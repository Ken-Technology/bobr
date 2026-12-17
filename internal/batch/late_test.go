// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch_test

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/batch"
	"github.com/Ken-Technology/bobr/internal/core"
)

// answerExecutor answers every row of a sync or flex chunk at once, as the executor does: succeeded on the
// chunk's lane with a sealed answer and its attempt (at the sync cost), then the chunk ended.
type answerExecutor struct{}

func (answerExecutor) Run(ctx context.Context, t *batch.Tick, job *core.BatchJob, c core.BatchChunk) error {
	rows, err := t.Parts.Store.ChunkRows(ctx, c.ID)
	if err != nil {
		return err
	}
	var moves []core.RowMove
	for _, r := range rows {
		if r.State != core.RowRunning || r.ChunkID != c.ID {
			continue
		}
		sealed, err := t.Env.SealAnswer(job.ID, r.ID, batch.RowAnswer{Response: &core.Response{
			Content: []core.ContentPart{{Type: "text", Text: "sync answer"}}, FinishReason: "stop"}})
		if err != nil {
			return err
		}
		lane := c.Lane
		moves = append(moves, core.RowMove{Seq: r.Seq, From: core.RowRunning, To: core.RowSucceeded, Lane: &lane, Result: sealed,
			Attempt: &core.BatchAttempt{Attempt: r.Attempts + 1, Lane: c.Lane, Vendor: c.Vendor, VendorModel: c.VendorModel,
				Status: "ok", CostUSD: syncCost}})
	}
	if _, err := t.Parts.Store.MoveRows(ctx, job.ID, moves); err != nil {
		return err
	}
	_, err = t.Parts.Store.MoveChunk(ctx, c.ID, core.ChunkRunning, core.ChunkEnded, core.ChunkMove{EndedAt: &t.Now})
	return err
}

func (answerExecutor) Wait(context.Context) {}

// abandonedAt279 runs the demo job to its last moment: its vendor batch cancelled at 219 s, polled at 250 s, and
// abandoned at 279 s with its rows answered on sync, so the job completed. It answers the abandoned chunk.
func abandonedAt279(t *testing.T, h *sched) (core.BatchJob, core.BatchChunk) {
	t.Helper()
	job, c := h.startEsc(t, escSpec)
	for _, d := range []time.Duration{219 * time.Second, 250 * time.Second, 279 * time.Second} {
		h.tickAt(t, job, d)
	}
	if j := h.getJob(t, job.ID); j.State != core.JobCompleted || j.Counts.Succeeded != 50 {
		t.Fatalf("job %+v", j)
	}
	c = h.chunkOf(t, job.ID, c.ID)
	if c.State != core.ChunkAbandoned || c.EndedAt != nil {
		t.Fatalf("chunk %+v", c)
	}
	return job, c
}

// answers are the job's results as custom id -> state, lane and answer text.
func (h *sched) answers(t *testing.T, jobID string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, r := range h.results(t, jobID) {
		text := ""
		if r.Response != nil && len(r.Response.Content) > 0 {
			text = r.Response.Content[0].Text
		}
		out[r.CustomID] = fmt.Sprintf("%s %s %s", r.State, r.Lane, text)
	}
	return out
}

// tenLate ends the cancelled vendor batch with its first 10 rows answered and billed, the others not.
func tenLate(h *sched) {
	h.mem.afterCancel = []memStatus{{st: core.VendorBatchStatus{State: "canceled", Total: 50, Done: 10}}}
	h.mem.setResults(func(b memBatch) ([]core.BatchResult, error) {
		var out []core.BatchResult
		for i, it := range b.Items {
			if i < 10 {
				out = append(out, memAnswer(it))
			} else {
				out = append(out, core.BatchResult{CustomID: it.CustomID, Status: "canceled"})
			}
		}
		return out, nil
	})
}

