// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/batch"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// shiftClock is the real clock moved forward by an offset the test sets.
type shiftClock struct{ off atomic.Int64 }

func (c *shiftClock) Now() time.Time { return time.Now().UTC().Add(time.Duration(c.off.Load())) }

// at moves the clock so that it reads t now; it never moves back.
func (c *shiftClock) at(t time.Time) {
	if d := time.Until(t); d > time.Duration(c.off.Load()) {
		c.off.Store(int64(d))
	}
}

func (c *shiftClock) add(d time.Duration) { c.off.Add(int64(d)) }

// sched is a server whose scheduler rounds the test runs itself: the slice registered, fake-a with a batch block,
// small-1 with a batch entry for fake-a at half the price, memAdapter in place of the openai batch adapter, and
// a clock the test moves. The batch.scheduler job is taken off the background runner, so no round runs unless
// the test runs it.
type sched struct {
	srv   *servertest.Server
	mem   *memAdapter
	clock *shiftClock
	job   api.Job
	api   *api.API
	a     *fakevendor.Vendor
	b     *fakevendor.Vendor // newDemoSched's fake-b
}

// batchRoute is small-1's route: tier 0 fake-a on sync and on batch (input 0.5, output 1), tier 1 fake-b.
const batchRoute = `{"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"},` +
	`{"vendor":"fake-a","vendor_model":"small-1","lane":"batch","price":{"input":0.5,"output":1}}]},` +
	`{"vendors":[{"vendor":"fake-b","vendor_model":"small-1"}]}]}`

// newSched builds a sched with fake-a's batch block vendorBatch (JSON); each tweak runs on the parts after
// the sched's own.
func newSched(t *testing.T, vendorBatch string, tweaks ...func(*api.Parts)) *sched {
	t.Helper()
	h := &sched{mem: &memAdapter{}, clock: &shiftClock{}}
	t.Cleanup(batch.SwapAdapter("openai", h.mem))
	h.startServer(t, vendorBatch, tweaks...)
	return h
}

// startServer starts h's server on h's clock, its batch.scheduler job taken out for h.round, with fake-a given
// vendorBatch as its batch block and model small-1 the batch route. Its vendor batches go through the openai
// batch adapter as it stands: newSched swaps in h.mem first.
func (h *sched) startServer(t *testing.T, vendorBatch string, tweaks ...func(*api.Parts)) {
	t.Helper()
	h.srv = servertest.Start(t, append([]func(*api.Parts){func(p *api.Parts) {
		p.Clock = h.clock
		p.Bind = append(p.Bind, func(a *api.API) { h.api = a })
		p.Jobs = slices.DeleteFunc(p.Jobs, func(j api.Job) bool {
			if j.Name == batch.JobName {
				h.job = j
				return true
			}
			return false
		})
	}}, tweaks...)...)
	if h.job.Run == nil || h.api == nil {
		t.Fatal("the server has no batch.scheduler job")
	}
	h.a = fakevendor.Start(t)
	h.srv.RegisterSlice(t, h.a, nil)
	// The planner sends rows to a vendor batch only when its turnaround fits the job's deadline. Without
	// expected_minutes the prior is the 24-hour window, which never fits the default 24-hour deadline.
	block := map[string]any{}
	if err := json.Unmarshal([]byte(vendorBatch), &block); err != nil {
		t.Fatal(err)
	}
	if _, ok := block["expected_minutes"]; !ok {
		block["expected_minutes"] = 1
	}
	b, _ := json.Marshal(block)
	h.srv.MustCLI(t, "set", "vendor", "fake-a", "--patch", `{"batch":`+string(b)+`}`, "--reason", "r")
	h.srv.MustCLI(t, "set", "model", "small-1", "--patch", batchRoute, "--reason", "r")
}

// row is one chat row of the job's operation, with its text "text of <id>".
func row(id, tenant, entity string) string { return rowText(id, tenant, entity, "text of "+id) }

// rowText is one chat row of the job's operation with its text.
func rowText(id, tenant, entity, text string) string {
	return fmt.Sprintf(`{"custom_id":%q,"tenant":%q,"entity":%q,"request":{"messages":[{"role":"user","content":[{"type":"text","text":%q}]}]}}`,
		id, tenant, entity, text)
}

// start creates a job of spec with rows and starts it.
func (h *sched) start(t *testing.T, spec string, rows ...string) core.BatchJob {
	t.Helper()
	job := create(t, h.srv, "", createBody(spec, rows...))
	s, b := call(t, h.srv, "", "POST", "/v1/batch/jobs/"+job.ID+"/start", "")
	return jobOf(t, s, b, http.StatusOK)
}

// round runs one scheduler round, as the server's runner would.
func (h *sched) round(t *testing.T) {
	t.Helper()
	if err := h.job.Run(context.Background(), h.api); err != nil {
		t.Fatalf("round: %v", err)
	}
}

// nextTick moves the clock past the job's next tick.
func (h *sched) nextTick() { h.clock.add(11 * time.Second) }

func (h *sched) chunks(t *testing.T, jobID string) []core.BatchChunk {
	t.Helper()
	cs, err := h.srv.Store.ListChunks(context.Background(), jobID)
	if err != nil {
		t.Fatal(err)
	}
	return cs
}

// onlyChunk is the job's one chunk.
func (h *sched) onlyChunk(t *testing.T, jobID string) core.BatchChunk {
	t.Helper()
	cs := h.chunks(t, jobID)
	if len(cs) != 1 {
		t.Fatalf("%d chunks, want 1: %+v", len(cs), cs)
	}
	return cs[0]
}

