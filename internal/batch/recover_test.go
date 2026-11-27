// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/batch"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// newFakeSched is a sched whose vendor batches go to the fake vendor fake-a through the openai batch adapter
// itself, not memAdapter: fake-a (OpenAI-shaped, a batch block whose expected_minutes of 1 lets the planner fit a
// vendor batch in the default deadline) and small-1 with a sync and a batch entry on it.
func newFakeSched(t *testing.T) *sched {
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
	h.srv.MustCLI(t, "set", "vendor", "fake-a", "--patch", `{"batch":{"expected_minutes":1}}`, "--reason", "r")
	h.srv.MustCLI(t, "set", "model", "small-1", "--patch", batchRoute, "--reason", "r")
	return h
}

// fiveRows are the rows of the recovery tests' jobs.
var fiveRows = chatRows("a", "b", "c", "d", "e")

// untilJob runs rounds, the clock moved past the next poll before each, until the job is in state; it fails
// the test after 20.
func (h *sched) untilJob(t *testing.T, jobID string, state core.BatchJobState) *core.BatchJob {
	t.Helper()
	for range 20 {
		if j := h.getJob(t, jobID); j.State == state {
			return j
		}
		h.clock.add(31 * time.Second)
		h.round(t)
	}
	j := h.getJob(t, jobID)
	if j.State != state {
		t.Fatalf("job %s is %s after 20 rounds, want %s: %+v", jobID, j.State, state, j)
	}
	return j
}

// eventsOf counts the job's events of kind.
func (h *sched) eventsOf(t *testing.T, jobID, kind string) int {
	t.Helper()
	n := 0
	for _, e := range h.events(t, jobID) {
		if e.Kind == kind {
			n++
		}
	}
	return n
}

// halfSubmitted moves a running chunk back to submitting, as a crash between the vendor's create and the move to
// running leaves it: no vendor batch id, no files, no poll, and made 10 minutes ago.
func halfSubmitted(t *testing.T, h *sched, chunkID string) {
	t.Helper()
	sqlExec(t, h.srv, `UPDATE batch_chunks SET state = 'submitting', vendor_batch_id = '', vendor_files = '{}', submitted_at = NULL,
		next_poll_at = NULL, created_at = now() - interval '10 minutes' WHERE id = $1`, chunkID)
}

// A job whose lease another node held is taken over with one taken_over event naming both nodes, and the
// recovery that follows writes no second one.
func TestTakenOverWritesEvent(t *testing.T) {
	h := newFakeSched(t)
	h.a.ScriptBatch(fakevendor.BatchScript{Hang: true})
	job := h.start(t, replySpec, fiveRows...)
	h.round(t)
	sqlExec(t, h.srv, `UPDATE batch_jobs SET lease_node = 'other-node', lease_until = now() - interval '1 minute' WHERE id = $1`, job.ID)
	h.nextTick()
	h.round(t)
	node := batch.NodeOf(h.srv.Parts.Batch)
	e := h.eventOf(t, job.ID, "taken_over")
	if !jsonEqual(e.Detail, fmt.Sprintf(`{"from":"other-node","to":%q}`, node)) || e.Node != node {
		t.Fatalf("taken_over %+v %s", e, e.Detail)
	}
	h.nextTick()
	h.round(t)
	if n := h.eventsOf(t, job.ID, "taken_over"); n != 1 {
		t.Fatalf("%d taken_over events, want 1", n)
	}
}