// A vendor batch abandoned at the last moment ends later with 10 billed answers for rows already answered on
// sync: one Late round records 10 ledger rows of their own (lane batch, attempt 1, ok, cost above 0, external id
// ending :late), appends each to its row's attempts, adds their cost to superseded_usd (the job's and the batch
// lane's), writes one superseded event, ends the chunk and deletes its files. The results are unchanged: the first
// answer wins. Reading the batch again adds nothing. A money rule: a billed answer is never dropped.
func TestLateAnswers(t *testing.T) {
	h := newEsc(t, answerExecutor{})
	job, c := abandonedAt279(t, h)
	before := h.answers(t, job.ID)
	tenLate(h)
	h.clock.at(c.NextPollAt.Add(time.Second))
	h.round(t)

	h.srv.Settle(t)
	late := 0
	for _, rows := range h.ledger(t, job.ID) {
		for _, r := range rows {
			if !strings.HasSuffix(r.ExternalID, ":late") {
				continue
			}
			late++
			if r.Lane != core.LaneBatch || r.Attempt != 1 || r.Status != "ok" || r.ErrorKind != "" || !near(r.CostUSD, batchCost) ||
				r.ID == r.CallID || !strings.HasPrefix(r.ExternalID, "batch:"+c.ID+":") || r.JobID != job.ID || r.Vendor != "fake-a" {
				t.Errorf("late ledger row %+v", r)
			}
		}
	}
	if late != 10 {
		t.Fatalf("%d late ledger rows, want 10", late)
	}
	for _, r := range h.rowsOf(t, job.ID, 50) {
		want := 2
		if r.Seq < 10 {
			want = 3
		}
		if r.Attempts != 2 || len(r.AttemptLog) != want || r.State != core.RowSucceeded || r.Lane != core.LaneSync {
			t.Fatalf("row %d: %+v", r.Seq, r)
		}
		if last := r.AttemptLog[want-1]; r.Seq < 10 && (last.Lane != core.LaneBatch || last.Attempt != 1 || last.Status != "ok") {
			t.Fatalf("row %d's late attempt %+v", r.Seq, last)
		}
	}
	j := h.getJob(t, job.ID)
	if !near(j.SupersededUSD, 10*batchCost) || !near(j.ByLane[core.LaneBatch].SupersededUSD, 10*batchCost) ||
		!near(j.ByLane[core.LaneBatch].CostUSD, 10*batchCost) || !near(j.CostUSD, 50*syncCost+10*batchCost) {
		t.Fatalf("job %+v", j)
	}
	es := h.eventsOfKind(t, job.ID, "superseded")
	if len(es) != 1 || es[0].Rows != 10 || es[0].ChunkID != c.ID {
		t.Fatalf("superseded events %+v", es)
	}
	if d := detail(t, es[0]); d["chunk"] != c.ID || d["target"] != "fake-a@batch" || d["rows"] != 10.0 || !near(d["usd"].(float64), 10*batchCost) {
		t.Fatalf("superseded detail %v", d)
	}
	if got := h.chunkOf(t, job.ID, c.ID); got.State != core.ChunkEnded || got.EndedAt == nil {
		t.Fatalf("chunk %+v", got)
	}
	if _, _, deletes := h.mem.counts(); deletes != 1 {
		t.Fatalf("the vendor's files were deleted %d times", deletes)
	}
	if after := h.answers(t, job.ID); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Fatalf("results changed:\nbefore %v\nafter  %v", before, after)
	}

	// The same results read again: nothing more.
	sqlExec(t, h.srv, `UPDATE batch_chunks SET state = 'abandoned', ended_at = NULL, next_poll_at = now() - interval '1 minute',
		poll_lease_until = NULL WHERE id = $1`, c.ID)
	h.round(t)
	h.srv.Settle(t)
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM calls WHERE job_id = $1 AND external_id LIKE '%:late'`, job.ID); n != 10 {
		t.Fatalf("%d late ledger rows after a second read, want 10", n)
	}
	if again := h.getJob(t, job.ID); !near(again.SupersededUSD, j.SupersededUSD) || !near(again.CostUSD, j.CostUSD) {
		t.Fatalf("job after a second read %+v", again)
	}
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND jsonb_array_length(attempt_log) = 3`, job.ID); n != 10 {
		t.Fatalf("%d rows with a late attempt after a second read, want 10", n)
	}
	if es := h.eventsOfKind(t, job.ID, "superseded"); len(es) != 1 {
		t.Fatalf("superseded events after a second read %+v", es)
	}
}

