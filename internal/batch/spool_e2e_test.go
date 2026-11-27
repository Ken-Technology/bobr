// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch_test

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/batch"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// vendorSched is newSched with the registered openai batch adapter in place of memAdapter: each vendor batch
// reaches fake-a, whose Batches() lists it. Its mem is nil.
func vendorSched(t *testing.T) *sched {
	t.Helper()
	h := &sched{clock: &shiftClock{}}
	h.srv = servertest.Start(t, func(p *api.Parts) {
		p.Clock = h.clock
		p.Bind = append(p.Bind, func(a *api.API) { h.api = a })
		p.Jobs = slices.DeleteFunc(p.Jobs, func(j api.Job) bool {
			if j.Name == batch.JobName {
				h.job = j
				return true
			}
			return false
		})
	})
	if h.job.Run == nil || h.api == nil {
		t.Fatal("the server has no batch.scheduler job")
	}
	h.a = fakevendor.Start(t)
	h.srv.RegisterSlice(t, h.a, nil)
	// As in newSched: the planner sends rows to a vendor batch only when its turnaround fits the job's deadline.
	h.srv.MustCLI(t, "set", "vendor", "fake-a", "--patch", `{"batch":{"expected_minutes":1}}`, "--reason", "r")
	h.srv.MustCLI(t, "set", "model", "small-1", "--patch", batchRoute, "--reason", "r")
	return h
}

// spoolIDs are n custom ids, prefix-0 on.
func spoolIDs(prefix string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("%s-%d", prefix, i)
	}
	return out
}

// addRows adds chat rows with ids to a running job.
func (h *sched) addRows(t *testing.T, jobID string, ids []string) {
	t.Helper()
	body := `{"rows":[` + strings.Join(chatRows(ids...), ",") + `]}`
	if s, b := call(t, h.srv, "", "POST", "/v1/batch/jobs/"+jobID+"/rows", body); s != http.StatusOK {
		t.Fatalf("add %d rows: %d %s", len(ids), s, b)
	}
}

// due makes the job due at the next round without moving the clock, which would age its queued rows.
func (h *sched) due(t *testing.T, jobID string) {
	t.Helper()
	sqlExec(t, h.srv, `UPDATE batch_jobs SET next_tick_at = now() WHERE id = $1`, jobID)
}

// vendorRows are the rows of each vendor batch fake-a received, oldest first.
func (h *sched) vendorRows() []int {
	var out []int
	for _, b := range h.a.Batches() {
		out = append(out, b.Rows)
	}
	return out
}

// An open job's rows wait until there are min_chunk_rows of them, then go out as one vendor batch; rows short of
// it go out once the oldest has waited max_wait_s, not before. A closed job completes; a job that is not open
// sends its rows at once.
func TestOpenJobSpools(t *testing.T) {
	h := vendorSched(t)

	first := h.start(t, `{"operation":"support.reply","open":true,"within":"1h","min_chunk_rows":50,"max_wait_s":60}`)
	h.addRows(t, first.ID, spoolIDs("a", 20))
	h.round(t)
	h.addRows(t, first.ID, spoolIDs("b", 20))
	h.due(t, first.ID)
	h.round(t)
	if got := h.vendorRows(); len(got) != 0 || h.rowsIn(t, first.ID, core.RowQueued) != 40 {
		t.Fatalf("after two adds of 20: vendor batches of %v rows and %d rows queued, want none and 40", got, h.rowsIn(t, first.ID, core.RowQueued))
	}
	h.addRows(t, first.ID, spoolIDs("c", 20))
	h.due(t, first.ID)
	h.round(t)
	if got := h.vendorRows(); !slices.Equal(got, []int{60}) {
		t.Fatalf("after the third add of 20: vendor batches of %v rows, want one of 60", got)
	}
	if c := h.onlyChunk(t, first.ID); c.Rows != 60 || c.Lane != core.LaneBatch || c.VendorBatchID != h.a.Batches()[0].ID {
		t.Fatalf("the open job's chunk %+v", c)
	}

	// max_wait_s 5, not 1: the rows age in real time between the add and the round, which a loaded runner can
	// stretch past a second.
	second := h.start(t, `{"operation":"support.reply","open":true,"within":"1h","min_chunk_rows":50,"max_wait_s":5}`)
	h.addRows(t, second.ID, spoolIDs("d", 20))
	h.round(t)
	if got := h.vendorRows(); !slices.Equal(got, []int{60}) {
		t.Fatalf("20 rows that waited under 5 s: vendor batches of %v rows, want only the first job's 60", got)
	}
	h.clock.add(5100 * time.Millisecond) // the oldest row has waited 5.1 s by the scheduler's clock
	h.due(t, second.ID)
	h.round(t)
	if got := h.vendorRows(); !slices.Equal(got, []int{60, 20}) {
		t.Fatalf("20 rows that waited 5.1 s: vendor batches of %v rows, want 60 and 20", got)
	}
	if c := h.onlyChunk(t, second.ID); c.Rows != 20 || c.VendorBatchID != h.a.Batches()[1].ID {
		t.Fatalf("the second job's chunk %+v", c)
	}

	s, b := call(t, h.srv, "", "POST", "/v1/batch/jobs/"+first.ID+"/close", "")
	if closed := jobOf(t, s, b, http.StatusOK); closed.Open {
		t.Fatalf("closed job %+v", closed)
	}
	for i := 0; h.getJob(t, first.ID).State != core.JobCompleted; i++ {
		if i == 5 {
			t.Fatalf("the closed job did not complete in 5 rounds: %+v", h.getJob(t, first.ID))
		}
		h.clock.add(31 * time.Second) // past the vendor batch's next poll and the job's next tick
		h.round(t)
	}
	if j := h.getJob(t, first.ID); j.Counts.Total != 60 || j.Counts.Succeeded != 60 {
		t.Fatalf("the closed job's counts %+v, want 60 succeeded", j.Counts)
	}

	// Its rows have waited over 30 s, short of the 300 s an open job waits by default: a job that is not open
	// sends them at once all the same.
	third := h.start(t, `{"operation":"support.reply","within":"1h"}`, chatRows(spoolIDs("d", 20)...)...)
	h.round(t)
	if got := h.vendorRows(); !slices.Equal(got, []int{60, 20, 20}) {
		t.Fatalf("a job that is not open: vendor batches of %v rows, want 60, 20 and 20", got)
	}
	if c := h.onlyChunk(t, third.ID); c.Rows != 20 || c.VendorBatchID != h.a.Batches()[2].ID {
		t.Fatalf("the third job's chunk %+v", c)
	}
}