// A chunk left submitting after its vendor batch was made is found at the vendor and adopted: the vendor holds
// one batch for it, and the job completes with one billed answer per row. A money rule: a crash never pays twice.
func TestHalfSubmittedChunkIsFound(t *testing.T) {
	h := newFakeSched(t)
	// No script: the batch ends at its first status read, which comes only after the chunk is adopted.
	job := h.start(t, replySpec, fiveRows...)
	h.round(t)
	c := h.onlyChunk(t, job.ID)
	if c.State != core.ChunkRunning || c.VendorBatchID == "" || c.Lane != core.LaneBatch {
		t.Fatalf("chunk %+v", c)
	}
	vendorBatch := c.VendorBatchID
	halfSubmitted(t, h, c.ID)

	h.nextTick()
	h.round(t)
	got := h.onlyChunk(t, job.ID)
	if got.VendorBatchID != vendorBatch || (got.State != core.ChunkRunning && got.State != core.ChunkEnded) || got.SubmittedAt == nil {
		t.Fatalf("chunk after the recovery %+v, want running (or ended) on %s", got, vendorBatch)
	}
	e := h.eventOf(t, job.ID, "recovered")
	if e.ChunkID != c.ID || !jsonEqual(e.Detail, fmt.Sprintf(`{"vendor_batch_id":%q}`, vendorBatch)) {
		t.Fatalf("recovered %+v %s", e, e.Detail)
	}
	if n := len(h.a.Batches()); n != 1 {
		t.Fatalf("the vendor holds %d batches, want 1", n)
	}

	j := h.untilJob(t, job.ID, core.JobCompleted)
	if j.Counts.Succeeded != 5 {
		t.Fatalf("job %+v", j)
	}
	if n := len(h.a.Batches()); n != 1 {
		t.Fatalf("the vendor holds %d batches, want 1", n)
	}
	h.srv.Settle(t)
	ledger := h.ledger(t, job.ID)
	rows := 0
	for _, r := range ledger {
		rows += len(r)
	}
	if len(ledger) != 5 || rows != 5 {
		t.Fatalf("%d ledger rows of %d calls, want 5 of 5", rows, len(ledger))
	}
	if h.eventsOf(t, job.ID, "resubmitted") != 0 {
		t.Fatal("a found chunk was sent again")
	}
}

// A chunk submitting for less than 5 minutes is not looked up: its submit may still be making the vendor batch,
// and a lookup that missed it would send the chunk again and pay twice. Once the 5 minutes pass, it is.
func TestFreshSubmittingChunkIsLeftAlone(t *testing.T) {
	h := newFakeSched(t)
	h.a.ScriptBatch(fakevendor.BatchScript{Hang: true})
	job := h.start(t, replySpec, fiveRows...)
	h.round(t)
	c := h.onlyChunk(t, job.ID)
	if c.State != core.ChunkRunning || c.VendorBatchID == "" {
		t.Fatalf("chunk %+v", c)
	}
	sqlExec(t, h.srv, `UPDATE batch_chunks SET state = 'submitting', vendor_batch_id = '', vendor_files = '{}', submitted_at = NULL,
		next_poll_at = NULL, created_at = $2 WHERE id = $1`, c.ID, h.clock.Now().Add(-time.Minute))
	lists := func() int {
		n := 0
		for _, r := range h.a.Requests() {
			if r.Method == http.MethodGet && r.Path == "/v1/batches" {
				n++
			}
		}
		return n
	}

	h.nextTick()
	h.round(t)
	if got := h.onlyChunk(t, job.ID); got.State != core.ChunkSubmitting || got.VendorBatchID != "" {
		t.Fatalf("a chunk submitting for a minute moved: %+v", got)
	}
	if n := lists(); n != 0 {
		t.Fatalf("%d batch lists reached the vendor, want none", n)
	}
	if n := h.eventsOf(t, job.ID, "recovered") + h.eventsOf(t, job.ID, "resubmitted"); n != 0 {
		t.Fatalf("%d recovery events, want none", n)
	}

	h.clock.add(5 * time.Minute)
	h.round(t)
	if got := h.onlyChunk(t, job.ID); got.VendorBatchID != c.VendorBatchID || h.eventsOf(t, job.ID, "recovered") != 1 || lists() == 0 {
		t.Fatalf("after 5 minutes the chunk %+v was not found at the vendor", got)
	}
}

