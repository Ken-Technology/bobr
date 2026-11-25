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
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/batch"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// execRoute is small-1's route for the executor's tests: tier 0 fake-a on sync, on flex (service tier flex, half
// price) and on batch; tier 1 fake-b on sync.
const execRoute = `{"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"},` +
	`{"vendor":"fake-a","vendor_model":"small-1","lane":"flex","service_tier":"flex","price":{"input":0.5,"output":1}},` +
	`{"vendor":"fake-a","vendor_model":"small-1","lane":"batch","price":{"input":0.5,"output":1}}]},` +
	`{"vendors":[{"vendor":"fake-b","vendor_model":"small-1"}]}]}`

// onlyARoute is small-1 on fake-a alone: sync and flex. limits, when not "", is the sync entry's limits (JSON).
func onlyARoute(limits string) string {
	l := ""
	if limits != "" {
		l = `,"limits":` + limits
	}
	return `{"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"` + l + `},` +
		`{"vendor":"fake-a","vendor_model":"small-1","lane":"flex","service_tier":"flex","price":{"input":0.5,"output":1}}]}]}`
}

// The flex price of one fake answer (12 input and 5 output tokens at 0.5 and 1 per million), and the sync price.
const (
	fakeFlexCost = 11e-6
	fakeSyncCost = 22e-6
)

// newExec is a sched with small-1 on route, whose executor's calls are drained before the server stops.
func newExec(t *testing.T, route string, tweaks ...func(*api.Parts)) *sched {
	t.Helper()
	h := newSched(t, `{}`, tweaks...)
	h.srv.MustCLI(t, "set", "model", "small-1", "--patch", route, "--reason", "r")
	t.Cleanup(func() { // before the server's own cleanups: the calls in flight end first
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		h.job.Drain(ctx)
	})
	return h
}

// settle waits until every sync and flex chunk of the job has ended, then until the ledger has written.
func (h *sched) settle(t *testing.T, jobID string) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for sqlInt(t, h.srv, `SELECT count(*) FROM batch_chunks WHERE job_id = $1 AND lane <> 'batch' AND state <> 'ended'`, jobID) > 0 {
		if time.Now().After(deadline) {
			t.Fatal("the job's sync and flex chunks did not end")
		}
		time.Sleep(20 * time.Millisecond)
	}
	h.srv.Settle(t)
}

// flexChunk puts every queued row of the job in one planned chunk on fake-a@flex, as a planner that picks flex
// would; the next round sends it to the executor.
func (h *sched) flexChunk(t *testing.T, jobID string) {
	t.Helper()
	rows, err := h.srv.Store.QueuedRows(context.Background(), jobID, 1000)
	if err != nil {
		t.Fatal(err)
	}
	seqs := make([]int64, len(rows))
	for i, r := range rows {
		seqs[i] = r.Seq
	}
	c := core.BatchChunk{ID: core.NewID(), JobID: jobID, Project: h.srv.Project, Lane: core.LaneFlex, Model: "small-1",
		Vendor: "fake-a", VendorModel: "small-1"}
	if out, err := h.srv.Store.CreateChunk(context.Background(), c, seqs); err != nil || out == nil || out.Rows != len(seqs) {
		t.Fatalf("flex chunk: %v %+v", err, out)
	}
}

// rowsByID are the job's rows as the results route answers them, every state.
func (h *sched) rowsByID(t *testing.T, jobID string) map[string]core.BatchRowResult {
	t.Helper()
	out := map[string]core.BatchRowResult{}
	for _, st := range []string{"queued", "running", "succeeded", "failed", "canceled"} {
		s, b := call(t, h.srv, "", "GET", "/v1/batch/jobs/"+jobID+"/results?limit=1000&state="+st, "")
		var page core.BatchResultPage
		if s != http.StatusOK || json.Unmarshal(b, &page) != nil {
			t.Fatalf("results: %d %s", s, b)
		}
		for _, r := range page.Results {
			out[r.CustomID] = r
		}
	}
	return out
}

// chats are the chat requests fake-a received.
func chats(v *fakevendor.Vendor) []fakevendor.Request {
	return slices.DeleteFunc(v.Requests(), func(r fakevendor.Request) bool { return r.Path != "/v1/chat/completions" })
}

