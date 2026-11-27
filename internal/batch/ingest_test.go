// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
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
	"github.com/Ken-Technology/bobr/internal/pricing"
)

// The costs of memUsage (1,000 input and 500 output tokens) on small-1: at fake-a's batch entry (0.5 and 1 per
// million) and at the sync price (1 and 2).
const (
	batchCost = 0.001
	syncCost  = 0.002
)

// recAdmitter records what it is asked and each Settle by call id; refuse, when set, refuses an input.
type recAdmitter struct {
	refuse func(in core.AdmitInput) *core.Admission

	mu      sync.Mutex
	inputs  []core.AdmitInput
	settled map[string][]float64
}

func (a *recAdmitter) Admit(_ context.Context, in core.AdmitInput) core.Admission {
	if in.Request != nil {
		in.Request = cloneRequest(in.Request) // lent for the time of Admit only: the copy is what is kept
	}
	a.mu.Lock()
	a.inputs = append(a.inputs, in)
	a.mu.Unlock()
	settle := func(usd float64) {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.settled == nil {
			a.settled = map[string][]float64{}
		}
		a.settled[in.CallID] = append(a.settled[in.CallID], usd)
	}
	if a.refuse != nil {
		if adm := a.refuse(in); adm != nil {
			adm.Settle = settle
			return *adm
		}
	}
	return core.Admission{Settle: settle}
}

func (a *recAdmitter) asked() []core.AdmitInput {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.inputs)
}

func (a *recAdmitter) settles(callID string) []float64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.settled[callID])
}

// cloneRequest is a deep copy of r.
func cloneRequest(r *core.Request) *core.Request {
	b, err := json.Marshal(r)
	if err != nil {
		panic(err)
	}
	var out core.Request
	if err := json.Unmarshal(b, &out); err != nil {
		panic(err)
	}
	return &out
}

// textOf is the text of an admitted chat request; "" for none.
func textOf(req *core.Request) string {
	if req == nil || len(req.Messages) == 0 || len(req.Messages[0].Content) == 0 {
		return ""
	}
	return req.Messages[0].Content[0].Text
}

// recOutcome is the package's Outcome step, counting the reads that failed.
type recOutcome struct {
	batch.Outcome
	mu     sync.Mutex
	failed int
}

func (o *recOutcome) IngestFailed(ctx context.Context, t *batch.Tick, job *core.BatchJob, c core.BatchChunk, err error) error {
	o.mu.Lock()
	o.failed++
	o.mu.Unlock()
	return o.Outcome.IngestFailed(ctx, t, job, c, err)
}

func (o *recOutcome) ingestFailed() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.failed
}

// writeCounter is a store that counts the rows of each AppendAttempts write.
type writeCounter struct {
	core.Store
	mu     sync.Mutex
	writes []int
}

func (s *writeCounter) AppendAttempts(ctx context.Context, jobID string, moves []core.RowMove) ([]int64, error) {
	s.mu.Lock()
	s.writes = append(s.writes, len(moves))
	s.mu.Unlock()
	return s.Store.AppendAttempts(ctx, jobID, moves)
}

// rowIDs maps each of the job's custom ids to its row id.
func rowIDs(t *testing.T, h *sched, jobID string) map[string]string {
	t.Helper()
	rows, err := h.srv.Store.Pool().Query(context.Background(), `SELECT custom_id, id::text FROM batch_rows WHERE job_id = $1`, jobID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var c, id string
		if err := rows.Scan(&c, &id); err != nil {
			t.Fatal(err)
		}
		out[c] = id
	}
	return out
}

// ledger is the job's ledger rows, by call id, through GET /admin/v1/calls.
func (h *sched) ledger(t *testing.T, jobID string) map[string][]core.CallRow {
	t.Helper()
	s, b := call(t, h.srv, "", "GET", "/admin/v1/calls?limit=500&job_id="+jobID, "")
	if s != http.StatusOK {
		t.Fatalf("calls: %d %s", s, b)
	}
	var page struct {
		Calls []core.CallRow `json:"calls"`
	}
	if err := json.Unmarshal(b, &page); err != nil {
		t.Fatal(err)
	}
	out := map[string][]core.CallRow{}
	for _, r := range page.Calls {
		out[r.CallID] = append(out[r.CallID], r)
	}
	return out
}

// results is the job's results page.
func (h *sched) results(t *testing.T, jobID string) []core.BatchRowResult {
	t.Helper()
	s, b := call(t, h.srv, "", "GET", "/v1/batch/jobs/"+jobID+"/results", "")
	if s != http.StatusOK {
		t.Fatalf("results: %d %s", s, b)
	}
	var page core.BatchResultPage
	if err := json.Unmarshal(b, &page); err != nil {
		t.Fatal(err)
	}
	return page.Results
}