func (h *sched) events(t *testing.T, jobID string) []core.BatchEvent {
	t.Helper()
	es, err := h.srv.Store.ListBatchEvents(context.Background(), h.srv.Project, jobID)
	if err != nil {
		t.Fatal(err)
	}
	return es
}

// eventOf is the job's first event of kind; it fails the test when there is none.
func (h *sched) eventOf(t *testing.T, jobID, kind string) core.BatchEvent {
	t.Helper()
	for _, e := range h.events(t, jobID) {
		if e.Kind == kind {
			return e
		}
	}
	t.Fatalf("no %s event", kind)
	return core.BatchEvent{}
}

func (h *sched) getJob(t *testing.T, jobID string) *core.BatchJob {
	t.Helper()
	j, err := h.srv.Store.GetBatchJob(context.Background(), h.srv.Project, jobID)
	if err != nil {
		t.Fatal(err)
	}
	return j
}

// rowsIn counts the job's rows in state.
func (h *sched) rowsIn(t *testing.T, jobID string, state core.RowState) int {
	t.Helper()
	return sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND state = $2`, jobID, string(state))
}

// pollAgain moves the clock past the chunk's next poll and runs a round.
func (h *sched) pollAgain(t *testing.T, jobID string) core.BatchChunk {
	t.Helper()
	c := h.onlyChunk(t, jobID)
	if c.NextPollAt == nil {
		t.Fatalf("chunk %s has no next poll", c.ID)
	}
	h.clock.at(c.NextPollAt.Add(time.Second))
	h.round(t)
	return h.onlyChunk(t, jobID)
}

// A started job's rows reach one vendor batch on fake-a@batch, with bobr's custom ids, the job's operation type,
// each row's request, the vendor's own key and base URL, and nothing of the caller's ids, tenant or entity. A
// security rule: only bobr's ids reach the vendor.
func TestRoundSubmitsBatchChunk(t *testing.T) {
	h := newSched(t, `{}`)
	var rows []string
	for i := range 5 {
		rows = append(rows, rowText(fmt.Sprintf("caller-id-%d", i), "tenant-x7", "entity-y7", fmt.Sprintf("row text %d", i)))
	}
	job := h.start(t, replySpec, rows...)
	h.round(t)

	if n := h.rowsIn(t, job.ID, core.RowRunning); n != 5 {
		t.Fatalf("%d rows running, want 5", n)
	}
	c := h.onlyChunk(t, job.ID)
	if c.Lane != core.LaneBatch || c.Vendor != "fake-a" || c.VendorModel != "small-1" || c.State != core.ChunkRunning || c.Rows != 5 ||
		c.SubmittedAt == nil || c.NextPollAt == nil || c.PollEveryS != 30 || c.EstUSD <= 0 {
		t.Fatalf("chunk %+v", c)
	}
	sent := h.mem.submitted()
	if len(sent) != 1 {
		t.Fatalf("%d vendor batches, want 1", len(sent))
	}
	b := sent[0]
	if c.VendorBatchID != b.ID || b.ChunkID != c.ID || !slices.Equal(c.VendorFiles, []string{b.ID + "_in"}) {
		t.Fatalf("chunk %s holds vendor batch %q, the adapter made %q for chunk %s", c.ID, c.VendorBatchID, b.ID, b.ChunkID)
	}
	if b.Target.APIKey != "sk-fake-a" || b.Target.BaseURL != h.a.URL+"/v1" || b.Target.Vendor != "fake-a" || b.Target.VendorModel != "small-1" ||
		b.Target.Route.Lane != core.LaneBatch || b.Target.Project != h.srv.Project {
		t.Fatalf("target %+v", b.Target)
	}
	if b.VB.MaxActive != 20 || b.VB.MaxRows != 50_000 || b.VB.API != "openai" {
		t.Fatalf("the vendor batch block given is not the effective one: %+v", b.VB)
	}
	if len(b.Items) != 5 {
		t.Fatalf("%d items", len(b.Items))
	}
	for i, it := range b.Items {
		if it.CustomID != fmt.Sprintf("r%d-1", i) || it.Type != core.TypeChat || it.Embed != nil || it.Request == nil ||
			it.Request.Messages[0].Content[0].Text != fmt.Sprintf("row text %d", i) {
			t.Errorf("item %d: %+v", i, it)
		}
	}
	items, _ := json.Marshal(b.Items)
	target, _ := json.Marshal(b.Target)
	for _, private := range []string{"caller-id-", "tenant-x7", "entity-y7"} {
		if strings.Contains(string(items), private) || strings.Contains(string(target), private) || strings.Contains(b.ChunkID, private) {
			t.Errorf("the vendor got %q", private)
		}
	}

	planned := h.eventOf(t, job.ID, "planned")
	plan := planEventOf(t, planned)
	onBatch := core.TargetKey{Vendor: "fake-a", VendorModel: "small-1", Lane: core.LaneBatch}
	if planned.Rows != 5 || planned.Node != batch.NodeOf(h.srv.Parts.Batch) ||
		!jsonEqual(plan.Chunks, fmt.Sprintf(`[{"chunk_id":%q,"target":"fake-a@batch","rows":5}]`, c.ID)) ||
		len(plan.Targets) != 1 || plan.Targets[0].Target != onBatch || plan.Targets[0].Rows != 5 || plan.Targets[0].EstUSD != c.EstUSD ||
		plan.EstUSD != c.EstUSD || plan.StatsSource != "prior" || plan.Notes == nil {
		t.Fatalf("planned event %+v %s", planned, planned.Detail)
	}
	submitted := h.eventOf(t, job.ID, "submitted")
	if submitted.ChunkID != c.ID || submitted.Rows != 5 || !jsonEqual(submitted.Detail, fmt.Sprintf(`{"vendor_batch_id":%q}`, b.ID)) {
		t.Fatalf("submitted event %+v %s", submitted, submitted.Detail)
	}
	for _, e := range h.events(t, job.ID) {
		if strings.Contains(string(e.Detail), "row text") {
			t.Errorf("event %s holds row text", e.Kind)
		}
	}
}

// A running vendor batch is polled at 30 seconds, backing off to twice that while its count of done rows stays,
// and back to 30 when it changes; a round inside the interval reads no status, and a status error changes no row.
func TestRoundPollsWithBackoff(t *testing.T) {
	h := newSched(t, `{}`)
	running := func(done int) memStatus {
		return memStatus{st: core.VendorBatchStatus{State: "running", Total: 3, Done: done}}
	}
	h.mem.setScript(running(0), running(0), running(2), memStatus{err: &core.VendorError{Kind: core.ErrServer, HTTPStatus: 503, Message: "down"}})
	job := h.start(t, replySpec, chatRows("a", "b", "c")...)
	h.round(t)
	if c := h.onlyChunk(t, job.ID); c.State != core.ChunkRunning || c.PollEveryS != 30 {
		t.Fatalf("submitted chunk %+v", c)
	}

	h.nextTick() // the job is due again, its chunk is not
	h.round(t)
	if n := h.mem.reads(); n != 0 {
		t.Fatalf("a round inside the poll interval read the status %d times", n)
	}

	for i, want := range []int{30, 60, 30} {
		c := h.pollAgain(t, job.ID)
		if c.PollEveryS != want || c.State != core.ChunkRunning || c.PollLeaseUntil != nil {
			t.Fatalf("poll %d: every %d, want %d: %+v", i+1, c.PollEveryS, want, c)
		}
		if got := c.NextPollAt.Sub(h.clock.Now()); got < time.Duration(want-5)*time.Second || got > time.Duration(want)*time.Second {
			t.Fatalf("poll %d: next poll in %s, want about %ds", i+1, got, want)
		}
		if h.mem.reads() != i+1 {
			t.Fatalf("poll %d: %d status reads", i+1, h.mem.reads())
		}
	}
	if c := h.onlyChunk(t, job.ID); c.Counts != (core.RowCounts{Total: 3, Running: 1, Succeeded: 2}) {
		t.Fatalf("chunk counts %+v", c.Counts)
	}

	c := h.pollAgain(t, job.ID) // the status read fails
	if c.State != core.ChunkRunning || c.PollEveryS != 60 || h.rowsIn(t, job.ID, core.RowRunning) != 3 {
		t.Fatalf("after a status error: chunk %+v, %d rows running", c, h.rowsIn(t, job.ID, core.RowRunning))
	}
}

// A vendor batch that ended moves its chunk to ended once its results are read into its rows (task 05), and the
// job, its rows all answered, completes in the same round.
func TestRoundEndsChunk(t *testing.T) {
	h := newSched(t, `{}`)
	job := h.start(t, replySpec, chatRows("a", "b")...)
	h.round(t)
	c := h.pollAgain(t, job.ID)
	if c.State != core.ChunkEnded || c.EndedAt == nil || c.Counts != (core.RowCounts{Total: 2, Succeeded: 2}) {
		t.Fatalf("chunk %+v", c)
	}
	if n := h.rowsIn(t, job.ID, core.RowSucceeded); n != 2 {
		t.Fatalf("%d rows succeeded, want 2", n)
	}
	if j := h.getJob(t, job.ID); j.State != core.JobCompleted {
		t.Fatalf("job %s", j.State)
	}
}

// A vendor batch that failed fails its chunk with the vendor's message and each row through the Outcome step, with
// kind server_error: the batch-only job has no target left once fake-a@batch is excluded. The chunk's counts say
// every row failed, none running.
func TestRoundFailedBatchGoesToOutcome(t *testing.T) {
	h := newSched(t, `{}`)
	h.mem.setScript(memStatus{st: core.VendorBatchStatus{State: "failed", Total: 3, Message: "quota"}})
	job := h.start(t, batchOnlySpec, chatRows("a", "b", "c")...)
	h.round(t)
	c := h.pollAgain(t, job.ID)
	if c.State != core.ChunkFailed || c.Error != "quota" || c.EndedAt == nil || c.Counts != (core.RowCounts{Total: 3, Failed: 3}) {
		t.Fatalf("chunk %+v", c)
	}
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND state = 'failed' AND error_kind = 'server_error'
		AND error_message = 'quota'`, job.ID); n != 3 {
		t.Fatalf("%d rows failed with server_error, want 3", n)
	}
	h.nextTick()
	h.round(t)
	if j := h.getJob(t, job.ID); j.State != core.JobCompleted || j.Counts.Failed != 3 {
		t.Fatalf("job %+v", j)
	}
}

