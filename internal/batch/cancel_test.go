// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch_test

import (
	"context"
	"net/http"
	"slices"
	"testing"

	"github.com/Ken-Technology/bobr/internal/batch"
	"github.com/Ken-Technology/bobr/internal/core"
)

// cancelJob asks for the job's cancel through the API.
func (h *sched) cancelJob(t *testing.T, jobID string) {
	t.Helper()
	s, b := call(t, h.srv, "", "POST", "/v1/batch/jobs/"+jobID+"/cancel", `{"reason":"stop"}`)
	if j := jobOf(t, s, b, http.StatusOK); j.State != core.JobCanceling {
		t.Fatalf("cancel: %+v", j)
	}
}

// A canceling job's running vendor batch is cancelled at the vendor once and polled; once it is cancelled, the
// answer it holds is kept and billed, the others are canceled with a ledger row of kind canceled at cost 0, and
// the job ends canceled and is announced once. A money rule.
func TestCancelRunningVendorBatch(t *testing.T) {
	ann := &countAnnouncer{}
	batch.SetStep(t, func(s *batch.Steps, _ batch.Deps) { s.Announcer = ann })
	h := newSched(t, `{}`)
	h.mem.setScript(memStatus{st: core.VendorBatchStatus{State: "running", Total: 5}})
	// The read in the round of the cancel finds the vendor still canceling; the next finds it canceled.
	h.mem.afterCancel = []memStatus{{st: core.VendorBatchStatus{State: "canceling", Total: 5}},
		{st: core.VendorBatchStatus{State: "canceled", Total: 5, Done: 1}}}
	h.mem.setResults(func(b memBatch) ([]core.BatchResult, error) {
		out := []core.BatchResult{memAnswer(b.Items[0])}
		for _, it := range b.Items[1:4] {
			out = append(out, core.BatchResult{CustomID: it.CustomID, Status: "canceled"})
		}
		return out, nil // the last item is not answered at all
	})
	job := h.start(t, replySpec, chatRows("a", "b", "c", "d", "e")...)
	h.round(t)
	if c := h.onlyChunk(t, job.ID); c.State != core.ChunkRunning {
		t.Fatalf("chunk %+v", c)
	}

	h.cancelJob(t, job.ID)
	h.round(t)
	c := h.onlyChunk(t, job.ID)
	if c.State != core.ChunkCanceling || c.CancelRequestedAt == nil || c.NextPollAt == nil || c.PollEveryS != 30 {
		t.Fatalf("chunk after the cancel %+v", c)
	}
	if calls, cancels, _ := h.mem.counts(); calls != 1 || cancels != 1 {
		t.Fatalf("Cancel called %d times, %d taken", calls, cancels)
	}
	if j := h.getJob(t, job.ID); j.State != core.JobCanceling {
		t.Fatalf("the job ended with its vendor batch in flight: %+v", j)
	}

	c = h.pollAgain(t, job.ID)
	if c.State != core.ChunkEnded || c.EndedAt == nil {
		t.Fatalf("chunk %+v", c)
	}
	j := h.getJob(t, job.ID)
	if j.State != core.JobCanceled || j.EndedAt == nil || j.Counts.Succeeded != 1 || j.Counts.Canceled != 4 || !near(j.CostUSD, batchCost) {
		t.Fatalf("job %+v", j)
	}
	// The rows the vendor's answers canceled before the job's end count in its event too.
	if e := h.eventOf(t, job.ID, "canceled"); e.Rows != 4 || !jsonEqual(e.Detail, `{"reason":"stop"}`) {
		t.Fatalf("canceled event %+v %s", e, e.Detail)
	}
	ids := rowIDs(t, h, job.ID)
	ledger := h.ledger(t, job.ID)
	if len(ledger) != 5 {
		t.Fatalf("ledger rows of %d calls, want 5", len(ledger))
	}
	if r := ledger[ids["a"]]; len(r) != 1 || r[0].Status != "ok" || !near(r[0].CostUSD, batchCost) {
		t.Fatalf("the answered row's ledger rows %+v", r)
	}
	for _, custom := range []string{"b", "c", "d", "e"} {
		r := ledger[ids[custom]]
		if len(r) != 1 || r[0].Status != "error" || r[0].ErrorKind != core.ErrCanceled || r[0].CostUSD != 0 {
			t.Errorf("ledger rows of %s: %+v", custom, r)
		}
		if state, kind, _, attempts, _ := rowOf(t, h, job.ID, custom); state != string(core.RowCanceled) || kind != string(core.ErrCanceled) || attempts != 1 {
			t.Errorf("row %s: %s %s, %d attempts", custom, state, kind, attempts)
		}
	}
	if told := ann.told(); !slices.Equal(told, []string{job.ID + " canceled"}) {
		t.Fatalf("announced %v", told)
	}

	h.nextTick()
	h.round(t)
	if calls, _, _ := h.mem.counts(); calls != 1 {
		t.Fatalf("Cancel called %d times after the job ended", calls)
	}
	if told := ann.told(); len(told) != 1 {
		t.Fatalf("announced %v", told)
	}
}