// rowOf reads one row's state, error kind, error message and attempts by custom id.
func rowOf(t *testing.T, h *sched, jobID, customID string) (state, kind, msg string, attempts, logged int) {
	t.Helper()
	if err := h.srv.Store.Pool().QueryRow(context.Background(), `SELECT state, error_kind, error_message, attempts,
		jsonb_array_length(attempt_log) FROM batch_rows WHERE job_id = $1 AND custom_id = $2`, jobID, customID).
		Scan(&state, &kind, &msg, &attempts, &logged); err != nil {
		t.Fatal(err)
	}
	return
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

// A job on the batch lane runs end to end: one vendor batch of 5 items, every row answered on lane batch, its
// results readable with one attempt each, one ledger row per row at half the sync price, the job's totals their
// sum, the vendor's files deleted once, and the job completed and announced once. A money rule.
func TestBatchJobEndToEnd(t *testing.T) {
	ann := &countAnnouncer{}
	batch.SetStep(t, func(s *batch.Steps, _ batch.Deps) { s.Announcer = ann })
	h := newSched(t, `{}`)
	job := h.start(t, replySpec, chatRows("a", "b", "c", "d", "e")...)
	h.round(t)
	c := h.pollAgain(t, job.ID)
	if c.State != core.ChunkEnded || c.EndedAt == nil || c.Counts != (core.RowCounts{Total: 5, Succeeded: 5}) {
		t.Fatalf("chunk %+v", c)
	}
	if sent := h.mem.submitted(); len(sent) != 1 || len(sent[0].Items) != 5 {
		t.Fatalf("vendor batches %+v", sent)
	}
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND state = 'succeeded' AND lane = 'batch'`, job.ID); n != 5 {
		t.Fatalf("%d rows succeeded on batch, want 5", n)
	}

	results := h.results(t, job.ID)
	if len(results) != 5 {
		t.Fatalf("%d results", len(results))
	}
	for _, r := range results {
		if r.State != core.RowSucceeded || r.Lane != core.LaneBatch || r.Response == nil || len(r.Response.Content) != 1 ||
			r.Response.Content[0].Text != "answer" || len(r.Attempts) != 1 || r.Attempts[0].Lane != core.LaneBatch ||
			r.Attempts[0].Vendor != "fake-a" || !near(r.CostUSD, batchCost) {
			t.Errorf("result %+v", r)
		}
	}

	wantSync, _ := pricing.Pricer{}.Cost(core.ModelSpec{Price: core.Price{Input: 1, Output: 2}}, core.RouteVendor{}, memUsage)
	if !near(wantSync, syncCost) {
		t.Fatalf("the sync price of the usage is %v", wantSync)
	}
	ids := rowIDs(t, h, job.ID)
	ledger := h.ledger(t, job.ID)
	if len(ledger) != 5 {
		t.Fatalf("ledger rows of %d calls, want 5", len(ledger))
	}
	for i, custom := range []string{"a", "b", "c", "d", "e"} {
		rows := ledger[ids[custom]]
		if len(rows) != 1 {
			t.Fatalf("row %s: %d ledger rows", custom, len(rows))
		}
		r := rows[0]
		if r.ID != ids[custom] || r.Attempt != 1 || r.Lane != core.LaneBatch || r.Vendor != "fake-a" || r.Status != "ok" ||
			r.JobID != job.ID || r.ExternalID != fmt.Sprintf("batch:%s:%d", c.ID, i) || r.Payer != core.PayerOperator ||
			r.Source != core.SourceGateway || r.Caller != job.CreatedBy || r.CacheStatus != core.CacheOff ||
			r.Operation != "support.reply" || r.Model != "small-1" || r.ThinkingAsked != core.ThinkingLow ||
			!near(r.CostUSD, batchCost) || !near(r.CostUSD*2, wantSync) {
			t.Errorf("ledger row of %s: %+v", custom, r)
		}
	}

	j := h.getJob(t, job.ID)
	if j.State != core.JobCompleted || j.ByLane[core.LaneBatch].Rows != 5 || !near(j.CostUSD, 5*batchCost) ||
		!near(j.ByLane[core.LaneBatch].CostUSD, 5*batchCost) {
		t.Fatalf("job %+v", j)
	}
	if _, _, deletes := h.mem.counts(); deletes != 1 {
		t.Fatalf("the vendor's files were deleted %d times", deletes)
	}
	if told := ann.told(); !slices.Equal(told, []string{job.ID + " completed"}) {
		t.Fatalf("announced %v", told)
	}
	h.eventOf(t, job.ID, "completed")
}

// Reading a vendor batch's results again records nothing again: 5 ledger rows and one attempt per row.
func TestIngestIsIdempotent(t *testing.T) {
	h := newSched(t, `{}`)
	job := h.start(t, replySpec, chatRows("a", "b", "c", "d", "e")...)
	h.round(t)
	c := h.pollAgain(t, job.ID)
	if c.State != core.ChunkEnded {
		t.Fatalf("chunk %+v", c)
	}
	sqlExec(t, h.srv, `UPDATE batch_chunks SET state = 'running', next_poll_at = now() - interval '1 minute', poll_lease_until = NULL
		WHERE id = $1`, c.ID)
	sqlExec(t, h.srv, `UPDATE batch_jobs SET state = 'running', ended_at = NULL, next_tick_at = now() - interval '1 minute' WHERE id = $1`, job.ID)
	h.nextTick()
	h.round(t)
	if again := h.onlyChunk(t, job.ID); again.State != core.ChunkEnded || again.Counts != c.Counts {
		t.Fatalf("the chunk read again: %+v, counts first %+v", again, c.Counts)
	}
	h.srv.Settle(t)
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM calls WHERE job_id = $1`, job.ID); n != 5 {
		t.Fatalf("%d ledger rows, want 5", n)
	}
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND attempts = 1 AND jsonb_array_length(attempt_log) = 1
		AND state = 'succeeded'`, job.ID); n != 5 {
		t.Fatalf("%d rows with one attempt, want 5", n)
	}
	if j := h.getJob(t, job.ID); !near(j.CostUSD, 5*batchCost) || j.Counts.Succeeded != 5 {
		t.Fatalf("job %+v", j)
	}
}

// 2,500 rows in one vendor batch are read in pages: every row succeeded, in at least 3 store writes of at most
// 1,000 rows each.
func TestIngestPages(t *testing.T) {
	counter := &writeCounter{}
	h := newSched(t, `{"max_rows":50000}`, func(p *api.Parts) { counter.Store = p.Store; p.Store = counter })
	var rows []string
	for i := range 2500 {
		rows = append(rows, chatRow(fmt.Sprintf("row-%d", i)))
	}
	job := create(t, h.srv, "", createBody(replySpec, rows[:1000]...))
	for _, part := range [][]string{rows[1000:2500]} {
		if s, b := call(t, h.srv, "", "POST", "/v1/batch/jobs/"+job.ID+"/rows", `{"rows":[`+strings.Join(part, ",")+`]}`); s != http.StatusOK {
			t.Fatalf("add: %d %s", s, b)
		}
	}
	if s, b := call(t, h.srv, "", "POST", "/v1/batch/jobs/"+job.ID+"/start", ""); s != http.StatusOK {
		t.Fatalf("start: %d %s", s, b)
	}
	h.round(t)
	if c := h.onlyChunk(t, job.ID); c.Rows != 2500 {
		t.Fatalf("chunk %+v", c)
	}
	h.pollAgain(t, job.ID)
	if n := h.rowsIn(t, job.ID, core.RowSucceeded); n != 2500 {
		t.Fatalf("%d rows succeeded, want 2500", n)
	}
	counter.mu.Lock()
	writes := slices.Clone(counter.writes)
	counter.mu.Unlock()
	if len(writes) < 3 || slices.Max(writes) > 1000 {
		t.Fatalf("store writes of %v rows", writes)
	}
}

// Results expired for one row and errored (rate_limit, nothing billed) for another: two ledger rows with those
// kinds at cost 0, both rows failed by the Outcome step (the batch-only job has no other target) with their
// attempt appended, and their Settle got 0. A money rule.
func TestIngestFailedResults(t *testing.T) {
	adm := &recAdmitter{}
	h := newSched(t, `{}`, func(p *api.Parts) { p.Admitter = adm })
	h.mem.setResults(func(b memBatch) ([]core.BatchResult, error) {
		out := memAnswers(b)
		out[0] = core.BatchResult{CustomID: b.Items[0].CustomID, Status: "expired"}
		out[1] = core.BatchResult{CustomID: b.Items[1].CustomID, Status: "errored",
			Err: &core.VendorError{Kind: core.ErrRateLimit, Message: "slow down"}}
		return out, nil
	})
	job := h.start(t, batchOnlySpec, chatRows("a", "b", "c", "d")...)
	h.round(t)
	h.pollAgain(t, job.ID)
	ids := rowIDs(t, h, job.ID)
	ledger := h.ledger(t, job.ID)
	for custom, kind := range map[string]core.ErrorKind{"a": core.ErrExpired, "b": core.ErrRateLimit} {
		rows := ledger[ids[custom]]
		if len(rows) != 1 || rows[0].Status != "error" || rows[0].ErrorKind != kind || rows[0].CostUSD != 0 || rows[0].CostSource != core.CostNone {
			t.Errorf("ledger rows of %s: %+v", custom, rows)
		}
		state, rowKind, _, attempts, logged := rowOf(t, h, job.ID, custom)
		if state != string(core.RowFailed) || rowKind != string(kind) || attempts != 1 || logged != 1 {
			t.Errorf("row %s: %s %s, %d attempts, %d logged", custom, state, rowKind, attempts, logged)
		}
		if got := adm.settles(ids[custom]); !slices.Equal(got, []float64{0}) {
			t.Errorf("row %s settled %v, want [0]", custom, got)
		}
	}
	for _, custom := range []string{"c", "d"} {
		if got := adm.settles(ids[custom]); len(got) != 1 || !near(got[0], batchCost) {
			t.Errorf("row %s settled %v", custom, got)
		}
	}
}

// A row the vendor batch did not answer fails with kind expired and its own message, with a ledger row.
func TestIngestUnansweredRow(t *testing.T) {
	h := newSched(t, `{}`)
	h.mem.setResults(func(b memBatch) ([]core.BatchResult, error) {
		out := memAnswers(b)
		return slices.Delete(out, 1, 2), nil
	})
	job := h.start(t, batchOnlySpec, chatRows("a", "b", "c")...)
	h.round(t)
	c := h.pollAgain(t, job.ID)
	state, kind, msg, attempts, _ := rowOf(t, h, job.ID, "b")
	if state != string(core.RowFailed) || kind != string(core.ErrExpired) || msg != "the vendor batch ended without answering the row" || attempts != 1 {
		t.Fatalf("row b: %s %s %q, %d attempts", state, kind, msg, attempts)
	}
	rows := h.ledger(t, job.ID)[rowIDs(t, h, job.ID)["b"]]
	if len(rows) != 1 || rows[0].ErrorKind != core.ErrExpired || rows[0].ExternalID != "batch:"+c.ID+":1" {
		t.Fatalf("ledger rows of b: %+v", rows)
	}
	if c.Counts != (core.RowCounts{Total: 3, Succeeded: 2, Failed: 1}) {
		t.Fatalf("chunk counts %+v", c.Counts)
	}
}

// Results that cannot be read leave every row and the chunk running, with its ended_at set, record no ledger
// row, and tell Outcome.IngestFailed.
func TestIngestReadErrorKeepsRows(t *testing.T) {
	out := &recOutcome{}
	batch.SetStep(t, func(s *batch.Steps, _ batch.Deps) { out.Outcome = s.Outcome; s.Outcome = out })
	h := newSched(t, `{}`)
	h.mem.setResults(func(memBatch) ([]core.BatchResult, error) {
		return nil, &core.VendorError{Kind: core.ErrServer, HTTPStatus: 503, Message: "the output file is not ready"}
	})
	job := h.start(t, replySpec, chatRows("a", "b", "c")...)
	h.round(t)
	c := h.pollAgain(t, job.ID)
	if c.State != core.ChunkRunning || c.EndedAt == nil || c.PollLeaseUntil != nil {
		t.Fatalf("chunk %+v", c)
	}
	if n := h.rowsIn(t, job.ID, core.RowRunning); n != 3 {
		t.Fatalf("%d rows running, want 3", n)
	}
	h.srv.Settle(t)
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM calls WHERE job_id = $1`, job.ID); n != 0 {
		t.Fatalf("%d ledger rows, want 0", n)
	}
	if out.ingestFailed() != 1 {
		t.Fatalf("IngestFailed was told %d times", out.ingestFailed())
	}

	// The next read, after the vendor's file is there, ingests it.
	h.mem.setResults(nil)
	ended := *c.EndedAt
	c = h.pollAgain(t, job.ID)
	if c.State != core.ChunkEnded || !c.EndedAt.Equal(ended) || h.rowsIn(t, job.ID, core.RowSucceeded) != 3 {
		t.Fatalf("the read after: chunk %+v", c)
	}
}

