// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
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
	"github.com/Ken-Technology/bobr/internal/route"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/simple"
)

// walkRouter tries the first vendor of each tier of the effective route in turn, as the route engine will.
type walkRouter struct{}

func (walkRouter) Do(ctx context.Context, snap *core.Snapshot, res *core.Resolved, _ core.RouteHints, send core.Send, on func(core.Attempt)) error {
	var last error
	for i, tier := range res.Model.Route {
		t, err := simple.TargetFor(snap, res.ModelName, i, tier.Vendors[0])
		if err != nil {
			return err
		}
		att := send(ctx, t)
		on(att)
		if att.Err == nil {
			return nil
		}
		last = att.Err
	}
	return last
}

// capsThinking sends the level asked when the target accepts it, else the first level the target accepts.
type capsThinking struct{}

func (capsThinking) Map(caps core.Capabilities, asked core.ThinkingLevel) core.ThinkingLevel {
	if asked == core.ThinkingUnset || len(caps.ThinkingLevels) == 0 || slices.Contains(caps.ThinkingLevels, asked) {
		return asked
	}
	return caps.ThinkingLevels[0]
}

// put writes one registry object through the API.
func put(t *testing.T, srv *servertest.Server, kind, name, spec string) {
	t.Helper()
	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/"+kind+"/"+name, `{"spec":`+spec+`}`, core.HeaderReason, "test")
	if resp.StatusCode != 200 {
		t.Fatalf("put %s %s: %d %s", kind, name, resp.StatusCode, body)
	}
}

// twoVendors is the slice plus a second OpenAI-format vendor, fake-c, and the model small-2 routed fake-a
// then fake-c. fake-c's copy of the model accepts only the thinking level high. Operation support.two runs
// it with thinking low.
func twoVendors(t *testing.T, tweaks ...func(*api.Parts)) (srv *servertest.Server, a, c *fakevendor.Vendor) {
	t.Helper()
	srv, a = slice(t, tweaks...)
	c = fakevendor.Start(t)
	srv.MustCLI(t, "vendor", "add", "fake-c", "--adapter", "openai", "--base-url", c.URL+"/v1")
	srv.MustCLI(t, "vendor", "key", "set", "fake-c", "--value", "sk-fake-c")
	c.Key = "sk-fake-c"
	put(t, srv, "model", "small-2", `{"types":["chat"],"price":{"input":1,"output":2},"capabilities":{"thinking_levels":["low","medium","high"]},
		"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-small"}]},
		{"vendors":[{"vendor":"fake-c","vendor_model":"c-small","capabilities":{"thinking_levels":["high"]}}]}]}`)
	srv.MustCLI(t, "op", "add", "support.two", "--group", "support", "--model", "small-2", "--thinking", "low")
	return srv, a, c
}