// A vendor batch the vendor ends at once when it is cancelled ends the job in the round that cancels it, the clock
// not moved: the job is canceled and its event names the 3 rows the cancel ended. Acceptance step 13 wants a
// cancel within 30 seconds, and the first poll after a cancel used to wait 30.
func TestCancelEndsInTheSameRound(t *testing.T) {
	h := newSched(t, `{}`)
	h.mem.setScript(memStatus{st: core.VendorBatchStatus{State: "running", Total: 3}})
	h.mem.afterCancel = []memStatus{{st: core.VendorBatchStatus{State: "canceled", Total: 3}}}
	h.mem.setResults(func(b memBatch) ([]core.BatchResult, error) {
		out := make([]core.BatchResult, len(b.Items))
		for i, it := range b.Items {
			out[i] = core.BatchResult{CustomID: it.CustomID, Status: "canceled"}
		}
		return out, nil
	})
	job := h.start(t, replySpec, chatRows("a", "b", "c")...)
	h.round(t)
	if c := h.onlyChunk(t, job.ID); c.State != core.ChunkRunning {
		t.Fatalf("chunk %+v", c)
	}
	h.cancelJob(t, job.ID)
	h.round(t)
	if c := h.onlyChunk(t, job.ID); c.State != core.ChunkEnded || c.CancelRequestedAt == nil {
		t.Fatalf("chunk after the cancel %+v", c)
	}
	j := h.getJob(t, job.ID)
	if j.State != core.JobCanceled || j.Counts.Canceled != 3 || j.Counts.Running != 0 {
		t.Fatalf("job %+v", j)
	}
	if e := h.eventOf(t, job.ID, "canceled"); e.Rows != 3 {
		t.Fatalf("canceled event %+v %s", e, e.Detail)
	}
	if calls, cancels, _ := h.mem.counts(); calls != 1 || cancels != 1 {
		t.Fatalf("Cancel called %d times, %d taken", calls, cancels)
	}
}

// A cancel the vendor does not take leaves the chunk running, and the next round asks again.
func TestCancelErrorRetries(t *testing.T) {
	h := newSched(t, `{}`)
	h.mem.setScript(memStatus{st: core.VendorBatchStatus{State: "running", Total: 2}})
	h.mem.cancelErrs = []error{&core.VendorError{Kind: core.ErrServer, HTTPStatus: 503, Message: "try later"}}
	job := h.start(t, replySpec, chatRows("a", "b")...)
	h.round(t)
	h.cancelJob(t, job.ID)
	h.round(t)
	if c := h.onlyChunk(t, job.ID); c.State != core.ChunkRunning || c.CancelRequestedAt != nil {
		t.Fatalf("chunk after a failed cancel %+v", c)
	}
	if calls, cancels, _ := h.mem.counts(); calls != 1 || cancels != 0 {
		t.Fatalf("Cancel called %d times, %d taken", calls, cancels)
	}
	h.nextTick()
	h.round(t)
	if c := h.onlyChunk(t, job.ID); c.State != core.ChunkCanceling || c.CancelRequestedAt == nil {
		t.Fatalf("chunk after the second cancel %+v", c)
	}
	if calls, cancels, _ := h.mem.counts(); calls != 2 || cancels != 1 {
		t.Fatalf("Cancel called %d times, %d taken", calls, cancels)
	}
}