// A submit error fails the chunk and its rows with the error's kind; the vendor key in the vendor's message
// reaches no chunk, row or event. A security rule.
func TestRoundSubmitErrorFailsChunk(t *testing.T) {
	h := newSched(t, `{}`)
	h.mem.submitErr = &core.VendorError{Kind: core.ErrAuth, HTTPStatus: 401, Message: "Incorrect API key provided: sk-fake-a. Check it."}
	job := h.start(t, batchOnlySpec, chatRows("a", "b")...)
	h.round(t)
	c := h.onlyChunk(t, job.ID)
	if c.State != core.ChunkFailed || c.Error == "" || strings.Contains(c.Error, "sk-fake-a") || !strings.Contains(c.Error, "Incorrect API key") ||
		c.Counts != (core.RowCounts{Total: 2, Failed: 2}) {
		t.Fatalf("chunk %+v", c)
	}
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND state = 'failed' AND error_kind = 'auth'
		AND strpos(error_message, 'sk-fake-a') = 0`, job.ID); n != 2 {
		t.Fatalf("%d rows failed with auth and no key, want 2", n)
	}
	for _, e := range h.events(t, job.ID) {
		if strings.Contains(string(e.Detail), "sk-fake-a") {
			t.Errorf("event %s holds the key: %s", e.Kind, e.Detail)
		}
	}
}

// A create that got no answer (a timeout: no HTTP status) may have made the vendor batch: the chunk stays
// submitting with no row failed, and once submitGrace passed, recovery finds the batch by its chunk and the chunk
// runs with it. Nothing is sent twice. A money rule.
func TestRoundSubmitNoAnswerFindsBatch(t *testing.T) {
	h := newSched(t, `{}`)
	h.mem.lostAnswer = &core.VendorError{Kind: core.ErrTimeout, Message: "timed out"}
	h.mem.setScript(memStatus{st: core.VendorBatchStatus{State: "running", Total: 2}})
	job := h.start(t, batchOnlySpec, chatRows("a", "b")...)
	h.round(t)
	c := h.onlyChunk(t, job.ID)
	if c.State != core.ChunkSubmitting || c.VendorBatchID != "" || h.rowsIn(t, job.ID, core.RowRunning) != 2 {
		t.Fatalf("after a create with no answer: chunk %+v, %d rows running", c, h.rowsIn(t, job.ID, core.RowRunning))
	}
	sent := h.mem.submitted()
	if len(sent) != 1 || sent[0].ChunkID != c.ID {
		t.Fatalf("vendor batches %+v", sent)
	}

	h.clock.add(6 * time.Minute) // past submitGrace
	h.round(t)
	c = h.onlyChunk(t, job.ID)
	if c.State != core.ChunkRunning || c.VendorBatchID != sent[0].ID {
		t.Fatalf("after recovery: chunk %+v, want running with %s", c, sent[0].ID)
	}
	if n := len(h.mem.submitted()); n != 1 {
		t.Fatalf("%d vendor batches, want 1", n)
	}
	if e := h.eventOf(t, job.ID, "recovered"); e.ChunkID != c.ID {
		t.Fatalf("recovered event %+v", e)
	}
	if n := h.rowsIn(t, job.ID, core.RowRunning); n != 2 {
		t.Fatalf("%d rows running, want 2", n)
	}
}

// A create whose connection failed made no vendor batch: the chunk stays submitting, then recovery finds no batch
// for it and sends it again once the vendor answers. The first submit's admissions are settled with 0 before the
// rows are admitted again, so no budget hold is left behind. A money rule.
func TestRoundSubmitNoAnswerSendsAgain(t *testing.T) {
	adm := &recAdmitter{}
	h := newSched(t, `{}`, func(p *api.Parts) { p.Admitter = adm })
	h.mem.submitErr = &core.VendorError{Kind: core.ErrServer, Message: "connection failed"}
	job := h.start(t, batchOnlySpec, chatRows("a", "b")...)
	h.round(t)
	if c := h.onlyChunk(t, job.ID); c.State != core.ChunkSubmitting || h.rowsIn(t, job.ID, core.RowFailed) != 0 {
		t.Fatalf("after a create with no answer: chunk %+v, %d rows failed", c, h.rowsIn(t, job.ID, core.RowFailed))
	}

	h.mem.submitErr = nil
	h.clock.add(6 * time.Minute) // past submitGrace
	h.round(t)
	sent := h.mem.submitted()
	c := h.onlyChunk(t, job.ID)
	if len(sent) != 1 || c.State != core.ChunkRunning || c.VendorBatchID != sent[0].ID || len(sent[0].Items) != 2 {
		t.Fatalf("chunk %+v, vendor batches %+v", c, sent)
	}
	h.eventOf(t, job.ID, "resubmitted")
	adm.mu.Lock()
	inputs, settled := slices.Clone(adm.inputs), adm.settled
	adm.mu.Unlock()
	if len(inputs) != 4 {
		t.Fatalf("%d admissions, want 4", len(inputs))
	}
	for _, in := range inputs[:2] {
		if got := settled[in.CallID]; !slices.Equal(got, []float64{0}) {
			t.Errorf("row %s: settled %v, want its first admission settled with 0", in.CallID, got)
		}
	}
}

// A submit bobr refused before sending (kind bad_request, no HTTP status) fails the chunk at once: no vendor batch
// can exist, so nothing waits for recovery.
func TestRoundSubmitRefusalFailsAtOnce(t *testing.T) {
	h := newSched(t, `{}`)
	h.mem.submitErr = &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: the vendor batch is over its row or byte limit"}
	job := h.start(t, batchOnlySpec, chatRows("a", "b")...)
	h.round(t)
	if c := h.onlyChunk(t, job.ID); c.State != core.ChunkFailed {
		t.Fatalf("chunk %+v", c)
	}
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND state = 'failed' AND error_kind = 'bad_request'`, job.ID); n != 2 {
		t.Fatalf("%d rows failed with bad_request, want 2", n)
	}
}