// waitChats waits until fake-a has received n chat requests.
func waitChats(t *testing.T, v *fakevendor.Vendor, n int) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); len(chats(v)) < n; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("fake-a received %d chat requests, want %d", len(chats(v)), n)
		}
	}
}

// maxOverlap is the most requests the vendor was answering at once.
func maxOverlap(reqs []fakevendor.Request) int {
	most := 0
	for _, r := range reqs {
		n := 0
		for _, o := range reqs {
			if !o.ReceivedAt.After(r.ReceivedAt) && (o.AnsweredAt.IsZero() || o.AnsweredAt.After(r.ReceivedAt)) {
				n++
			}
		}
		most = max(most, n)
	}
	return most
}

func manyRows(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = row(fmt.Sprintf("r%02d", i), "tenant-1", "entity-1")
	}
	return out
}

// A sync chunk's rows run through the call pipeline: each succeeds on sync with one ledger row (the row id as
// call id, attempt 1, lane sync, the job id, the row's tenant and entity, the creator as caller) and that
// attempt in its list, and the job counts them.
func TestExecutorSyncRows(t *testing.T) {
	h := newExec(t, execRoute)
	job := h.start(t, `{"operation":"support.reply","lanes":["sync"]}`, manyRows(20)...)
	h.round(t)
	h.settle(t, job.ID)

	res := h.rowsByID(t, job.ID)
	for id, r := range res {
		if r.State != core.RowSucceeded || r.Lane != core.LaneSync || r.Response == nil || !near(r.CostUSD, fakeSyncCost) ||
			len(r.Attempts) != 1 || r.Attempts[0].Attempt != 1 || r.Attempts[0].Lane != core.LaneSync || r.Attempts[0].Status != "ok" ||
			r.Attempts[0].Vendor != "fake-a" {
			t.Fatalf("row %s: %+v", id, r)
		}
	}
	if len(res) != 20 || len(chats(h.a)) != 20 {
		t.Fatalf("%d rows, %d chat requests", len(res), len(chats(h.a)))
	}
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM calls c JOIN batch_rows r ON r.id = c.call_id AND r.job_id::text = c.job_id
		WHERE c.job_id = $1 AND c.attempt = 1 AND c.lane = 'sync' AND c.status = 'ok' AND c.source = 'gateway'
		AND c.operation = 'support.reply' AND c.tenant = 'tenant-1' AND c.entity = 'entity-1' AND c.caller = $2
		AND c.payer = 'operator' AND NOT c.fell_back`, job.ID, job.CreatedBy); n != 20 {
		t.Fatalf("%d ledger rows as wanted, want 20", n)
	}
	h.nextTick()
	h.round(t)
	j := h.getJob(t, job.ID)
	if j.State != core.JobCompleted || j.Counts.Succeeded != 20 || j.ByLane[core.LaneSync].Rows != 20 ||
		!near(j.CostUSD, 20*fakeSyncCost) || !near(j.SyncEquivalentUSD, 20*fakeSyncCost) {
		t.Fatalf("job %+v", j)
	}
}

// An embedding chunk: each result holds the vectors, and the ledger rows are of type embedding.
func TestExecutorEmbeddings(t *testing.T) {
	h := newExec(t, execRoute)
	h.srv.MustCLI(t, "model", "add", "embed-1", "--tier", "fake-a", "--type", "embedding", "--price-input", "0.1")
	h.srv.MustCLI(t, "op", "add", "docs.embed", "--group", "support", "--type", "embedding", "--model", "embed-1")
	job := h.start(t, `{"operation":"docs.embed","lanes":["sync"]}`,
		`{"custom_id":"e1","embed":{"input":["first text","second text"]}}`, `{"custom_id":"e2","embed":{"input":["third text"]}}`)
	h.round(t)
	h.settle(t, job.ID)
	res := h.rowsByID(t, job.ID)
	if r := res["e1"]; r.State != core.RowSucceeded || r.Embedding == nil || len(r.Embedding.Vectors) != 2 || r.Response != nil {
		t.Fatalf("e1 %+v", r)
	}
	if r := res["e2"]; r.State != core.RowSucceeded || r.Embedding == nil || len(r.Embedding.Vectors) != 1 {
		t.Fatalf("e2 %+v", r)
	}
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM calls WHERE job_id = $1 AND type = 'embedding' AND status = 'ok' AND lane = 'sync'`, job.ID); n != 2 {
		t.Fatalf("%d embedding ledger rows, want 2", n)
	}
}