// A cancelled vendor batch is polled 30 s after the cancel, then 60 s, 120 s ... apart, never more than 15
// minutes, the interval kept in poll_every_s; past its submit plus its window plus 6 hours it is not polled.
func TestLatePollCadence(t *testing.T) {
	h := newEsc(t, answerExecutor{})
	job, c := h.startEsc(t, escSpec)
	h.tickAt(t, job, 219*time.Second)
	c = h.chunkOf(t, job.ID, c.ID)
	if c.PollEveryS != 30 || c.NextPollAt.Sub(*c.CancelRequestedAt) != 30*time.Second {
		t.Fatalf("after the cancel %+v", c)
	}
	h.tickAt(t, job, 250*time.Second)
	c = h.chunkOf(t, job.ID, c.ID)
	if c.PollEveryS != 60 {
		t.Fatalf("after the first poll %+v", c)
	}
	h.tickAt(t, job, 279*time.Second) // the last moment: abandoned
	if c = h.chunkOf(t, job.ID, c.ID); c.State != core.ChunkAbandoned {
		t.Fatalf("chunk %+v", c)
	}

	reads := h.mem.reads()
	for i, want := range []int{120, 240, 480, 900, 900, 900} {
		at := *c.NextPollAt
		h.clock.at(at)
		h.round(t)
		if got := h.mem.reads(); got != reads+1 {
			t.Fatalf("poll %d: %d status reads, want 1", i, got-reads)
		}
		reads++
		c = h.chunkOf(t, job.ID, c.ID)
		if gap := c.NextPollAt.Sub(at); c.PollEveryS != want || gap < time.Duration(want)*time.Second || gap > time.Duration(want)*time.Second+time.Second {
			t.Fatalf("poll %d: every %d s, next in %v; want %d s", i, c.PollEveryS, gap, want)
		}
		h.clock.at(at.Add(time.Duration(want-1) * time.Second)) // not due yet
		h.round(t)
		if got := h.mem.reads(); got != reads {
			t.Fatalf("poll %d: read again before its next poll", i)
		}
	}

	h.clock.at(c.SubmittedAt.Add(30*time.Hour + time.Minute)) // past submit + the 24 hour window + 6 hours
	h.round(t)
	h.clock.at(c.SubmittedAt.Add(60 * time.Hour))
	h.round(t)
	if got := h.mem.reads(); got != reads {
		t.Fatalf("%d status reads past the window", got-reads)
	}
	if c = h.chunkOf(t, job.ID, c.ID); c.State != core.ChunkAbandoned || c.EndedAt != nil {
		t.Fatalf("chunk past the window %+v", c)
	}
}

// A billed result naming an attempt of the row that never went out in this vendor batch is not hedge tax: only an
// attempt the row's attempt list holds on the chunk's target is recorded late. A money rule.
func TestLateAnswerOfAnotherAttempt(t *testing.T) {
	h := newEsc(t, answerExecutor{})
	job, c := abandonedAt279(t, h)
	tenLate(h)
	h.mem.setResults(func(b memBatch) ([]core.BatchResult, error) {
		var out []core.BatchResult
		for i, it := range b.Items {
			switch {
			case i < 10:
				out = append(out, memAnswer(it))
			case i < 15: // attempt 2 of the row ran on sync, not in this vendor batch
				it.CustomID = strings.TrimSuffix(it.CustomID, "-1") + "-2"
				out = append(out, memAnswer(it))
			default:
				out = append(out, core.BatchResult{CustomID: it.CustomID, Status: "canceled"})
			}
		}
		return out, nil
	})
	h.clock.at(c.NextPollAt.Add(time.Second))
	h.round(t)

	h.srv.Settle(t)
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM calls WHERE job_id = $1 AND external_id LIKE '%:late'`, job.ID); n != 10 {
		t.Fatalf("%d late ledger rows, want 10", n)
	}
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND jsonb_array_length(attempt_log) = 3`, job.ID); n != 10 {
		t.Fatalf("%d rows with a late attempt, want 10", n)
	}
	if j := h.getJob(t, job.ID); !near(j.SupersededUSD, 10*batchCost) {
		t.Fatalf("job %+v", j)
	}
	if got := h.chunkOf(t, job.ID, c.ID); got.State != core.ChunkEnded {
		t.Fatalf("chunk %+v", got)
	}
}