// A chunk left submitting that its vendor does not show is sent again: the chunk goes back to planned with an
// event resubmitted, the next submit makes a second vendor batch, and the job completes.
func TestLostChunkIsSubmittedAgain(t *testing.T) {
	h := newFakeSched(t)
	job := h.start(t, replySpec, fiveRows...)
	h.round(t)
	c := h.onlyChunk(t, job.ID)
	if c.State != core.ChunkRunning || c.VendorBatchID == "" {
		t.Fatalf("chunk %+v", c)
	}
	// A new id: the vendor batch's bobr_chunk metadata no longer names the chunk.
	lost := core.NewID()
	sqlExec(t, h.srv, `UPDATE batch_chunks SET id = $2 WHERE id = $1`, c.ID, lost)
	sqlExec(t, h.srv, `UPDATE batch_rows SET chunk_id = $2 WHERE chunk_id = $1`, c.ID, lost)
	halfSubmitted(t, h, lost)

	h.nextTick()
	h.round(t)
	if e := h.eventOf(t, job.ID, "resubmitted"); e.ChunkID != lost || e.Rows != 5 {
		t.Fatalf("resubmitted %+v", e)
	}
	if h.eventsOf(t, job.ID, "recovered") != 0 {
		t.Fatal("a lost chunk was adopted")
	}
	// The same round's submit sent it again.
	if got := h.onlyChunk(t, job.ID); got.ID != lost || got.VendorBatchID == "" || got.VendorBatchID == c.VendorBatchID {
		t.Fatalf("chunk after the recovery %+v", got)
	}

	j := h.untilJob(t, job.ID, core.JobCompleted)
	if j.Counts.Succeeded != 5 {
		t.Fatalf("job %+v", j)
	}
	if n := len(h.a.Batches()); n != 2 {
		t.Fatalf("the vendor holds %d batches, want 2", n)
	}
}

// A chunk left submitting whose vendor batch was never made is sent again, not joined to another job's batch of
// as many rows, which a lookup by request count (Anthropic's) answers: another chunk holds that batch. A tenancy
// and money rule: one job's answers never become another's rows' answers.
func TestHalfSubmittedChunkNeverAdoptsAHeldBatch(t *testing.T) {
	h := newSched(t, `{}`)
	h.mem.findRows = true
	other := h.start(t, replySpec, chatRows("a", "b", "c")...)
	h.round(t)
	held := h.onlyChunk(t, other.ID)
	if held.State != core.ChunkRunning || held.VendorBatchID == "" {
		t.Fatalf("the other job's chunk %+v", held)
	}

	// A chunk of the job's 3 rows left submitting by a process that stopped before the vendor's create.
	job := h.start(t, replySpec, chatRows("a", "b", "c")...)
	rows, _ := h.srv.Store.Pool().Query(context.Background(), `SELECT seq FROM batch_rows WHERE job_id = $1 ORDER BY seq`, job.ID)
	seqs, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil || len(seqs) != 3 {
		t.Fatalf("seqs %v, %v", seqs, err)
	}
	c, err := h.srv.Store.CreateChunk(context.Background(), core.BatchChunk{ID: core.NewID(), JobID: job.ID, Project: h.srv.Project,
		Lane: core.LaneBatch, Model: "small-1", Vendor: "fake-a", VendorModel: "small-1"}, seqs)
	if err != nil || c == nil || c.Rows != 3 {
		t.Fatalf("CreateChunk: %+v, %v", c, err)
	}
	halfSubmitted(t, h, c.ID)
	if ref, _ := h.mem.Find(context.Background(), core.Target{}, c.ID, time.Time{}, 3); ref == nil || ref.ID != held.VendorBatchID {
		t.Fatalf("the lookup answers %+v, want the other job's batch %s", ref, held.VendorBatchID)
	}

	h.nextTick()
	h.round(t)
	if h.eventsOf(t, job.ID, "recovered") != 0 {
		t.Fatal("the chunk adopted the other job's vendor batch")
	}
	if e := h.eventOf(t, job.ID, "resubmitted"); e.ChunkID != c.ID || e.Rows != 3 {
		t.Fatalf("resubmitted %+v", e)
	}
	if got := h.onlyChunk(t, job.ID); got.VendorBatchID == "" || got.VendorBatchID == held.VendorBatchID {
		t.Fatalf("chunk after the recovery %+v, want its own vendor batch", got)
	}
	if got := h.onlyChunk(t, other.ID); got.VendorBatchID != held.VendorBatchID {
		t.Fatalf("the other job's chunk %+v", got)
	}
	if j := h.untilJob(t, job.ID, core.JobCompleted); j.Counts.Succeeded != 3 {
		t.Fatalf("job %+v", j)
	}
	if n := len(h.mem.submitted()); n != 2 {
		t.Fatalf("the vendor holds %d batches, want 2", n)
	}
}