// The flex lane: fake-a answers five chat calls 429 with Retry-After 1. A flex chunk of 20 rows ends with 20
// succeeded on flex; fake-a received 25 chat requests, each with service tier flex; five flex ledger rows of kind
// rate_limit cost 0, and the 20 answers cost the flex price.
func TestExecutorFlexRetries(t *testing.T) {
	h := newExec(t, execRoute)
	for range 5 {
		h.a.Script(fakevendor.Reply{Status: http.StatusTooManyRequests, RetryAfter: "1", Path: "/v1/chat/completions"})
	}
	job := h.start(t, `{"operation":"support.reply","lanes":["flex","sync"],"within":"20m"}`, manyRows(20)...)
	h.flexChunk(t, job.ID)
	h.round(t)
	h.settle(t, job.ID)

	res := h.rowsByID(t, job.ID)
	for id, r := range res {
		if r.State != core.RowSucceeded || r.Lane != core.LaneFlex || r.Response == nil {
			t.Fatalf("row %s: %+v", id, r)
		}
	}
	reqs := chats(h.a)
	if len(res) != 20 || len(reqs) != 25 {
		t.Fatalf("%d rows succeeded, %d chat requests, want 20 and 25", len(res), len(reqs))
	}
	for _, r := range reqs {
		if !strings.Contains(string(r.Body), `"service_tier":"flex"`) {
			t.Fatalf("a request without service tier flex: %s", r.Body)
		}
	}
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM calls WHERE job_id = $1 AND lane = 'flex' AND error_kind = 'rate_limit' AND cost_usd = 0`, job.ID); n != 5 {
		t.Fatalf("%d rate_limit ledger rows, want 5", n)
	}
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM calls WHERE job_id = $1 AND lane = 'flex' AND status = 'ok' AND cost_usd = $2`, job.ID, fakeFlexCost); n != 20 {
		t.Fatalf("%d answers at the flex price, want 20", n)
	}
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM calls WHERE job_id = $1 AND lane <> 'flex'`, job.ID); n != 0 {
		t.Fatalf("%d ledger rows off flex", n)
	}
}

// With escalate auto, a flex row still busy at the last moment goes back to queued with the flex target excluded,
// then runs on sync. With escalate never, the row stays on flex past that moment and retries until its attempts
// are spent, then fails with its kind.
func TestExecutorFlexEscalates(t *testing.T) {
	h := newExec(t, execRoute)
	h.a.Script(fakevendor.Reply{Status: http.StatusTooManyRequests, RetryAfter: "1", Path: "/v1/chat/completions"})
	auto := h.start(t, `{"operation":"support.reply","lanes":["flex","sync"],"within":"20m","escalate":"auto","max_cost_usd":1}`,
		row("a", "", ""))
	h.flexChunk(t, auto.ID)
	h.clock.at(auto.DeadlineAt.Add(-40 * time.Second)) // the last moment (deadline - 30 s - 20 s) has passed
	h.round(t)
	h.settle(t, auto.ID)
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND state = 'queued' AND chunk_id IS NULL
		AND attempts = 1 AND excluded = ARRAY['fake-a@flex']`, auto.ID); n != 1 {
		t.Fatalf("the busy row did not go back to queued with fake-a@flex excluded")
	}
	time.Sleep(1100 * time.Millisecond) // the circuit the 429 opened closes
	h.nextTick()
	h.round(t)
	h.settle(t, auto.ID)
	r := h.rowsByID(t, auto.ID)["a"]
	if r.State != core.RowSucceeded || r.Lane != core.LaneSync || len(r.Attempts) != 2 || r.Attempts[0].Lane != core.LaneFlex ||
		r.Attempts[0].ErrorKind != core.ErrRateLimit || r.Attempts[1].Lane != core.LaneSync || r.Attempts[1].Status != "ok" {
		t.Fatalf("escalated row %+v", r)
	}

	for range core.BatchMaxAttempts {
		h.a.Script(fakevendor.Reply{Status: http.StatusTooManyRequests, RetryAfter: "1", Path: "/v1/chat/completions"})
	}
	never := h.start(t, `{"operation":"support.reply","lanes":["flex","sync"],"within":"20m"}`, row("b", "", ""))
	h.flexChunk(t, never.ID)
	h.clock.at(never.DeadlineAt.Add(-40 * time.Second))
	h.round(t)
	h.settle(t, never.ID)
	r = h.rowsByID(t, never.ID)["b"]
	if r.State != core.RowFailed || r.Error == nil || r.Error.Kind != core.ErrRateLimit || len(r.Attempts) != core.BatchMaxAttempts {
		t.Fatalf("never: %+v", r)
	}
	for _, a := range r.Attempts {
		if a.Lane != core.LaneFlex {
			t.Fatalf("never: an attempt off flex: %+v", r.Attempts)
		}
	}
}