// A round that stopped between a failed vendor batch's chunk move and its rows' move left the rows running in the
// failed chunk: the next round fails them as the failed batch would have (server_error, the chunk's error), the
// chunk's counts then say none runs, and the job completes.
func TestRoundSweepsFailedChunkRows(t *testing.T) {
	h := newSched(t, `{}`)
	job := h.start(t, batchOnlySpec, chatRows("a", "b", "c")...)
	h.round(t)
	c := h.onlyChunk(t, job.ID)
	sqlExec(t, h.srv, `UPDATE batch_chunks SET state = 'failed', error = 'quota', ended_at = now(), counts = '{"total":3,"running":3}'
		WHERE id = $1`, c.ID)
	h.nextTick()
	h.round(t)
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND state = 'failed' AND error_kind = 'server_error'
		AND error_message = 'quota'`, job.ID); n != 3 {
		t.Fatalf("%d rows failed with server_error, want 3", n)
	}
	if c := h.onlyChunk(t, job.ID); c.State != core.ChunkFailed || c.Counts != (core.RowCounts{Total: 3, Failed: 3}) {
		t.Fatalf("chunk %+v", c)
	}
	h.nextTick()
	h.round(t)
	if j := h.getJob(t, job.ID); j.State != core.JobCompleted || j.Counts.Failed != 3 {
		t.Fatalf("job %+v", j)
	}
}

// stealWarmer hands the job's lease to another node while the first vendor batch is being sent, as when a send
// outlasts the lease.
type stealWarmer struct {
	next  batch.Warmer
	steal func(jobID string)
	once  sync.Once
}

func (w *stealWarmer) Warm(ctx context.Context, t *batch.Tick, job *core.BatchJob, ch *core.BatchChunk, rows []core.BatchRow, items []core.BatchItem) {
	w.next.Warm(ctx, t, job, ch, rows, items)
	w.once.Do(func() { w.steal(job.ID) })
}

// The job's lease is renewed before each chunk is sent: once another process took the job during a send, the
// round sends no other chunk and leaves it planned. A money rule.
func TestSubmitRenewsLeasePerChunk(t *testing.T) {
	var h *sched
	w := &stealWarmer{steal: func(jobID string) {
		sqlExec(t, h.srv, `UPDATE batch_jobs SET lease_node = 'other-node', lease_until = now() + interval '1 minute' WHERE id = $1`, jobID)
	}}
	batch.SetStep(t, func(s *batch.Steps, _ batch.Deps) { w.next, s.Warmer = s.Warmer, w })
	h = newSched(t, `{"max_rows":1}`)
	job := h.start(t, batchOnlySpec, chatRows("a", "b")...)
	h.round(t)
	if sent := h.mem.submitted(); len(sent) != 1 {
		t.Fatalf("%d vendor batches sent after the lease was lost, want 1", len(sent))
	}
	states := map[core.ChunkState]int{}
	for _, c := range h.chunks(t, job.ID) {
		states[c.State]++
	}
	if states[core.ChunkRunning] != 1 || states[core.ChunkPlanned] != 1 {
		t.Fatalf("chunk states %v, want one running and one planned", states)
	}
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_jobs WHERE id = $1 AND lease_node = 'other-node'`, job.ID); n != 1 {
		t.Fatal("the round took the lease back")
	}
}

