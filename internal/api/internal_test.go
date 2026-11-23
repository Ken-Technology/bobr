// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// rows is a ledger that keeps what it is given.
type rows struct {
	mu   sync.Mutex
	rows []core.CallRow
}

func (l *rows) Record(row core.CallRow) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.rows = append(l.rows, row)
}
func (l *rows) Close(context.Context) error { return nil }

type fixedClock struct{}

func (fixedClock) Now() time.Time { return time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC) }

func testAPI() (*API, *rows) {
	l := &rows{}
	return New(Parts{Log: slog.New(slog.DiscardHandler), Clock: fixedClock{}, Ledger: l}), l
}

// The answer of a route that is not built yet, in each error format. No real route is named, so the task
// that builds a route never edits this test.
func TestNotBuilt(t *testing.T) {
	a, _ := testAPI()
	serve := func(f ErrorFormat) (int, map[string]any) {
		rt := Route{Pattern: "POST /v1/later", Role: RoleNone, Format: f, Handler: a.notBuilt}
		rec := httptest.NewRecorder()
		a.wrap(rt).ServeHTTP(rec, httptest.NewRequest("POST", "/v1/later", nil))
		var v map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
			t.Fatalf("%v: %s", err, rec.Body)
		}
		return rec.Code, v
	}
	const msg = "POST /v1/later is not built yet"
	code, v := serve(FormatAdmin)
	if e := v["error"].(map[string]any); code != 404 || e["code"] != "not_found" || e["message"] != msg {
		t.Fatalf("admin format: %d %v", code, v)
	}
	code, v = serve(FormatOpenAI)
	if e := v["error"].(map[string]any); code != 404 || e["type"] != "invalid_request_error" || e["message"] != msg {
		t.Fatalf("openai format: %d %v", code, v)
	}
	code, v = serve(FormatAnthropic)
	if e := v["error"].(map[string]any); code != 404 || v["type"] != "error" || e["type"] != "not_found_error" || e["message"] != msg {
		t.Fatalf("anthropic format: %d %v", code, v)
	}
}

// The error kind of a refused row says who is at fault: the caller, a vendor, or bobr itself.
func TestRefusedRowKinds(t *testing.T) {
	a, _ := testAPI()
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, c := range map[string]struct {
		ctx  context.Context
		err  error
		want core.ErrorKind
	}{
		"invalid":           {context.Background(), core.Errorf(core.ErrInvalid, "bad"), core.ErrBadRequest},
		"not found":         {context.Background(), core.Errorf(core.ErrNotFound, "gone"), core.ErrBadRequest},
		"too many gateways": {context.Background(), errHops, core.ErrBadRequest},
		"a vendor error":    {context.Background(), &core.VendorError{Kind: core.ErrLimited}, core.ErrLimited},
		"anything else":     {context.Background(), errors.New("the registry could not be loaded"), core.ErrServer},
		"a canceled call":   {canceled, core.Errorf(core.ErrNotFound, "gone"), core.ErrCanceled},
	} {
		row := a.refusedRow(c.ctx, &CallResult{CallID: core.NewID()}, CallInput{}, "", c.err)
		if row.Status != "refused" || row.ErrorKind != c.want || row.Type != core.TypeChat {
			t.Errorf("%s: row %+v, want kind %s", name, row, c.want)
		}
	}
}