// An admitter refusing a row with kind budget keeps it out of the vendor batch; its ledger row carries the
// refusal's kind and budget mark, and the row fails. A money rule.
func TestAdmitterRefusesRow(t *testing.T) {
	adm := &recAdmitter{refuse: func(in core.AdmitInput) *core.Admission {
		if textOf(in.Request) == "text of b" {
			return &core.Admission{Refused: &core.VendorError{Kind: core.ErrBudget, Message: "budget b1 is spent"},
				Budget: &core.BudgetMark{Action: core.BudgetBlocked, Budget: "b1"}}
		}
		return nil
	}}
	h := newSched(t, `{}`, func(p *api.Parts) { p.Admitter = adm })
	job := h.start(t, batchOnlySpec, chatRows("a", "b", "c", "d", "e")...)
	h.round(t)
	sent := h.mem.submitted()
	if len(sent) != 1 || len(sent[0].Items) != 4 {
		t.Fatalf("vendor batches %+v", sent)
	}
	for _, it := range sent[0].Items {
		if textOf(it.Request) == "text of b" {
			t.Fatal("the refused row was sent")
		}
	}
	ids := rowIDs(t, h, job.ID)
	rows := h.ledger(t, job.ID)[ids["b"]]
	if len(rows) != 1 || rows[0].Status != "error" || rows[0].ErrorKind != core.ErrBudget || rows[0].BudgetAction != core.BudgetBlocked ||
		rows[0].BudgetName != "b1" || rows[0].CostUSD != 0 || rows[0].Lane != core.LaneBatch {
		t.Fatalf("ledger rows of b: %+v", rows)
	}
	if state, kind, _, attempts, _ := rowOf(t, h, job.ID, "b"); state != string(core.RowFailed) || kind != string(core.ErrBudget) || attempts != 1 {
		t.Fatalf("row b: %s %s, %d attempts", state, kind, attempts)
	}
	if got := adm.settles(ids["b"]); !slices.Equal(got, []float64{0}) {
		t.Fatalf("the refused row settled %v", got)
	}
	h.pollAgain(t, job.ID)
	if j := h.getJob(t, job.ID); j.State != core.JobCompleted || j.Counts.Succeeded != 4 || j.Counts.Failed != 1 {
		t.Fatalf("job %+v", j)
	}
}

