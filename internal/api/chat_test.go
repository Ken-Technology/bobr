// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/route"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/simple"
)

const sayHi = `{"model":"small-1","messages":[{"role":"user","content":"Say hi"}]}`

// slice boots bobr with tweaks, registers acceptance step 2 against a fake vendor, and returns both.
func slice(t *testing.T, tweaks ...func(*api.Parts)) (*servertest.Server, *fakevendor.Vendor) {
	t.Helper()
	srv := servertest.Start(t, tweaks...)
	fv := fakevendor.Start(t)
	srv.RegisterSlice(t, fv, nil)
	return srv, fv
}

// chat posts body to /v1/chat/completions with the header pairs; X-Bobr-Operation is support.reply unless a pair sets it.
func chat(t *testing.T, srv *servertest.Server, body string, header ...string) (*http.Response, []byte) {
	t.Helper()
	return srv.Do(t, "POST", "/v1/chat/completions", body, append([]string{core.HeaderOperation, "support.reply"}, header...)...)
}

// wantOpenAIError checks a status and an OpenAI-format error, and the message when message is not "".
func wantOpenAIError(t *testing.T, resp *http.Response, body []byte, status int, code, message string) {
	t.Helper()
	v := decode(t, body)
	typ := "invalid_request_error"
	if status >= 500 {
		typ = "server_error"
	}
	if resp.StatusCode != status || at(v, "error", "code") != code || at(v, "error", "type") != typ {
		t.Fatalf("got %d %s, want %d %s", resp.StatusCode, body, status, code)
	}
	if e := v["error"].(map[string]any); e["param"] != nil || !hasKey(e, "param") {
		t.Fatalf("error has no null param: %s", body)
	}
	if message != "" && at(v, "error", "message") != message {
		t.Fatalf("message %q, want %q", at(v, "error", "message"), message)
	}
}

func hasKey(m map[string]any, k string) bool { _, ok := m[k]; return ok }