// Every call status and code, by error. A kind with no row here answers 500, which this test would catch.
func TestCallErrorStatus(t *testing.T) {
	want := map[core.ErrorKind]int{
		core.ErrRateLimit: 429, core.ErrServer: 502, core.ErrTimeout: 504, core.ErrEmptyOutput: 502, core.ErrBadOutput: 502,
		core.ErrBilling: 502, core.ErrRefused: 400, core.ErrAuth: 502, core.ErrBadRequest: 400, core.ErrCanceled: 499,
		core.ErrCircuitOpen: 503, core.ErrLimited: 503, core.ErrContextLength: 400, core.ErrUnavailable: 502,
	}
	for kind := range core.DefaultActions {
		status, code := callErrorStatus(&core.VendorError{Kind: kind})
		if status != want[kind] || code != string(kind) {
			t.Errorf("%s: %d %s, want %d", kind, status, code, want[kind])
		}
	}
	for name, c := range map[string]struct {
		err    error
		status int
		code   string
	}{
		"invalid":   {core.Errorf(core.ErrInvalid, "x"), 400, "invalid"},
		"not found": {core.Errorf(core.ErrNotFound, "x"), 404, "not_found"},
		"hops":      {errHops, 508, "loop"},
		"other":     {errors.New("x"), 500, "internal"},
	} {
		if status, code := callErrorStatus(c.err); status != c.status || code != c.code {
			t.Errorf("%s: %d %s", name, status, code)
		}
	}
}

// The one error writer: what each format answers, the retry headers, and that no vendor words reach the
// caller for an auth or a billing failure.
func TestWriteCallError(t *testing.T) {
	a, _ := testAPI()
	write := func(f ErrorFormat, vendor string, err error) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		a.writeCallError(rec, f, &CallResult{CallID: "c1", Vendor: vendor, Err: err})
		return rec
	}
	for name, c := range map[string]struct {
		f                  ErrorFormat
		err                *core.VendorError
		status             int
		retryAfter, should string
		body               string // a substring of the answer
	}{
		"rate limit":       {FormatOpenAI, &core.VendorError{Kind: core.ErrRateLimit, RetryAfter: 2500 * time.Millisecond, Message: "slow down"}, 429, "3", "false", `"vendor fake-a: rate_limit: slow down"`},
		"circuit open":     {FormatOpenAI, &core.VendorError{Kind: core.ErrCircuitOpen}, 503, "1", "true", `"code":"circuit_open"`},
		"limited":          {FormatAnthropic, &core.VendorError{Kind: core.ErrLimited, RetryAfter: 4 * time.Second}, 503, "4", "true", `"type":"api_error"`},
		"auth":             {FormatOpenAI, &core.VendorError{Kind: core.ErrAuth, Message: "Incorrect API key provided: sk-live-123"}, 502, "", "false", `the vendor did not accept the key bobr holds for it`},
		"billing":          {FormatOpenAI, &core.VendorError{Kind: core.ErrBilling, Message: "org-77 is over its quota"}, 502, "", "false", `the vendor account is out of credit or over its quota`},
		"context length":   {FormatOpenAI, &core.VendorError{Kind: core.ErrContextLength, Message: "too long"}, 400, "", "false", `"code":"context_length"`},
		"unavailable":      {FormatOpenAI, &core.VendorError{Kind: core.ErrUnavailable, Message: "no such model"}, 502, "", "false", `"code":"unavailable"`},
		"anthropic, gone":  {FormatAnthropic, &core.VendorError{Kind: core.ErrUnavailable, Message: "no such model"}, 404, "", "false", `"type":"not_found_error"`},
		"native":           {FormatAdmin, &core.VendorError{Kind: core.ErrRateLimit, RetryAfter: time.Second, Message: "slow down"}, 502, "1", "false", `"code":"vendor_error","message":"vendor fake-a: rate_limit: slow down","kind":"rate_limit"`},
		"native, held":     {FormatAdmin, &core.VendorError{Kind: core.ErrLimited}, 502, "1", "true", `"kind":"limited"`},
		"native, no words": {FormatAdmin, &core.VendorError{Kind: core.ErrAuth, Message: "sk-live-123"}, 502, "", "false", `"kind":"auth"`},
	} {
		rec := write(c.f, "fake-a", c.err)
		if rec.Code != c.status || rec.Header().Get("Retry-After") != c.retryAfter || rec.Header().Get(core.HeaderShouldRetry) != c.should ||
			!strings.Contains(rec.Body.String(), c.body) || strings.Contains(rec.Body.String(), "sk-live-123") || strings.Contains(rec.Body.String(), "org-77") {
			t.Errorf("%s: %d Retry-After %q x-should-retry %q %s", name, rec.Code, rec.Header().Get("Retry-After"), rec.Header().Get(core.HeaderShouldRetry), rec.Body)
		}
	}
	// What is not a vendor error: the caller's own mistake keeps its words, bobr's own failure does not.
	if rec := write(FormatAdmin, "", core.Errorf(core.ErrNotFound, "operation x is not registered")); rec.Code != 404 ||
		!strings.Contains(rec.Body.String(), `"code":"not_found","message":"operation x is not registered"`) || rec.Header().Get(core.HeaderShouldRetry) != "false" {
		t.Errorf("not found: %d %s", rec.Code, rec.Body)
	}
	if rec := write(FormatOpenAI, "", errors.New("pq: password authentication failed for user bobr")); rec.Code != 500 || strings.Contains(rec.Body.String(), "password") {
		t.Errorf("internal: %d %s", rec.Code, rec.Body)
	}
	if rec := write(FormatOpenAI, "", errHops); rec.Code != http.StatusLoopDetected || !strings.Contains(rec.Body.String(), `"code":"loop"`) {
		t.Errorf("hops: %d %s", rec.Code, rec.Body)
	}
}