// The admitter is asked once per row with the row's id, tenant, entity and unit, the request as it is sent, no
// key, and a hold of the vendor's window plus an hour. A security and money rule.
func TestAdmitInput(t *testing.T) {
	for _, c := range []struct {
		block string
		hold  time.Duration
	}{{`{}`, 25 * time.Hour}, {`{"window_hours":2}`, 3 * time.Hour}} {
		adm := &recAdmitter{}
		h := newSched(t, c.block, func(p *api.Parts) { p.Admitter = adm })
		job := h.start(t, replySpec,
			`{"custom_id":"a","tenant":"t1","entity":"e1","unit":"u1","request":{"max_tokens":9999,"messages":[{"role":"user","content":[{"type":"text","text":"text of a"}]}]}}`,
			`{"custom_id":"b","tenant":"t2","request":{"messages":[{"role":"user","content":[{"type":"text","text":"text of b"}]}]}}`)
		h.round(t)
		ids := rowIDs(t, h, job.ID)
		sent := map[string]*core.Request{} // each sent item's request by row id; the two groups are two vendor batches
		for _, b := range h.mem.submitted() {
			for _, it := range b.Items {
				sent[map[string]string{"r0-1": ids["a"], "r1-1": ids["b"]}[it.CustomID]] = it.Request
			}
		}
		asked := adm.asked()
		if len(asked) != 2 || len(sent) != 2 {
			t.Fatalf("the admitter was asked %d times, %d items sent, want 2 and 2", len(asked), len(sent))
		}
		for _, in := range asked {
			custom := map[string]string{ids["a"]: "a", ids["b"]: "b"}[in.CallID]
			want := map[string][3]string{"a": {"t1", "e1", "u1"}, "b": {"t2", "", ""}}[custom]
			if custom == "" || in.Project != h.srv.Project || in.Tenant != want[0] || in.Entity != want[1] || in.UnitKey != want[2] {
				t.Errorf("%s: input %+v", custom, in)
			}
			if in.HoldFor != c.hold || in.Target.APIKey != "" || in.Target.Vendor != "fake-a" || in.Resolved == nil ||
				in.Resolved.Operation != "support.reply" {
				t.Errorf("%s: hold %s, key %q, target %+v", custom, in.HoldFor, in.Target.APIKey, in.Target)
			}
			if in.Request == nil || in.Request.MaxTokens != 512 || in.MaxTokens != 512 || in.InputTokens <= 0 ||
				!jsonSame(t, in.Request, sent[in.CallID]) {
				t.Errorf("%s: request %+v, max tokens %d, input tokens %d", custom, in.Request, in.MaxTokens, in.InputTokens)
			}
		}
	}
}

// jsonSame reports whether a and b encode the same.
func jsonSame(t *testing.T, a, b any) bool {
	t.Helper()
	x, err1 := json.Marshal(a)
	y, err2 := json.Marshal(b)
	return err1 == nil && err2 == nil && string(x) == string(y)
}

// Each admitted row's Settle runs exactly once: with its cost when its answer is read, and with 0 when its
// vendor batch was never sent. A money rule.
func TestSettleOnce(t *testing.T) {
	adm := &recAdmitter{}
	h := newSched(t, `{}`, func(p *api.Parts) { p.Admitter = adm })
	job := h.start(t, replySpec, chatRows("a", "b", "c")...)
	h.round(t)
	h.pollAgain(t, job.ID)
	h.nextTick()
	h.round(t)
	for custom, id := range rowIDs(t, h, job.ID) {
		if got := adm.settles(id); len(got) != 1 || !near(got[0], batchCost) {
			t.Errorf("row %s settled %v, want once with %v", custom, got, batchCost)
		}
	}

	failed := &recAdmitter{}
	h = newSched(t, `{}`, func(p *api.Parts) { p.Admitter = failed })
	h.mem.submitErr = &core.VendorError{Kind: core.ErrServer, HTTPStatus: 500, Message: "upstream broke"}
	// Batch only: on every lane the rows would fail over to fake-a@sync, whose own Settle could land before the check.
	job = h.start(t, batchOnlySpec, chatRows("a", "b")...)
	h.round(t)
	h.nextTick()
	h.round(t)
	for custom, id := range rowIDs(t, h, job.ID) {
		if got := failed.settles(id); !slices.Equal(got, []float64{0}) {
			t.Errorf("row %s of a failed submit settled %v, want [0]", custom, got)
		}
	}
}

// A submit error records one ledger row per row with its kind and cost 0, fails every row and the chunk.
func TestSubmitErrorRecordsRows(t *testing.T) {
	h := newSched(t, `{}`)
	h.mem.submitErr = &core.VendorError{Kind: core.ErrServer, HTTPStatus: 500, Message: "upstream broke"}
	job := h.start(t, batchOnlySpec, chatRows("a", "b", "c")...)
	h.round(t)
	c := h.onlyChunk(t, job.ID)
	if c.State != core.ChunkFailed || c.Error != "upstream broke" {
		t.Fatalf("chunk %+v", c)
	}
	ledger := h.ledger(t, job.ID)
	for custom, id := range rowIDs(t, h, job.ID) {
		rows := ledger[id]
		if len(rows) != 1 || rows[0].Status != "error" || rows[0].ErrorKind != core.ErrServer || rows[0].CostUSD != 0 ||
			rows[0].ExternalID == "" || rows[0].Lane != core.LaneBatch {
			t.Errorf("ledger rows of %s: %+v", custom, rows)
		}
		if state, kind, _, attempts, logged := rowOf(t, h, job.ID, custom); state != string(core.RowFailed) || kind != string(core.ErrServer) ||
			attempts != 1 || logged != 1 {
			t.Errorf("row %s: %s %s, %d attempts", custom, state, kind, attempts)
		}
	}
}

