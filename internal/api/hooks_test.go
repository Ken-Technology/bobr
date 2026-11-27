// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/simple"
)

// hookRec records what the fake call hooks were asked, in one shared log, in the order they were called.
type hookRec struct {
	mu        sync.Mutex
	log       []string
	lookup    core.CacheLookup                     // what the fake cache answers
	control   core.CacheControl                    // the cache control the fake cache saw
	fillErr   error                                // what the fake filler answers
	thinking  core.ThinkingLevel                   // the thinking level the fake filler writes into a chat request; "" for none
	admission func(core.AdmitInput) core.Admission // the fake admitter's answer; nil admits with a recording Settle
	settled   []float64                            // the costs the fake admitter was settled with
	ends      []core.CallEnd                       // what the fake observer heard
}

func (r *hookRec) add(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.log = append(r.log, name)
}

func (r *hookRec) got() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.log)
}

func (r *hookRec) count(name string) int {
	n := 0
	for _, s := range r.got() {
		if s == name {
			n++
		}
	}
	return n
}

func (r *hookRec) reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.log, r.settled, r.ends = nil, nil, nil
}

// settle is a Settle that records the cost it was called with.
func (r *hookRec) settle(usd float64) {
	r.add("settle")
	r.mu.Lock()
	defer r.mu.Unlock()
	r.settled = append(r.settled, usd)
}

func (r *hookRec) settledWith() []float64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.settled)
}

func (r *hookRec) callEnds() []core.CallEnd {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.ends)
}

// wire puts the fakes in p: a recording resolver wrapper and the five hooks.
func (r *hookRec) wire(p *api.Parts) {
	p.Resolver = recResolver{p.Resolver, r}
	p.Prompts, p.Cache, p.Planner, p.Admitter, p.Observer = recFiller{r}, recCache{r}, recPlanner{r}, recAdmitter{r}, recObserver{r}
}

type recResolver struct {
	core.Resolver
	r *hookRec
}

func (x recResolver) Resolve(ctx context.Context, snap *core.Snapshot, in core.ResolveInput) (*core.Resolved, error) {
	x.r.add("resolve")
	return x.Resolver.Resolve(ctx, snap, in)
}

// recFiller turns X-Bobr-Prompt "name@N" into PromptUse{name, N}.
type recFiller struct{ r *hookRec }

func (x recFiller) Fill(_ context.Context, _ *core.Resolved, req *core.Request, reported string) (core.PromptUse, error) {
	x.r.add("fill")
	if x.r.fillErr != nil {
		return core.PromptUse{}, x.r.fillErr
	}
	if req != nil && x.r.thinking != core.ThinkingUnset {
		req.Thinking = x.r.thinking
	}
	name, v, ok := strings.Cut(reported, "@")
	if !ok {
		return core.PromptUse{}, nil
	}
	n, _ := strconv.ParseInt(v, 10, 64)
	return core.PromptUse{Name: name, Version: n}, nil
}

type recCache struct{ r *hookRec }

func (x recCache) Lookup(_ context.Context, q core.CacheQuery) core.CacheLookup {
	x.r.add("lookup")
	x.r.mu.Lock()
	defer x.r.mu.Unlock()
	x.r.control = q.Control
	return x.r.lookup
}

func (x recCache) Fill(core.CacheQuery, core.CacheLookup, *core.Response, core.CallRow) {
	x.r.add("cache-fill")
}

type recPlanner struct{ r *hookRec }

func (x recPlanner) Plan(context.Context, core.PlanInput, *core.Request, *core.RouteHints) (int64, func(core.Attempt)) {
	x.r.add("plan")
	return 7, func(core.Attempt) { x.r.add("plan-done") }
}

type recAdmitter struct{ r *hookRec }

func (x recAdmitter) Admit(_ context.Context, in core.AdmitInput) core.Admission {
	x.r.add("admit")
	if x.r.admission != nil {
		return x.r.admission(in)
	}
	return core.Admission{Settle: x.r.settle}
}

type recObserver struct{ r *hookRec }

func (x recObserver) CallEnded(e core.CallEnd) {
	x.r.add("observe")
	x.r.mu.Lock()
	defer x.r.mu.Unlock()
	x.r.ends = append(x.r.ends, e)
}

