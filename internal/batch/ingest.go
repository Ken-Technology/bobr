// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/redact"
)

// Ingest: the results of an ended vendor batch read into its rows, a page of 1,000 at a time, each page one
// store write. It is safe to repeat: every ledger row's external_id is batch:<chunk id>:<seq>, which the
// ledger skips when it has it, and every row move is a compare-and-set that never appends an attempt twice.

const ingestPage = 1000

// The errors ingest gives rows. They are bobr's own words, never the vendor's or the row's.
const (
	msgUnanswered    = "the vendor batch ended without answering the row"
	msgVendorFailed  = "the vendor batch did not answer the row"
	msgEmptyAnswer   = "the vendor batch answered the row with nothing"
	msgJobCanceled   = "the job was canceled"
	msgBatchCanceled = "the vendor batch was cancelled before it answered the row"
	msgNotTaken      = "the vendor did not take the batch"
	msgAttemptFailed = "the row's attempt in the vendor batch failed"
)

// ingest reads an ended vendor batch's results into its rows (the Spec's requirement 4). An error from
// reading the results leaves every row and the chunk as they are.
func ingest(ctx context.Context, tk *Tick, job *core.BatchJob, c core.BatchChunk) error {
	snap, err := tk.registry().Snapshot(job.Project)
	if err != nil {
		return err
	}
	_, a := batchAPI(tk.Env, snap.Vendors[c.Vendor])
	if a == nil {
		return fmt.Errorf("chunk %s: vendor %s has no batch API bobr can use", c.ID, c.Vendor)
	}
	tg, err := vendorTarget(tk, snap, c)
	if err != nil {
		return fmt.Errorf("chunk %s: %w", c.ID, err)
	}
	rows, err := tk.store().ChunkRows(ctx, c.ID)
	if err != nil {
		return err
	}
	rc := newRecorder(tk, job, snap, &c, tg, rows)
	for i := range rows {
		rows[i].Request = nil // ingest never needs the text
	}

	ref := core.VendorBatchRef{ID: c.VendorBatchID, Files: c.VendorFiles}
	page := make([]core.BatchResult, 0, ingestPage)
	err = a.Results(ctx, tg, ref, func(r core.BatchResult) error {
		page = append(page, r)
		if len(page) < ingestPage {
			return nil
		}
		err := rc.page(ctx, page)
		page = page[:0]
		return err
	})
	if err == nil && len(page) > 0 {
		err = rc.page(ctx, page)
	}
	if err != nil {
		return errors.New("chunk " + c.ID + ": the results were not read: " + redact.Text(err.Error(), tg.APIKey))
	}

	// The rows the vendor did not answer: kind expired, or canceled in a canceling job.
	var unanswered []core.BatchRow
	for _, r := range rows {
		switch {
		case rc.seen[r.Seq]:
		case r.State == core.RowRunning && r.ChunkID == c.ID:
			unanswered = append(unanswered, r)
		default:
			rc.countDone(r)
		}
	}
	kind, msg := core.ErrExpired, msgUnanswered
	if job.State == core.JobCanceling {
		kind, msg = core.ErrCanceled, msgBatchCanceled
	}
	if err := rc.failRows(ctx, unanswered, kind, msg, nil); err != nil {
		return errors.New("chunk " + c.ID + ": the rows the vendor did not answer were not recorded: " + err.Error())
	}
	settleRest(c.ID)
	rc.counts.Total = int64(c.Rows)
	m := core.ChunkMove{Counts: &rc.counts}
	if c.EndedAt == nil {
		m.EndedAt = &tk.Now
	}
	if _, err := tk.store().MoveChunk(ctx, c.ID, c.State, core.ChunkEnded, m); err != nil {
		return ignoreConflict(err) // read again at the next poll; another process that ended it deletes the files
	}
	// The files go once the chunk is ended, so a delete never comes before a read that may still be needed.
	if err := a.Delete(ctx, tg, ref); err != nil {
		if ctx.Err() == nil {
			tk.log().Warn("batch: the files of a vendor batch were not deleted", "job", job.ID, "chunk", c.ID, "vendor", c.Vendor,
				"err", redact.Text(err.Error(), tg.APIKey))
		}
	} else if len(c.VendorFiles) > 0 {
		// The files are gone, so retention has nothing left to delete at the vendor for this chunk.
		if _, err := tk.store().ClearBatchChunkFiles(ctx, c.ID, c.VendorFiles); err != nil && ctx.Err() == nil {
			tk.log().Warn("batch: a chunk's vendor files were deleted but are still listed", "job", job.ID, "chunk", c.ID, "err", err)
		}
	}
	return nil
}