// countPlanner counts the plans made.
type countPlanner struct {
	core.Planner
	n *atomic.Int32
}

func (p countPlanner) Plan(in core.BatchPlanInput) core.BatchPlan {
	p.n.Add(1)
	return p.Planner.Plan(in)
}

// A job whose queued rows cannot be placed, fake-a being at max_active, is planned again only after a wait that
// doubles from one tick, not every tick.
func TestPlanBacksOff(t *testing.T) {
	var plans atomic.Int32
	batch.SetStep(t, func(s *batch.Steps, _ batch.Deps) { s.Planner = countPlanner{Planner: s.Planner, n: &plans} })
	h := newSched(t, `{"max_active":1,"max_rows":1}`)
	h.mem.setScript(memStatus{st: core.VendorBatchStatus{State: "running", Total: 1}})
	job := h.start(t, replySpec, chatRows("a", "b", "c")...)
	h.round(t) // a is placed
	// Round 2 places nothing and waits a tick; round 3 places nothing and waits two; round 4 is inside that wait.
	for i, want := range []int32{2, 3, 3, 4} {
		h.nextTick()
		h.round(t)
		if got := plans.Load(); got != want {
			t.Fatalf("round %d: %d plans, want %d", i+2, got, want)
		}
	}
	if n := h.rowsIn(t, job.ID, core.RowQueued); n != 2 {
		t.Fatalf("%d rows queued, want 2", n)
	}
}

// countAnnouncer records each job it is told ended.
type countAnnouncer struct {
	mu   sync.Mutex
	jobs []string
}

func (a *countAnnouncer) Announce(_ context.Context, _ *batch.Tick, job *core.BatchJob) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.jobs = append(a.jobs, job.ID+" "+string(job.State))
}