// reverseOrder submits the items last first.
type reverseOrder struct{}

func (reverseOrder) Order(items []core.BatchItem) []int {
	out := make([]int, len(items))
	for i := range out {
		out[i] = len(items) - 1 - i
	}
	return out
}

// recWarmer records the rows and items it warmed, and how many vendor batches were sent before it ran.
type recWarmer struct {
	mem   *memAdapter
	mu    sync.Mutex
	rows  []int64
	items []string
	sent  int
}

func (w *recWarmer) Warm(_ context.Context, _ *batch.Tick, _ *core.BatchJob, _ *core.BatchChunk, rows []core.BatchRow, items []core.BatchItem) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.sent = len(w.mem.submitted())
	for i := range rows {
		w.rows = append(w.rows, rows[i].Seq)
		w.items = append(w.items, items[i].CustomID)
	}
}

// The submit sends the items in the Orderer's order, and Warm runs before it with the rows in the same order.
func TestOrdererAndWarmer(t *testing.T) {
	w := &recWarmer{}
	batch.SetStep(t, func(s *batch.Steps, _ batch.Deps) { s.Orderer, s.Warmer = reverseOrder{}, w })
	h := newSched(t, `{}`)
	w.mem = h.mem
	h.start(t, replySpec, chatRows("a", "b", "c", "d")...)
	h.round(t)
	sent := h.mem.submitted()
	if len(sent) != 1 {
		t.Fatalf("%d vendor batches", len(sent))
	}
	var got []string
	for _, it := range sent[0].Items {
		got = append(got, it.CustomID)
	}
	if want := []string{"r3-1", "r2-1", "r1-1", "r0-1"}; !slices.Equal(got, want) {
		t.Fatalf("items sent %v, want %v", got, want)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.sent != 0 || !slices.Equal(w.items, got) || !slices.Equal(w.rows, []int64{3, 2, 1, 0}) {
		t.Fatalf("warmed rows %v, items %v, after %d vendor batches", w.rows, w.items, w.sent)
	}
}

// fillFails fails the fill of a row whose text says "fill fails", quoting the text, as a filler's error may.
type fillFails struct{ api.Parts }

type quotingFiller struct{ core.PromptFiller }

func (f quotingFiller) Fill(ctx context.Context, r *core.Resolved, req *core.Request, reported string) (core.PromptUse, error) {
	if strings.Contains(textOf(req), "fill fails") {
		return core.PromptUse{}, errors.Join(core.ErrInvalid, errors.New("cannot fill: "+textOf(req)))
	}
	return f.PromptFiller.Fill(ctx, r, req, reported)
}

// Rows holding a marker, one whose prompt fill fails with an error that quotes it, and one the vendor fails with
// a message that quotes it: no ledger row's error message, no event, no chunk error and no row error holds the
// marker. A security rule.
func TestNoRowTextInLedgerOrEvents(t *testing.T) {
	const marker = "MARKER-ROW-TEXT"
	h := newSched(t, `{}`, func(p *api.Parts) { p.Prompts = quotingFiller{p.Prompts} })
	h.srv.MustCLI(t, "set", "operation", "support.reply", "--patch", `{"settings":{"capture":false}}`, "--reason", "r")
	h.mem.setResults(func(b memBatch) ([]core.BatchResult, error) {
		out := memAnswers(b)
		out[0] = core.BatchResult{CustomID: b.Items[0].CustomID, Status: "errored", Err: &core.VendorError{Kind: core.ErrBadRequest,
			HTTPStatus: 400, Message: "invalid content: " + textOf(b.Items[0].Request)}}
		return out, nil
	})
	job := h.start(t, replySpec, rowText("a", "", "", marker+" one"), rowText("b", "", "", marker+" fill fails"),
		rowText("c", "", "", marker+" three"))
	h.round(t)
	h.pollAgain(t, job.ID)
	h.nextTick()
	h.round(t)

	ledger := h.ledger(t, job.ID)
	if len(ledger) != 3 {
		t.Fatalf("ledger rows of %d calls, want 3", len(ledger))
	}
	ids := rowIDs(t, h, job.ID)
	if r := ledger[ids["b"]]; len(r) != 1 || r[0].Status != "refused" || r[0].ErrorKind != core.ErrBadRequest || r[0].ErrorMessage == "" {
		t.Fatalf("the fill error's ledger row %+v", r)
	}
	if r := ledger[ids["a"]]; len(r) != 1 || r[0].ErrorKind != core.ErrBadRequest || r[0].HTTPStatus != 400 {
		t.Fatalf("the vendor error's ledger row %+v", r)
	}
	for _, rows := range ledger {
		for _, r := range rows {
			if strings.Contains(r.ErrorMessage, marker) {
				t.Errorf("ledger row %s holds the row text: %q", r.ID, r.ErrorMessage)
			}
		}
	}
	for _, e := range h.events(t, job.ID) {
		if strings.Contains(string(e.Detail), marker) {
			t.Errorf("event %s holds the row text", e.Kind)
		}
	}
	for _, c := range h.chunks(t, job.ID) {
		if strings.Contains(c.Error, marker) {
			t.Errorf("chunk %s holds the row text", c.ID)
		}
	}
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND strpos(error_message, $2) > 0`, job.ID, marker); n != 0 {
		t.Errorf("%d rows hold the row text in their error", n)
	}
	if j := h.getJob(t, job.ID); j.State != core.JobCompleted || j.Counts.Failed != 2 || j.Counts.Succeeded != 1 {
		t.Fatalf("job %+v", j)
	}
}

// rowChunks maps each of the job's row ids to its chunk id.
func rowChunks(t *testing.T, h *sched, jobID string) map[string]string {
	t.Helper()
	rows, err := h.srv.Store.Pool().Query(context.Background(), `SELECT id::text, coalesce(chunk_id::text, '') FROM batch_rows
		WHERE job_id = $1`, jobID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, chunk string
		if err := rows.Scan(&id, &chunk); err != nil {
			t.Fatal(err)
		}
		out[id] = chunk
	}
	return out
}

// An operation whose two variants run two models, with rows that have no unit, so that every resolve draws a
// variant anew: each row is sent, admitted and recorded under the variant that runs its vendor batch's model,
// and priced at that model's batch entry. A money rule: the ledger names what the vendor ran.
func TestVariantsOnTwoModelsAgree(t *testing.T) {
	adm := &recAdmitter{}
	h := newSched(t, `{}`, func(p *api.Parts) { p.Admitter = adm })
	h.srv.MustCLI(t, "model", "add", "small-2", "--tier", "fake-a", "--price-input", "3", "--price-output", "6",
		"--thinking-levels", "low,medium,high")
	h.srv.MustCLI(t, "set", "model", "small-2", "--patch", `{"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-2"},`+
		`{"vendor":"fake-a","vendor_model":"small-2","lane":"batch","price":{"input":1.5,"output":3}}]}]}`, "--reason", "r")
	h.srv.MustCLI(t, "set", "operation", "support.reply", "--patch", `{"variants":[{"name":"a","weight":1,"settings":{"max_tokens":100}},`+
		`{"name":"b","weight":1,"settings":{"model":"small-2","max_tokens":200}}]}`, "--reason", "r")
	var rows []string
	for i := range 10 {
		rows = append(rows, row(fmt.Sprintf("row-%d", i), fmt.Sprintf("tenant-%d", i), ""))
	}
	job := h.start(t, replySpec, rows...)
	h.round(t)
	h.clock.add(time.Minute) // past every vendor batch's first poll
	h.round(t)
	if j := h.getJob(t, job.ID); j.Counts.Succeeded != 10 {
		t.Fatalf("job %+v", j)
	}

	type runs struct {
		variant   string
		maxTokens int
		cost      float64
	}
	want := map[string]runs{"small-1": {"a", 100, batchCost}, "small-2": {"b", 200, 3 * batchCost}}
	chunks := map[string]core.BatchChunk{}
	for _, c := range h.chunks(t, job.ID) {
		if _, ok := want[c.Model]; !ok || c.VendorModel != c.Model {
			t.Fatalf("chunk %+v", c)
		}
		chunks[c.ID] = c
	}
	for _, b := range h.mem.submitted() {
		w := want[chunks[b.ChunkID].Model]
		for _, it := range b.Items {
			if it.Request == nil || it.Request.MaxTokens != w.maxTokens {
				t.Errorf("item %s of a vendor batch on %s was prepared as another variant: %+v", it.CustomID, chunks[b.ChunkID].Model, it.Request)
			}
		}
	}
	chunkOf := rowChunks(t, h, job.ID)
	for _, in := range adm.asked() {
		c := chunks[chunkOf[in.CallID]]
		w := want[c.Model]
		if in.Resolved == nil || in.Resolved.ModelName != c.Model || in.Resolved.Variant != w.variant || in.Request == nil ||
			in.Request.MaxTokens != w.maxTokens {
			t.Errorf("row %s on %s was admitted as %+v", in.CallID, c.Model, in.Resolved)
		}
	}
	h.srv.Settle(t)
	ledger := h.ledger(t, job.ID)
	if len(ledger) != 10 {
		t.Fatalf("ledger rows of %d calls, want 10", len(ledger))
	}
	for id, rs := range ledger {
		c := chunks[chunkOf[id]]
		w := want[c.Model]
		if len(rs) != 1 || rs[0].Model != c.Model || rs[0].VendorModel != c.VendorModel || rs[0].Variant != w.variant ||
			!near(rs[0].CostUSD, w.cost) {
			t.Errorf("row %s on %s was recorded as %+v", id, c.Model, rs)
		}
	}
}

// failingWrites is a store whose AppendAttempts fails while fail is set, as a write that does not reach the
// database.
type failingWrites struct {
	core.Store
	fail atomic.Bool
}

func (s *failingWrites) AppendAttempts(ctx context.Context, jobID string, moves []core.RowMove) ([]int64, error) {
	if s.fail.Load() {
		return nil, errors.New("the database went away")
	}
	return s.Store.AppendAttempts(ctx, jobID, moves)
}

// recObserver keeps each call end it is told.
type recObserver struct {
	core.CallObserver
	mu   sync.Mutex
	ends []core.CallEnd
}

func (o *recObserver) CallEnded(e core.CallEnd) {
	o.mu.Lock()
	o.ends = append(o.ends, e)
	o.mu.Unlock()
	if o.CallObserver != nil {
		o.CallObserver.CallEnded(e)
	}
}

// A write of an ingest page that fails keeps each row's admission for the read that follows: each row's Settle
// runs once, with its cost, and its observed ledger row still carries what preparing it gave. A money rule.
func TestIngestWriteErrorKeepsSettle(t *testing.T) {
	adm, st, obs := &recAdmitter{}, &failingWrites{}, &recObserver{}
	h := newSched(t, `{}`, func(p *api.Parts) {
		st.Store, p.Store, p.Admitter = p.Store, st, adm
		obs.CallObserver, p.Observer = p.Observer, obs
	})
	job := h.start(t, replySpec, chatRows("a", "b", "c")...)
	h.round(t)
	st.fail.Store(true)
	if c := h.pollAgain(t, job.ID); c.State != core.ChunkRunning || h.rowsIn(t, job.ID, core.RowRunning) != 3 {
		t.Fatalf("chunk after a failed write %+v", c)
	}
	ids := rowIDs(t, h, job.ID)
	for custom, id := range ids {
		if got := adm.settles(id); len(got) != 0 {
			t.Fatalf("row %s settled %v before its write", custom, got)
		}
	}
	st.fail.Store(false)
	if c := h.pollAgain(t, job.ID); c.State != core.ChunkEnded || h.rowsIn(t, job.ID, core.RowSucceeded) != 3 {
		t.Fatalf("chunk after the read again %+v", c)
	}
	for custom, id := range ids {
		if got := adm.settles(id); len(got) != 1 || !near(got[0], batchCost) {
			t.Errorf("row %s settled %v, want once with %v", custom, got, batchCost)
		}
	}
	obs.mu.Lock()
	defer obs.mu.Unlock()
	if len(obs.ends) != 3 {
		t.Fatalf("%d call ends, want 3", len(obs.ends))
	}
	for _, e := range obs.ends {
		if len(e.Rows) != 1 || e.Rows[0].ThinkingAsked != core.ThinkingLow || e.Rows[0].Variant == "" {
			t.Errorf("call end %+v", e.Rows)
		}
	}
}

// A submit the vendor answers with an HTTP status: each row's ledger row carries the status, and the vendor's
// text, which may quote the rows, only where the operation's text may be kept. A security rule.
func TestSubmitErrorVendorText(t *testing.T) {
	const marker = "MARKER-ROW-TEXT"
	h := newSched(t, `{}`)
	h.srv.MustCLI(t, "set", "operation", "support.reply", "--patch", `{"settings":{"capture":false}}`, "--reason", "r")
	h.mem.submitErr = &core.VendorError{Kind: core.ErrBadRequest, HTTPStatus: 400, Message: "invalid content: " + marker}
	job := h.start(t, replySpec, rowText("a", "", "", marker+" one"), rowText("b", "", "", marker+" two"))
	h.round(t)
	h.srv.Settle(t)
	ledger := h.ledger(t, job.ID)
	for custom, id := range rowIDs(t, h, job.ID) {
		rs := ledger[id]
		if len(rs) != 1 || rs[0].ErrorKind != core.ErrBadRequest || rs[0].HTTPStatus != 400 || rs[0].ErrorMessage == "" ||
			strings.Contains(rs[0].ErrorMessage, marker) {
			t.Errorf("ledger rows of %s: %+v", custom, rs)
		}
	}
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND state = 'failed' AND strpos(error_message, $2) = 0`,
		job.ID, marker); n != 2 {
		t.Fatalf("%d rows failed without the vendor's text, want 2", n)
	}
}