// C42, test 1: a call with two attempts. Row ids, fell_back, the tier, the cost header, and that the answer
// to a call whose every attempt failed is the last attempt's, Retry-After included.
func TestTwoAttempts(t *testing.T) {
	srv, a, c := twoVendors(t, func(p *api.Parts) { p.Router = walkRouter{}; p.Thinking = capsThinking{} })
	two := []string{core.HeaderOperation, "support.two"}

	a.Script(fakevendor.Reply{Status: 429, RetryAfter: "9"})
	resp, body := chat(t, srv, sayHi, two...)
	if resp.StatusCode != 200 {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	id := resp.Header.Get(core.HeaderCallID)
	if resp.Header.Get(core.HeaderFellBack) != "true" || resp.Header.Get(core.HeaderVendor) != "fake-c" ||
		resp.Header.Get(core.HeaderCost) != "0.000022" || resp.Header.Get("Retry-After") != "" || resp.Header.Get(core.HeaderShouldRetry) != "" {
		t.Fatalf("headers = %v", resp.Header)
	}
	rows := rowsOf(t, srv, resp)
	slices.SortFunc(rows, func(x, y core.CallRow) int { return x.Attempt - y.Attempt })
	if len(rows) != 2 {
		t.Fatalf("rows = %+v", rows)
	}
	first, second := rows[0], rows[1]
	if first.ID != id || first.CallID != id || first.Attempt != 1 || first.FellBack || first.Tier != 0 || first.Vendor != "fake-a" ||
		first.VendorModel != "a-small" || first.Status != "error" || first.ErrorKind != core.ErrRateLimit || first.HTTPStatus != 429 ||
		first.CostUSD != 0 || first.CostSource != core.CostNone || first.FinishReason != "" || first.ThinkingSent != core.ThinkingLow {
		t.Fatalf("attempt 1 = %+v", first)
	}
	if second.ID == id || second.CallID != id || second.Attempt != 2 || !second.FellBack || second.Tier != 1 || second.Vendor != "fake-c" ||
		second.VendorModel != "c-small" || second.Status != "ok" || second.CostUSD != 0.000022 || second.CostSource != core.CostPriceTable ||
		second.FinishReason != "stop" || second.ThinkingAsked != core.ThinkingLow || second.ThinkingSent != core.ThinkingHigh {
		t.Fatalf("attempt 2 = %+v", second)
	}
	// The thinking level is mapped once per target: fake-a got what the model accepts, fake-c what its own copy does.
	var toA, toC map[string]any
	_ = json.Unmarshal(a.Requests()[0].Body, &toA)
	_ = json.Unmarshal(c.Requests()[0].Body, &toC)
	if toA["reasoning_effort"] != "low" || toC["reasoning_effort"] != "high" || toA["model"] != "a-small" || toC["model"] != "c-small" {
		t.Fatalf("vendor bodies: %s\n%s", a.Requests()[0].Body, c.Requests()[0].Body)
	}

	// Both attempts fail: the answer is the last attempt's, with its Retry-After and its vendor.
	a.Script(fakevendor.Reply{Status: 500})
	c.Script(fakevendor.Reply{Status: 429, RetryAfter: "7"})
	resp, body = chat(t, srv, sayHi, two...)
	wantOpenAIError(t, resp, body, 429, "rate_limit", "vendor fake-c: rate_limit: fake vendor error 429")
	if resp.Header.Get("Retry-After") != "7" || resp.Header.Get(core.HeaderVendor) != "fake-c" || resp.Header.Get(core.HeaderFellBack) != "true" ||
		resp.Header.Get(core.HeaderShouldRetry) != "false" || resp.Header.Get(core.HeaderCost) != "0" {
		t.Fatalf("headers = %v", resp.Header)
	}
	if rows := rowsOf(t, srv, resp); len(rows) != 2 {
		t.Fatalf("rows = %+v", rows)
	}

	// The tier filter of the calls list.
	resp, body = srv.Do(t, "GET", "/admin/v1/calls?tier=1", "")
	var list struct {
		Calls []core.CallRow `json:"calls"`
	}
	if err := json.Unmarshal(body, &list); err != nil || resp.StatusCode != 200 || len(list.Calls) != 2 || list.Calls[0].Vendor != "fake-c" || list.Calls[0].Tier != 1 {
		t.Fatalf("calls at tier 1: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/calls?tier=first", "")
	wantError(t, resp, body, 400, "invalid", "tier must be a whole number, 0 or more")
	if out := srv.MustCLI(t, "calls", "list", "--tier", "1", "--json"); strings.Count(out, `"tier": 1`) != 2 || strings.Contains(out, `"tier": 0`) {
		t.Fatalf("calls list --tier 1:\n%s", out)
	}
}

// A vendor order on the operation makes the route the call runs on, and a stray name is refused at the write.
func TestOperationVendorOrder(t *testing.T) {
	srv, a, c := twoVendors(t)
	put(t, srv, "operation", "support.c-first", `{"group":"support","type":"chat","settings":{"model":"small-2","vendors":["fake-c","fake-a"]}}`)
	resp, body := chat(t, srv, sayHi, core.HeaderOperation, "support.c-first")
	if resp.StatusCode != 200 || resp.Header.Get(core.HeaderVendor) != "fake-c" {
		t.Fatalf("%d %v %s", resp.StatusCode, resp.Header, body)
	}
	if row := oneRow(t, srv, resp); row.Vendor != "fake-c" || row.VendorModel != "c-small" || row.Tier != 0 || len(a.Requests()) != 0 || len(c.Requests()) != 1 {
		t.Fatalf("row = %+v", row)
	}
	resp, body = srv.Do(t, "PUT", "/admin/v1/objects/operation/support.stray",
		`{"spec":{"group":"support","type":"chat","settings":{"model":"small-1","vendors":["fake-c"]}}}`, core.HeaderReason, "test")
	wantError(t, resp, body, 400, "invalid", "vendors names fake-c, which is not in the route of model small-1")
}

// The route's type must be the operation's.
func TestOperationTypeMustMatchTheRoute(t *testing.T) {
	srv, fv := slice(t)
	put(t, srv, "operation", "docs.embed", `{"group":"support","type":"embedding"}`)
	resp, body := chat(t, srv, sayHi, core.HeaderOperation, "docs.embed")
	wantOpenAIError(t, resp, body, 400, "invalid", "operation docs.embed is an embedding operation, not chat")
	if row := oneRow(t, srv, resp); row.Status != "refused" || row.ErrorKind != core.ErrBadRequest || len(fv.Requests()) != 0 {
		t.Fatalf("row = %+v", row)
	}
}

// logBuffer collects log lines.
type logBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// noLedgerStore is a store whose ledger table cannot be written.
type noLedgerStore struct{ core.Store }

func (noLedgerStore) InsertCalls(context.Context, []core.CallRow) (int64, error) {
	return 0, errors.New("the ledger table is gone")
}

// C42, test 2, first half: a failed ledger insert never fails the call, and the warning names the call by
// its id and holds nothing of the request.
func TestLedgerFailureNeverFailsTheCall(t *testing.T) {
	logs := &logBuffer{}
	srv, _ := slice(t, func(p *api.Parts) {
		_ = p.Ledger.Close(context.Background()) // the writer Wire built; this test uses its own
		p.Ledger = simple.NewLedger(noLedgerStore{p.Store}, slog.New(slog.NewJSONHandler(logs, nil)))
	})
	resp, body := chat(t, srv, `{"model":"small-1","messages":[{"role":"user","content":"a private question"}]}`,
		core.HeaderTenant, "tenant-77", core.HeaderEntity, "entity-88")
	if resp.StatusCode != 200 || !strings.Contains(string(body), "Hello from the fake vendor.") {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	id := resp.Header.Get(core.HeaderCallID)
	var line map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(logs.String())), &line); err != nil {
		t.Fatalf("want one warning, got %q: %v", logs.String(), err)
	}
	if line["level"] != "WARN" || line["call_id"] != id || line["err"] != "the ledger table is gone" {
		t.Fatalf("warning = %v", line)
	}
	for _, private := range []string{"a private question", "tenant-77", "entity-88", "sk-fake-a", srv.AdminKey, "Hello from the fake vendor."} {
		if strings.Contains(logs.String(), private) {
			t.Fatalf("the warning holds %q: %s", private, logs.String())
		}
	}
}

// C42, test 2, second half: a caller that goes away still leaves its row, as canceled.
func TestCanceledCallStillWritesItsRow(t *testing.T) {
	srv, fv := slice(t)
	fv.Script(fakevendor.Reply{Delay: 5 * time.Second})
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "POST", srv.URL+"/v1/chat/completions", strings.NewReader(sayHi))
	req.Header.Set("Authorization", "Bearer "+srv.AdminKey)
	req.Header.Set(core.HeaderOperation, "support.reply")
	if resp, err := http.DefaultClient.Do(req); err == nil {
		resp.Body.Close()
		t.Fatalf("the canceled request got an answer: %d", resp.StatusCode)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		rows, _, err := srv.Store.ListCalls(context.Background(), "demo", core.CallFilter{Operation: "support.reply"})
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) == 1 {
			if r := rows[0]; r.Status != "error" || r.ErrorKind != core.ErrCanceled || r.Vendor != "fake-a" || r.ErrorMessage != "canceled" {
				t.Fatalf("row = %+v", r)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("no row for the canceled call after 5 seconds: %+v", rows)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// C42, test 3: usage and cost through the whole pipeline, for a cached answer, a reasoning answer, cache
// writes, and an answer the vendor billed that bobr turned into an error.
func TestUsageAndCostThroughThePipeline(t *testing.T) {
	srv, fv := slice(t)
	routeOneTier(t, srv)
	usageBody := func(content, finish, usage string) string {
		return `{"id":"chatcmpl-x","object":"chat.completion","model":"small-1","choices":[{"index":0,"message":{"role":"assistant","content":` +
			content + `},"finish_reason":"` + finish + `"}],"usage":` + usage + `}`
	}

	// Cached and reasoning tokens. The model has no cache price, so cached tokens bill at the input price
	// and the cost is an estimate: (60 + 40) x 1 + (10 + 20) x 2 per million.
	fv.Script(fakevendor.Reply{Usage: &fakevendor.Usage{Prompt: 100, Completion: 30, Cached: 40, Reasoning: 10}, FinishReason: "length"})
	resp, body := chat(t, srv, sayHi)
	if resp.StatusCode != 200 || resp.Header.Get(core.HeaderCost) != "0.00016" {
		t.Fatalf("%d cost %q %s", resp.StatusCode, resp.Header.Get(core.HeaderCost), body)
	}
	row := oneRow(t, srv, resp)
	if u := row.Usage; u.InputTokens != 60 || u.CacheReadTokens != 40 || u.ReasoningTokens != 10 || u.OutputTokens != 20 ||
		row.CostUSD != 0.00016 || row.CostSource != core.CostEstimate || row.FinishReason != "length" || row.Tier != 0 {
		t.Fatalf("cached row = %+v", row)
	}
	var raw map[string]any
	if err := json.Unmarshal(row.Usage.Raw, &raw); err != nil || raw["prompt_tokens"] != float64(100) {
		t.Fatalf("the vendor's usage object was not kept: %s", row.Usage.Raw)
	}
	// The caller reads the same numbers back, in OpenAI's terms, with what the vendor said beside the text.
	v := decode(t, body)
	if at(v, "usage", "prompt_tokens") != float64(100) || at(v, "usage", "prompt_tokens_details", "cached_tokens") != float64(40) ||
		at(v, "usage", "completion_tokens_details", "reasoning_tokens") != float64(10) || v["system_fingerprint"] != "fp_fake" ||
		v["service_tier"] != "default" || at(v, "choices").([]any)[0].(map[string]any)["finish_reason"] != "length" {
		t.Fatalf("answer = %s", body)
	}

	// Cache writes are their own class: 100 input, 900 written, billed at the input price as an estimate.
	fv.Script(fakevendor.Reply{Body: usageBody(`"ok"`, "stop", `{"prompt_tokens":1000,"completion_tokens":5,"prompt_tokens_details":{"cache_write_tokens":900}}`)})
	resp, body = chat(t, srv, sayHi)
	row = oneRow(t, srv, resp)
	if u := row.Usage; resp.StatusCode != 200 || u.InputTokens != 100 || u.CacheWriteTokens != 900 || row.CostUSD != 0.00101 || row.CostSource != core.CostEstimate {
		t.Fatalf("cache write row = %+v (%d %s)", row, resp.StatusCode, body)
	}
	if at(decode(t, body), "usage", "prompt_tokens_details", "cache_write_tokens") != float64(900) {
		t.Fatalf("answer = %s", body)
	}

	// An empty answer cut at the token limit: the vendor billed 50 prompt and 512 reasoning tokens. bobr
	// answers an error, and the row and the cost header still say what was spent.
	fv.Script(fakevendor.Reply{Body: usageBody(`""`, "length", `{"prompt_tokens":50,"completion_tokens":512,"completion_tokens_details":{"reasoning_tokens":512}}`)})
	resp, body = chat(t, srv, sayHi)
	wantOpenAIError(t, resp, body, 502, "empty_output", "vendor fake-a: empty_output: the vendor's answer has no text")
	if resp.Header.Get(core.HeaderCost) != "0.001074" {
		t.Fatalf("cost header %q", resp.Header.Get(core.HeaderCost))
	}
	row = oneRow(t, srv, resp)
	if row.Status != "error" || row.ErrorKind != core.ErrEmptyOutput || row.HTTPStatus != 200 || row.Usage.InputTokens != 50 ||
		row.Usage.ReasoningTokens != 512 || row.CostUSD != 0.001074 || row.CostSource != core.CostPriceTable || row.HasCapture {
		t.Fatalf("billed error row = %+v", row)
	}

	// A refusal is billed too.
	fv.Script(fakevendor.Reply{Body: `{"id":"x","model":"small-1","choices":[{"index":0,"message":{"role":"assistant","content":null,
		"refusal":"I can't help with that."},"finish_reason":"stop"}],"usage":{"prompt_tokens":20,"completion_tokens":7}}`})
	resp, body = chat(t, srv, sayHi)
	wantOpenAIError(t, resp, body, 400, "refused", "")
	if row = oneRow(t, srv, resp); row.ErrorKind != core.ErrRefused || row.Usage.InputTokens != 20 || row.Usage.OutputTokens != 7 || row.CostUSD != 0.000034 {
		t.Fatalf("refusal row = %+v", row)
	}
}

// C42, test 4: a call refused before the pipeline still carries a call id and leaves one refused row.
func TestRefusalsBeforeTheCallLeaveARow(t *testing.T) {
	srv, fv := slice(t)
	refused := func(resp *http.Response, kind core.ErrorKind, message string) core.CallRow {
		t.Helper()
		row := oneRow(t, srv, resp)
		if row.Status != "refused" || row.ErrorKind != kind || row.ErrorMessage != message || row.Vendor != "" ||
			row.Type != core.TypeChat || row.CostSource != core.CostNone || resp.Header.Get(core.HeaderShouldRetry) != "false" {
			t.Fatalf("row = %+v, x-should-retry %q", row, resp.Header.Get(core.HeaderShouldRetry))
		}
		return row
	}

	resp, body := chat(t, srv, `{"model":"small-1","stream":true,"messages":[{"role":"user","content":"hi"}]}`, core.HeaderTenant, "t1")
	wantOpenAIError(t, resp, body, 400, "invalid", "streaming arrives in a later release")
	if row := refused(resp, core.ErrBadRequest, "streaming arrives in a later release"); row.Operation != "support.reply" || row.Model != "small-1" || row.Tenant != "t1" {
		t.Fatalf("row = %+v", row)
	}

	big := `{"model":"small-1","messages":[{"role":"user","content":"` + strings.Repeat("x", 33<<20) + `"}]}`
	resp, body = chat(t, srv, big)
	wantOpenAIError(t, resp, body, 413, "invalid", "the body is larger than 32 MiB")
	refused(resp, core.ErrBadRequest, "the body is larger than 32 MiB")

	resp, body = chat(t, srv, `{"model":"small-1","messages":[{"role":"user","content":"hi"}],"logprobs":true}`)
	wantOpenAIError(t, resp, body, 400, "invalid", "logprobs arrive in a later release")
	refused(resp, core.ErrBadRequest, "logprobs arrive in a later release")

	// The call's own values are bounded; a refused value is not stored on the row.
	resp, body = chat(t, srv, sayHi, core.HeaderTenant, strings.Repeat("t", 257))
	wantOpenAIError(t, resp, body, 400, "invalid", "X-Bobr-Tenant must be at most 256 bytes of valid UTF-8, with no control characters")
	if row := refused(resp, core.ErrBadRequest, "X-Bobr-Tenant must be at most 256 bytes of valid UTF-8, with no control characters"); row.Tenant != "" {
		t.Fatalf("the refused tenant was stored: %d bytes", len(row.Tenant))
	}
	resp, body = chat(t, srv, sayHi, core.HeaderEntity, "a\tb")
	wantOpenAIError(t, resp, body, 400, "invalid", "X-Bobr-Entity must be at most 256 bytes of valid UTF-8, with no control characters")
	resp, body = chat(t, srv, `{"model":"small\u0000-1","messages":[{"role":"user","content":"hi"}]}`)
	wantOpenAIError(t, resp, body, 400, "invalid", "model must be at most 256 bytes of valid UTF-8, with no control characters")
	if row := oneRow(t, srv, resp); row.Model != "" {
		t.Fatalf("the refused model was stored: %q", row.Model)
	}
	// A byte that is not UTF-8 is refused before any vendor bills the call, and the row is still written.
	resp, body = chat(t, srv, sayHi, core.HeaderTenant, "a\xff")
	wantOpenAIError(t, resp, body, 400, "invalid", "X-Bobr-Tenant must be at most 256 bytes of valid UTF-8, with no control characters")
	if row := refused(resp, core.ErrBadRequest, "X-Bobr-Tenant must be at most 256 bytes of valid UTF-8, with no control characters"); row.Tenant != "" {
		t.Fatalf("the refused tenant was stored: %q", row.Tenant)
	}

	// A call that has passed through more than 2 bobr gateways is a loop.
	resp, body = chat(t, srv, sayHi, core.HeaderHop, "3")
	wantOpenAIError(t, resp, body, 508, "loop", "")
	refused(resp, core.ErrBadRequest, "the call passed through more than 2 bobr gateways; a vendor's base URL points back at bobr")

	if n := len(fv.Requests()); n != 0 {
		t.Fatalf("the vendor got %d requests", n)
	}
	// The key check comes first: its 401 has no call id and leaves no row.
	resp, _ = chat(t, srv, `{"stream":true}`, "Authorization", "")
	if resp.StatusCode != 401 || resp.Header.Get(core.HeaderCallID) != "" {
		t.Fatalf("401: %d %v", resp.StatusCode, resp.Header)
	}
}

// A vendor's NUL bytes never cost a row: the text columns are cleaned before the insert.
func TestVendorBytesNeverLoseTheRow(t *testing.T) {
	srv, fv := slice(t)
	fv.Script(fakevendor.Reply{Body: `{"id":"x","model":"small-1","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},
		"finish_reason":"stop\u0000"}],"usage":{"prompt_tokens":12,"completion_tokens":5}}`})
	resp, body := chat(t, srv, sayHi)
	if resp.StatusCode != 200 {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	if row := oneRow(t, srv, resp); row.FinishReason != "stop" || row.CostUSD != 0.000022 {
		t.Fatalf("row = %+v", row)
	}
	fv.Script(fakevendor.Reply{Status: 400, Body: `{"error":{"message":"bad\u0000 input"}}`})
	resp, body = chat(t, srv, sayHi)
	wantOpenAIError(t, resp, body, 400, "bad_request", "")
	if row := oneRow(t, srv, resp); row.ErrorKind != core.ErrBadRequest || row.ErrorMessage != "bad input" {
		t.Fatalf("row = %+v", row)
	}
}

// DS16: two attempts the vendors billed. The cost header is their sum, and equals the rows.
func TestTwoPricedAttempts(t *testing.T) {
	srv, a, _ := twoVendors(t, func(p *api.Parts) { p.Router = walkRouter{}; p.Thinking = capsThinking{} })
	// fake-a bills 50 prompt and 512 reasoning tokens for an empty answer; fake-c answers (12 and 5).
	a.Script(fakevendor.Reply{Body: `{"id":"x","model":"a-small","choices":[{"index":0,"message":{"role":"assistant","content":""},
		"finish_reason":"length"}],"usage":{"prompt_tokens":50,"completion_tokens":512,"completion_tokens_details":{"reasoning_tokens":512}}}`})
	resp, body := chat(t, srv, sayHi, core.HeaderOperation, "support.two")
	if resp.StatusCode != 200 || resp.Header.Get(core.HeaderFellBack) != "true" {
		t.Fatalf("%d %v %s", resp.StatusCode, resp.Header, body)
	}
	rows := rowsOf(t, srv, resp)
	slices.SortFunc(rows, func(x, y core.CallRow) int { return x.Attempt - y.Attempt })
	if len(rows) != 2 || rows[0].ErrorKind != core.ErrEmptyOutput || rows[0].CostUSD != 0.001074 || rows[0].CostSource != core.CostPriceTable ||
		rows[1].Status != "ok" || rows[1].CostUSD != 0.000022 {
		t.Fatalf("rows = %+v", rows)
	}
	header, err := strconv.ParseFloat(resp.Header.Get(core.HeaderCost), 64)
	if err != nil || resp.Header.Get(core.HeaderCost) != "0.001096" || header != math.Round((rows[0].CostUSD+rows[1].CostUSD)*1e9)/1e9 {
		t.Fatalf("X-Bobr-Cost %q, rows %v and %v", resp.Header.Get(core.HeaderCost), rows[0].CostUSD, rows[1].CostUSD)
	}
}

// Every vendor request counts the gateways the call has passed, so a loop ends.
func TestHopHeaderIsCountedAndSent(t *testing.T) {
	srv, fv := slice(t)
	for sent, want := range map[string]string{"": "1", "2": "3", "many": "1"} {
		resp, body := chat(t, srv, sayHi, core.HeaderHop, sent)
		if resp.StatusCode != 200 {
			t.Fatalf("hop %q: %d %s", sent, resp.StatusCode, body)
		}
		reqs := fv.Requests()
		if got := reqs[len(reqs)-1].Header.Get(core.HeaderHop); got != want {
			t.Errorf("hop %q in: the vendor got %q, want %q", sent, got, want)
		}
	}
}

// C42, test 5: a vendor whose secret is missing gets no key, and its 401 is an auth failure of the vendor,
// answered 502 with bobr's own words.
func TestMissingVendorSecret(t *testing.T) {
	logs := &logBuffer{}
	srv := servertest.Start(t, func(p *api.Parts) {
		p.Log = slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	})
	fv := fakevendor.Start(t)
	fv.Key = "sk-fake-a"
	srv.MustCLI(t, "vendor", "add", "fake-a", "--adapter", "openai", "--base-url", fv.URL+"/v1") // and no `vendor key set`
	srv.MustCLI(t, "model", "add", "small-1", "--tier", "fake-a", "--price-input", "1", "--price-output", "2")
	srv.MustCLI(t, "group", "add", "support")
	srv.MustCLI(t, "op", "add", "support.reply", "--group", "support", "--model", "small-1")

	resp, body := chat(t, srv, `{"model":"small-1","messages":[{"role":"user","content":"a private question"}]}`)
	wantOpenAIError(t, resp, body, 502, "auth", "vendor fake-a: auth: the vendor did not accept the key bobr holds for it")
	got := fv.Requests()
	if len(got) != 1 || got[0].Header.Get("Authorization") != "" {
		t.Fatalf("vendor requests: %d, Authorization %q", len(got), got[0].Header.Get("Authorization"))
	}
	row := oneRow(t, srv, resp)
	if row.Status != "error" || row.ErrorKind != core.ErrAuth || row.HTTPStatus != 401 || row.ErrorMessage != "fake vendor error 401" || row.CostSource != core.CostNone {
		t.Fatalf("row = %+v", row)
	}
	for _, private := range []string{"a private question", srv.AdminKey, "sk-fake-a"} {
		if strings.Contains(logs.String(), private) {
			t.Fatalf("the log holds %q:\n%s", private, logs.String())
		}
	}
	if !strings.Contains(logs.String(), `"route":"POST /v1/chat/completions","status":502`) {
		t.Fatalf("the log has no line for the call:\n%s", logs.String())
	}
}

// A vendor that echoes the key it was sent never gets it into the ledger, the answer or the log.
func TestVendorKeyNeverLeavesBobr(t *testing.T) {
	logs := &logBuffer{}
	// simple.Gate: the gate would skip fake-a for 5 minutes after the auth failure, and the second call must reach it.
	srv, fv := slice(t, func(p *api.Parts) {
		p.Log = slog.New(slog.NewJSONHandler(logs, nil))
		p.Gate = simple.Gate{}
		p.Router = route.New(p.Gate)
	})
	routeOneTier(t, srv)
	fv.Script(
		fakevendor.Reply{Status: 401, Body: `{"error":{"message":"Incorrect API key provided: sk-fake-a. Find yours at example.com.","code":"invalid_api_key"}}`},
		fakevendor.Reply{Status: 500, Body: `{"error":{"message":"upstream said: Bearer sk-fake-a was refused"}}`},
	)
	resp, body := chat(t, srv, sayHi)
	wantOpenAIError(t, resp, body, 502, "auth", "vendor fake-a: auth: the vendor did not accept the key bobr holds for it")
	if row := oneRow(t, srv, resp); row.ErrorMessage != "Incorrect API key provided: [vendor key]. Find yours at example.com." {
		t.Fatalf("row message = %q", row.ErrorMessage)
	}
	resp, body = chat(t, srv, sayHi)
	wantOpenAIError(t, resp, body, 502, "server_error", "vendor fake-a: server_error: upstream said: Bearer [vendor key] was refused")
	if row := oneRow(t, srv, resp); strings.Contains(row.ErrorMessage, "sk-fake-a") {
		t.Fatalf("row message = %q", row.ErrorMessage)
	}
	if strings.Contains(logs.String(), "sk-fake-a") {
		t.Fatalf("the log holds the vendor key:\n%s", logs.String())
	}
}

// A vendor that cannot be reached is named, and its address is not.
func TestUnreachableVendorHidesItsAddress(t *testing.T) {
	srv := servertest.Start(t)
	srv.MustCLI(t, "vendor", "add", "fake-a", "--adapter", "openai", "--base-url", "http://127.0.0.1:9/v1")
	srv.MustCLI(t, "model", "add", "small-1", "--tier", "fake-a")
	srv.MustCLI(t, "group", "add", "support")
	srv.MustCLI(t, "op", "add", "support.reply", "--group", "support", "--model", "small-1")
	resp, body := chat(t, srv, sayHi)
	wantOpenAIError(t, resp, body, 502, "server_error", "vendor fake-a: server_error: connection failed")
	if row := oneRow(t, srv, resp); row.ErrorMessage != "connection failed" || strings.Contains(string(body), "127.0.0.1") {
		t.Fatalf("row %+v, body %s", row, body)
	}
}

// Only the route says what tier a call is billed at: the caller's own service_tier never reaches the vendor.
func TestCallerCannotSetTheServiceTier(t *testing.T) {
	srv, fv := slice(t)
	resp, body := chat(t, srv, `{"model":"small-1","service_tier":"priority","user":"u-1","messages":[{"role":"user","content":"hi"}]}`)
	if resp.StatusCode != 200 {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	var sent map[string]any
	_ = json.Unmarshal(fv.Requests()[0].Body, &sent)
	if _, has := sent["service_tier"]; has || sent["user"] != "u-1" {
		t.Fatalf("vendor body = %s", fv.Requests()[0].Body)
	}
}

// The gate holding a call back is the one failure worth sending again, and the header says so.
func TestShouldRetryHeader(t *testing.T) {
	held, _ := slice(t, func(p *api.Parts) { p.Gate = refuseGate{}; p.Router = simple.Router{Gate: p.Gate} })
	resp, _ := chat(t, held, sayHi)
	if resp.StatusCode != 503 || resp.Header.Get(core.HeaderShouldRetry) != "true" || resp.Header.Get("Retry-After") != "3" {
		t.Fatalf("held back: %d %v", resp.StatusCode, resp.Header)
	}
	// simple.Gate: the gate would open the circuit for 2 seconds on the 429, and the third call must reach the vendor.
	srv, fv := slice(t, func(p *api.Parts) { p.Gate = simple.Gate{}; p.Router = route.New(p.Gate) })
	routeOneTier(t, srv)
	fv.Script(fakevendor.Reply{Status: 500}, fakevendor.Reply{Status: 429, RetryAfter: "2"})
	for _, status := range []int{502, 429} {
		if resp, _ := chat(t, srv, sayHi); resp.StatusCode != status || resp.Header.Get(core.HeaderShouldRetry) != "false" {
			t.Fatalf("vendor failure: %d, x-should-retry %q", resp.StatusCode, resp.Header.Get(core.HeaderShouldRetry))
		}
	}
	if resp, _ := chat(t, srv, sayHi); resp.StatusCode != 200 || resp.Header.Get(core.HeaderShouldRetry) != "" {
		t.Fatalf("success: %d, x-should-retry %q", resp.StatusCode, resp.Header.Get(core.HeaderShouldRetry))
	}
}

// cacheKeyRouter records the cache key the pipeline hands the router.
type cacheKeyRouter struct {
	simple.Router
	key *atomic.Value
}

func (r cacheKeyRouter) Do(ctx context.Context, snap *core.Snapshot, res *core.Resolved, h core.RouteHints, send core.Send, on func(core.Attempt)) error {
	r.key.Store(h.CacheKey)
	return r.Router.Do(ctx, snap, res, h, send, on)
}

func TestRouterGetsTheCacheKey(t *testing.T) {
	key := &atomic.Value{}
	srv, _ := slice(t, func(p *api.Parts) { p.Router = cacheKeyRouter{Router: simple.Router{Gate: p.Gate}, key: key} })
	if resp, body := chat(t, srv, `{"model":"small-1","prompt_cache_key":"k1","messages":[{"role":"user","content":"hi"}]}`); resp.StatusCode != 200 {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	if key.Load() != "k1" {
		t.Fatalf("the router got cache key %v", key.Load())
	}
	if resp, body := chat(t, srv, sayHi); resp.StatusCode != 200 || key.Load() != "" {
		t.Fatalf("no cache marks: %d %s, key %v", resp.StatusCode, body, key.Load())
	}
}

// One pipeline for every call type: a call that is not a chat passes Do, and gets the same resolution,
// key, hop header, ledger row and pricing. Do keeps its own answer.
func TestCallWithDo(t *testing.T) {
	srv, fv := slice(t)
	put(t, srv, "model", "embed-1", `{"types":["embedding"],"price":{"input":0.5},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"e-1"}]}]}`)
	put(t, srv, "operation", "docs.embed", `{"group":"support","type":"embedding","settings":{"model":"embed-1"}}`)
	a := api.New(srv.Parts)
	in := api.CallInput{Principal: core.Principal{Project: "demo", Name: "admin", Kind: "key", Role: core.RoleAdmin},
		Operation: "docs.embed", Type: core.TypeEmbedding, Tenant: "t1"}

	var got core.Target
	in.Do = func(_ context.Context, ad core.Adapter, t core.Target) (core.Usage, error) {
		got = t
		if ad.Name() != "openai" {
			return core.Usage{}, errors.New("wrong adapter")
		}
		return core.Usage{InputTokens: 2_000_000}, nil
	}
	res := a.Call(context.Background(), in)
	if res.Err != nil || res.Response != nil || res.Vendor != "fake-a" || res.CostUSD != 1 || res.Resolved.Type != core.TypeEmbedding {
		t.Fatalf("result = %+v", res)
	}
	if got.APIKey != "sk-fake-a" || got.VendorModel != "e-1" || got.Headers[core.HeaderHop] != "1" || len(fv.Requests()) != 0 {
		t.Fatalf("target = %+v", got)
	}
	srv.Settle(t)
	rows, _, err := srv.Store.ListCalls(context.Background(), "demo", core.CallFilter{CallID: res.CallID})
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows: %+v %v", rows, err)
	}
	if r := rows[0]; r.Type != core.TypeEmbedding || r.Status != "ok" || r.Usage.InputTokens != 2_000_000 || r.CostUSD != 1 ||
		r.ThinkingAsked != "" || r.ThinkingSent != "" || r.FinishReason != "" || r.HasCapture || r.Tenant != "t1" || r.Model != "embed-1" {
		t.Fatalf("row = %+v", r)
	}

	// A failure Do reports keeps the usage it returns beside it, and an error that is not a vendor's is bobr's own.
	in.Do = func(context.Context, core.Adapter, core.Target) (core.Usage, error) {
		return core.Usage{InputTokens: 1_000_000}, &core.VendorError{Kind: core.ErrBadOutput, HTTPStatus: 200, Message: "no vectors"}
	}
	res = a.Call(context.Background(), in)
	var ve *core.VendorError
	if !errors.As(res.Err, &ve) || ve.Kind != core.ErrBadOutput || res.CostUSD != 0.5 {
		t.Fatalf("billed failure: %+v", res)
	}
	in.Do = func(context.Context, core.Adapter, core.Target) (core.Usage, error) {
		return core.Usage{}, errors.New("boom")
	}
	if res = a.Call(context.Background(), in); !errors.As(res.Err, &ve) || ve.Kind != core.ErrServer || ve.Message != "bobr: boom" {
		t.Fatalf("plain error: %+v", res)
	}

	// The chat route refuses the embedding operation; a chat operation refuses an embedding call.
	in.Operation, in.Do = "support.reply", func(context.Context, core.Adapter, core.Target) (core.Usage, error) { return core.Usage{}, nil }
	if res = a.Call(context.Background(), in); !errors.Is(res.Err, core.ErrInvalid) || res.Err.Error() != "operation support.reply is a chat operation, not embedding" {
		t.Fatalf("type mismatch: %v", res.Err)
	}
}

// A secret is a header value: a line break in it would be a second header.
func TestSecretWithControlCharacters(t *testing.T) {
	srv := servertest.Start(t)
	resp, body := srv.Do(t, "PUT", "/admin/v1/secrets/fake-a", `{"value":"sk-live\n"}`, core.HeaderReason, "test")
	wantError(t, resp, body, 400, "invalid", "value must not hold control characters, such as a line break at its end")
	if _, err := srv.Store.GetSecret(context.Background(), "demo", "fake-a"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("the refused secret was stored: %v", err)
	}
}