// racingStore is the store of a process that loses a race to another: before its first write that answers rows
// from a vendor batch, the other process escalates those rows (each moved to queued with its batch attempt
// recorded as canceled), as escalation at the last moment does.
type racingStore struct {
	core.Store
	armed atomic.Bool
}

func (s *racingStore) AppendAttempts(ctx context.Context, jobID string, moves []core.RowMove) ([]int64, error) {
	var first []core.RowMove
	for _, m := range moves {
		if m.To == core.RowSucceeded && m.Attempt != nil && m.Attempt.Lane == core.LaneBatch {
			at := core.BatchAttempt{Attempt: m.Attempt.Attempt, Lane: m.Attempt.Lane, Vendor: m.Attempt.Vendor,
				VendorModel: m.Attempt.VendorModel, Tier: m.Attempt.Tier, Status: "error", ErrorKind: core.ErrCanceled}
			first = append(first, core.RowMove{Seq: m.Seq, From: core.RowRunning, To: core.RowQueued, Exclude: "fake-a@batch", Attempt: &at})
		}
	}
	if len(first) > 0 && s.armed.CompareAndSwap(true, false) {
		if _, err := s.Store.AppendAttempts(ctx, jobID, first); err != nil {
			return nil, err
		}
	}
	return s.Store.AppendAttempts(ctx, jobID, moves)
}

// A billed answer whose row another process moved on between the read and the write is not dropped: it is a late
// answer, with a ledger row of its own (external id ending :late), its attempt appended, its cost in
// superseded_usd, and one superseded event. A money rule: a billed answer is never dropped from the ledger.
func TestLateAnswerRowMovedFirst(t *testing.T) {
	racing := &racingStore{}
	h := newEscWith(t, nil, []func(*api.Parts){func(p *api.Parts) {
		racing.Store = p.Store
		p.Store = racing
	}})
	tenLate(h)
	job, c := h.startEsc(t, escSpec)
	h.tickAt(t, job, 219*time.Second)
	racing.armed.Store(true)
	h.tickAt(t, job, 250*time.Second) // the first poll after the cancel reads the 10 answers
	if racing.armed.Load() {
		t.Fatal("no write answered rows from the vendor batch")
	}

	h.srv.Settle(t)
	late, answered := 0, 0
	for _, rows := range h.ledger(t, job.ID) {
		for _, r := range rows {
			switch {
			case strings.HasSuffix(r.ExternalID, ":late"):
				late++
				if r.Lane != core.LaneBatch || r.Attempt != 1 || r.Status != "ok" || !near(r.CostUSD, batchCost) || r.ID == r.CallID ||
					r.ExternalID != fmt.Sprintf("batch:%s:%d:late", c.ID, sqlInt(t, h.srv, `SELECT seq FROM batch_rows WHERE id = $1`, r.CallID)) {
					t.Errorf("late ledger row %+v", r)
				}
			case r.Status == "ok":
				answered++
			}
		}
	}
	if late != 10 || answered != 0 {
		t.Fatalf("%d late ledger rows and %d answers, want 10 and 0", late, answered)
	}
	for _, r := range h.rowsOf(t, job.ID, 10) {
		if r.State == core.RowSucceeded || len(r.AttemptLog) != 2 || r.AttemptLog[0].ErrorKind != core.ErrCanceled ||
			r.AttemptLog[1].Status != "ok" || r.AttemptLog[1].Attempt != 1 || r.Attempts != 1 {
			t.Fatalf("row %d: %+v", r.Seq, r)
		}
	}
	if j := h.getJob(t, job.ID); !near(j.SupersededUSD, 10*batchCost) || !near(j.ByLane[core.LaneBatch].SupersededUSD, 10*batchCost) {
		t.Fatalf("job %+v", j)
	}
	es := h.eventsOfKind(t, job.ID, "superseded")
	if len(es) != 1 || es[0].Rows != 10 || es[0].ChunkID != c.ID {
		t.Fatalf("superseded events %+v", es)
	}
	if d := detail(t, es[0]); d["target"] != "fake-a@batch" || !near(d["usd"].(float64), 10*batchCost) {
		t.Fatalf("superseded detail %v", d)
	}
	if es := h.eventsOfKind(t, job.ID, "escalated"); len(es) != 1 || es[0].Rows != 40 {
		t.Fatalf("escalated events %+v", es)
	}
}