// A result's error is the vendor's answer even when the adapter gives it no HTTP status of its own (an Anthropic
// row error has none): its text, which may quote the row, is kept only where the operation's text may be. A
// security rule.
func TestResultErrorVendorText(t *testing.T) {
	const marker = "MARKER-ROW-TEXT"
	h := newSched(t, `{}`)
	h.srv.MustCLI(t, "set", "operation", "support.reply", "--patch", `{"settings":{"capture":false}}`, "--reason", "r")
	h.mem.setResults(func(b memBatch) ([]core.BatchResult, error) {
		out := make([]core.BatchResult, len(b.Items))
		for i, it := range b.Items {
			out[i] = core.BatchResult{CustomID: it.CustomID, Status: "errored",
				Err: &core.VendorError{Kind: core.ErrBadRequest, Message: "messages.0: " + marker}}
		}
		return out, nil
	})
	job := h.start(t, batchOnlySpec, chatRows("a", "b")...)
	h.round(t)
	h.pollAgain(t, job.ID)
	h.srv.Settle(t)
	ledger := h.ledger(t, job.ID)
	for custom, id := range rowIDs(t, h, job.ID) {
		rs := ledger[id]
		if len(rs) != 1 || rs[0].ErrorKind != core.ErrBadRequest || rs[0].HTTPStatus != 0 || rs[0].ErrorMessage == "" ||
			strings.Contains(rs[0].ErrorMessage, marker) {
			t.Errorf("ledger rows of %s: %+v", custom, rs)
		}
	}
	if n := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND state = 'failed' AND error_message <> '' AND strpos(error_message, $2) = 0`,
		job.ID, marker); n != 2 {
		t.Fatalf("%d rows failed without the vendor's text, want 2", n)
	}
}

// failOnceOutcome is the package's Outcome step whose first RowsFailed fails, as a write that does not reach the
// database.
type failOnceOutcome struct {
	batch.Outcome
	failed atomic.Bool
}

func (o *failOnceOutcome) RowsFailed(ctx context.Context, t *batch.Tick, job *core.BatchJob, failed []batch.RowFailure) error {
	if o.failed.CompareAndSwap(false, true) {
		return errors.New("the database went away")
	}
	return o.Outcome.RowsFailed(ctx, t, job, failed)
}

// A refused row whose Outcome step fails at the submit does not stop the others: they are sent. When the vendor
// batch ends, the refused row goes to the Outcome step without a second attempt, which it never sent.
func TestRefusedRowOutcomeFails(t *testing.T) {
	out := &failOnceOutcome{}
	batch.SetStep(t, func(s *batch.Steps, _ batch.Deps) { out.Outcome = s.Outcome; s.Outcome = out })
	adm := &recAdmitter{refuse: func(in core.AdmitInput) *core.Admission {
		if textOf(in.Request) == "text of b" {
			return &core.Admission{Refused: &core.VendorError{Kind: core.ErrBudget, Message: "budget b1 is spent"},
				Budget: &core.BudgetMark{Action: core.BudgetBlocked, Budget: "b1"}}
		}
		return nil
	}}
	h := newSched(t, `{}`, func(p *api.Parts) { p.Admitter = adm })
	job := h.start(t, batchOnlySpec, chatRows("a", "b", "c")...)
	h.round(t)
	c := h.onlyChunk(t, job.ID)
	if sent := h.mem.submitted(); c.State != core.ChunkRunning || len(sent) != 1 || len(sent[0].Items) != 2 {
		t.Fatalf("chunk %+v, vendor batches %+v", c, sent)
	}
	if state, _, _, attempts, _ := rowOf(t, h, job.ID, "b"); state != string(core.RowRunning) || attempts != 1 {
		t.Fatalf("row b after its Outcome step failed: %s, %d attempts", state, attempts)
	}
	h.pollAgain(t, job.ID)
	if state, kind, _, attempts, logged := rowOf(t, h, job.ID, "b"); state != string(core.RowFailed) || kind != string(core.ErrBudget) ||
		attempts != 1 || logged != 1 {
		t.Fatalf("row b: %s %s, %d attempts, %d logged", state, kind, attempts, logged)
	}
	h.srv.Settle(t)
	if rs := h.ledger(t, job.ID)[rowIDs(t, h, job.ID)["b"]]; len(rs) != 1 || rs[0].ErrorKind != core.ErrBudget {
		t.Fatalf("ledger rows of b: %+v", rs)
	}
	if j := h.getJob(t, job.ID); j.Counts.Succeeded != 2 || j.Counts.Failed != 1 || j.Counts.Running != 0 {
		t.Fatalf("job %+v", j)
	}
}

// endFails is a store whose MoveChunk to ended fails while fail is set.
type endFails struct {
	core.Store
	fail atomic.Bool
}

func (s *endFails) MoveChunk(ctx context.Context, chunkID string, from, to core.ChunkState, m core.ChunkMove) (*core.BatchChunk, error) {
	if to == core.ChunkEnded && s.fail.Load() {
		return nil, errors.New("the database went away")
	}
	return s.Store.MoveChunk(ctx, chunkID, from, to, m)
}

// The vendor's files are deleted only once the chunk is ended: in a canceling job, which waits for its vendor
// batches, a move to ended that fails leaves them for the read that follows, which ends the chunk, deletes them
// once and ends the job.
func TestIngestDeletesAfterEnd(t *testing.T) {
	st := &endFails{}
	h := newSched(t, `{}`, func(p *api.Parts) { st.Store, p.Store = p.Store, st })
	h.mem.setScript(memStatus{st: core.VendorBatchStatus{State: "running", Total: 2}})
	// The read in the round of the cancel finds the vendor still canceling.
	h.mem.afterCancel = []memStatus{{st: core.VendorBatchStatus{State: "canceling", Total: 2}},
		{st: core.VendorBatchStatus{State: "canceled", Total: 2, Done: 2}}}
	job := h.start(t, replySpec, chatRows("a", "b")...)
	h.round(t)
	h.cancelJob(t, job.ID)
	h.round(t)
	if c := h.onlyChunk(t, job.ID); c.State != core.ChunkCanceling {
		t.Fatalf("chunk after the cancel %+v", c)
	}
	st.fail.Store(true)
	if c := h.pollAgain(t, job.ID); c.State != core.ChunkCanceling {
		t.Fatalf("chunk after a failed move %+v", c)
	}
	if _, _, deletes := h.mem.counts(); deletes != 0 {
		t.Fatalf("the files were deleted %d times while the chunk is still in flight", deletes)
	}
	st.fail.Store(false)
	if c := h.pollAgain(t, job.ID); c.State != core.ChunkEnded {
		t.Fatalf("chunk after the read again %+v", c)
	}
	if _, _, deletes := h.mem.counts(); deletes != 1 {
		t.Fatalf("the files were deleted %d times, want 1", deletes)
	}
	// Deleted files are no longer listed, so retention sends the vendor no second delete for them.
	if c := h.onlyChunk(t, job.ID); len(c.VendorFiles) != 0 {
		t.Fatalf("the ended chunk still lists %v", c.VendorFiles)
	}
	if j := h.getJob(t, job.ID); j.State != core.JobCanceled || j.Counts.Succeeded != 2 {
		t.Fatalf("job %+v", j)
	}
}

// A vendor batch the vendor reports failed records one ledger row per row, with kind server_error and cost 0,
// and settles each row's admission with 0. A money rule.
func TestFailedVendorBatchRecordsRows(t *testing.T) {
	adm := &recAdmitter{}
	h := newSched(t, `{}`, func(p *api.Parts) { p.Admitter = adm })
	h.mem.setScript(memStatus{st: core.VendorBatchStatus{State: "failed", Total: 3, Message: "quota"}})
	job := h.start(t, batchOnlySpec, chatRows("a", "b", "c")...)
	h.round(t)
	if c := h.pollAgain(t, job.ID); c.State != core.ChunkFailed {
		t.Fatalf("chunk %+v", c)
	}
	h.srv.Settle(t)
	ledger := h.ledger(t, job.ID)
	for custom, id := range rowIDs(t, h, job.ID) {
		rs := ledger[id]
		if len(rs) != 1 || rs[0].Status != "error" || rs[0].ErrorKind != core.ErrServer || rs[0].CostUSD != 0 ||
			rs[0].Lane != core.LaneBatch || rs[0].Attempt != 1 {
			t.Errorf("ledger rows of %s: %+v", custom, rs)
		}
		if got := adm.settles(id); !slices.Equal(got, []float64{0}) {
			t.Errorf("row %s settled %v, want [0]", custom, got)
		}
	}
}

// A chunk planned on one model whose operation runs another by the time it is sent (a registry edit, with no
// variant on the chunk's model): its rows are not sent under the other model's settings; each fails with
// bad_request and its own message, with a ledger row under the chunk's model. A money rule.
func TestConfigChangedAfterPlan(t *testing.T) {
	h := newSched(t, `{}`)
	h.srv.MustCLI(t, "model", "add", "small-2", "--tier", "fake-a", "--price-input", "3", "--price-output", "6",
		"--thinking-levels", "low,medium,high")
	job := h.start(t, replySpec, chatRows("a", "b")...)
	planned, err := h.srv.Store.CreateChunk(context.Background(), core.BatchChunk{ID: core.NewID(), JobID: job.ID, Project: job.Project,
		Lane: core.LaneBatch, Model: "small-1", Vendor: "fake-a", VendorModel: "small-1"}, []int64{0, 1})
	if err != nil || planned == nil || planned.Rows != 2 {
		t.Fatalf("CreateChunk: %+v, %v", planned, err)
	}
	h.srv.MustCLI(t, "set", "operation", "support.reply", "--patch", `{"settings":{"model":"small-2"}}`, "--reason", "r")
	h.round(t)
	if sent := h.mem.submitted(); len(sent) != 0 {
		t.Fatalf("vendor batches %+v", sent)
	}
	if c := h.onlyChunk(t, job.ID); c.State != core.ChunkEnded {
		t.Fatalf("chunk %+v", c)
	}
	h.srv.Settle(t)
	ledger := h.ledger(t, job.ID)
	for _, custom := range []string{"a", "b"} {
		state, kind, msg, attempts, _ := rowOf(t, h, job.ID, custom)
		if state != string(core.RowFailed) || kind != string(core.ErrBadRequest) || msg != "the row's config changed after it was planned" ||
			attempts != 1 {
			t.Errorf("row %s: %s %s %q, %d attempts", custom, state, kind, msg, attempts)
		}
		if rs := ledger[rowIDs(t, h, job.ID)[custom]]; len(rs) != 1 || rs[0].Model != "small-1" || rs[0].ErrorKind != core.ErrBadRequest {
			t.Errorf("ledger rows of %s: %+v", custom, rs)
		}
	}
}