func (a *countAnnouncer) told() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.jobs)
}

// A sync-only job's rows go to a fake-a@sync chunk, which the default executor fails; the job then completes and
// is announced once.
func TestRoundSyncChunkDefaultExecutor(t *testing.T) {
	ann := &countAnnouncer{}
	batch.SetStep(t, func(s *batch.Steps, _ batch.Deps) { s.Announcer, s.Executor = ann, batch.NoExecutor })
	h := newSched(t, `{}`)
	job := h.start(t, `{"operation":"support.reply","lanes":["sync"]}`, chatRows("a", "b", "c")...)
	h.round(t)
	c := h.onlyChunk(t, job.ID)
	if c.Lane != core.LaneSync || c.Vendor != "fake-a" || c.State != core.ChunkEnded || c.Rows != 3 {
		t.Fatalf("chunk %+v", c)
	}
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND state = 'failed' AND error_kind = 'bad_request'
		AND error_message = 'the sync and flex lanes are not built yet' AND lane = 'sync'`, job.ID); n != 3 {
		t.Fatalf("%d rows failed by the default executor, want 3", n)
	}
	if len(h.mem.submitted()) != 0 {
		t.Fatal("a sync chunk reached the batch adapter")
	}
	h.nextTick()
	h.round(t)
	j := h.getJob(t, job.ID)
	if j.State != core.JobCompleted || j.EndedAt == nil || j.ResultsExpireAt == nil || !j.ResultsExpireAt.Equal(j.EndedAt.AddDate(0, 0, 7)) {
		t.Fatalf("job %+v", j)
	}
	if e := h.eventOf(t, job.ID, "completed"); e.Rows != 3 {
		t.Fatalf("completed event %+v", e)
	}
	if told := ann.told(); !slices.Equal(told, []string{job.ID + " completed"}) {
		t.Fatalf("announced %v", told)
	}
}

// An operation set sensitive after the job started: the rows are planned onto fake-a@batch as before, each
// marked sensitive before it is sent. A security rule.
func TestRoundSensitiveGroup(t *testing.T) {
	h := newSched(t, `{}`)
	job := h.start(t, replySpec, chatRows("a", "b", "c")...)
	if job.Sensitive {
		t.Fatal("the job started sensitive")
	}
	h.srv.MustCLI(t, "set", "operation", "support.reply", "--patch", `{"sensitive":true}`, "--reason", "r")
	h.round(t)
	if c := h.onlyChunk(t, job.ID); c.Lane != core.LaneBatch || c.Vendor != "fake-a" || c.State != core.ChunkRunning || c.Rows != 3 {
		t.Fatalf("chunk %+v", c)
	}
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND sensitive AND state = 'running'`, job.ID); n != 3 {
		t.Fatalf("%d rows marked sensitive, want 3", n)
	}
	if sent := h.mem.submitted(); len(sent) != 1 || len(sent[0].Items) != 3 {
		t.Fatalf("vendor batches %+v", sent)
	}
}