// A row whose config carries a privacy requirement is refused on flex with kind privacy: it goes back to queued
// with the flex target excluded and runs on sync; nothing went to the vendor on flex.
func TestExecutorPrivacyOnFlex(t *testing.T) {
	h := newExec(t, execRoute)
	h.srv.MustCLI(t, "set", "vendor", "fake-a", "--patch", `{"privacy":{"no_training":"account","evidence":"assumed for this test, not proven"}}`, "--reason", "r")
	h.srv.MustCLI(t, "override", "add", "t1-private", "--tenant", "t1", "--op", "support.reply", "--privacy", "no-training")
	job := h.start(t, `{"operation":"support.reply","lanes":["flex","sync"]}`, row("a", "t1", ""))
	h.flexChunk(t, job.ID)
	h.round(t)
	h.settle(t, job.ID)
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND state = 'queued' AND excluded = ARRAY['fake-a@flex']`, job.ID); n != 1 {
		t.Fatal("the row did not go back to queued with fake-a@flex excluded")
	}
	h.nextTick()
	h.round(t)
	h.settle(t, job.ID)
	r := h.rowsByID(t, job.ID)["a"]
	if r.State != core.RowSucceeded || r.Lane != core.LaneSync || len(r.Attempts) != 2 || r.Attempts[0].ErrorKind != core.ErrPrivacy ||
		r.Attempts[0].Lane != core.LaneFlex || r.Attempts[1].Lane != core.LaneSync {
		t.Fatalf("row %+v", r)
	}
	for _, req := range chats(h.a) {
		if strings.Contains(string(req.Body), `"service_tier"`) {
			t.Fatalf("a request went out on flex: %s", req.Body)
		}
	}
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM calls WHERE job_id = $1 AND lane = 'flex' AND error_kind = 'privacy'`, job.ID); n != 1 {
		t.Fatalf("%d privacy ledger rows on flex, want 1", n)
	}
}

