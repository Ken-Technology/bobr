// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"context"
	"errors"
	"runtime/debug"
	"slices"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/redact"
)

// Late answers: a vendor batch cancelled ahead of a deadline, or abandoned, is polled until the vendor ends it,
// or until its submit plus its window plus 6 hours. A cancel returns the work the vendor finished, billed, and a
// vendor may finish rows after bobr gave up on them. The first answer wins: a row still running in the chunk
// takes its answer as ingest takes any. A later billed answer is never dropped: it becomes a ledger row of its
// own, and its cost the job's superseded_usd, the hedge tax.

// eventSuperseded tells of the late answers one poll found.
const eventSuperseded = "superseded"

const (
	lateChunksPerRound = 20
	lateGrace          = 6 * time.Hour              // how long after its window a vendor batch is still polled
	lateHorizon        = 168*time.Hour + lateGrace  // the longest window, plus the grace
	latePollMax        = 15 * time.Minute           // the longest wait between two late polls
	lateStop           = lateHorizon + 24*time.Hour // a chunk past its window is next due here: never taken again
)

// Late polls the cancelled and abandoned vendor batches that are due, of any job, each under a poll lease and
// each its own failure boundary.
func (escalator) Late(ctx context.Context, t *Tick) error {
	chunks, err := t.store().LateChunks(ctx, t.Now, t.Now.Add(-lateHorizon), lateChunksPerRound)
	if err != nil {
		return err
	}
	for _, c := range chunks {
		if ctx.Err() != nil {
			return nil // the server stops: the poll leases lapse
		}
		lateOne(ctx, t, c)
	}
	return nil
}

// lateOne polls one chunk; an error or a panic is a Warn line, and the next chunk goes on.
func lateOne(ctx context.Context, t *Tick, c core.BatchChunk) {
	defer func() {
		if recover() != nil {
			// The stack names the step; the panic value is never logged, as it might hold row text.
			t.log().Warn("batch: a late poll panicked", "job", c.JobID, "chunk", c.ID, "stack", string(debug.Stack()))
		}
	}()
	if err := pollLate(ctx, t, c); err != nil && ctx.Err() == nil {
		t.log().Warn("batch: a cancelled vendor batch was not polled; it is polled again later", "job", c.JobID, "chunk", c.ID, "err", err)
	}
}

// pollLate reads one late chunk's status. Not ended: the next poll, backed off. Ended: its results are read, the
// rows a cancel ahead did not answer go to a fast lane, the chunk ends and the vendor's files are deleted. An
// error changes no row: the next poll tries again.
func pollLate(ctx context.Context, t *Tick, c core.BatchChunk) error {
	job, err := t.store().GetBatchJob(ctx, c.Project, c.JobID)
	if err != nil {
		return err
	}
	snap, err := t.registry().Snapshot(c.Project)
	if err != nil {
		return err
	}
	vb, _ := batchAPI(t.Env, snap.Vendors[c.Vendor])
	if c.SubmittedAt == nil || !t.Now.Before(c.SubmittedAt.Add(time.Duration(vb.Effective("", core.VendorBatch{}).WindowHours)*time.Hour+lateGrace)) {
		// Past its window: no answer comes any more, and its files are the retention task's. Its next poll is
		// past LateChunks' oldest, so it is never taken again.
		return t.store().SetChunkPoll(ctx, c.ID, t.Now.Add(lateStop), c.PollEveryS)
	}
	a, tg, err := chunkVendor(t, snap, c)
	if err != nil {
		return errors.Join(err, latePoll(ctx, t, c))
	}
	st, err := a.Status(ctx, tg, chunkRef(c))
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return errors.Join(errors.New("the vendor batch's status: "+redact.Text(err.Error(), tg.APIKey)), latePoll(ctx, t, c))
	}
	switch st.State {
	case "ended", "expired", "canceled":
		if err := lateResults(ctx, t, job, snap, c, a, tg); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return errors.Join(err, latePoll(ctx, t, c))
		}
	case "failed": // no results to read
	default:
		return latePoll(ctx, t, c)
	}
	// The cancel finished first: the rows it did not answer go to a fast lane now, before the chunk ends.
	if c.Error == core.ChunkCanceledAhead && c.State == core.ChunkCanceling && job.State == core.JobRunning {
		rows, err := runningRows(ctx, t, c)
		if err == nil {
			err = escalateRows(ctx, t, job, snap, c, rows)
		}
		if err != nil {
			return errors.Join(err, latePoll(ctx, t, c))
		}
	}
	if _, err := t.store().MoveChunk(ctx, c.ID, c.State, core.ChunkEnded, core.ChunkMove{EndedAt: &t.Now}); err != nil {
		return ignoreConflict(err) // another process ended it, and deletes the files
	}
	settleRest(c.ID)
	if err := a.Delete(ctx, tg, chunkRef(c)); err != nil && ctx.Err() == nil {
		t.log().Warn("batch: the files of a vendor batch were not deleted", "job", job.ID, "chunk", c.ID, "vendor", c.Vendor,
			"err", redact.Text(err.Error(), tg.APIKey))
	}
	return nil
}