// A tenant delete keeps the tenant's rows of a job whose vendor batch the late poller still polls, with keep usage and
// without: the job completed on sync with its vendor batch abandoned, so every row has ended, but each billed answer
// that batch gives later needs its row to be recorded. The delete deletes none of them and answers not complete,
// with the 50 rows in remaining.batch_rows, but takes their request and result at once, with their bytes: recording a
// late answer reads only a row's metadata. The late answers then come and are recorded as they are with no delete
// (10 ledger rows ending :late, their cost in superseded_usd), and write no text back. Once the batch has ended, a
// rerun deletes the rows and answers complete. A money rule: a billed answer is never dropped.
func TestLateAnswersAfterTenantDelete(t *testing.T) {
	for _, keep := range []string{"", core.TenantKeepUsage} {
		t.Run("keep="+keep, func(t *testing.T) {
			ctx := context.Background()
			h := newEsc(t, answerExecutor{})
			job, c := abandonedAt279(t, h)
			sqlExec(t, h.srv, `UPDATE batch_rows SET tenant = 'acme' WHERE job_id = $1`, job.ID)
			audit := core.Audit{Reason: "acme left", Actor: "admin", ActorKind: "key"}
			const withText = `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND (request IS NOT NULL OR result IS NOT NULL)`
			if n := sqlInt(t, h.srv, withText, job.ID); n != 50 || h.getJob(t, job.ID).Bytes <= 0 {
				t.Fatalf("%d rows hold text before the delete, want 50, and the job's bytes above 0", n)
			}

			res, err := h.srv.Store.DeleteTenantData(ctx, job.Project, "acme", keep, false, audit)
			if err != nil {
				t.Fatal(err)
			}
			if res.Counts.BatchRows != 0 || res.Complete == nil || *res.Complete || res.Remaining == nil || res.Remaining.BatchRows != 50 {
				t.Errorf("delete %+v complete %v remaining %+v: want no batch row deleted, the 50 rows remaining", res.Counts,
					res.Complete, res.Remaining)
			}
			if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1`, job.ID); n != 50 {
				t.Errorf("the job has %d rows after the delete, want 50", n)
			}
			if n := sqlInt(t, h.srv, withText, job.ID); n != 0 {
				t.Errorf("%d rows keep their request or result after the delete, want none", n)
			}
			if b := h.getJob(t, job.ID).Bytes; b != 0 {
				t.Errorf("the job holds %d bytes after the delete, want 0", b)
			}

			tenLate(h)
			h.clock.at(c.NextPollAt.Add(time.Second))
			h.round(t)
			h.srv.Settle(t)
			if n := sqlInt(t, h.srv, `SELECT count(*) FROM calls WHERE job_id = $1 AND external_id LIKE '%:late'`, job.ID); n != 10 {
				t.Fatalf("%d late ledger rows, want 10", n)
			}
			if j := h.getJob(t, job.ID); !near(j.SupersededUSD, 10*batchCost) {
				t.Fatalf("superseded %v, want %v", j.SupersededUSD, 10*batchCost)
			}
			if got := h.chunkOf(t, job.ID, c.ID); got.State != core.ChunkEnded {
				t.Fatalf("chunk %+v, want ended", got)
			}
			if n := sqlInt(t, h.srv, withText, job.ID); n != 0 {
				t.Errorf("%d rows hold text after the late answers, want none", n)
			}

			again, err := h.srv.Store.DeleteTenantData(ctx, job.Project, "acme", keep, false, audit)
			if err != nil {
				t.Fatal(err)
			}
			if again.Counts.BatchRows != 50 || again.Complete == nil || !*again.Complete {
				t.Fatalf("the rerun %+v complete %v remaining %+v: want the 50 rows deleted, and complete", again.Counts,
					again.Complete, again.Remaining)
			}
		})
	}
}