func TestHooksRunInOrder(t *testing.T) {
	rec := &hookRec{lookup: core.CacheLookup{Status: core.CacheMiss, Key: "k"}}
	srv, _, _ := twoVendors(t, rec.wire)
	resp, body := chat(t, srv, sayHi)
	if resp.StatusCode != 200 || resp.Header.Get(core.HeaderCache) != "miss" {
		t.Fatalf("%d %v %s", resp.StatusCode, resp.Header, body)
	}
	want := []string{"resolve", "fill", "lookup", "plan", "admit", "settle", "plan-done", "cache-fill", "observe"}
	if got := rec.got(); !slices.Equal(got, want) {
		t.Fatalf("hooks ran %v, want %v", got, want)
	}
	row := oneRow(t, srv, resp)
	if len(rec.settled) != 1 || rec.settled[0] <= 0 || rec.settled[0] != row.CostUSD {
		t.Fatalf("settled %v, row cost %v", rec.settled, row.CostUSD)
	}
	if row.CacheStatus != core.CacheMiss || row.CachePlanID != 7 {
		t.Fatalf("row = %+v", row)
	}
	if ends := rec.callEnds(); len(ends) != 1 || ends[0].CallID != row.CallID || len(ends[0].Rows) != 1 ||
		ends[0].Resolved == nil || ends[0].StartedAt.IsZero() || ends[0].EndedAt.Before(ends[0].StartedAt) {
		t.Fatalf("observer heard %+v", ends)
	}
}

func TestAdmitOncePerAttempt(t *testing.T) {
	rec := &hookRec{lookup: core.CacheLookup{Status: core.CacheMiss}}
	srv, a, c := twoVendors(t, rec.wire)
	a.Script(fakevendor.Reply{Status: 429})
	resp, body := chat(t, srv, sayHi, core.HeaderOperation, "support.two")
	if resp.StatusCode != 200 || resp.Header.Get(core.HeaderVendor) != "fake-c" || len(a.Requests()) != 1 || len(c.Requests()) != 1 {
		t.Fatalf("%d %v %s", resp.StatusCode, resp.Header, body)
	}
	for name, want := range map[string]int{"resolve": 1, "fill": 1, "lookup": 1, "plan": 1, "admit": 2, "settle": 2,
		"plan-done": 1, "cache-fill": 1, "observe": 1} {
		if n := rec.count(name); n != want {
			t.Errorf("%s ran %d times, want %d: %v", name, n, want, rec.got())
		}
	}
	if ends := rec.callEnds(); len(ends) != 1 || len(ends[0].Rows) != 2 || ends[0].Rows[0].Attempt != 1 || ends[0].Rows[1].Attempt != 2 {
		t.Fatalf("observer heard %+v", ends)
	}
}

// ageSince reports whether a cache age header is base seconds plus the time that has passed since start.
// The setup between start and the call takes seconds on a loaded machine, so the age is a range, not a value.
func ageSince(age string, base int, start time.Time) bool {
	n, err := strconv.Atoi(age)
	return err == nil && n >= base && n <= base+int(time.Since(start).Seconds())+1
}