// latePoll sets a late chunk's next poll: its interval doubled, from 30 seconds, at most 15 minutes.
func latePoll(ctx context.Context, t *Tick, c core.BatchChunk) error {
	every := pollFirst
	if c.PollEveryS > 0 {
		every = min(2*time.Duration(c.PollEveryS)*time.Second, latePollMax)
	}
	return t.store().SetChunkPoll(ctx, c.ID, t.Now.Add(every), int(every/time.Second))
}

// lateResults reads an ended vendor batch's results a page at a time, and writes one superseded event for the
// late answers it recorded.
func lateResults(ctx context.Context, t *Tick, job *core.BatchJob, snap *core.Snapshot, c core.BatchChunk, a core.BatchAdapter, tg core.Target) error {
	rc := newRecorder(t, job, snap, &c, tg, nil)
	ahead := c.Error == core.ChunkCanceledAhead && job.State == core.JobRunning
	rows, usd := 0, 0.0
	page := make([]core.BatchResult, 0, ingestPage)
	flush := func() error {
		n, cost, err := rc.late(ctx, page, ahead)
		rows, usd, page = rows+n, usd+cost, page[:0]
		return err
	}
	err := a.Results(ctx, tg, chunkRef(c), func(r core.BatchResult) error {
		if page = append(page, r); len(page) < ingestPage {
			return nil
		}
		return flush()
	})
	if err == nil && len(page) > 0 {
		err = flush()
	}
	if rows > 0 {
		t.event(ctx, job.ID, eventSuperseded, rows, map[string]any{"chunk": c.ID, "target": chunkKey(c).String(), "rows": rows,
			"usd": round9(usd)}, c.ID)
	}
	if err != nil {
		return errors.New("the results were not read: " + redact.Text(err.Error(), tg.APIKey))
	}
	return nil
}

// late records one page of a late chunk's results. A row still running in the chunk takes its result as ingest
// takes any; in a chunk cancelled ahead of a running job, one the cancel did not answer is left for escalation.
// A billed answer for a row that left the chunk (answered elsewhere, or moved on) is a late answer, recorded
// through the ledger's no-move form, when the row's attempts hold the attempt it names in this vendor batch. A
// row answered by this vendor batch, a result that billed nothing, or one naming an attempt bobr never sent here
// is left as it is. It answers the late answers appended and their cost.
func (rc *recorder) late(ctx context.Context, results []core.BatchResult, ahead bool) (int, float64, error) {
	seqs := make([]int64, 0, len(results))
	for _, r := range results {
		if seq, _, ok := parseCustomID(r.CustomID); ok {
			seqs = append(seqs, seq)
		}
	}
	rows, err := rc.tk.store().LateRows(ctx, rc.job.ID, seqs)
	if err != nil {
		return 0, 0, err
	}
	bySeq := make(map[int64]core.BatchRow, len(rows))
	for _, r := range rows {
		bySeq[r.Seq] = r
	}
	var answers []core.BatchResult
	var late []attempt
	for _, r := range results {
		seq, att, ok := parseCustomID(r.CustomID)
		row, known := bySeq[seq]
		if !ok || !known || rc.seen[seq] {
			rc.tk.log().Debug("batch: a late result names no row of the job, or one already read", "job", rc.job.ID, "chunk", rc.c.ID)
			continue
		}
		switch {
		case row.State == core.RowRunning && row.ChunkID == rc.c.ID:
			if ahead && unanswered(r) {
				rc.seen[seq] = true // left running: escalation moves it
				continue
			}
			rc.rows[seq] = row
			answers = append(answers, r) // page marks it seen
		case row.State == core.RowSucceeded && row.ChunkID == rc.c.ID:
			rc.seen[seq] = true // its answer came from this vendor batch
		default:
			rc.seen[seq] = true
			if u := resultUsage(r); r.Status == "succeeded" && hasUsage(u) && rc.sentHere(row, att) {
				a := rc.attempt(ctx, row)
				a.Attempt, a.Status, a.HTTP, a.Usage = att, "ok", 200, u
				late = append(late, a)
			}
		}
	}
	if len(answers) > 0 {
		if err := rc.page(ctx, answers); err != nil {
			return 0, 0, err
		}
	}
	appended, usd, err := recordLate(ctx, rc.tk, late)
	return len(appended), usd, err
}

// sentHere reports whether the row's attempt att went out in this vendor batch: its attempts hold attempt att on
// the chunk's target.
func (rc *recorder) sentHere(row core.BatchRow, att int) bool {
	return slices.ContainsFunc(row.AttemptLog, func(a core.BatchAttempt) bool {
		return a.Attempt == att && a.Lane == rc.c.Lane && a.Vendor == rc.c.Vendor && a.VendorModel == rc.c.VendorModel &&
			a.Tier == rc.c.Tier
	})
}

// unanswered reports whether a result is one a cancel leaves: no answer, and no error of the row's own.
func unanswered(r core.BatchResult) bool {
	return r.Status != "succeeded" && (r.Err == nil || r.Err.Kind == core.ErrCanceled || r.Err.Kind == core.ErrExpired)
}

// resultUsage is what a result billed: its own usage, else its answer's.
func resultUsage(r core.BatchResult) core.Usage {
	switch {
	case hasUsage(r.Usage):
		return r.Usage
	case r.Response != nil:
		return r.Response.Usage
	case r.Embed != nil:
		return r.Embed.Usage
	}
	return r.Usage
}