// The failure table: bad_request fails the row; server_error on the only sync target sends it back to queued
// with that target excluded (flex is left); the 4th attempt fails it with its kind.
func TestExecutorFailureTable(t *testing.T) {
	h := newExec(t, onlyARoute(""))
	spec := `{"operation":"support.reply","lanes":["sync","flex"]}`

	h.a.Script(fakevendor.Reply{Status: http.StatusBadRequest, Path: "/v1/chat/completions"})
	bad := h.start(t, spec, row("a", "", ""))
	h.round(t)
	h.settle(t, bad.ID)
	if r := h.rowsByID(t, bad.ID)["a"]; r.State != core.RowFailed || r.Error == nil || r.Error.Kind != core.ErrBadRequest || len(r.Attempts) != 1 {
		t.Fatalf("bad_request: %+v", r)
	}

	h.a.Script(fakevendor.Reply{Status: http.StatusInternalServerError, Path: "/v1/chat/completions"})
	srvErr := h.start(t, spec, row("b", "", ""))
	h.round(t)
	h.settle(t, srvErr.ID)
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND state = 'queued' AND attempts = 1
		AND excluded = ARRAY['fake-a@sync'] AND attempt_log->0->>'error_kind' = 'server_error'`, srvErr.ID); n != 1 {
		t.Fatal("server_error: the row did not go back to queued with fake-a@sync excluded")
	}

	h.a.Script(fakevendor.Reply{Status: http.StatusInternalServerError, Path: "/v1/chat/completions"})
	fourth := h.start(t, spec, row("c", "", ""))
	sqlExec(t, h.srv, `UPDATE batch_rows SET attempts = 3 WHERE job_id = $1`, fourth.ID)
	h.round(t)
	h.settle(t, fourth.ID)
	if r := h.rowsByID(t, fourth.ID)["c"]; r.State != core.RowFailed || r.Error == nil || r.Error.Kind != core.ErrServer ||
		len(r.Attempts) != 1 || r.Attempts[0].Attempt != 4 {
		t.Fatalf("4th attempt: %+v", r)
	}
}

// The first answer wins: a row answered before its send is never sent; a row answered while its call runs keeps
// that answer, and the call's cost is added to the job's superseded_usd.
func TestExecutorFirstAnswerWins(t *testing.T) {
	h := newExec(t, execRoute)
	h.a.Script(fakevendor.Reply{Delay: time.Second, Path: "/v1/chat/completions"})
	job := h.start(t, `{"operation":"support.reply","lanes":["sync"],"max_concurrency":1}`, row("a", "", ""), row("b", "", ""))
	h.round(t)
	waitChats(t, h.a, 1) // a is in flight; b waits for the job's one slot
	seqs := map[string]int64{}
	rows, err := h.srv.Store.ChunkRows(context.Background(), h.onlyChunk(t, job.ID).ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		seqs[r.CustomID] = r.Seq
	}
	moved, err := h.srv.Store.MoveRows(context.Background(), job.ID, []core.RowMove{
		{Seq: seqs["a"], From: core.RowRunning, To: core.RowSucceeded}, {Seq: seqs["b"], From: core.RowRunning, To: core.RowSucceeded}})
	if err != nil || moved != 2 {
		t.Fatalf("moved %d: %v", moved, err)
	}
	h.settle(t, job.ID)

	if n := len(chats(h.a)); n != 1 {
		t.Fatalf("%d chat requests, want 1: b was answered before its send", n)
	}
	res := h.rowsByID(t, job.ID)
	for _, id := range []string{"a", "b"} {
		if r := res[id]; r.State != core.RowSucceeded || r.Response != nil || len(r.Attempts) != 0 {
			t.Fatalf("row %s lost its first answer: %+v", id, r)
		}
	}
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM calls WHERE job_id = $1 AND status = 'ok' AND cost_usd = $2`, job.ID, fakeSyncCost); n != 1 {
		t.Fatalf("%d ledger rows of a's call, want 1", n)
	}
	j := h.getJob(t, job.ID)
	if !near(j.SupersededUSD, fakeSyncCost) || !near(j.ByLane[core.LaneSync].SupersededUSD, fakeSyncCost) {
		t.Fatalf("superseded %v, by lane %+v", j.SupersededUSD, j.ByLane)
	}
}

// limitOnce refuses one admission with kind limited when armed.
type limitOnce struct {
	next  core.Admitter
	armed atomic.Bool
}

func (l *limitOnce) Admit(ctx context.Context, in core.AdmitInput) core.Admission {
	if l.armed.CompareAndSwap(true, false) {
		return core.Admission{Refused: &core.VendorError{Kind: core.ErrLimited, RetryAfter: time.Second, Message: "bobr: limited for this test"}}
	}
	return l.next.Admit(ctx, in)
}