// The call's own values are bounded, and a refused one never reaches the row.
func TestCheckCallInput(t *testing.T) {
	long := strings.Repeat("x", 257)
	ok := CallInput{Operation: "support.reply", Tenant: strings.Repeat("x", 256), Entity: "é-1", Unit: "u", Session: "s", Model: "small-1", Hop: 2}
	if err := checkCallInput(&ok); err != nil || ok.Tenant == "" {
		t.Fatalf("a valid call: %v", err)
	}
	for name, in := range map[string]CallInput{
		"long tenant": {Tenant: long}, "long entity": {Entity: long}, "long unit": {Unit: long}, "long session": {Session: long},
		"long model": {Model: long}, "long operation": {Operation: long}, "a tab": {Tenant: "a\tb"}, "a line break": {Model: "a\nb"},
		"a delete": {Entity: "a\x7fb"},
	} {
		err := checkCallInput(&in)
		if !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), "256 bytes") {
			t.Errorf("%s: %v", name, err)
		}
		if in.Tenant+in.Entity+in.Unit+in.Session+in.Model+in.Operation != "" {
			t.Errorf("%s: the refused value was kept: %+v", name, in)
		}
	}
	hops := CallInput{Hop: 3}
	if err := checkCallInput(&hops); !errors.Is(err, errHops) {
		t.Fatalf("three gateways: %v", err)
	}
}

// RouteHints.CacheKey: the caller's own key, else a hash of everything up to the last cache hint.
func TestCacheKey(t *testing.T) {
	text := func(s string, hint bool) core.ContentPart {
		p := core.ContentPart{Type: core.PartText, Text: s}
		if hint {
			p.Cache = &core.CacheHint{}
		}
		return p
	}
	msg := func(parts ...core.ContentPart) core.Message { return core.Message{Role: core.RoleUser, Content: parts} }
	base := &core.Request{System: []core.ContentPart{text("manual", true)}, Messages: []core.Message{msg(text("question one", false))}}
	sameSystem := &core.Request{System: []core.ContentPart{text("manual", true)}, Messages: []core.Message{msg(text("question two", false))}}
	otherSystem := &core.Request{System: []core.ContentPart{text("another manual", true)}, Messages: []core.Message{msg(text("question one", false))}}
	k := cacheKey(base)
	if len(k) != 64 || k != cacheKey(sameSystem) || k == cacheKey(otherSystem) {
		t.Fatalf("keys: %q %q %q", k, cacheKey(sameSystem), cacheKey(otherSystem))
	}
	// The last hint wins: one in the messages covers the system and the messages up to it.
	inMessages := &core.Request{System: base.System, Messages: []core.Message{msg(text("doc", true), text("tail", false)), msg(text("later", false))}}
	otherTail := &core.Request{System: base.System, Messages: []core.Message{msg(text("doc", true), text("other tail", false))}}
	if cacheKey(inMessages) == k || cacheKey(inMessages) != cacheKey(otherTail) {
		t.Fatalf("a hint in the messages: %q %q", cacheKey(inMessages), cacheKey(otherTail))
	}
	if got := cacheKey(&core.Request{PromptCacheKey: "k1", System: base.System}); got != "k1" {
		t.Fatalf("the caller's own key: %q", got)
	}
	if got := cacheKey(&core.Request{Messages: []core.Message{msg(text("hi", false))}}); got != "" {
		t.Fatalf("nothing marked: %q", got)
	}
	tools := &core.Request{Tools: []core.Tool{{Name: "a", Cache: &core.CacheHint{}}, {Name: "b"}}}
	if got := cacheKey(tools); len(got) != 64 {
		t.Fatalf("a hint on a tool: %q", got)
	}
}