// Sync rows a dead process left running go back to the queue, their attempts after the ledger's, with one
// rows_requeued event counting the rows that had a billed answer.
func TestStaleLiveRowsRequeued(t *testing.T) {
	h := newFakeSched(t)
	h.a.ScriptBatch(fakevendor.BatchScript{Hang: true})
	job := h.start(t, replySpec, fiveRows...)
	ids := rowIDs(t, h, job.ID)
	// A sync chunk of rows a and b, sent 20 minutes ago by a process that then died.
	seqs := []int64{int64(sqlInt(t, h.srv, `SELECT seq FROM batch_rows WHERE job_id = $1 AND custom_id = 'a'`, job.ID)),
		int64(sqlInt(t, h.srv, `SELECT seq FROM batch_rows WHERE job_id = $1 AND custom_id = 'b'`, job.ID))}
	live, err := h.srv.Store.CreateChunk(context.Background(), core.BatchChunk{ID: core.NewID(), JobID: job.ID, Project: h.srv.Project,
		Lane: core.LaneSync, Model: "small-1", Vendor: "fake-a", VendorModel: "small-1"}, seqs)
	if err != nil || live == nil || live.Rows != 2 {
		t.Fatalf("CreateChunk: %+v, %v", live, err)
	}
	sqlExec(t, h.srv, `UPDATE batch_chunks SET state = 'running', submitted_at = now() - interval '20 minutes' WHERE id = $1`, live.ID)
	sqlExec(t, h.srv, `UPDATE batch_rows SET updated_at = now() - interval '20 minutes' WHERE chunk_id = $1`, live.ID)
	at := time.Now().UTC().Add(-19 * time.Minute)
	if _, err := h.srv.Store.InsertCalls(context.Background(), []core.CallRow{{ID: ids["a"], CallID: ids["a"], Attempt: 1,
		Project: h.srv.Project, StartedAt: at, Operation: "support.reply", Type: core.TypeChat, Model: "small-1", Vendor: "fake-a",
		VendorModel: "small-1", Status: "ok", CostUSD: 0.001, CostSource: core.CostPriceTable, Source: "gateway", Lane: core.LaneSync,
		JobID: job.ID}}); err != nil {
		t.Fatal(err)
	}

	h.round(t)
	e := h.eventOf(t, job.ID, "rows_requeued")
	if e.Rows != 2 || !jsonEqual(e.Detail, `{"answered":1}`) || e.Node != batch.NodeOf(h.srv.Parts.Batch) {
		t.Fatalf("rows_requeued %+v %s", e, e.Detail)
	}
	for _, custom := range []string{"a", "b"} {
		var state, chunk string
		var attempts int
		if err := h.srv.Store.Pool().QueryRow(context.Background(), `SELECT state, coalesce(chunk_id::text, ''), attempts
			FROM batch_rows WHERE job_id = $1 AND custom_id = $2`, job.ID, custom).Scan(&state, &chunk, &attempts); err != nil {
			t.Fatal(err)
		}
		// Queued, or planned again in the same round.
		if state != string(core.RowQueued) && (state != string(core.RowRunning) || chunk == "") {
			t.Errorf("row %s is %s in chunk %q", custom, state, chunk)
		}
		if custom == "a" && attempts < 1 {
			t.Errorf("row a has %d attempts, want at least the ledger's 1", attempts)
		}
	}
	if j := h.getJob(t, job.ID); j.Counts.Total != 5 || j.Counts.Queued+j.Counts.Running != 5 {
		t.Fatalf("counts %+v", j.Counts)
	}
	for _, c := range h.chunks(t, job.ID) {
		if c.ID == live.ID && c.State != core.ChunkEnded {
			t.Fatalf("the dead process's sync chunk %+v, want ended", c)
		}
	}
	h.nextTick()
	h.round(t)
	if n := h.eventsOf(t, job.ID, "rows_requeued"); n != 1 {
		t.Fatalf("%d rows_requeued events, want 1", n)
	}
}