// An operation set no_batch after the job started: the round sends nothing, and fails each queued row with
// batch_refused and deletes its text. A security rule.
func TestRoundNoBatch(t *testing.T) {
	h := newSched(t, `{}`)
	job := h.start(t, replySpec, chatRows("a", "b", "c")...)
	h.srv.MustCLI(t, "set", "operation", "support.reply", "--patch", `{"no_batch":true}`, "--reason", "r")
	h.round(t)
	if cs := h.chunks(t, job.ID); len(cs) != 0 {
		t.Fatalf("chunks %+v", cs)
	}
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND state = 'failed' AND error_kind = 'bad_request'
		AND error_message = 'batch_refused' AND request IS NULL`, job.ID); n != 3 {
		t.Fatalf("%d rows refused with their text deleted, want 3", n)
	}
	if j := h.getJob(t, job.ID); j.Bytes != 0 || j.Counts.Failed != 3 {
		t.Fatalf("job %+v", j)
	}
	if len(h.mem.submitted()) != 0 {
		t.Fatal("a vendor batch was sent")
	}
}

// A tenant whose override sets a privacy requirement has its rows planned onto sync only; the other tenant's
// rows go to the vendor batch. A security rule.
func TestRoundPrivacyUnmet(t *testing.T) {
	batch.SetStep(t, func(s *batch.Steps, _ batch.Deps) { s.Executor = batch.NoExecutor }) // the sync rows fail at once
	h := newSched(t, `{}`)
	h.srv.MustCLI(t, "set", "vendor", "fake-a", "--patch", `{"privacy":{"no_training":"account","evidence":"assumed for this test, not proven"}}`, "--reason", "r")
	h.srv.MustCLI(t, "override", "add", "t1-private", "--tenant", "t1", "--op", "support.reply", "--privacy", "no-training")
	job := h.start(t, replySpec, row("a", "t1", ""), row("b", "t2", ""), row("c", "t1", ""), row("d", "t2", ""))
	h.round(t)
	cs := h.chunks(t, job.ID)
	if len(cs) != 2 {
		t.Fatalf("chunks %+v", cs)
	}
	lanes := map[string]core.BatchChunk{}
	for _, c := range cs {
		lanes[c.Vendor+"@"+c.Lane] = c
	}
	if c := lanes["fake-a@sync"]; c.Rows != 2 || c.State != core.ChunkEnded {
		t.Fatalf("sync chunk %+v", c)
	}
	if c := lanes["fake-a@batch"]; c.Rows != 2 || c.State != core.ChunkRunning {
		t.Fatalf("batch chunk %+v", c)
	}
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND tenant = 't1' AND lane = 'sync' AND state = 'failed'`, job.ID); n != 2 {
		t.Fatalf("%d rows of t1 on sync, want 2", n)
	}
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND tenant = 't2' AND lane = 'batch' AND state = 'running'`, job.ID); n != 2 {
		t.Fatalf("%d rows of t2 on batch, want 2", n)
	}
	sent := h.mem.submitted()
	if len(sent) != 1 || len(sent[0].Items) != 2 || sent[0].Items[0].Request.Messages[0].Content[0].Text != "text of b" {
		t.Fatalf("vendor batches %+v", sent)
	}
}

// fake-a's max_active 1 lets one vendor batch start; the other rows wait queued, also at the next round while it
// runs.
func TestRoundRespectsMaxActive(t *testing.T) {
	h := newSched(t, `{"max_active":1,"max_rows":1}`)
	job := h.start(t, replySpec, chatRows("a", "b", "c")...)
	h.round(t)
	if c := h.onlyChunk(t, job.ID); c.Rows != 1 || c.State != core.ChunkRunning {
		t.Fatalf("chunk %+v", c)
	}
	if n := h.rowsIn(t, job.ID, core.RowQueued); n != 2 {
		t.Fatalf("%d rows queued, want 2", n)
	}
	h.nextTick()
	h.round(t)
	if cs := h.chunks(t, job.ID); len(cs) != 1 {
		t.Fatalf("%d chunks with one slot in flight", len(cs))
	}
}

// A canceling job with no vendor batch in flight ends at the next round: its rows canceled, the job canceled
// with its end set, and an event canceled with the reason.
func TestRoundCancelsJobWithoutChunks(t *testing.T) {
	ann := &countAnnouncer{}
	batch.SetStep(t, func(s *batch.Steps, _ batch.Deps) { s.Announcer = ann })
	h := newSched(t, `{}`)
	job := h.start(t, replySpec, chatRows("a", "b", "c")...)
	s, b := call(t, h.srv, "", "POST", "/v1/batch/jobs/"+job.ID+"/cancel", `{"reason":"cleanup"}`)
	if canceling := jobOf(t, s, b, http.StatusOK); canceling.State != core.JobCanceling {
		t.Fatalf("cancel: %+v", canceling)
	}
	h.round(t)
	j := h.getJob(t, job.ID)
	if j.State != core.JobCanceled || j.EndedAt == nil || j.ResultsExpireAt == nil || j.Counts.Canceled != 3 || j.Counts.Queued != 0 {
		t.Fatalf("job %+v", j)
	}
	if n := h.rowsIn(t, job.ID, core.RowCanceled); n != 3 {
		t.Fatalf("%d rows canceled", n)
	}
	if e := h.eventOf(t, job.ID, "canceled"); !jsonEqual(e.Detail, `{"reason":"cleanup"}`) || e.Rows != 3 {
		t.Fatalf("canceled event %+v %s", e, e.Detail)
	}
	if len(h.chunks(t, job.ID)) != 0 || len(h.mem.submitted()) != 0 {
		t.Fatal("a canceling job was planned or sent")
	}
	if told := ann.told(); !slices.Equal(told, []string{job.ID + " canceled"}) {
		t.Fatalf("announced %v", told)
	}
}

// Two processes on one database each run a round at once: the job is taken by one, one chunk is made, and the
// vendor gets one batch. A money rule.
func TestTwoProcessesOneJob(t *testing.T) {
	h := newSched(t, `{}`)
	other := batch.SecondProcess(h.srv.Parts.Batch)
	job := h.start(t, replySpec, chatRows("a", "b", "c", "d")...)
	var wg sync.WaitGroup
	for _, j := range []api.Job{h.job, other} {
		wg.Go(func() {
			if err := j.Run(context.Background(), h.api); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if c := h.onlyChunk(t, job.ID); c.Rows != 4 || c.State != core.ChunkRunning {
		t.Fatalf("chunk %+v", c)
	}
	if sent := h.mem.submitted(); len(sent) != 1 || len(sent[0].Items) != 4 {
		t.Fatalf("%d vendor batches", len(sent))
	}
	planned := 0
	for _, e := range h.events(t, job.ID) {
		if e.Kind == "planned" {
			planned++
		}
	}
	if planned != 1 {
		t.Fatalf("%d planned events", planned)
	}
}

// meetPlanner holds its first two plans until both have begun, each for at most 10 seconds, so two rounds read
// the vendor's free slots before either makes a chunk; met is closed once they did.
type meetPlanner struct {
	core.Planner
	begun atomic.Int32
	met   chan struct{}
}

func (p *meetPlanner) Plan(in core.BatchPlanInput) core.BatchPlan {
	if p.begun.Add(1) == 2 {
		close(p.met)
	}
	select {
	case <-p.met:
	case <-time.After(10 * time.Second):
	}
	return p.Planner.Plan(in)
}

// Two processes on one database each plan a job of one project at once on fake-a's last free slot (max_active
// 1), so each makes a chunk: the move to submitting counts the vendor's batches in flight again, under a lock, so
// the vendor gets one batch. The other chunk is abandoned unsent and its row goes back to the queue, where it
// waits while that batch runs. A money rule.
func TestTwoProcessesOneSlot(t *testing.T) {
	meet := &meetPlanner{met: make(chan struct{})}
	batch.SetStep(t, func(s *batch.Steps, _ batch.Deps) { meet.Planner, s.Planner = s.Planner, meet })
	h := newSched(t, `{"max_active":1}`)
	h.mem.setScript(memStatus{st: core.VendorBatchStatus{State: "running", Total: 1}})
	other := batch.SecondProcessAs(h.srv.Parts.Batch, "node-b")
	jobA := h.start(t, batchOnlySpec, chatRows("a")...)
	jobB := h.start(t, batchOnlySpec, chatRows("b")...)
	// Each process holds the lease of one job, so their plans run at once.
	for id, node := range map[string]string{jobA.ID: batch.NodeOf(h.srv.Parts.Batch), jobB.ID: "node-b"} {
		sqlExec(t, h.srv, `UPDATE batch_jobs SET lease_node = $2, lease_until = now() + interval '1 minute' WHERE id = $1`, id, node)
	}
	var wg sync.WaitGroup
	for _, j := range []api.Job{h.job, other} {
		wg.Go(func() {
			if err := j.Run(context.Background(), h.api); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	select {
	case <-meet.met:
	default:
		t.Fatal("the two plans did not run at once")
	}
	states := func() map[core.ChunkState]int {
		out := map[core.ChunkState]int{}
		for _, id := range []string{jobA.ID, jobB.ID} {
			for _, c := range h.chunks(t, id) {
				out[c.State]++
			}
		}
		return out
	}
	if sent := h.mem.submitted(); len(sent) != 1 {
		t.Fatalf("%d vendor batches sent with max_active 1, want 1", len(sent))
	}
	if got := states(); got[core.ChunkRunning] != 1 || got[core.ChunkAbandoned] != 1 || len(got) != 2 {
		t.Fatalf("chunk states %v, want one running and one abandoned", got)
	}
	queued := func() int { return h.rowsIn(t, jobA.ID, core.RowQueued) + h.rowsIn(t, jobB.ID, core.RowQueued) }
	if n := queued(); n != 1 {
		t.Fatalf("%d rows queued, want the unsent chunk's 1", n)
	}

	// The next rounds send nothing while the first batch runs: the row waits in the queue.
	h.nextTick()
	for _, j := range []api.Job{h.job, other} {
		if err := j.Run(context.Background(), h.api); err != nil {
			t.Fatal(err)
		}
	}
	if sent, n := h.mem.submitted(), queued(); len(sent) != 1 || n != 1 {
		t.Fatalf("%d vendor batches sent and %d rows queued while the slot is taken, want 1 and 1", len(sent), n)
	}
}

// A job whose lease another node held and let lapse is taken over, with an event naming both nodes.
func TestTakenOver(t *testing.T) {
	h := newSched(t, `{}`)
	job := h.start(t, replySpec, chatRows("a")...)
	sqlExec(t, h.srv, `UPDATE batch_jobs SET lease_node = 'other-node', lease_until = now() - interval '1 minute' WHERE id = $1`, job.ID)
	h.round(t)
	e := h.eventOf(t, job.ID, "taken_over")
	node := batch.NodeOf(h.srv.Parts.Batch)
	if !jsonEqual(e.Detail, fmt.Sprintf(`{"from":"other-node","to":%q}`, node)) || e.Node != node {
		t.Fatalf("taken_over %+v %s", e, e.Detail)
	}
	// Its own lease again: no second event.
	h.nextTick()
	h.round(t)
	n := 0
	for _, e := range h.events(t, job.ID) {
		if e.Kind == "taken_over" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d taken_over events", n)
	}
}

// blockingExec starts each chunk's calls in a goroutine that waits until released or its context ends.
type blockingExec struct {
	release chan struct{}
	runs    atomic.Int32
	wg      sync.WaitGroup
}

func (e *blockingExec) Run(ctx context.Context, _ *batch.Tick, _ *core.BatchJob, _ core.BatchChunk) error {
	e.runs.Add(1)
	e.wg.Go(func() {
		select {
		case <-e.release:
		case <-ctx.Done():
		}
	})
	return nil
}

func (e *blockingExec) Wait(ctx context.Context) {
	done := make(chan struct{})
	go func() { e.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// Drain waits for the executor's calls in flight, until they return or its context ends; the round itself never
// waits for them.
func TestDrainWaitsForExecutor(t *testing.T) {
	ex := &blockingExec{release: make(chan struct{})}
	batch.SetStep(t, func(s *batch.Steps, _ batch.Deps) { s.Executor = ex })
	h := newSched(t, `{}`)
	h.start(t, `{"operation":"support.reply","lanes":["sync"]}`, chatRows("a", "b")...)
	h.round(t) // returns with the call still blocked
	if ex.runs.Load() != 1 {
		t.Fatalf("the executor ran %d chunks", ex.runs.Load())
	}

	ended, cancel := context.WithCancel(context.Background())
	cancel()
	h.job.Drain(ended) // a context that ended: Drain gives up at once

	drained := make(chan struct{})
	go func() { h.job.Drain(context.Background()); close(drained) }()
	select {
	case <-drained:
		t.Fatal("Drain returned with a call in flight")
	case <-time.After(200 * time.Millisecond):
	}
	close(ex.release)
	select {
	case <-drained:
	case <-time.After(10 * time.Second):
		t.Fatal("Drain did not return after the call returned")
	}
}