// The executor's caps: Workers 2 keeps two calls in flight at most; an entry with concurrency 4 keeps two; a
// limited refusal sends the row back to queued and halves the entry's cap for a minute of the clock.
func TestExecutorLimits(t *testing.T) {
	t.Run("workers", func(t *testing.T) {
		batch.SetStep(t, func(s *batch.Steps, _ batch.Deps) { s.Executor = batch.NewExecutor(2) })
		h := newExec(t, execRoute)
		h.a.SetDefault(fakevendor.Reply{Delay: 200 * time.Millisecond})
		job := h.start(t, `{"operation":"support.reply","lanes":["sync"],"max_concurrency":8}`, manyRows(6)...)
		h.round(t)
		h.settle(t, job.ID)
		if n := h.rowsIn(t, job.ID, core.RowSucceeded); n != 6 {
			t.Fatalf("%d rows succeeded", n)
		}
		if n := maxOverlap(chats(h.a)); n != 2 {
			t.Fatalf("%d calls at once, want 2", n)
		}
	})

	t.Run("entry", func(t *testing.T) {
		lim := &limitOnce{}
		h := newExec(t, onlyARoute(`{"concurrency":4}`), func(p *api.Parts) { lim.next = p.Admitter; p.Admitter = lim })
		h.a.SetDefault(fakevendor.Reply{Delay: 200 * time.Millisecond})
		job := h.start(t, `{"operation":"support.reply","lanes":["sync"]}`, manyRows(6)...)
		h.round(t)
		h.settle(t, job.ID)
		if n := h.rowsIn(t, job.ID, core.RowSucceeded); n != 6 {
			t.Fatalf("%d rows succeeded", n)
		}
		if n := maxOverlap(chats(h.a)); n != 2 {
			t.Fatalf("%d calls at once, want 2: half the entry's concurrency", n)
		}

		const entry = "fake-a/small-1@sync"
		if c := batch.ExecCap(h.srv.Parts.Batch, entry, 4, h.clock.Now()); c != 2 {
			t.Fatalf("cap %d before a limited refusal, want 2", c)
		}
		lim.armed.Store(true)
		limited := h.start(t, `{"operation":"support.reply","lanes":["sync"]}`, row("x", "", ""))
		h.round(t)
		h.settle(t, limited.ID)
		if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND state = 'queued' AND attempts = 1
			AND excluded = '{}' AND attempt_log->0->>'error_kind' = 'limited'`, limited.ID); n != 1 {
			t.Fatal("the limited row did not go back to queued with nothing excluded")
		}
		if c := batch.ExecCap(h.srv.Parts.Batch, entry, 4, h.clock.Now()); c != 1 {
			t.Fatalf("cap %d after a limited refusal, want 1", c)
		}
		h.clock.add(61 * time.Second)
		if c := batch.ExecCap(h.srv.Parts.Batch, entry, 4, h.clock.Now()); c != 2 {
			t.Fatalf("cap %d a minute later, want 2", c)
		}
		h.round(t)
		h.settle(t, limited.ID)
		if r := h.rowsByID(t, limited.ID)["x"]; r.State != core.RowSucceeded || len(r.Attempts) != 2 {
			t.Fatalf("the limited row, sent again: %+v", r)
		}
	})
}

// At stop the round's context ends: every call in flight returns, its row goes back to queued with the ledger row
// Call recorded, and Drain returns only after the last one.
func TestExecutorDrainAtStop(t *testing.T) {
	h := newExec(t, execRoute)
	h.a.SetDefault(fakevendor.Reply{Delay: time.Minute})
	job := h.start(t, `{"operation":"support.reply","lanes":["sync"]}`, manyRows(3)...)
	ctx, stop := context.WithCancel(context.Background())
	if err := h.job.Run(ctx, h.api); err != nil {
		t.Fatal(err)
	}
	waitChats(t, h.a, 3)

	drained := make(chan struct{})
	go func() { h.job.Drain(context.Background()); close(drained) }()
	select {
	case <-drained:
		t.Fatal("Drain returned with calls in flight")
	case <-time.After(200 * time.Millisecond):
	}
	stop()
	select {
	case <-drained:
	case <-time.After(20 * time.Second):
		t.Fatal("Drain did not return after the calls were cut off")
	}
	// Read at once: Drain returned only after every row was moved.
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND state = 'queued' AND chunk_id IS NULL
		AND attempts = 1 AND excluded = '{}'`, job.ID); n != 3 {
		t.Fatalf("%d rows back to queued, want 3", n)
	}
	if c := h.onlyChunk(t, job.ID); c.State != core.ChunkEnded {
		t.Fatalf("chunk %+v", c)
	}
	h.srv.Settle(t)
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM calls WHERE job_id = $1 AND status <> 'ok'`, job.ID); n != 3 {
		t.Fatalf("%d ledger rows of the cut calls, want 3", n)
	}
}

// The steps the package builds hold the executor, not the default.
func TestExecutorStepRegistered(t *testing.T) {
	srv := servertest.Start(t)
	if got := fmt.Sprintf("%T", batch.ExecutorOf(srv.Parts.Batch)); got != "*batch.executor" {
		t.Fatalf("the Executor step is %s", got)
	}
}