// rowsOf returns the ledger rows of one call, by the X-Bobr-Call-Id of its answer.
func rowsOf(t *testing.T, srv *servertest.Server, resp *http.Response) []core.CallRow {
	t.Helper()
	id := resp.Header.Get(core.HeaderCallID)
	if id == "" {
		t.Fatal("no X-Bobr-Call-Id")
	}
	srv.Settle(t)
	rows, _, err := srv.Store.ListCalls(context.Background(), "demo", core.CallFilter{CallID: id})
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

// oneRow is rowsOf for a call that must have exactly one row, whose id is the call id.
func oneRow(t *testing.T, srv *servertest.Server, resp *http.Response) core.CallRow {
	t.Helper()
	rows := rowsOf(t, srv, resp)
	if len(rows) != 1 || rows[0].ID != resp.Header.Get(core.HeaderCallID) || rows[0].Attempt != 1 {
		t.Fatalf("rows = %+v", rows)
	}
	return rows[0]
}

func TestChatRefusesWhatComesLater(t *testing.T) {
	srv, fv := slice(t)
	resp, body := chat(t, srv, `{"model":"small-1","messages":[{"role":"user","content":"hi"}],"tools":[{"type":"custom","custom":{"name":"f"}}]}`)
	wantOpenAIError(t, resp, body, 400, "invalid", "custom tools are not supported yet")
	resp, body = chat(t, srv, `{"model":"small-1","messages":[{"role":"user","content":"hi"}],"functions":[{"name":"f"}]}`)
	wantOpenAIError(t, resp, body, 400, "invalid", "use tools instead of functions")
	resp, body = chat(t, srv, `[1]`)
	wantOpenAIError(t, resp, body, 400, "invalid", "the body must be a JSON object")
	if n := len(fv.Requests()); n != 0 {
		t.Fatalf("the vendor got %d requests", n)
	}
}

func TestChatVendorFailures(t *testing.T) {
	// simple.Gate never holds a call back, so each call shows the vendor's own answer: the gate would open the circuit on the 429.
	srv, fv := slice(t, func(p *api.Parts) { p.Gate = simple.Gate{}; p.Router = route.New(p.Gate) })
	routeOneTier(t, srv)

	fv.Script(fakevendor.Reply{Status: 500})
	resp, body := chat(t, srv, sayHi)
	wantOpenAIError(t, resp, body, 502, "server_error", "vendor fake-a: server_error: fake vendor error 500")
	if resp.Header.Get("Retry-After") != "" || resp.Header.Get(core.HeaderVendor) != "fake-a" || resp.Header.Get(core.HeaderCost) != "0" {
		t.Fatalf("headers = %v", resp.Header)
	}
	row := oneRow(t, srv, resp)
	if row.Status != "error" || row.ErrorKind != core.ErrServer || row.HTTPStatus != 500 || row.ErrorMessage != "fake vendor error 500" ||
		row.CostUSD != 0 || row.CostSource != core.CostNone || row.HasCapture || row.Vendor != "fake-a" {
		t.Fatalf("row = %+v", row)
	}

	fv.Script(fakevendor.Reply{Status: 429, RetryAfter: "3"})
	resp, body = chat(t, srv, sayHi)
	wantOpenAIError(t, resp, body, 429, "rate_limit", "")
	if resp.Header.Get("Retry-After") != "3" {
		t.Fatalf("Retry-After = %q", resp.Header.Get("Retry-After"))
	}
	if row := oneRow(t, srv, resp); row.ErrorKind != core.ErrRateLimit || row.Status != "error" {
		t.Fatalf("row = %+v", row)
	}

	// A wait under a second still answers Retry-After: 1.
	fv.Script(fakevendor.Reply{Status: 429, RetryAfter: "0.2"})
	if resp, _ = chat(t, srv, sayHi); resp.Header.Get("Retry-After") != "1" {
		t.Fatalf("Retry-After = %q", resp.Header.Get("Retry-After"))
	}
}

// refuseGate refuses every target, like an open circuit.
type refuseGate struct{}

func (refuseGate) Allow(core.Target) (func(core.Usage, *core.VendorError), *core.VendorError) {
	return nil, &core.VendorError{Kind: core.ErrCircuitOpen, RetryAfter: 3 * time.Second}
}

func TestChatGateRefuses(t *testing.T) {
	srv, fv := slice(t, func(p *api.Parts) { p.Gate = refuseGate{}; p.Router = simple.Router{Gate: p.Gate} })
	resp, body := chat(t, srv, sayHi)
	wantOpenAIError(t, resp, body, 503, "circuit_open", "vendor fake-a: circuit_open")
	if resp.Header.Get("Retry-After") != "3" {
		t.Fatalf("Retry-After = %q", resp.Header.Get("Retry-After"))
	}
	if n := len(fv.Requests()); n != 0 {
		t.Fatalf("the vendor got %d requests", n)
	}
	row := oneRow(t, srv, resp)
	if row.Status != "error" || row.ErrorKind != core.ErrCircuitOpen || row.Vendor != "fake-a" || row.CostSource != core.CostNone {
		t.Fatalf("row = %+v", row)
	}
}

// countingCapturer counts its calls and keeps every capture, in st.
type countingCapturer struct {
	n  atomic.Int32
	st core.Store
}

func (c *countingCapturer) Capture(ctx context.Context, row core.CallRow, request, response []byte) bool {
	c.n.Add(1)
	return !row.Sensitive && json.Valid(request) && json.Valid(response) && storeCapture(ctx, c.st, row, request, response)
}

// storeCapture stores the texts as the call's capture, unsealed, so the row reads has_capture true: the store
// reads it true only while a capture of the call is stored.
func storeCapture(ctx context.Context, st core.Store, row core.CallRow, request, response []byte) bool {
	now := time.Now()
	c := core.Capture{CallID: row.CallID, Project: row.Project, CreatedAt: now, ExpiresAt: now.Add(time.Hour)}
	return st.PutCapture(ctx, c, request, response) == nil
}

func TestChatCaptureFollowsTheOperation(t *testing.T) {
	counter := &countingCapturer{}
	srv, fv := slice(t, func(p *api.Parts) { counter.st, p.Capturer = p.Store, counter })
	routeOneTier(t, srv)

	resp, body := chat(t, srv, sayHi)
	if resp.StatusCode != 200 {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	if row := oneRow(t, srv, resp); counter.n.Load() != 1 || !row.HasCapture || row.Sensitive {
		t.Fatalf("captures %d, row %+v", counter.n.Load(), row)
	}

	srv.MustCLI(t, "op", "add", "support.secret", "--group", "support", "--model", "small-1", "--sensitive")
	resp, body = chat(t, srv, sayHi, core.HeaderOperation, "support.secret")
	if resp.StatusCode != 200 {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	if row := oneRow(t, srv, resp); counter.n.Load() != 1 || row.HasCapture || !row.Sensitive {
		t.Fatalf("sensitive: captures %d, row %+v", counter.n.Load(), row)
	}

	fv.Script(fakevendor.Reply{Status: 500})
	resp, _ = chat(t, srv, sayHi, core.HeaderOperation, "support.secret")
	if row := oneRow(t, srv, resp); row.Status != "error" || row.ErrorKind != core.ErrServer || row.ErrorMessage != "" || counter.n.Load() != 1 {
		t.Fatalf("sensitive failure: row %+v", row)
	}
}

func TestChatRefusedBeforeAnyAttempt(t *testing.T) {
	srv, fv := slice(t)
	resp, body := chat(t, srv, `{"model":"small-9","messages":[{"role":"user","content":"Say hi"}]}`, core.HeaderOperation, "support.nope")
	wantOpenAIError(t, resp, body, 404, "not_found", "model small-9 is not registered")
	if resp.Header.Get(core.HeaderVendor) != "" || resp.Header.Get(core.HeaderModel) != "" {
		t.Fatalf("headers = %v", resp.Header)
	}
	row := oneRow(t, srv, resp)
	if row.Status != "refused" || row.Operation != "support.nope" || row.Vendor != "" || row.Model != "small-9" ||
		row.ErrorKind != core.ErrBadRequest || row.ErrorMessage != "model small-9 is not registered" || row.CostSource != core.CostNone {
		t.Fatalf("row = %+v", row)
	}

	resp, body = srv.Do(t, "POST", "/v1/chat/completions", `{"messages":[{"role":"user","content":"Say hi"}]}`)
	wantOpenAIError(t, resp, body, 400, "invalid", "name the operation in the X-Bobr-Operation header, or a model in the request")
	if row := oneRow(t, srv, resp); row.Status != "refused" || row.Operation != "" {
		t.Fatalf("row = %+v", row)
	}
	if n := len(fv.Requests()); n != 0 {
		t.Fatalf("the vendor got %d requests", n)
	}
}

// A call refused before a model is found still carries the group resolution gives: unsorted for an
// operation the gateway has not seen, and the operation's own group for one it holds.
func TestChatRefusedRowGroup(t *testing.T) {
	srv, _ := slice(t)
	const body = `{"model":"small-9","messages":[{"role":"user","content":"Say hi"}]}`
	srv.MustCLI(t, "op", "add", "support.bare", "--group", "support")
	for op, group := range map[string]string{"brand.new": core.UnsortedGroup, "support.bare": "support"} {
		resp, b := chat(t, srv, body, core.HeaderOperation, op)
		wantOpenAIError(t, resp, b, 404, "not_found", "model small-9 is not registered")
		if row := oneRow(t, srv, resp); row.Status != "refused" || row.Operation != op || row.Group != group {
			t.Errorf("%s: row = %+v, want group %s", op, row, group)
		}
	}
}

// hintRouter records the session the pipeline hands the router.
type hintRouter struct {
	simple.Router
	session *atomic.Value
}

func (r hintRouter) Do(ctx context.Context, snap *core.Snapshot, res *core.Resolved, h core.RouteHints, send core.Send, on func(core.Attempt)) error {
	r.session.Store(h.SessionID)
	return r.Router.Do(ctx, snap, res, h, send, on)
}

func TestChatOperationSettingsWin(t *testing.T) {
	session := &atomic.Value{}
	srv, fv := slice(t, func(p *api.Parts) { p.Router = hintRouter{Router: simple.Router{Gate: p.Gate}, session: session} })
	resp, body := chat(t, srv, `{"model":"other","max_tokens":9,"reasoning_effort":"high","temperature":0.5,"user":"u-1",
		"messages":[{"role":"system","content":"Be brief."},{"role":"user","content":"hi"}]}`,
		core.HeaderTenant, "t1", core.HeaderEntity, "e1", core.HeaderUnit, "u1", core.HeaderSession, "s-1")
	if resp.StatusCode != 200 {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	var sent map[string]any
	if err := json.Unmarshal(fv.Requests()[0].Body, &sent); err != nil {
		t.Fatal(err)
	}
	if sent["model"] != "small-1" || sent["max_tokens"] != float64(512) || sent["reasoning_effort"] != "low" ||
		sent["temperature"] != 0.5 || sent["user"] != "u-1" {
		t.Fatalf("vendor body = %s", fv.Requests()[0].Body)
	}
	if !sameJSON(t, sent["messages"], `[{"role":"system","content":"Be brief."},{"role":"user","content":"hi"}]`) {
		t.Fatalf("messages = %v", sent["messages"])
	}
	row := oneRow(t, srv, resp)
	if row.Tenant != "t1" || row.Entity != "e1" || row.UnitKey != "u1" || row.ThinkingAsked != core.ThinkingLow || row.ThinkingSent != core.ThinkingLow {
		t.Fatalf("row = %+v", row)
	}
	if session.Load() != "s-1" {
		t.Fatalf("the router got session %v", session.Load())
	}
}

func TestChatNeedsAKey(t *testing.T) {
	srv, fv := slice(t)
	resp, body := chat(t, srv, sayHi, "Authorization", "")
	wantOpenAIError(t, resp, body, 401, "unauthorized", "missing API key")
	srv.Settle(t)
	rows, _, err := srv.Store.ListCalls(context.Background(), "demo", core.CallFilter{})
	if err != nil || len(rows) != 0 || len(fv.Requests()) != 0 {
		t.Fatalf("rows %d, vendor requests %d, %v", len(rows), len(fv.Requests()), err)
	}
}

func TestModelsAndCallsRoutes(t *testing.T) {
	srv, _ := slice(t)
	resp, body := srv.Do(t, "GET", "/v1/models", "")
	if resp.StatusCode != 200 || !sameJSON(t, decode(t, body), `{"object":"list","data":[{"id":"small-1","object":"model","created":0,"owned_by":"bobr"}]}`) {
		t.Fatalf("models: %d %s", resp.StatusCode, body)
	}

	resp, body = chat(t, srv, sayHi)
	if resp.StatusCode != 200 {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	id := resp.Header.Get(core.HeaderCallID)
	resp, body = srv.Do(t, "GET", "/admin/v1/calls/"+id, "")
	var detail struct {
		CallID   string         `json:"call_id"`
		Attempts []core.CallRow `json:"attempts"`
	}
	if err := json.Unmarshal(body, &detail); err != nil || resp.StatusCode != 200 || detail.CallID != id || len(detail.Attempts) != 1 ||
		detail.Attempts[0].ID != id || detail.Attempts[0].CallID != id || detail.Attempts[0].Attempt != 1 {
		t.Fatalf("get call: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/calls/"+core.NewID(), "")
	wantError(t, resp, body, 404, "not_found", "")
	resp, body = srv.Do(t, "GET", "/admin/v1/calls/not-a-uuid", "")
	wantError(t, resp, body, 404, "not_found", "call not-a-uuid not found")
	resp, body = srv.Do(t, "GET", "/admin/v1/calls?limit=x", "")
	wantError(t, resp, body, 400, "invalid", "")
	if msg, _ := at(decode(t, body), "error", "message").(string); !strings.Contains(msg, "limit") {
		t.Fatalf("message %q does not name limit", msg)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/calls?since=yesterday", "")
	wantError(t, resp, body, 400, "invalid", "")
	resp, body = srv.Do(t, "GET", "/admin/v1/calls?cursor=nope", "")
	wantError(t, resp, body, 400, "invalid", "")

	resp, body = srv.Do(t, "GET", "/admin/v1/calls?operation=support.other", "")
	if resp.StatusCode != 200 || !sameJSON(t, decode(t, body), `{"calls":[],"next_cursor":""}`) {
		t.Fatalf("empty list: %d %s", resp.StatusCode, body)
	}

	out := srv.MustCLI(t, "calls", "list")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 2 || strings.Join(strings.Fields(lines[0]), " ") != "STARTED OPERATION MODEL VENDOR STATUS IN OUT COST" {
		t.Fatalf("calls list:\n%s", out)
	}
	if f := strings.Fields(lines[1]); len(f) != 8 || f[1] != "support.reply" || f[2] != "small-1" || f[3] != "fake-a" ||
		f[4] != "ok" || f[5] != "12" || f[6] != "5" || f[7] != "0.000022" {
		t.Fatalf("calls list row: %q", lines[1])
	}
}