func TestCacheHitServesNoVendor(t *testing.T) {
	stored := &core.Response{ID: "chatcmpl-old", VendorModel: "a-small", FinishReason: "stop",
		Content: []core.ContentPart{{Type: core.PartText, Text: "The stored answer."}}, Usage: core.Usage{InputTokens: 12, OutputTokens: 5}}
	start := time.Now()
	rec := &hookRec{lookup: core.CacheLookup{Status: core.CacheHit, Response: stored, StoredAt: start.Add(-90 * time.Second),
		SourceCallID: "S", SavedUSD: 0.002}}
	srv, a, c := twoVendors(t, rec.wire)
	resp, body := chat(t, srv, sayHi)
	if resp.StatusCode != 200 || !strings.Contains(string(body), "The stored answer.") {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	if age := resp.Header.Get(core.HeaderCacheAge); resp.Header.Get(core.HeaderCache) != "hit" || !ageSince(age, 90, start) ||
		resp.Header.Get(core.HeaderCost) != "0" || resp.Header.Get(core.HeaderVendor) != "" || resp.Header.Get(core.HeaderModel) != "small-1" {
		t.Fatalf("headers = %v", resp.Header)
	}
	if id := resp.Header.Get(core.HeaderCallID); at(decode(t, body), "id") != "chatcmpl-"+id {
		t.Fatalf("the answer's id is not the call's: %s", body)
	}
	if len(a.Requests())+len(c.Requests()) != 0 {
		t.Fatalf("a vendor got a request")
	}
	row := oneRow(t, srv, resp)
	if row.Status != "ok" || row.CacheStatus != core.CacheHit || row.Vendor != "" || row.CostUSD != 0 || row.CostSource != core.CostNone ||
		row.CacheHitOf != "S" || row.SavedUSD != 0.002 || row.Usage.InputTokens != 0 || row.FinishReason != "stop" {
		t.Fatalf("row = %+v", row)
	}
	if got, want := rec.got(), []string{"resolve", "fill", "lookup", "observe"}; !slices.Equal(got, want) {
		t.Fatalf("hooks ran %v, want %v", got, want)
	}
	if ends := rec.callEnds(); len(ends) != 1 || len(ends[0].Rows) != 1 {
		t.Fatalf("observer heard %+v", ends)
	}
}

func TestCacheHitOnEmbeddingsIsBypassed(t *testing.T) {
	stored := &core.Response{FinishReason: "stop", Content: []core.ContentPart{{Type: core.PartText, Text: "x"}}}
	rec := &hookRec{lookup: core.CacheLookup{Status: core.CacheHit, Response: stored, StoredAt: time.Now(), SourceCallID: "S"}}
	srv, fv := slice(t, rec.wire)
	srv.MustCLI(t, "model", "add", "embed-1", "--tier", "fake-a", "--type", "embedding", "--price-input", "0.1")
	srv.MustCLI(t, "op", "add", "docs.embed", "--group", "support", "--type", "embedding", "--model", "embed-1")
	resp, body := srv.Do(t, "POST", "/v1/embeddings", `{"model":"embed-1","input":"hi"}`, core.HeaderOperation, "docs.embed")
	if resp.StatusCode != 200 || len(fv.Requests()) != 1 {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	if resp.Header.Get(core.HeaderCache) != "bypass" || resp.Header.Get(core.HeaderCacheReason) != "not_servable" ||
		resp.Header.Get(core.HeaderCacheAge) != "" || resp.Header.Get(core.HeaderVendor) != "fake-a" {
		t.Fatalf("headers = %v", resp.Header)
	}
	if row := oneRow(t, srv, resp); row.CacheStatus != core.CacheBypass || row.CacheReason != "not_servable" || row.CacheHitOf != "" || row.Vendor != "fake-a" {
		t.Fatalf("row = %+v", row)
	}
	// A bypass is not filled.
	if rec.count("cache-fill") != 0 || rec.count("admit") != 1 {
		t.Fatalf("hooks ran %v", rec.got())
	}
}

func TestAdmitterRefusalAnswersBudget(t *testing.T) {
	rec := &hookRec{admission: func(core.AdmitInput) core.Admission {
		return core.Admission{
			Refused: &core.VendorError{Kind: core.ErrBudget, Message: "budget b1 is spent", RetryAfter: 30 * time.Second},
			Budget:  &core.BudgetMark{Action: core.BudgetBlocked, Budget: "b1"},
		}
	}}
	srv, fv := slice(t, rec.wire)
	checkRows := func(resp *http.Response) {
		t.Helper()
		rows := rowsOf(t, srv, resp)
		if len(rows) != 2 { // small-1 routes fake-a, then fake-b: both refused
			t.Fatalf("rows = %+v", rows)
		}
		for _, row := range rows {
			if row.Status != "error" || row.ErrorKind != core.ErrBudget || row.BudgetAction != core.BudgetBlocked || row.BudgetName != "b1" ||
				row.HTTPStatus != 0 || row.CostUSD != 0 {
				t.Fatalf("row = %+v", row)
			}
		}
		if resp.Header.Get("Retry-After") != "30" || resp.Header.Get(core.HeaderShouldRetry) != "false" ||
			!strings.Contains(resp.Header.Get(core.HeaderBudget), "action=blocked") || !strings.Contains(resp.Header.Get(core.HeaderBudget), `name="b1"`) {
			t.Fatalf("headers = %v", resp.Header)
		}
	}

	resp, body := chat(t, srv, sayHi)
	v := decode(t, body)
	if resp.StatusCode != 429 || at(v, "error", "code") != "budget_exceeded" || at(v, "error", "type") != "insufficient_quota" {
		t.Fatalf("chat: %d %s", resp.StatusCode, body)
	}
	checkRows(resp)

	resp, body = srv.Do(t, "POST", "/v1/messages", `{"model":"small-1","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`,
		core.HeaderOperation, "support.reply")
	v = decode(t, body)
	if resp.StatusCode != 429 || v["type"] != "error" || at(v, "error", "type") != "rate_limit_error" {
		t.Fatalf("messages: %d %s", resp.StatusCode, body)
	}
	checkRows(resp)

	resp, body = srv.Do(t, "POST", "/v1/calls", nativeBody("support.reply", "", ""))
	nativeFailed(t, resp, body, 429, "budget_exceeded", core.ErrBudget)
	checkRows(resp)

	if n := len(fv.Requests()); n != 0 {
		t.Fatalf("the vendor got %d requests", n)
	}
	if n := rec.count("observe"); n != 3 {
		t.Fatalf("observe ran %d times for 3 calls", n)
	}
}

func TestPromptFillErrorRefuses(t *testing.T) {
	rec := &hookRec{fillErr: core.Errorf(core.ErrInvalid, "prompt p has no version 9")}
	srv, fv := slice(t, rec.wire)
	resp, body := chat(t, srv, sayHi, core.HeaderPrompt, "p@9")
	wantOpenAIError(t, resp, body, 400, "invalid", "prompt p has no version 9")
	if row := oneRow(t, srv, resp); row.Status != "refused" || row.ErrorKind != core.ErrBadRequest || row.Operation != "support.reply" {
		t.Fatalf("row = %+v", row)
	}
	if len(fv.Requests()) != 0 {
		t.Fatal("the vendor got a request")
	}
	if got, want := rec.got(), []string{"resolve", "fill", "observe"}; !slices.Equal(got, want) {
		t.Fatalf("hooks ran %v, want %v", got, want)
	}
}

// With no prompt store, an operation that binds a prompt is refused, not sent without it. The write of a binding
// is refused too, so the binding here is one stored before that check. The server wires the prompt filler, so
// the test puts the no-op back.
func TestBoundPromptWithoutAStoreRefuses(t *testing.T) {
	ctx := context.Background()
	srv, fv := slice(t, func(p *api.Parts) { p.Prompts = simple.Prompts{} })
	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/operation/support.prompted",
		`{"spec":{"group":"support","type":"chat","settings":{"model":"small-1","prompt":{"name":"p1"}}}}`, core.HeaderReason, "test")
	wantError(t, resp, body, http.StatusBadRequest, "invalid",
		"this change names objects that do not exist: operation support.prompted binds prompt p1, which does not exist")
	put(t, srv, "operation", "support.prompted", `{"group":"support","type":"chat","settings":{"model":"small-1"}}`)
	if _, err := srv.Store.Pool().Exec(ctx, `UPDATE registry_objects SET spec = jsonb_set(spec, '{settings,prompt}', '{"name":"p1"}')
		WHERE project = 'demo' AND kind = 'operation' AND name = 'support.prompted'`); err != nil {
		t.Fatal(err)
	}
	if err := srv.Parts.Registry.Refresh(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	resp, body = chat(t, srv, sayHi, core.HeaderOperation, "support.prompted")
	wantOpenAIError(t, resp, body, 400, "invalid", "operation support.prompted binds prompt p1, and this server has no prompt store")
	if row := oneRow(t, srv, resp); row.Status != "refused" || len(fv.Requests()) != 0 {
		t.Fatalf("row = %+v", row)
	}
}

func TestRefusedBeforeResolveIsObserved(t *testing.T) {
	rec := &hookRec{}
	srv, fv := slice(t, rec.wire)
	resp, body := chat(t, srv, sayHi, core.HeaderRun, strings.Repeat("r", 257))
	wantOpenAIError(t, resp, body, 400, "invalid", "X-Bobr-Run must be at most 256 bytes of valid UTF-8, with no control characters")
	if row := oneRow(t, srv, resp); row.Status != "refused" || row.Run != "" {
		t.Fatalf("row = %+v", row)
	}
	if len(fv.Requests()) != 0 {
		t.Fatal("the vendor got a request")
	}
	if got := rec.got(); !slices.Equal(got, []string{"observe"}) {
		t.Fatalf("hooks ran %v", got)
	}
	if ends := rec.callEnds(); len(ends) != 1 || ends[0].Resolved != nil || len(ends[0].Rows) != 1 {
		t.Fatalf("observer heard %+v", ends)
	}

	// A refusal before the pipeline (a body bobr does not take) is observed too, with its trace id.
	rec.reset()
	resp, _ = chat(t, srv, `[1]`)
	if resp.StatusCode != 400 || resp.Header.Get(core.HeaderTraceID) != strings.ReplaceAll(resp.Header.Get(core.HeaderCallID), "-", "") {
		t.Fatalf("%d %v", resp.StatusCode, resp.Header)
	}
	if ends := rec.callEnds(); len(ends) != 1 || len(ends[0].Rows) != 1 || ends[0].CallID != resp.Header.Get(core.HeaderCallID) {
		t.Fatalf("observer heard %+v", ends)
	}
}

func TestCallHeadersAndRowFields(t *testing.T) {
	const (
		trace  = "4bf92f3577b34da6a3ce929d0e0e4736"
		parent = "00f067aa0ba902b7"
	)
	rec := &hookRec{}
	srv, _ := slice(t, rec.wire)
	resp, body := chat(t, srv, sayHi, core.HeaderTraceParent, "00-"+trace+"-"+parent+"-01", core.HeaderRun, "r1",
		core.HeaderSession, "s1", core.HeaderPrompt, "p@3", core.HeaderCacheControl, "no-store, max-age=60, foo")
	if resp.StatusCode != 200 {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	if _, err := strconv.ParseInt(resp.Header.Get(core.HeaderOverheadMS), 10, 64); err != nil || resp.Header.Get(core.HeaderTraceID) != trace ||
		resp.Header.Get(core.HeaderCache) != "off" || resp.Header.Get(core.HeaderCacheReason) != "" || resp.Header.Get(core.HeaderBudget) != "" {
		t.Fatalf("headers = %v", resp.Header)
	}
	row := oneRow(t, srv, resp)
	if row.TraceID != trace || row.ParentSpanID != parent || row.Run != "r1" || row.SessionID != "s1" || row.Caller != "admin" ||
		row.Lane != core.LaneSync || row.Payer != core.PayerOperator || row.Source != core.SourceGateway ||
		row.PromptName != "p" || row.PromptVersion != 3 || row.CacheStatus != core.CacheOff {
		t.Fatalf("row = %+v", row)
	}
	rec.mu.Lock()
	control := rec.control
	rec.mu.Unlock()
	if control != (core.CacheControl{NoStore: true, HasMaxAge: true, MaxAge: 60 * time.Second}) {
		t.Fatalf("the cache saw %+v", control)
	}
	if ends := rec.callEnds(); len(ends) != 1 || ends[0].Trace.TraceID != trace || ends[0].Trace.ParentID != parent || !ends[0].Trace.Sampled {
		t.Fatalf("observer heard %+v", ends)
	}

	// Without a traceparent, or with a malformed one, the trace id is the call id without dashes.
	for _, tp := range []string{"", "00-" + strings.ToUpper(trace) + "-" + parent + "-01"} {
		resp, body = chat(t, srv, sayHi, core.HeaderTraceParent, tp)
		id := strings.ReplaceAll(resp.Header.Get(core.HeaderCallID), "-", "")
		if resp.StatusCode != 200 || len(id) != 32 || resp.Header.Get(core.HeaderTraceID) != id {
			t.Fatalf("traceparent %q: %d %v %s", tp, resp.StatusCode, resp.Header, body)
		}
		if row := oneRow(t, srv, resp); row.TraceID != id || row.ParentSpanID != "" || row.SessionID != "" || row.Run != "" {
			t.Fatalf("traceparent %q: row = %+v", tp, row)
		}
	}
}

// callHintsRouter records the route hints the pipeline hands the router.
type callHintsRouter struct {
	core.Router
	mu   *sync.Mutex
	seen *[]core.RouteHints
}

func (r callHintsRouter) Do(ctx context.Context, snap *core.Snapshot, res *core.Resolved, h core.RouteHints, send core.Send, on func(core.Attempt)) error {
	r.mu.Lock()
	*r.seen = append(*r.seen, h)
	r.mu.Unlock()
	return r.Router.Do(ctx, snap, res, h, send, on)
}

func TestRouteHintsCarryTheCall(t *testing.T) {
	var mu sync.Mutex
	var seen []core.RouteHints
	srv, _ := slice(t, func(p *api.Parts) { p.Router = callHintsRouter{Router: p.Router, mu: &mu, seen: &seen} })
	const system, user = "You answer in one line.", "What is the capital of a made-up country?"
	resp, body := chat(t, srv, `{"model":"small-1","messages":[{"role":"system","content":"`+system+`"},{"role":"user","content":"`+user+`"}]}`,
		core.HeaderTenant, "t1", core.HeaderEntity, "e1", core.HeaderUnit, "u1")
	if resp.StatusCode != 200 {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 1 {
		t.Fatalf("the router ran %d times", len(seen))
	}
	h := seen[0]
	if h.CallID != resp.Header.Get(core.HeaderCallID) || h.Tenant != "t1" || h.Entity != "e1" || h.UnitKey != "u1" || h.MaxTokens != 512 ||
		h.InputTokens != (len(system)+len(user))/4 {
		t.Fatalf("hints = %+v, want %d input tokens", h, (len(system)+len(user))/4)
	}
}

func TestInProcessCallFields(t *testing.T) {
	srv, _ := slice(t)
	// batch: a call on lane flex runs on the model's flex entry (the lane resolver), so small-1 gets one.
	srv.MustCLI(t, "set", "model", "small-1", "--patch", `{"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"},`+
		`{"vendor":"fake-a","vendor_model":"small-1","lane":"flex","service_tier":"flex"}]},{"vendors":[{"vendor":"fake-b","vendor_model":"small-1"}]}]}`,
		"--reason", "r")
	a := api.New(srv.Parts)
	id := core.NewID()
	in := api.CallInput{Principal: core.Principal{Project: "demo", Name: "eval-runner", Kind: "key", Role: core.RoleAdmin},
		Operation: "support.reply", Request: &core.Request{Messages: []core.Message{{Role: core.RoleUser,
			Content: []core.ContentPart{{Type: core.PartText, Text: "hi"}}}}},
		CallID: id, AttemptBase: 2, Source: core.SourceEval, JobID: "j1", Lane: core.LaneFlex}
	res := a.Call(context.Background(), in)
	if res.Err != nil || res.CallID != id || res.Trace.TraceID != strings.ReplaceAll(id, "-", "") || len(res.Rows) != 1 {
		t.Fatalf("result = %+v", res)
	}
	srv.Settle(t)
	rows, _, err := srv.Store.ListCalls(context.Background(), "demo", core.CallFilter{CallID: id})
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows: %+v %v", rows, err)
	}
	if r := rows[0]; r.CallID != id || r.Attempt != 3 || r.ID == id || r.Source != core.SourceEval || r.JobID != "j1" ||
		r.Lane != core.LaneFlex || r.Caller != "eval-runner" || r.FellBack {
		t.Fatalf("row = %+v", r)
	}

	for name, bad := range map[string]func(*api.CallInput){
		"call id":      func(in *api.CallInput) { in.CallID = "abc" },
		"attempt base": func(in *api.CallInput) { in.AttemptBase = 101 },
		"below zero":   func(in *api.CallInput) { in.AttemptBase = -1 },
		"lane":         func(in *api.CallInput) { in.Lane = "slow" },
		"job id":       func(in *api.CallInput) { in.JobID = strings.Repeat("j", 257) },
		"dimensions":   func(in *api.CallInput) { in.Dimensions = 65537 },
	} {
		b := api.CallInput{Principal: in.Principal, Operation: in.Operation, Request: in.Request}
		bad(&b)
		res := a.Call(context.Background(), b)
		if !errors.Is(res.Err, core.ErrInvalid) || res.CallID == "abc" || len(res.Rows) != 1 || res.Rows[0].Status != "refused" ||
			res.Rows[0].Attempt != 1 || res.Rows[0].Lane != core.LaneSync || res.Rows[0].Dimensions != 0 {
			t.Errorf("%s: %v, rows %+v", name, res.Err, res.Rows)
		}
	}

	// A refused attempt base drops the caller's call id too: its refused row, numbered 1, would take the id of
	// the earlier run's first row.
	taken := core.NewID()
	res = a.Call(context.Background(), api.CallInput{Principal: in.Principal, Operation: in.Operation, Request: in.Request,
		CallID: taken, AttemptBase: 101})
	if !errors.Is(res.Err, core.ErrInvalid) || res.CallID == taken || len(res.Rows) != 1 || res.Rows[0].ID == taken ||
		res.Rows[0].CallID == taken || res.Rows[0].Attempt != 1 {
		t.Fatalf("attempt base 101: %v, rows %+v", res.Err, res.Rows)
	}
	// Another refused field keeps it, and the refused row is numbered after the earlier run's.
	kept := core.NewID()
	res = a.Call(context.Background(), api.CallInput{Principal: in.Principal, Operation: in.Operation, Request: in.Request,
		CallID: kept, AttemptBase: 2, Lane: "slow"})
	if !errors.Is(res.Err, core.ErrInvalid) || res.CallID != kept || len(res.Rows) != 1 || res.Rows[0].ID == kept ||
		res.Rows[0].CallID != kept || res.Rows[0].Attempt != 3 {
		t.Fatalf("lane slow: %v, rows %+v", res.Err, res.Rows)
	}
}

func TestRowsCarryResolvedLabels(t *testing.T) {
	srv, _ := slice(t)
	resp, body := srv.Do(t, "GET", "/admin/v1/objects/model/small-1", "")
	var obj struct {
		Spec map[string]any `json:"spec"`
	}
	if err := json.Unmarshal(body, &obj); err != nil || resp.StatusCode != 200 {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	obj.Spec["family"], obj.Spec["catalog"] = "fam", "lab/small-1"
	spec, _ := json.Marshal(obj.Spec)
	put(t, srv, "model", "small-1", string(spec))
	resp, body = chat(t, srv, sayHi)
	if resp.StatusCode != 200 {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	if row := oneRow(t, srv, resp); row.Family != "fam" || row.CatalogModel != "lab/small-1" {
		t.Fatalf("row = %+v", row)
	}
}

func TestEmbeddingsRecordDimensions(t *testing.T) {
	srv, fv := embedSetup(t)
	resp, body := srv.Do(t, "POST", "/v1/embeddings", `{"model":"embed-1","input":"hi","dimensions":256}`, core.HeaderOperation, "docs.embed")
	if resp.StatusCode != 200 {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	if row := oneRow(t, srv, resp); row.Dimensions != 256 {
		t.Fatalf("row = %+v", row)
	}

	// Dimensions past 65536 are refused before any vendor: the one refused row lands in the ledger, without them.
	for _, dims := range []string{"65537", "3000000000"} {
		resp, body = srv.Do(t, "POST", "/v1/embeddings", `{"model":"embed-1","input":"hi","dimensions":`+dims+`}`,
			core.HeaderOperation, "docs.embed")
		wantOpenAIError(t, resp, body, 400, "invalid", "dimensions must be an integer from 1 to 65536")
		if row := oneRow(t, srv, resp); row.Status != "refused" || row.Dimensions != 0 {
			t.Fatalf("dimensions %s: row = %+v", dims, row)
		}
	}
	if n := len(fv.Requests()); n != 1 {
		t.Fatalf("the vendor got %d requests, want 1", n)
	}
}

// Each kind an admitter may refuse with answers its own status and code, in every format.
func TestAdmitterRefusalKinds(t *testing.T) {
	var kind atomic.Value
	rec := &hookRec{admission: func(core.AdmitInput) core.Admission {
		return core.Admission{Refused: &core.VendorError{Kind: kind.Load().(core.ErrorKind), Message: "refused by a fake admitter"}}
	}}
	srv, fv := slice(t, rec.wire)

	kind.Store(core.ErrPrivacy)
	resp, body := chat(t, srv, sayHi)
	wantOpenAIError(t, resp, body, 400, "privacy_unmet", "")
	resp, body = srv.Do(t, "POST", "/v1/calls", nativeBody("support.reply", "", ""))
	nativeFailed(t, resp, body, 400, "privacy_unmet", core.ErrPrivacy)

	kind.Store(core.ErrExpired)
	resp, body = chat(t, srv, sayHi)
	wantOpenAIError(t, resp, body, 504, "expired", "")
	resp, body = srv.Do(t, "POST", "/v1/calls", nativeBody("support.reply", "", ""))
	nativeFailed(t, resp, body, 504, "vendor_error", core.ErrExpired)

	// A budget refusal that does not say when to try again answers no Retry-After.
	kind.Store(core.ErrBudget)
	resp, body = chat(t, srv, sayHi)
	if v := decode(t, body); resp.StatusCode != 429 || at(v, "error", "code") != "budget_exceeded" || resp.Header.Get("Retry-After") != "" ||
		resp.Header.Get(core.HeaderShouldRetry) != "false" || resp.Header.Get(core.HeaderBudget) != "" {
		t.Fatalf("budget: %d %v %s", resp.StatusCode, resp.Header, body)
	}
	if n := len(fv.Requests()); n != 0 {
		t.Fatalf("the vendor got %d requests", n)
	}
}

// A stored answer is replayed to a stream as a stream, and no vendor is called. The stream's headers carry the
// cache status and the trace id, and leave out the overhead, which is not known before the stream ends.
func TestCacheHitOnAStreamIsReplayed(t *testing.T) {
	stored := &core.Response{FinishReason: "stop", Content: []core.ContentPart{{Type: core.PartText, Text: "The stored answer."}}}
	rec := &hookRec{lookup: core.CacheLookup{Status: core.CacheHit, Response: stored, StoredAt: time.Now(), SourceCallID: "S"}}
	srv, fv := slice(t, rec.wire)
	resp, body := chat(t, srv, `{"model":"small-1","stream":true,"messages":[{"role":"user","content":"Say hi"}]}`)
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") ||
		!strings.Contains(string(body), "The stored answer.") || !strings.Contains(string(body), "[DONE]") || len(fv.Requests()) != 0 {
		t.Fatalf("%d %v %s", resp.StatusCode, resp.Header, body)
	}
	id := resp.Header.Get(core.HeaderCallID)
	if resp.Header.Get(core.HeaderCache) != "hit" || resp.Header.Get(core.HeaderCacheReason) != "" ||
		resp.Header.Get(core.HeaderTraceID) != strings.ReplaceAll(id, "-", "") || resp.Header.Get(core.HeaderCacheAge) == "" ||
		resp.Header.Values(core.HeaderOverheadMS) != nil || resp.Header.Values(core.HeaderCost) != nil {
		t.Fatalf("headers = %v", resp.Header)
	}
	if row := oneRow(t, srv, resp); !row.Stream || row.CacheStatus != core.CacheHit || row.CacheReason != "" || row.CacheHitOf != "S" {
		t.Fatalf("row = %+v", row)
	}
	if rec.count("cache-fill") != 0 || rec.count("observe") != 1 {
		t.Fatalf("hooks ran %v", rec.got())
	}
}

// A thinking level the prompt filler sets is the call's ask, unless the operation sets one: the registry wins.
func TestFillerSetsThinking(t *testing.T) {
	rec := &hookRec{thinking: core.ThinkingHigh}
	srv, fv := slice(t, rec.wire)
	srv.MustCLI(t, "op", "add", "support.free", "--group", "support", "--model", "small-1")
	resp, body := chat(t, srv, sayHi, core.HeaderOperation, "support.free")
	if resp.StatusCode != 200 {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	if row := oneRow(t, srv, resp); row.ThinkingAsked != core.ThinkingHigh || row.ThinkingSent != core.ThinkingHigh {
		t.Fatalf("row = %+v", row)
	}
	var sent map[string]any
	if err := json.Unmarshal(fv.Requests()[0].Body, &sent); err != nil || sent["reasoning_effort"] != "high" {
		t.Fatalf("vendor body: %s", fv.Requests()[0].Body)
	}

	resp, body = chat(t, srv, sayHi) // support.reply sets thinking low
	if resp.StatusCode != 200 {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	if row := oneRow(t, srv, resp); row.ThinkingAsked != core.ThinkingLow {
		t.Fatalf("row = %+v", row)
	}
}

// X-Bobr-Overhead-Ms is bobr's own time: the vendor's leaves it out.
func TestOverheadLeavesOutTheVendor(t *testing.T) {
	srv, fv := slice(t)
	const delay = 500 * time.Millisecond
	fv.Script(fakevendor.Reply{Delay: delay})
	resp, body := chat(t, srv, sayHi)
	if resp.StatusCode != 200 {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	ms, err := strconv.ParseInt(resp.Header.Get(core.HeaderOverheadMS), 10, 64)
	if row := oneRow(t, srv, resp); err != nil || ms < 0 || ms >= delay.Milliseconds() || row.LatencyMS < delay.Milliseconds() {
		t.Fatalf("overhead %q, row latency %d ms", resp.Header.Get(core.HeaderOverheadMS), row.LatencyMS)
	}
}

// A chat hit with no stored answer cannot be served: it becomes a bypass, and the vendor answers.
func TestCacheHitWithoutAnAnswerIsBypassed(t *testing.T) {
	rec := &hookRec{lookup: core.CacheLookup{Status: core.CacheHit, StoredAt: time.Now(), SourceCallID: "S"}}
	srv, fv := slice(t, rec.wire)
	resp, body := chat(t, srv, sayHi)
	if resp.StatusCode != 200 || len(fv.Requests()) != 1 {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	if resp.Header.Get(core.HeaderCache) != "bypass" || resp.Header.Get(core.HeaderCacheReason) != "not_servable" ||
		resp.Header.Get(core.HeaderCacheAge) != "" || resp.Header.Get(core.HeaderVendor) != "fake-a" {
		t.Fatalf("headers = %v", resp.Header)
	}
	if row := oneRow(t, srv, resp); row.CacheStatus != core.CacheBypass || row.CacheReason != "not_servable" || row.CacheHitOf != "" {
		t.Fatalf("row = %+v", row)
	}
	if rec.count("cache-fill") != 0 || rec.count("plan") != 1 || rec.count("admit") != 1 {
		t.Fatalf("hooks ran %v", rec.got())
	}
}

// An admitter that refuses is still settled, with 0, once per attempt.
func TestRefusingAdmitterIsSettledWithZero(t *testing.T) {
	rec := &hookRec{}
	rec.admission = func(core.AdmitInput) core.Admission {
		return core.Admission{Refused: &core.VendorError{Kind: core.ErrBudget, Message: "budget b1 is spent"}, Settle: rec.settle}
	}
	srv, fv := slice(t, rec.wire)
	resp, body := chat(t, srv, sayHi)
	if resp.StatusCode != 429 || len(fv.Requests()) != 0 {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	if got := rec.settledWith(); !slices.Equal(got, []float64{0, 0}) { // fake-a, then fake-b
		t.Fatalf("settled %v, want [0 0]", got)
	}
}

// dropReports is a router that reports no attempt to the pipeline.
type dropReports struct{ core.Router }

func (r dropReports) Do(ctx context.Context, snap *core.Snapshot, res *core.Resolved, h core.RouteHints, send core.Send, _ func(core.Attempt)) error {
	return r.Router.Do(ctx, snap, res, h, send, func(core.Attempt) {})
}

// An admitted attempt the router never reports is settled with 0 when the route ends, so no hold is kept.
func TestUnreportedAttemptIsSettledWithZero(t *testing.T) {
	rec := &hookRec{}
	srv, fv := slice(t, rec.wire, func(p *api.Parts) { p.Router = dropReports{p.Router} })
	resp, body := chat(t, srv, sayHi)
	if resp.StatusCode != 500 || len(fv.Requests()) != 1 {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	if got := rec.settledWith(); !slices.Equal(got, []float64{0}) {
		t.Fatalf("settled %v, want [0]", got)
	}
	// No attempt was reported, so the call still has its one refused row.
	if row := oneRow(t, srv, resp); row.Status != "refused" || row.ErrorKind != core.ErrServer ||
		row.ErrorMessage != "the router reported success without an answer" {
		t.Fatalf("row = %+v", row)
	}
}

// A budget mark on an attempt that went ahead is answered in X-Bobr-Budget and recorded on its row.
func TestBudgetMarkOnASuccess(t *testing.T) {
	rec := &hookRec{admission: func(core.AdmitInput) core.Admission {
		return core.Admission{Budget: &core.BudgetMark{Action: core.BudgetOver, Budget: "b2", Used: 1.2}}
	}}
	srv, _ := slice(t, rec.wire)
	resp, body := chat(t, srv, sayHi)
	if resp.StatusCode != 200 {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	if b := resp.Header.Get(core.HeaderBudget); b != `name="b2", used=1.2, remaining=0.0, action=over` {
		t.Fatalf("X-Bobr-Budget = %q", b)
	}
	if row := oneRow(t, srv, resp); row.Status != "ok" || row.BudgetAction != core.BudgetOver || row.BudgetName != "b2" {
		t.Fatalf("row = %+v", row)
	}
}