// recorder records the attempts of one chunk's rows: an ingest, a submit's refused rows, a failed vendor batch.
type recorder struct {
	tk      *Tick
	job     *core.BatchJob
	c       *core.BatchChunk
	tg      core.Target
	g       *groups
	snap    *core.Snapshot
	rows    map[int64]core.BatchRow // the chunk's rows by seq, without their text
	seen    map[int64]bool          // the rows a result named
	started time.Time               // the chunk's submit
	counts  core.RowCounts          // what the results said, for the chunk
}

// newRecorder is a recorder of chunk c's rows, their text dropped.
func newRecorder(tk *Tick, job *core.BatchJob, snap *core.Snapshot, c *core.BatchChunk, tg core.Target, rows []core.BatchRow) *recorder {
	rc := &recorder{tk: tk, job: job, c: c, tg: tg, g: newGroups(tk, job, snap, c.Model), snap: snap,
		rows: make(map[int64]core.BatchRow, len(rows)), seen: map[int64]bool{}, started: tk.Now}
	if c.SubmittedAt != nil {
		rc.started = *c.SubmittedAt
	}
	for _, r := range rows {
		r.Request = nil // no step after the submit needs the text
		rc.rows[r.Seq] = r
	}
	return rc
}

// page records one page of results in one store write, then hands the page's failed rows to the Outcome step
// together.
func (rc *recorder) page(ctx context.Context, results []core.BatchResult) error {
	var as []attempt
	var again []RowFailure // failed attempts an earlier read recorded, whose Outcome step never ran
	for _, r := range results {
		seq, att, ok := parseCustomID(r.CustomID)
		row, known := rc.rows[seq]
		if !ok || !known || rc.seen[seq] {
			rc.tk.log().Debug("batch: a result names no row of the vendor batch, or one already read", "job", rc.job.ID, "chunk", rc.c.ID)
			continue
		}
		rc.seen[seq] = true
		answered := r.Status == "succeeded" && (r.Response != nil || r.Embed != nil)
		switch {
		case row.State != core.RowRunning || row.ChunkID != rc.c.ID:
			rc.countDone(row)
			rc.tk.log().Debug("batch: a result of a row that left the vendor batch is skipped", "job", rc.job.ID, "chunk", rc.c.ID, "row", row.ID)
		case att == row.Attempts+1:
			a, err := rc.attemptOf(ctx, row, r, answered)
			if err != nil {
				return err
			}
			as = append(as, a)
		case att == row.Attempts && !answered && rc.job.State != core.JobCanceling:
			a := rc.attempt(ctx, row)
			kind, msg, _ := rc.resultError(a.Res, row, r)
			rc.counts.Failed++
			again = append(again, rc.failure(row, kind, msg))
		default:
			rc.tk.log().Debug("batch: a result of another attempt of the row is skipped", "job", rc.job.ID, "chunk", rc.c.ID, "row", row.ID)
		}
	}
	return rc.record(ctx, as, again)
}

// attemptOf is the attempt one result records. A succeeded result's answer is sealed into its move.
func (rc *recorder) attemptOf(ctx context.Context, row core.BatchRow, r core.BatchResult, answered bool) (attempt, error) {
	a := rc.attempt(ctx, row)
	a.Usage = r.Usage
	switch {
	case hasUsage(a.Usage):
	case r.Response != nil:
		a.Usage = r.Response.Usage
	case r.Embed != nil:
		a.Usage = r.Embed.Usage
	}
	if !answered {
		kind, msg, status := rc.resultError(a.Res, row, r)
		rc.fail(&a, kind, msg)
		a.HTTP = status
		return a, nil
	}
	sealed, err := rc.tk.Env.SealAnswer(rc.job.ID, row.ID, RowAnswer{Response: r.Response, Embed: r.Embed})
	if err != nil {
		return attempt{}, err
	}
	rc.counts.Succeeded++
	lane := core.LaneBatch
	a.Status, a.HTTP = "ok", 200
	a.Move = core.RowMove{From: core.RowRunning, To: core.RowSucceeded, Result: sealed, Lane: &lane}
	return a, nil
}

