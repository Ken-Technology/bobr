// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/batch"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// newWarmSched is a sched on the batch demo's registry (newDemoSched) with fake-b pointed at a fake vendor the
// test reads: fake-a is OpenAI-shaped with sync, flex and batch entries in tier 0, fake-b a second vendor with a
// sync entry in tier 1. edit, when set, changes the demo's text before it is applied.
func newWarmSched(t *testing.T, edit func(string) string) (*sched, *fakevendor.Vendor) {
	t.Helper()
	h := newDemoSched(t, edit)
	b := fakevendor.Start(t)
	h.srv.MustCLI(t, "set", "vendor", "fake-b", "--patch", `{"base_url":"`+b.URL+`"}`, "--reason", "r")
	return h, b
}

// prefixRow is one chat row of support.summarize with system prompt system, a cache hint on it when hinted, and
// its own user message.
func prefixRow(id, system string, hinted bool, message string) string {
	part := map[string]any{"type": "text", "text": system}
	if hinted {
		part["cache"] = map[string]any{}
	}
	b, _ := json.Marshal(map[string]any{"custom_id": id, "request": map[string]any{
		"system":   []any{part},
		"messages": []any{map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": message}}}},
	}})
	return string(b)
}

// prefixRows are n rows with system prompt system, custom ids prefix-0 on, each with its own ticket.
func prefixRows(prefix, system string, hinted bool, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = prefixRow(fmt.Sprintf("%s-%d", prefix, i), system, hinted, fmt.Sprintf("Summarize ticket %d: the %s screen is blank.", i, prefix))
	}
	return out
}

// interleave is a and b alternated, a first; the longer one's rest at the end.
func interleave(a, b []string) []string {
	var out []string
	for i := range max(len(a), len(b)) {
		if i < len(a) {
			out = append(out, a[i])
		}
		if i < len(b) {
			out = append(out, b[i])
		}
	}
	return out
}

const (
	chatPath   = "/v1/chat/completions"
	systemA    = "You summarize support tickets for a note-taking app in one sentence."
	systemB    = "You turn repair requests into one-line case notes for a dispatcher."
	systemC    = "You sort incoming messages into the queue they belong to."
	warmedKind = "warmed"
)

// maxTokens is the max_tokens of a chat request body.
func maxTokens(t *testing.T, body []byte) any {
	t.Helper()
	var b map[string]any
	if err := json.Unmarshal(body, &b); err != nil {
		t.Fatalf("chat body %s: %v", body, err)
	}
	return b["max_tokens"]
}

// warmedEvent is a warmed event's detail.
type warmedEvent struct {
	CallID    string `json:"call_id"`
	Vendor    string `json:"vendor"`
	Status    string `json:"status"`
	ErrorKind string `json:"error_kind"`
}

// warmed is the job's warmed events and their details.
func (h *sched) warmed(t *testing.T, jobID string) ([]core.BatchEvent, []warmedEvent) {
	t.Helper()
	var es []core.BatchEvent
	var ds []warmedEvent
	for _, e := range h.events(t, jobID) {
		if e.Kind != warmedKind {
			continue
		}
		var d warmedEvent
		if err := json.Unmarshal(e.Detail, &d); err != nil {
			t.Fatalf("warmed event detail %s: %v", e.Detail, err)
		}
		es, ds = append(es, e), append(ds, d)
	}
	return es, ds
}

