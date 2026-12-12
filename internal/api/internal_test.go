// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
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

// A 404 answer in each error format, through wrap.
func TestNotFoundFormats(t *testing.T) {
	a, _ := testAPI()
	serve := func(f ErrorFormat) (int, map[string]any) {
		nope := func(w http.ResponseWriter, r *http.Request) {
			writeError(w, f, http.StatusNotFound, "not_found", "nope")
		}
		rt := Route{Pattern: "POST /v1/later", Role: RoleNone, Format: f, Handler: nope}
		rec := httptest.NewRecorder()
		a.wrap(rt).ServeHTTP(rec, httptest.NewRequest("POST", "/v1/later", nil))
		var v map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
			t.Fatalf("%v: %s", err, rec.Body)
		}
		return rec.Code, v
	}
	const msg = "nope"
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
	// Nothing sends budget, expired or privacy yet; the pipeline maps them (budget_exceeded, privacy_unmet) when it does.
	unmapped := map[core.ErrorKind]bool{core.ErrBudget: true, core.ErrExpired: true, core.ErrPrivacy: true}
	for kind := range core.DefaultActions {
		if unmapped[kind] {
			continue
		}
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
		// The last vendor does not take a field the caller set: the request has to change, as on one host.
		"declined": {&core.VendorError{Kind: core.ErrUnavailable, Declined: "resolution"}, 400, "bad_request"},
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
		"rate limit":   {FormatOpenAI, &core.VendorError{Kind: core.ErrRateLimit, RetryAfter: 2500 * time.Millisecond, Message: "slow down"}, 429, "3", "false", `"vendor fake-a: rate_limit: slow down"`},
		"circuit open": {FormatOpenAI, &core.VendorError{Kind: core.ErrCircuitOpen}, 503, "1", "true", `"code":"circuit_open"`},
		// A route vendor's retries spent its retry_ms: bobr already waited, so the caller does not retry.
		"circuit open, waited": {FormatOpenAI, &core.VendorError{Kind: core.ErrCircuitOpen, RetryAfter: 20 * time.Second, Waited: true}, 503, "20", "false", `"code":"circuit_open"`},
		"native, held, waited": {FormatAdmin, &core.VendorError{Kind: core.ErrLimited, Waited: true}, 503, "1", "false", `"kind":"limited"`},
		"limited":              {FormatAnthropic, &core.VendorError{Kind: core.ErrLimited, RetryAfter: 4 * time.Second}, 503, "4", "true", `"type":"api_error"`},
		"auth":                 {FormatOpenAI, &core.VendorError{Kind: core.ErrAuth, Message: "Incorrect API key provided: sk-live-123"}, 502, "", "false", `the vendor did not accept the key bobr holds for it`},
		"billing":              {FormatOpenAI, &core.VendorError{Kind: core.ErrBilling, Message: "org-77 is over its quota"}, 502, "", "false", `the vendor account is out of credit or over its quota`},
		"context length":       {FormatOpenAI, &core.VendorError{Kind: core.ErrContextLength, Message: "too long"}, 400, "", "false", `"code":"context_length"`},
		"unavailable":          {FormatOpenAI, &core.VendorError{Kind: core.ErrUnavailable, Message: "no such model"}, 502, "", "false", `"code":"unavailable"`},
		"anthropic, gone":      {FormatAnthropic, &core.VendorError{Kind: core.ErrUnavailable, Message: "no such model"}, 404, "", "false", `"type":"not_found_error"`},
		// The admin shape takes the same statuses; its code stays vendor_error and the kind is in "kind".
		"native":           {FormatAdmin, &core.VendorError{Kind: core.ErrRateLimit, RetryAfter: time.Second, Message: "slow down"}, 429, "1", "false", `"code":"vendor_error","message":"vendor fake-a: rate_limit: slow down","kind":"rate_limit"`},
		"native, held":     {FormatAdmin, &core.VendorError{Kind: core.ErrLimited}, 503, "1", "true", `"code":"vendor_error","message":"vendor fake-a: limited","kind":"limited"`},
		"native, open":     {FormatAdmin, &core.VendorError{Kind: core.ErrCircuitOpen}, 503, "1", "true", `"kind":"circuit_open"`},
		"native, no words": {FormatAdmin, &core.VendorError{Kind: core.ErrAuth, Message: "sk-live-123"}, 502, "", "false", `"kind":"auth"`},
		"native, too long": {FormatAdmin, &core.VendorError{Kind: core.ErrContextLength, Message: "too long"}, 400, "", "false", `"code":"vendor_error","message":"vendor fake-a: context_length: too long","kind":"context_length"`},
		"native, refused":  {FormatAdmin, &core.VendorError{Kind: core.ErrRefused}, 400, "", "false", `"kind":"refused"`},
		"native, gone":     {FormatAdmin, &core.VendorError{Kind: core.ErrUnavailable}, 502, "", "false", `"kind":"unavailable"`},
		"native, timeout":  {FormatAdmin, &core.VendorError{Kind: core.ErrTimeout}, 504, "", "false", `"kind":"timeout"`},
		"native, canceled": {FormatAdmin, &core.VendorError{Kind: core.ErrCanceled}, 499, "", "false", `"kind":"canceled"`},
		// A field the last vendor declined answers bad_request in every format, never retried, the Anthropic route included.
		"declined":            {FormatOpenAI, &core.VendorError{Kind: core.ErrUnavailable, Declined: "resolution", Message: "Invalid value"}, 400, "", "false", `"message":"vendor fake-a: bad_request: Invalid value","type":"invalid_request_error","param":null,"code":"bad_request"`},
		"anthropic, declined": {FormatAnthropic, &core.VendorError{Kind: core.ErrUnavailable, Declined: "resolution"}, 400, "", "false", `"type":"invalid_request_error"`},
		"native, declined":    {FormatAdmin, &core.VendorError{Kind: core.ErrUnavailable, Declined: "resolution"}, 400, "", "false", `"code":"vendor_error","message":"vendor fake-a: bad_request","kind":"bad_request"`},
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
		"a delete": {Entity: "a\x7fb"}, "an invalid byte": {Tenant: "a\xff"}, "a cut rune": {Unit: "\xc3"}, "invalid in a session": {Session: "s\xfe"},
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
		b, ok := a.readCallBody(rec, req, FormatOpenAI, core.TypeChat)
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
	if _, ok := a.readCallBody(rec, req, FormatAdmin, core.TypeEmbedding); ok || rec.Code != 413 || !strings.Contains(rec.Body.String(), "larger than 32 MiB") {
		t.Fatalf("an endless body: %d %s", rec.Code, rec.Body)
	}
	if !a.bodies.TryAcquire(bodyBudget) {
		t.Fatal("a refused body kept its share of the budget")
	}
	// The refused row has the route's type.
	if last := ledger.rows[len(ledger.rows)-1]; last.Type != core.TypeEmbedding || last.Status != "refused" {
		t.Fatalf("the refused body's row = %+v", last)
	}
}