// failRows records a failed attempt of kind, with no usage, for each of rows, a page at a time, and hands them
// to the Outcome step; in a canceling job they are canceled instead. ve, when set, is the vendor's own answer
// (an HTTP status): each row keeps its message as the call pipeline keeps it (vendorMessage), and its status.
// A row whose last attempt is already one here (triedHere) gets no other: it goes to the Outcome step as it is,
// and in a canceling job is left for the job's end to cancel.
func (rc *recorder) failRows(ctx context.Context, rows []core.BatchRow, kind core.ErrorKind, msg string, ve *core.VendorError) error {
	var fresh []core.BatchRow
	var again []RowFailure
	for _, row := range rows {
		last, ok := rc.triedHere(row)
		switch {
		case !ok:
			fresh = append(fresh, row)
		case rc.job.State == core.JobCanceling:
			rc.counts.Canceled++
		default:
			rc.counts.Failed++
			m := msg
			if last.ErrorKind != kind {
				m = msgAttemptFailed
			}
			again = append(again, rc.failure(row, last.ErrorKind, m))
		}
	}
	for len(fresh) > 0 {
		n := min(len(fresh), ingestPage)
		as := make([]attempt, n)
		for i, row := range fresh[:n] {
			as[i] = rc.attempt(ctx, row)
			m := msg
			if ve != nil {
				m, as[i].HTTP = cmp.Or(vendorMessage(as[i].Res, row, ve, rc.tg.APIKey), msgNotTaken), ve.HTTPStatus
			}
			rc.fail(&as[i], kind, m)
		}
		if err := rc.record(ctx, as, nil); err != nil {
			return err
		}
		fresh = fresh[n:]
	}
	return rc.record(ctx, nil, again)
}

// triedHere reports whether a running row's last attempt is already one on this chunk's target that billed
// nothing: refused at the chunk's submit, or failed by an earlier read of its results, with the Outcome step not
// run after it (its write failed). Such a row was never sent, or its attempt here is recorded. An attempt on the
// same target in an earlier chunk (a retry rule sent the row back to it) is not one here: the row has not changed
// since it joined this chunk (CreateChunk stamps both in one transaction).
func (rc *recorder) triedHere(row core.BatchRow) (core.BatchAttempt, bool) {
	if len(row.AttemptLog) == 0 {
		return core.BatchAttempt{}, false
	}
	last := row.AttemptLog[len(row.AttemptLog)-1]
	return last, last.Attempt == row.Attempts && last.Status != "ok" && last.Lane == core.LaneBatch && last.Vendor == rc.c.Vendor &&
		last.VendorModel == rc.c.VendorModel && last.Tier == rc.c.Tier && !hasUsage(last.Usage) && row.UpdatedAt.After(rc.c.CreatedAt)
}

// record records the attempts in one store write, then hands the failed rows whose attempt it recorded, and
// again, to the Outcome step together, each row as its move left it: its attempt here last in its attempt log. A
// row's admission leaves the book only once its move applied: a failed write leaves it, with its Settle, for the
// retry.
func (rc *recorder) record(ctx context.Context, as []attempt, again []RowFailure) error {
	moved, err := recordAttempts(ctx, rc.tk, as)
	if err != nil {
		return err
	}
	failed := again
	for _, a := range as {
		if !moved[a.Row.Seq] {
			continue
		}
		book.take(rc.c.ID, a.Row.Seq) // settled by recordAttempts
		if a.Move.To == core.RowRunning {
			row := a.Row
			row.Attempts++
			row.AttemptLog = append(slices.Clone(row.AttemptLog), *a.Move.Attempt)
			failed = append(failed, rc.failure(row, a.Kind, a.Message))
		}
	}
	if len(failed) == 0 {
		return nil
	}
	return rc.tk.Env.Steps.Outcome.RowsFailed(ctx, rc.tk, rc.job, failed)
}

// attempt is the attempt of one of the chunk's rows, with no result yet, and the row's admission from the book:
// its Settle, its budget mark, what preparing it gave, and the resolve it was sent under. A row the book does not
// hold (another process sent it) is resolved again on the chunk's model; one whose group no longer resolves is
// recorded under the chunk's model.
func (rc *recorder) attempt(ctx context.Context, row core.BatchRow) attempt {
	row.Request = nil // no step after the submit needs the text
	a := attempt{Job: rc.job, Chunk: rc.c, Target: rc.tg, Row: row, Attempt: row.Attempts + 1, Started: rc.started, Ended: rc.tk.Now}
	e, ok := book.peek(rc.c.ID, row.Seq)
	a.Budget, a.Settle = e.Budget, e.Settle
	if ok && e.Res != nil {
		a.Res, a.Prepared = e.Res, &e.Prepared
		return a
	}
	res, err := rc.g.of(ctx, row)
	if err != nil {
		res = chunkResolved(rc.job, rc.snap, rc.c)
	}
	a.Res = res
	return a
}