// The bodies being read share one budget. A body that does not fit waits, then the call is refused with a
// row, 503 limited and the headers that tell a client to come back.
func TestBodyBudget(t *testing.T) {
	a, ledger := testAPI()
	defer func(d time.Duration) { bodyWait = d }(bodyWait)
	bodyWait = 50 * time.Millisecond
	read := func(body string) (*httptest.ResponseRecorder, []byte, bool, context.CancelFunc) {
		ctx, cancel := context.WithCancel(context.Background())
		req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(body)).WithContext(ctx)
		req.Header.Set(core.HeaderTenant, "t1")
		rec := httptest.NewRecorder()
		b, ok := a.readCallBody(rec, req, FormatOpenAI)
		return rec, b, ok, cancel
	}

	_, b, ok, done := read(`{"model":"m"}`)
	if !ok || string(b) != `{"model":"m"}` {
		t.Fatalf("a small body: %q %v", b, ok)
	}
	// The body's share is held until its request ends.
	if a.bodies.TryAcquire(bodyBudget) {
		t.Fatal("the whole budget was free while a body was held")
	}
	done()
	deadline := time.Now().Add(2 * time.Second)
	for !a.bodies.TryAcquire(bodyBudget) { // now this test holds the whole budget
		if time.Now().After(deadline) {
			t.Fatal("the body's share was not given back when its request ended")
		}
		time.Sleep(time.Millisecond)
	}

	rec, _, ok, done := read(`{"model":"m"}`)
	defer done()
	if ok || rec.Code != 503 || rec.Header().Get("Retry-After") != "1" || rec.Header().Get(core.HeaderShouldRetry) != "true" ||
		rec.Header().Get(core.HeaderCallID) == "" || !strings.Contains(rec.Body.String(), `"code":"limited"`) {
		t.Fatalf("no room: %d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	if len(ledger.rows) != 1 || ledger.rows[0].Status != "refused" || ledger.rows[0].ErrorKind != core.ErrLimited ||
		ledger.rows[0].CallID != rec.Header().Get(core.HeaderCallID) || ledger.rows[0].Tenant != "t1" {
		t.Fatalf("rows = %+v", ledger.rows)
	}
	a.bodies.Release(bodyBudget)

	// A body of unknown length that turns out too large is refused the same way as a declared one.
	req := httptest.NewRequest("POST", "/v1/chat/completions", &endless{left: maxCallBody + 1})
	req.ContentLength = -1
	rec = httptest.NewRecorder()
	if _, ok := a.readCallBody(rec, req, FormatAdmin); ok || rec.Code != 413 || !strings.Contains(rec.Body.String(), "larger than 32 MiB") {
		t.Fatalf("an endless body: %d %s", rec.Code, rec.Body)
	}
	if !a.bodies.TryAcquire(bodyBudget) {
		t.Fatal("a refused body kept its share of the budget")
	}
}

// endless is a body of left bytes of spaces.
type endless struct{ left int }

func (e *endless) Read(p []byte) (int, error) {
	if e.left <= 0 {
		return 0, errors.New("unexpected: read past the limit")
	}
	n := min(len(p), e.left)
	for i := range p[:n] {
		p[i] = ' '
	}
	e.left -= n
	return n, nil
}