// syncCalls are the job's ledger rows on lane sync, after the ledger writer flushed.
func (h *sched) syncCalls(t *testing.T, jobID string) []core.CallRow {
	t.Helper()
	h.srv.Settle(t)
	rows, _, err := h.srv.Store.ListCalls(context.Background(), h.srv.Project, core.CallFilter{JobID: jobID, Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	return slices.DeleteFunc(rows, func(r core.CallRow) bool { return r.Lane != core.LaneSync })
}

// checkWarmRows checks that the job's ledger has exactly n sync rows, each attempt 1 with status status, a call id
// that is no row's id, and that every row of the job has one attempt, on lane batch: no warm is in a row's
// attempt list. It answers the call ids.
func (h *sched) checkWarmRows(t *testing.T, jobID string, n int, status string) []string {
	t.Helper()
	calls := h.syncCalls(t, jobID)
	if len(calls) != n {
		t.Fatalf("%d sync ledger rows, want %d: %+v", len(calls), n, calls)
	}
	var ids []string
	for _, c := range calls {
		if c.Attempt != 1 || c.Status != status || c.JobID != jobID {
			t.Errorf("warm ledger row %+v, want attempt 1, status %s, the job's id", c, status)
		}
		if k := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND id = $2`, jobID, c.CallID); k != 0 {
			t.Errorf("the warm call id %s is a row's id", c.CallID)
		}
		ids = append(ids, c.CallID)
	}
	if k := sqlInt(t, h.srv, `SELECT count(*) FROM batch_rows WHERE job_id = $1 AND (attempts <> 1
		OR jsonb_array_length(attempt_log) <> 1 OR attempt_log->0->>'lane' IS DISTINCT FROM 'batch')`, jobID); k != 0 {
		t.Errorf("%d rows have another attempt than their one on lane batch", k)
	}
	return ids
}

// submitAt is the index in reqs of the first request of a vendor batch's submit (its file upload or its create);
// -1 when there is none.
func submitAt(reqs []fakevendor.Request) int {
	return slices.IndexFunc(reqs, func(r fakevendor.Request) bool {
		return r.Method == "POST" && (r.Path == "/v1/files" || r.Path == "/v1/batches")
	})
}

// warmChats are the chat requests in reqs and their indexes.
func warmChats(reqs []fakevendor.Request) (at []int, chats []fakevendor.Request) {
	for i, r := range reqs {
		if r.Method == "POST" && r.Path == chatPath {
			at, chats = append(at, i), append(chats, r)
		}
	}
	return at, chats
}

// Two hinted prefixes of 60 rows each in one vendor batch: fake-a gets exactly one max_tokens 1 chat call per
// prefix, both before the batch's submit; the job has a warmed event per prefix with its rows and the chunk id;
// the ledger has the two calls on lane sync under the job, in no row's attempts; fake-b gets nothing.
func TestWarmOneCallPerSharedPrefix(t *testing.T) {
	h, b := newWarmSched(t, nil)
	job := h.start(t, onBatch, interleave(prefixRows("a", systemA, true, 60), prefixRows("b", systemB, true, 60))...)
	h.runToEnd(t, job.ID)
	if j := h.getJob(t, job.ID); j.State != core.JobCompleted || j.Counts.Succeeded != 120 {
		t.Fatalf("job %+v", j)
	}
	c := h.onlyChunk(t, job.ID)
	if c.Vendor != "fake-a" || c.Lane != core.LaneBatch {
		t.Fatalf("chunk %+v, want fake-a@batch", c)
	}

	reqs := h.a.Requests()
	at, chats := warmChats(reqs)
	sub := submitAt(reqs)
	if len(chats) != 2 || sub < 0 || at[1] > sub {
		t.Fatalf("chat calls at %v, submit at %d; want two chat calls before the submit", at, sub)
	}
	for _, r := range chats {
		if n := maxTokens(t, r.Body); n != 1.0 {
			t.Errorf("warm max_tokens %v, want 1", n)
		}
	}
	systems := map[string]bool{}
	for _, r := range chats {
		for _, s := range []string{systemA, systemB} {
			if bytes.Contains(r.Body, []byte(s)) {
				systems[s] = true
			}
		}
	}
	if len(systems) != 2 {
		t.Errorf("the two warms do not carry the two system prompts: %v", systems)
	}

	es, ds := h.warmed(t, job.ID)
	if len(es) != 2 {
		t.Fatalf("%d warmed events, want 2", len(es))
	}
	ids := h.checkWarmRows(t, job.ID, 2, "ok")
	for i, e := range es {
		if e.Rows != 60 || e.ChunkID != c.ID || ds[i].Status != "ok" || ds[i].ErrorKind != "" || ds[i].Vendor != "fake-a" ||
			!slices.Contains(ids, ds[i].CallID) {
			t.Errorf("warmed event %+v %+v, want 60 rows, chunk %s, ok on fake-a, a warm call id of %v", e, ds[i], c.ID, ids)
		}
	}
	if got := b.Requests(); len(got) != 0 {
		t.Errorf("fake-b received %d requests, want none", len(got))
	}
	// The warms are not in the job's totals, which count the rows' attempts.
	if j := h.shown(t, job.ID); len(j.ByLane) != 1 || j.ByLane[core.LaneBatch].Attempts != 120 {
		t.Errorf("by lane %+v, want only the batch lane's 120 attempts", j.ByLane)
	}
}

// A hinted prefix of 49 rows and an unhinted one of 100 get no warm: no chat call, no warmed event, and the vendor
// batch is submitted.
func TestWarmSkipsSmallAndUnhintedPrefixes(t *testing.T) {
	h, _ := newWarmSched(t, nil)
	job := h.start(t, onBatch, interleave(prefixRows("a", systemA, true, 49), prefixRows("c", systemC, false, 100))...)
	h.round(t)
	if recs := h.a.Batches(); len(recs) != 1 || len(recs[0].CustomIDs) != 149 {
		t.Fatalf("vendor batches %+v, want one of 149 rows", recs)
	}
	if _, chats := warmChats(h.a.Requests()); len(chats) != 0 {
		t.Fatalf("%d chat calls, want none", len(chats))
	}
	if es, _ := h.warmed(t, job.ID); len(es) != 0 {
		t.Fatalf("warmed events %+v, want none", es)
	}
}

// A warm that fails changes nothing: the batch is submitted and the job completes; the warmed event says it failed
// and why, its ledger row is an error, and fake-b, excluded, gets no chat call.
func TestWarmFailureStillSubmits(t *testing.T) {
	h, b := newWarmSched(t, nil)
	h.a.Script(fakevendor.Reply{Status: 500, Path: chatPath})
	job := h.start(t, onBatch, prefixRows("a", systemA, true, 60)...)
	h.runToEnd(t, job.ID)
	if j := h.getJob(t, job.ID); j.State != core.JobCompleted || j.Counts.Succeeded != 60 {
		t.Fatalf("job %+v", j)
	}
	if recs := h.a.Batches(); len(recs) != 1 {
		t.Fatalf("%d vendor batches, want 1", len(recs))
	}
	es, ds := h.warmed(t, job.ID)
	if len(es) != 1 || ds[0].Status != "error" || ds[0].ErrorKind != string(core.ErrServer) || es[0].Rows != 60 {
		t.Fatalf("warmed events %+v %+v, want one with status error and kind server_error", es, ds)
	}
	ids := h.checkWarmRows(t, job.ID, 1, "error")
	if ds[0].CallID != ids[0] {
		t.Errorf("the event's call id %s, the ledger's %s", ds[0].CallID, ids[0])
	}
	if got := b.Requests(); len(got) != 0 {
		t.Errorf("fake-b received %d requests, want none: it is excluded", len(got))
	}
}

// An operation that asks for thinking high: the warm asks for none (max_tokens 1 and thinking off), while the
// batch lines keep the operation's thinking.
func TestWarmSendsNoThinking(t *testing.T) {
	h, _ := newWarmSched(t, func(demo string) string {
		model := "kind: model\nname: small-1\nspec:\n  types: [chat]\n"
		op := "    model: small-1\n    max_tokens: 256\n"
		if !strings.Contains(demo, model) || !strings.Contains(demo, op) {
			t.Fatalf("the demo has no small-1 model or support.summarize settings:\n%s", demo)
		}
		demo = strings.Replace(demo, model, model+"  capabilities:\n    thinking_levels: [none, low, medium, high]\n", 1)
		return strings.Replace(demo, op, op+"    thinking: high\n", 1)
	})
	h.start(t, onBatch, prefixRows("a", systemA, true, 50)...)
	h.round(t)
	_, chats := warmChats(h.a.Requests())
	if len(chats) != 1 {
		t.Fatalf("%d chat calls, want 1", len(chats))
	}
	var warm map[string]any
	if err := json.Unmarshal(chats[0].Body, &warm); err != nil {
		t.Fatal(err)
	}
	if n := maxTokens(t, chats[0].Body); n != 1.0 {
		t.Errorf("warm max_tokens %v, want 1", n)
	}
	if effort, ok := warm["reasoning_effort"]; ok && effort != "none" {
		t.Errorf("warm reasoning_effort %v, want none or no field", effort)
	}
	recs := h.a.Batches()
	if len(recs) != 1 || len(recs[0].Bodies) != 50 {
		t.Fatalf("vendor batches %+v", recs)
	}
	for _, body := range recs[0].Bodies {
		if !bytes.Contains(body, []byte(`"reasoning_effort":"high"`)) {
			t.Fatalf("batch line %s does not keep thinking high", body)
		}
	}
}

// A warm still running when the warms' time is up is cancelled: the submit goes on within a second of the warm's
// start, and the warmed event and the warm's ledger row are still written.
func TestWarmTimeBound(t *testing.T) {
	batch.SetWarmWait(t, 200*time.Millisecond)
	h, _ := newWarmSched(t, nil)
	h.a.Script(fakevendor.Reply{Delay: 2 * time.Second, Path: chatPath})
	job := h.start(t, onBatch, prefixRows("a", systemA, true, 50)...)
	h.round(t)
	reqs := h.a.Requests()
	at, _ := warmChats(reqs)
	sub := submitAt(reqs)
	if len(at) != 1 || sub < 0 || sub < at[0] {
		t.Fatalf("chat calls at %v, submit at %d", at, sub)
	}
	if d := reqs[sub].ReceivedAt.Sub(reqs[at[0]].ReceivedAt); d > time.Second {
		t.Fatalf("the submit came %v after the warm started, want at most a second", d)
	}
	es, ds := h.warmed(t, job.ID)
	if len(es) != 1 || ds[0].Status != "error" {
		t.Fatalf("warmed events %+v %+v, want one that failed", es, ds)
	}
	if calls := h.syncCalls(t, job.ID); len(calls) != 1 || calls[0].Status != "error" || calls[0].CallID != ds[0].CallID {
		t.Fatalf("sync ledger rows %+v, want the cancelled warm's", calls)
	}
}

// prefixFile is examples/batch/rows-prefix-200.jsonl, its lines.
func prefixFile(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile("../../examples/batch/rows-prefix-200.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
}

// seqOf is the sequence number in a bobr custom id: "r" + base 36 + "-" + attempt.
func seqOf(t *testing.T, id string) int64 {
	t.Helper()
	s, _, ok := strings.Cut(strings.TrimPrefix(id, "r"), "-")
	n, err := strconv.ParseInt(s, 36, 64)
	if !ok || err != nil {
		t.Fatalf("custom id %q", id)
	}
	return n
}

// Acceptance step 17: a job of 200 rows on the batch lane, two long hinted system prompts interleaved, runs as one
// vendor batch in which all rows of one prompt come before all rows of the other; fake-a gets two warm chat calls
// before the batch's submit; the job has two warmed events; the ledger has two sync rows with the job id and call
// ids that are no row's; the job completes with 200 rows succeeded.
func TestPrefixJobOrdersAndWarms(t *testing.T) {
	h, b := newWarmSched(t, nil)
	job := h.start(t, onBatch, prefixFile(t)...)
	h.runToEnd(t, job.ID)
	if j := h.getJob(t, job.ID); j.State != core.JobCompleted || j.Counts.Succeeded != 200 {
		t.Fatalf("job %+v", j)
	}
	recs := h.a.Batches()
	if len(recs) != 1 || len(recs[0].CustomIDs) != 200 {
		t.Fatalf("vendor batches %+v, want one of 200 rows", recs)
	}
	// Even sequence numbers carry one prompt and odd ones the other: one parity fills the first 100 places.
	ids := recs[0].CustomIDs
	first := seqOf(t, ids[0]) % 2
	for i, id := range ids {
		if inFirst := seqOf(t, id)%2 == first; inFirst != (i < 100) {
			t.Fatalf("custom ids %v: place %d holds a row of the other prompt", ids, i)
		}
	}

	reqs := h.a.Requests()
	at, chats := warmChats(reqs)
	sub := submitAt(reqs)
	if len(chats) != 2 || sub < 0 || at[1] > sub {
		t.Fatalf("chat calls at %v, submit at %d; want two warm calls before the submit", at, sub)
	}
	es, ds := h.warmed(t, job.ID)
	if len(es) != 2 {
		t.Fatalf("%d warmed events, want 2", len(es))
	}
	calls := h.checkWarmRows(t, job.ID, 2, "ok")
	for i, e := range es {
		if e.Rows != 100 || ds[i].Status != "ok" || !slices.Contains(calls, ds[i].CallID) {
			t.Errorf("warmed event %+v %+v", e, ds[i])
		}
	}
	if got := b.Requests(); len(got) != 0 {
		t.Errorf("fake-b received %d requests, want none", len(got))
	}
}

// examples/batch/rows-prefix-200.jsonl: 200 lines, each a row as bobr batch submit reads it, alternating between
// exactly two system prompts of over 4,000 characters, each with a cache hint, and every custom_id distinct.
func TestPrefixExampleFile(t *testing.T) {
	lines := prefixFile(t)
	if len(lines) != 200 {
		t.Fatalf("%d lines, want 200", len(lines))
	}
	seen := map[string]bool{}
	var prompts []string
	for i, line := range lines {
		// As bobr batch submit reads a native line: one core.BatchRowIn, no unknown field, with a custom_id and a request.
		dec := json.NewDecoder(bufio.NewReader(strings.NewReader(line)))
		dec.DisallowUnknownFields()
		var r core.BatchRowIn
		if err := dec.Decode(&r); err != nil {
			t.Fatalf("line %d: %v", i+1, err)
		}
		if _, err := dec.Token(); err != io.EOF {
			t.Fatalf("line %d: data after the row", i+1)
		}
		if r.CustomID == "" || r.Request == nil || r.Embed != nil || seen[r.CustomID] {
			t.Fatalf("line %d: custom_id %q, request %v, embed %v, seen before %v", i+1, r.CustomID, r.Request != nil,
				r.Embed != nil, seen[r.CustomID])
		}
		seen[r.CustomID] = true
		if len(r.Request.System) != 1 || r.Request.System[0].Cache == nil || len(r.Request.System[0].Text) <= 4000 {
			t.Fatalf("line %d: the system prompt is not one hinted part of over 4,000 characters", i+1)
		}
		prompt := r.Request.System[0].Text
		if !slices.Contains(prompts, prompt) {
			prompts = append(prompts, prompt)
		}
		if len(prompts) > 2 || prompt != prompts[i%2] {
			t.Fatalf("line %d: the lines do not alternate between two system prompts", i+1)
		}
	}
	if len(prompts) != 2 {
		t.Fatalf("%d system prompts, want 2", len(prompts))
	}
}