// fail makes a a failed attempt of kind: its row stays running for the Outcome step, or in a canceling job is
// canceled.
func (rc *recorder) fail(a *attempt, kind core.ErrorKind, msg string) {
	a.Status, a.Kind, a.Message = "error", kind, msg
	a.Move = failMove(rc.job)
	if a.Move.To == core.RowCanceled {
		rc.counts.Canceled++
	} else {
		rc.counts.Failed++
	}
}

// countDone counts, for the chunk, a row an earlier read of the results already recorded: a repeat read gives
// the chunk the same counts as the first.
func (rc *recorder) countDone(row core.BatchRow) {
	switch {
	case row.State == core.RowSucceeded && row.ChunkID == rc.c.ID:
		rc.counts.Succeeded++
	case row.State == core.RowCanceled:
		rc.counts.Canceled++
	default:
		rc.counts.Failed++
	}
}

// resultError is a result's error kind, its message (bobr's own words where the vendor's is not kept) and its
// HTTP status.
func (rc *recorder) resultError(res *core.Resolved, row core.BatchRow, r core.BatchResult) (core.ErrorKind, string, int) {
	switch {
	case r.Status == "succeeded":
		return core.ErrEmptyOutput, msgEmptyAnswer, 0
	case r.Err != nil:
		// A result's error is the vendor's answer whatever HTTP status the adapter gives it (an Anthropic row error
		// has none), so its text is kept only where the call's text may be.
		ve := *r.Err
		ve.HTTPStatus = cmp.Or(ve.HTTPStatus, http.StatusOK)
		msg := cmp.Or(vendorMessage(res, row, &ve, rc.tg.APIKey), msgVendorFailed)
		return cmp.Or(r.Err.Kind, core.ErrServer), msg, r.Err.HTTPStatus
	case r.Status == "expired":
		return core.ErrExpired, msgUnanswered, 0
	case r.Status == "canceled":
		return core.ErrCanceled, msgBatchCanceled, 0
	}
	return core.ErrServer, msgVendorFailed, 0
}

// vendorMessage is a vendor error's message as a row and its ledger row keep it, the key redacted. As the call
// pipeline keeps it: when the vendor answered with an HTTP status (its text may quote the request), only where
// the call's text may be kept; and never for a sensitive row ("").
func vendorMessage(res *core.Resolved, row core.BatchRow, ve *core.VendorError, key string) string {
	if row.Sensitive || res == nil || res.Sensitive || ve.HTTPStatus != 0 && !res.CaptureOn() {
		return ""
	}
	return cut(redact.Text(ve.Message, key), maxMessage)
}

// failMove is the move of a row whose attempt failed: it stays running for the Outcome step, or in a canceling
// job it is canceled.
func failMove(job *core.BatchJob) core.RowMove {
	if job.State == core.JobCanceling {
		return core.RowMove{From: core.RowRunning, To: core.RowCanceled, ErrorKind: core.ErrCanceled, ErrorMessage: msgJobCanceled}
	}
	return core.RowMove{From: core.RowRunning, To: core.RowRunning}
}

// failure is a row's failed attempt as the Outcome step gets it.
func (rc *recorder) failure(row core.BatchRow, kind core.ErrorKind, msg string) RowFailure {
	return RowFailure{Row: row, Chunk: rc.c, Target: core.TargetKey{Vendor: rc.c.Vendor, VendorModel: rc.c.VendorModel, Lane: rc.c.Lane},
		Kind: kind, Message: cut(msg, maxMessage)}
}

// chunkResolved stands in for the resolve of a row whose group no longer resolves: the job's operation on the
// chunk's model, so its ledger row is still priced.
func chunkResolved(job *core.BatchJob, snap *core.Snapshot, c *core.BatchChunk) *core.Resolved {
	op := snap.Operations[job.Operation]
	return &core.Resolved{Operation: job.Operation, Group: op.Group, Type: opType(op), ModelName: c.Model, Model: snap.Models[c.Model]}
}