// A chunk planned but never sent ends at once when its job is canceled, while a vendor batch of the job is still
// in flight: abandoned with its end set, its rows canceled, nothing more sent and no ledger row.
func TestCancelPlannedChunk(t *testing.T) {
	h := newSched(t, `{"max_active":1,"max_rows":2}`)
	h.mem.setScript(memStatus{st: core.VendorBatchStatus{State: "running", Total: 2}})
	job := h.start(t, replySpec, chatRows("a", "b", "c", "d", "e")...)
	h.round(t)
	running := h.onlyChunk(t, job.ID)
	if running.State != core.ChunkRunning || running.Rows != 2 {
		t.Fatalf("chunk %+v", running)
	}
	var queued []int64
	rows, err := h.srv.Store.Pool().Query(context.Background(), `SELECT seq FROM batch_rows WHERE job_id = $1 AND state = 'queued'`, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var seq int64
		if err := rows.Scan(&seq); err != nil {
			t.Fatal(err)
		}
		queued = append(queued, seq)
	}
	rows.Close()
	planned, err := h.srv.Store.CreateChunk(context.Background(), core.BatchChunk{ID: core.NewID(), JobID: job.ID, Project: job.Project,
		Lane: core.LaneBatch, Model: "small-1", Vendor: "fake-a", VendorModel: "small-1"}, queued)
	if err != nil || planned == nil || planned.State != core.ChunkPlanned || planned.Rows != 3 {
		t.Fatalf("CreateChunk of %v: %+v, %v", queued, planned, err)
	}

	h.cancelJob(t, job.ID)
	h.round(t)
	for _, c := range h.chunks(t, job.ID) {
		switch {
		case c.ID == planned.ID && (c.State != core.ChunkAbandoned || c.EndedAt == nil):
			t.Fatalf("the planned chunk %+v", c)
		case c.ID == running.ID && c.State != core.ChunkCanceling:
			t.Fatalf("the vendor batch %+v", c)
		}
	}
	if n := h.rowsIn(t, job.ID, core.RowCanceled); n != 3 {
		t.Fatalf("%d rows canceled, want 3", n)
	}
	if j := h.getJob(t, job.ID); j.State != core.JobCanceling || j.Counts.Canceled != 3 || j.Counts.Running != 2 {
		t.Fatalf("job %+v", j)
	}
	if len(h.mem.submitted()) != 1 {
		t.Fatal("a canceled chunk was sent")
	}
	h.srv.Settle(t)
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM calls WHERE job_id = $1`, job.ID); n != 0 {
		t.Fatalf("%d ledger rows, want 0", n)
	}
}

// A vendor batch that ended but whose results could not be read yet has nothing to cancel: the job's cancel
// does not ask the vendor each round, and the next read ingests it and ends the job.
func TestCancelSkipsEndedVendorBatch(t *testing.T) {
	h := newSched(t, `{}`)
	h.mem.setResults(func(memBatch) ([]core.BatchResult, error) {
		return nil, &core.VendorError{Kind: core.ErrServer, HTTPStatus: 503, Message: "the output file is not ready"}
	})
	job := h.start(t, replySpec, chatRows("a", "b")...)
	h.round(t)
	if c := h.pollAgain(t, job.ID); c.State != core.ChunkRunning || c.EndedAt == nil {
		t.Fatalf("chunk after a failed read %+v", c)
	}
	h.cancelJob(t, job.ID)
	h.round(t)
	h.nextTick()
	h.round(t)
	if calls, _, _ := h.mem.counts(); calls != 0 {
		t.Fatalf("Cancel called %d times on a vendor batch that ended", calls)
	}
	h.mem.setResults(nil)
	if c := h.pollAgain(t, job.ID); c.State != core.ChunkEnded {
		t.Fatalf("chunk after the read again %+v", c)
	}
	if j := h.getJob(t, job.ID); j.State != core.JobCanceled || j.Counts.Succeeded != 2 {
		t.Fatalf("job %+v", j)
	}
	if calls, _, _ := h.mem.counts(); calls != 0 {
		t.Fatalf("Cancel called %d times", calls)
	}
}