// A running job made by a key that was then revoked is cancelled at its next tick, with reason key_revoked: its
// vendor batch is cancelled at the vendor and the job ends canceled. A job of a live key runs on. A security rule.
func TestRevokedKeyCancelsTheJob(t *testing.T) {
	h := newFakeSched(t)
	var created struct {
		Key    string      `json:"key"`
		APIKey core.APIKey `json:"api_key"`
	}
	if err := json.Unmarshal([]byte(h.srv.MustCLI(t, "key", "create", "k1", "--role", "call", "--json")), &created); err != nil ||
		created.Key == "" || created.APIKey.ID == "" {
		t.Fatalf("key create: %+v, %v", created, err)
	}
	auth := "Bearer " + created.Key
	h.a.ScriptBatch(fakevendor.BatchScript{Hang: true})
	h.a.ScriptBatch(fakevendor.BatchScript{Hang: true})
	keyJob := create(t, h.srv, auth, createBody(replySpec, fiveRows...))
	if s, b := call(t, h.srv, auth, "POST", "/v1/batch/jobs/"+keyJob.ID+"/start", ""); s != http.StatusOK {
		t.Fatalf("start: %d %s", s, b)
	}
	adminJob := h.start(t, replySpec, fiveRows...)
	h.round(t)
	keyChunk := h.onlyChunk(t, keyJob.ID)
	if keyChunk.State != core.ChunkRunning || h.onlyChunk(t, adminJob.ID).State != core.ChunkRunning {
		t.Fatalf("the chunks are not running: %+v", h.chunks(t, keyJob.ID))
	}

	h.srv.MustCLI(t, "key", "revoke", created.APIKey.ID)
	j := h.untilJob(t, keyJob.ID, core.JobCanceled)
	if j.CancelReason != "key_revoked" {
		t.Fatalf("job %+v", j)
	}
	e := h.eventOf(t, keyJob.ID, "cancel_requested")
	if !jsonEqual(e.Detail, `{"reason":"key_revoked","key":"k1"}`) {
		t.Fatalf("cancel_requested %+v %s", e, e.Detail)
	}
	if n := h.eventsOf(t, keyJob.ID, "cancel_requested"); n != 1 {
		t.Fatalf("%d cancel_requested events, want 1", n)
	}
	for _, b := range h.a.Batches() {
		want := 0
		if b.ID == keyChunk.VendorBatchID {
			want = 1
		}
		if b.Cancels != want {
			t.Errorf("vendor batch %s got %d cancels, want %d", b.ID, b.Cancels, want)
		}
	}
	if aj := h.getJob(t, adminJob.ID); aj.State != core.JobRunning || aj.CancelReason != "" {
		t.Fatalf("the admin key's job %+v", aj)
	}
}