// Parts.BodyBudget sets the budget; 0 means the default.
func TestBodyBudgetSetting(t *testing.T) {
	a := New(Parts{BodyBudget: 64 << 20})
	if !a.bodies.TryAcquire(64<<20) || a.bodies.TryAcquire(1) {
		t.Fatal("the budget is not 64 MiB")
	}
	if a := New(Parts{}); !a.bodies.TryAcquire(bodyBudget) || a.bodies.TryAcquire(1) {
		t.Fatal("the default budget is not 512 MiB")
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

// bodyServer serves POST /v1/body through wrap: it reads the body with readCallBody and echoes it, after
// waiting hold and checking that the request is still alive.
func bodyServer(t *testing.T, a *API, hold time.Duration) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(a.wrap(Route{Pattern: "POST /v1/body", Role: RoleNone, Format: FormatOpenAI, Handler: func(w http.ResponseWriter, r *http.Request) {
		body, ok := a.readCallBody(w, r, FormatOpenAI, core.TypeChat)
		if !ok {
			return
		}
		time.Sleep(hold)
		if r.Context().Err() != nil {
			http.Error(w, "the request was canceled while the call ran", http.StatusInternalServerError)
			return
		}
		_, _ = w.Write(body)
	}}))
	t.Cleanup(srv.Close)
	return srv
}

// slowBody opens a connection that declares a body of size bytes and sends one byte of it.
func slowBody(t *testing.T, srv *httptest.Server, size int) net.Conn {
	t.Helper()
	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	if _, err := fmt.Fprintf(conn, "POST /v1/body HTTP/1.1\r\nHost: bobr\r\nContent-Length: %d\r\n\r\n{", size); err != nil {
		t.Fatal(err)
	}
	return conn
}

// The budget counts what has arrived, not what was declared: 16 bodies that declare 32 MiB each and send
// one byte hold 16 MiB, not the whole 512, and a small call gets through at once.
func TestSlowBodiesDoNotHoldTheBudget(t *testing.T) {
	a, _ := testAPI()
	old := bodyWait
	t.Cleanup(func() { bodyWait = old }) // a cleanup, so it runs after the server has stopped
	bodyWait = 200 * time.Millisecond
	srv := bodyServer(t, a, 0)
	var slow []net.Conn
	for range 16 {
		slow = append(slow, slowBody(t, srv, maxCallBody))
	}
	// Wait until the 16 bodies hold more than 15 MiB between them.
	for deadline := time.Now().Add(5 * time.Second); a.bodies.TryAcquire(bodyBudget - 15<<20); {
		a.bodies.Release(bodyBudget - 15<<20)
		if time.Now().After(deadline) {
			t.Fatal("the slow bodies never took their share")
		}
		time.Sleep(5 * time.Millisecond)
	}
	resp, err := http.Post(srv.URL+"/v1/body", "application/json", strings.NewReader(`{"model":"m"}`))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(got) != `{"model":"m"}` {
		t.Fatalf("a small call beside 16 slow bodies: %d %s", resp.StatusCode, got)
	}
	// A slow body that goes away gives its share back.
	for _, c := range slow {
		c.Close()
	}
	for deadline := time.Now().Add(5 * time.Second); !a.bodies.TryAcquire(bodyBudget); {
		if time.Now().After(deadline) {
			t.Fatal("the closed bodies kept their share")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// A body must arrive within the read deadline; the call is refused with a row.
func TestBodyMustArriveInTime(t *testing.T) {
	a, ledger := testAPI()
	old := bodyTimeout
	t.Cleanup(func() { bodyTimeout = old }) // a cleanup, so it runs after the server has stopped
	bodyTimeout = 300 * time.Millisecond
	srv := bodyServer(t, a, 0)
	conn := slowBody(t, srv, 100)
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 400 || !strings.Contains(string(got), "did not arrive within 60 seconds") || resp.Header.Get(core.HeaderCallID) == "" {
		t.Fatalf("a body that never arrives: %d %s", resp.StatusCode, got)
	}
	ledger.mu.Lock()
	defer ledger.mu.Unlock()
	if len(ledger.rows) != 1 || ledger.rows[0].Status != "refused" || ledger.rows[0].ErrorKind != core.ErrBadRequest {
		t.Fatalf("rows = %+v", ledger.rows)
	}
}

// A media body's read deadline grows with its limit, 60 seconds for each 32 MiB: under a 100 MiB limit a body has
// four times the deadline, and one that never arrives is refused naming 240 seconds.
func TestMediaBodyDeadlineGrowsWithTheLimit(t *testing.T) {
	a, _ := testAPI()
	old := bodyTimeout
	t.Cleanup(func() { bodyTimeout = old }) // a cleanup, so it runs after the server has stopped
	bodyTimeout = 300 * time.Millisecond
	srv := httptest.NewServer(a.wrap(Route{Pattern: "POST /v1/body", Role: RoleNone, Format: FormatOpenAI, Handler: func(w http.ResponseWriter, r *http.Request) {
		if body, ok := a.readCallBodyLimit(w, r, FormatOpenAI, core.TypeTranscription, 100<<20); ok {
			_, _ = w.Write(body)
		}
	}}))
	t.Cleanup(srv.Close)
	answer := func(conn net.Conn) (int, string) {
		t.Helper()
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(got)
	}

	// The rest of the body comes after twice bodyTimeout, well inside four times it.
	conn := slowBody(t, srv, 2)
	time.Sleep(2 * bodyTimeout)
	if _, err := conn.Write([]byte("}")); err != nil {
		t.Fatal(err)
	}
	if status, got := answer(conn); status != 200 || got != "{}" {
		t.Fatalf("a media body slower than one step of the deadline: %d %s", status, got)
	}

	if status, got := answer(slowBody(t, srv, 100)); status != 400 || !strings.Contains(got, "did not arrive within 240 seconds") {
		t.Fatalf("a media body that never arrives: %d %s", status, got)
	}
}

// The read deadline ends with the read: a call that runs longer than it, after its body arrived, is not cut off.
func TestBodyDeadlineEndsWithTheRead(t *testing.T) {
	a, _ := testAPI()
	old := bodyTimeout
	t.Cleanup(func() { bodyTimeout = old }) // a cleanup, so it runs after the server has stopped
	bodyTimeout = 200 * time.Millisecond
	srv := bodyServer(t, a, 600*time.Millisecond)
	resp, err := http.Post(srv.URL+"/v1/body", "application/json", strings.NewReader(`{"model":"m"}`))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(got) != `{"model":"m"}` {
		t.Fatalf("a call longer than the read deadline: %d %s", resp.StatusCode, got)
	}
}

// C11: a handler behind wrap can flush what it wrote, as a streamed answer must.
func TestWrapLetsAHandlerFlush(t *testing.T) {
	a, _ := testAPI()
	var err error
	rt := Route{Pattern: "POST /v1/later", Role: RoleNone, Format: FormatOpenAI, Handler: func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("data: {}\n\n"))
		err = http.NewResponseController(w).Flush()
	}}
	rec := httptest.NewRecorder()
	a.wrap(rt).ServeHTTP(rec, httptest.NewRequest("POST", "/v1/later", nil))
	if err != nil || !rec.Flushed || rec.Body.String() != "data: {}\n\n" {
		t.Fatalf("flush through wrap: %v, flushed %v", err, rec.Flushed)
	}
}
