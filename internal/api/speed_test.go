// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"math"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/adapter/anthropic"
	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// fastModel is small-1 with tier 0 vendor fast in fast mode, at the fast rate (input 8, output 40), and tier 1
// vendor standard at the standard speed, on the model's price (input 1, output 2). A vendor is on a lane once in a
// model's route, so the standard tier is another vendor.
func fastModel(fast, standard string) string {
	return `{"spec":{"types":["chat"],"price":{"input":1,"output":2},"capabilities":{"thinking_levels":["low","medium","high"]},"route":[` +
		`{"vendors":[{"vendor":"` + fast + `","vendor_model":"small-1","speed":"fast","price":{"input":8,"output":40}}]},` +
		`{"vendors":[{"vendor":"` + standard + `","vendor_model":"small-1"}]}]}}`
}

// The cost of the fake's default answer (12 prompt and 5 completion tokens) at the fast rate.
const fastCostUSD = 12*8e-6 + 5*40e-6

// newFastSetup is the slice (fake-a on a, fake-b on b) and vendor claude: anthropic on Anthropic's own API, the only
// anthropic host that takes a fast entry, whose calls the server's anthropic adapter sends to b. fake-a's dialect
// takes fast mode as an AI-SDK gateway does.
func newFastSetup(t *testing.T) *flexSetup {
	t.Helper()
	a, b := fakevendor.Start(t), fakevendor.Start(t)
	to, err := url.Parse(b.URL)
	if err != nil {
		t.Fatal(err)
	}
	srv := servertest.Start(t, func(p *api.Parts) {
		p.Adapters["anthropic"] = anthropic.New(&http.Client{Transport: hostTo{to}})
	})
	s := &flexSetup{srv: srv, a: a, b: b}
	s.srv.RegisterSlice(t, s.a, s.b)
	s.srv.MustCLI(t, "vendor", "add", "claude", "--adapter", "anthropic", "--base-url", "https://api.anthropic.com")
	s.srv.MustCLI(t, "set", "vendor", "fake-a", "--patch", `{"dialect":{"speed":"provider_options"}}`, "--reason", "test: the host's fast mode")
	return s
}

// hostTo sends every request to the test server u, whatever host it names.
type hostTo struct{ u *url.URL }

func (h hostTo) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.URL.Scheme, r.URL.Host, r.Host = h.u.Scheme, h.u.Host, h.u.Host
	return http.DefaultTransport.RoundTrip(r)
}

// wantRow fails unless row is ok at vendor, costs usd from source, and has the fact speed (none for "").
func wantRow(t *testing.T, row core.CallRow, vendor string, usd float64, source core.CostSource, speed string) {
	t.Helper()
	if row.Vendor != vendor || row.Status != "ok" || row.CostSource != source || math.Abs(row.CostUSD-usd) > 1e-12 ||
		row.Usage.Facts[core.FactSpeed] != speed {
		t.Errorf("row %s %s %g %s facts %v, want %s ok at %g from %s, speed %q", row.Vendor, row.Status, row.CostUSD,
			row.CostSource, row.Usage.Facts, vendor, usd, source, speed)
	}
}

// fastRow is the one ledger row of a call.
func fastRow(t *testing.T, s *flexSetup, callID string) core.CallRow {
	t.Helper()
	rows := s.rows(t, callID)
	if len(rows) != 1 {
		t.Fatalf("call %s: %d rows, want 1: %+v", callID, len(rows), rows)
	}
	return rows[0]
}

// fastChat sends body to the OpenAI-format route on support.reply and fails unless vendor answers it 200.
func fastChat(t *testing.T, s *flexSetup, body, vendor string) (callID string) {
	t.Helper()
	resp, out := s.srv.Do(t, "POST", "/v1/chat/completions", body, core.HeaderOperation, "support.reply")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != vendor {
		t.Fatalf("answer %d from %q, want 200 from %s: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), vendor, out)
	}
	return resp.Header.Get(core.HeaderCallID)
}

// A fast route entry on Anthropic's own API sends speed fast, and the answer says it ran fast, so the ledger charges
// the call at the entry's price, the fast rate, not the model's, and its row says speed fast.
func TestFastEntryBillsTheFastRate(t *testing.T) {
	s := newFastSetup(t)
	s.putModel(t, "small-1", fastModel("claude", "fake-a"))
	resp, out := s.call(t, "support.reply", 0)
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "claude" {
		t.Fatalf("answer %d from %q: %+v", resp.StatusCode, resp.Header.Get(core.HeaderVendor), out)
	}
	if math.Abs(out.CostUSD-fastCostUSD) > 1e-12 {
		t.Errorf("cost_usd %g, want the fast rate's %g", out.CostUSD, fastCostUSD)
	}
	wantRow(t, fastRow(t, s, out.CallID), "claude", fastCostUSD, core.CostPriceTable, core.SpeedFast)
	reqs := s.b.Requests()
	if len(reqs) != 1 || !strings.Contains(string(reqs[0].Body), `"speed":"fast"`) {
		t.Fatalf("claude saw %d requests, want one with speed fast: %+v", len(reqs), reqs)
	}
}

// A fast entry goes only on a vendor whose adapter can send it: an openai vendor needs the dialect's speed, and an
// anthropic vendor must be Anthropic's own API, which another host that speaks its Messages API is not. Then a
// streamed call sends the gateway's options, fast or fail, and the answer's last chunk says it ran fast: the ledger
// charges the fast rate.
func TestFastEntryNeedsAHostThatTakesIt(t *testing.T) {
	s := newFastSetup(t)
	s.srv.MustCLI(t, "vendor", "add", "plain", "--adapter", "openai", "--base-url", s.a.URL+"/v1")
	for vendor, why := range map[string]string{
		"fake-b": "; only Anthropic's own API, https://api.anthropic.com, takes its speed",
		"plain":  "; a host that has a fast mode says how it takes it in its dialect's speed",
	} {
		resp, body := s.srv.Do(t, "PUT", "/admin/v1/objects/model/small-1", fastModel(vendor, "fake-a"), core.HeaderReason, "test: a fast entry")
		if resp.StatusCode == http.StatusOK || !strings.Contains(string(body), "cannot send speed fast"+why) {
			t.Errorf("a fast entry on %s: %d %s, want refused", vendor, resp.StatusCode, body)
		}
	}

	s.putModel(t, "small-1", fastModel("fake-a", "fake-b"))
	callID := fastChat(t, s, `{"model":"small-1","stream":true,"messages":[{"role":"user","content":"Say hi"}]}`, "fake-a")
	reqs := flexChats(s.a)
	if len(reqs) != 1 {
		t.Fatalf("fake-a saw %d chat requests, want 1", len(reqs))
	}
	var sent struct {
		Stream          bool `json:"stream"`
		ProviderOptions struct {
			Gateway map[string]any `json:"gateway"`
		} `json:"providerOptions"`
	}
	if err := json.Unmarshal(reqs[0].Body, &sent); err != nil {
		t.Fatal(err)
	}
	if !sent.Stream || sent.ProviderOptions.Gateway["speed"] != "fast" || sent.ProviderOptions.Gateway["allowFallbackFromFast"] != false {
		t.Errorf("fake-a got %s, want a stream with providerOptions.gateway speed fast and allowFallbackFromFast false", reqs[0].Body)
	}
	wantRow(t, fastRow(t, s, callID), "fake-a", fastCostUSD, core.CostPriceTable, core.SpeedFast)
}

// An AI-SDK gateway's answer to a fast entry, in the shape the gateway sends it (fakevendor.GatewayChat): the
// provider_metadata that says the speed sits inside the choice, and a stream's last chunk carries it with the finish
// reason and the usage. The call bills the entry's fast price from the price table and its row says speed fast,
// streamed or not, also when the answer carries no provider_metadata at all: the call asked for fast or nothing, and
// a host that will not serve it fast answers a 4xx (TestFastEntryDeclinedMovesOn). An answer that says it ran at the
// standard speed bills the model's price. The gateway's own usage.cost is not read on a vendor without cost_field.
// A money rule.
func TestFastEntryBillsTheGatewaysAnswer(t *testing.T) {
	s := newFastSetup(t)
	s.putModel(t, "small-1", fastModel("fake-a", "claude"))
	for _, c := range []struct {
		name, speed string // speed is the one the answer says, "" for no provider_metadata
		stream      bool
		usd         float64
		want        string
	}{
		{"stream", core.SpeedFast, true, fastCostUSD, core.SpeedFast},
		{"stream, no provider_metadata", "", true, fastCostUSD, core.SpeedFast},
		{"stream at the standard speed", core.SpeedStandard, true, syncCostUSD, core.SpeedStandard},
		{"chat", core.SpeedFast, false, fastCostUSD, core.SpeedFast},
		{"chat, no provider_metadata", "", false, fastCostUSD, core.SpeedFast},
		{"chat at the standard speed", core.SpeedStandard, false, syncCostUSD, core.SpeedStandard},
	} {
		body := `{"model":"small-1","messages":[{"role":"user","content":"Say hi"}]}`
		reply := fakevendor.Reply{Body: fakevendor.GatewayChat(false, c.speed)}
		if c.stream {
			body = `{"model":"small-1","stream":true,"messages":[{"role":"user","content":"Say hi"}]}`
			reply = fakevendor.Reply{Stream: &fakevendor.StreamReply{Raw: fakevendor.GatewayChat(true, c.speed)}}
		}
		s.a.Script(reply)
		callID := fastChat(t, s, body, "fake-a")
		t.Run(c.name, func(t *testing.T) {
			wantRow(t, fastRow(t, s, callID), "fake-a", c.usd, core.CostPriceTable, c.want)
		})
	}
}

// A fast entry whose answer says it ran at the standard speed, as a host that broke the fast-or-fail request would,
// bills at the model's price, the standard rate, streamed or not, and its row says speed standard. A cost the vendor
// reports still wins, whatever the speed, and is read from the gateway's own answer, streamed or not. A money rule.
func TestFastEntryServedStandardBillsStandard(t *testing.T) {
	s := newFastSetup(t)
	for _, c := range []struct{ name, model, vendor, body string }{
		{"anthropic", fastModel("claude", "fake-a"), "claude", `{"model":"small-1","messages":[{"role":"user","content":"Say hi"}]}`},
		{"anthropic stream", fastModel("claude", "fake-a"), "claude", `{"model":"small-1","stream":true,"messages":[{"role":"user","content":"Say hi"}]}`},
		{"gateway", fastModel("fake-a", "claude"), "fake-a", `{"model":"small-1","messages":[{"role":"user","content":"Say hi"}]}`},
		{"gateway stream", fastModel("fake-a", "claude"), "fake-a", `{"model":"small-1","stream":true,"messages":[{"role":"user","content":"Say hi"}]}`},
	} {
		s.putModel(t, "small-1", c.model)
		if c.vendor == "claude" {
			s.b.Script(fakevendor.Reply{Speed: "standard"})
		} else {
			s.a.Script(fakevendor.Reply{Speed: "standard"})
		}
		callID := fastChat(t, s, c.body, c.vendor)
		t.Run(c.name, func(t *testing.T) {
			wantRow(t, fastRow(t, s, callID), c.vendor, syncCostUSD, core.CostPriceTable, core.SpeedStandard)
		})
	}

	// The gateway reports its cost: that cost is the row's, whatever the speed.
	s.srv.MustCLI(t, "set", "vendor", "fake-a", "--patch", `{"dialect":{"speed":"provider_options","cost_field":"openrouter"}}`, "--reason", "test: the host's cost")
	s.putModel(t, "small-1", fastModel("fake-a", "claude"))
	cost := 0.004
	for _, speed := range []string{"standard", ""} {
		s.a.Script(fakevendor.Reply{Speed: speed, Usage: &fakevendor.Usage{Prompt: 12, Completion: 5, Cost: &cost}})
		callID := fastChat(t, s, `{"model":"small-1","messages":[{"role":"user","content":"Say hi"}]}`, "fake-a")
		want := map[string]string{"standard": core.SpeedStandard, "": core.SpeedFast}[speed]
		wantRow(t, fastRow(t, s, callID), "fake-a", cost, core.CostVendorReported, want)
	}
	for _, stream := range []bool{false, true} {
		body := `{"model":"small-1","messages":[{"role":"user","content":"Say hi"}]}`
		reply := fakevendor.Reply{Body: fakevendor.GatewayChat(false, core.SpeedFast)}
		if stream {
			body = `{"model":"small-1","stream":true,"messages":[{"role":"user","content":"Say hi"}]}`
			reply = fakevendor.Reply{Stream: &fakevendor.StreamReply{Raw: fakevendor.GatewayChat(true, core.SpeedFast)}}
		}
		s.a.Script(reply)
		callID := fastChat(t, s, body, "fake-a")
		wantRow(t, fastRow(t, s, callID), "fake-a", 0.000296, core.CostVendorReported, core.SpeedFast)
	}
}

// A caller cannot run a call in fast mode, on another model or on other providers: its top-level speed, a model
// maker's speed in providerOptions, and the gateway's speed, models, routing and byok are never sent, on the
// OpenAI-format route to a gateway, streamed or not, and on the Anthropic-format route to Anthropic. The gateway's
// own user tag still goes, and the call bills at the standard rate. A money rule.
func TestCallerCannotPickFastMode(t *testing.T) {
	s := newFastSetup(t)
	const opts = `"speed":"fast","providerOptions":{"anthropic":{"speed":"fast"},"openai":{"serviceTier":"priority"},` +
		`"gateway":{"speed":"fast","allowFallbackFromFast":true,"models":["maker/small-1-fast"],"order":["x"],"only":["x"],"byok":{"x":[{"apiKey":"k"}]},"user":"u-1"}}`
	for _, stream := range []bool{false, true} {
		before := len(flexChats(s.a))
		body := `{"model":"small-1","stream":` + map[bool]string{false: "false", true: "true"}[stream] +
			`,"messages":[{"role":"user","content":"Say hi"}],` + opts + `}`
		callID := fastChat(t, s, body, "fake-a")
		reqs := flexChats(s.a)
		if len(reqs) != before+1 {
			t.Fatalf("stream %v: fake-a saw %d chat requests, want %d", stream, len(reqs), before+1)
		}
		var sent map[string]json.RawMessage
		if err := json.Unmarshal(reqs[before].Body, &sent); err != nil {
			t.Fatal(err)
		}
		if _, ok := sent["speed"]; ok || string(sent["providerOptions"]) != `{"gateway":{"user":"u-1"}}` {
			t.Errorf("stream %v: fake-a got %s, want no speed and providerOptions only the gateway's user", stream, reqs[before].Body)
		}
		wantRow(t, fastRow(t, s, callID), "fake-a", syncCostUSD, core.CostPriceTable, "")
	}

	s.putModel(t, "small-1", `{"spec":{"types":["chat"],"price":{"input":1,"output":2},"route":[{"vendors":[{"vendor":"claude","vendor_model":"small-1"}]}]}}`)
	resp, out := s.srv.Do(t, "POST", "/v1/messages", `{"model":"small-1","max_tokens":64,"messages":[{"role":"user","content":"Say hi"}],`+opts+`}`,
		core.HeaderOperation, "support.reply")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("messages: %d %s", resp.StatusCode, out)
	}
	reqs := s.b.Requests()
	if len(reqs) != 1 {
		t.Fatalf("claude saw %d requests, want 1", len(reqs))
	}
	var sent map[string]json.RawMessage
	if err := json.Unmarshal(reqs[0].Body, &sent); err != nil {
		t.Fatal(err)
	}
	if _, ok := sent["speed"]; ok || string(sent["providerOptions"]) != `{"gateway":{"user":"u-1"}}` {
		t.Errorf("claude got %s, want no speed and providerOptions only the gateway's user", reqs[0].Body)
	}
	wantRow(t, fastRow(t, s, resp.Header.Get(core.HeaderCallID)), "claude", syncCostUSD, core.CostPriceTable, "")
}

// A vendor that answers 400 to a fast entry, as Anthropic does for a model with no fast mode, declines its speed:
// the route moves on to its standard tier, and the call is answered, never stopped. The declined attempt's row is
// an error of kind unavailable with the fact declined speed, and it costs nothing. On Anthropic's API and on a
// gateway, streamed or not.
func TestFastEntryDeclinedMovesOn(t *testing.T) {
	s := newFastSetup(t)
	refuse := map[string]fakevendor.Reply{
		"claude": {Status: http.StatusBadRequest, Body: `{"type":"error","error":{"type":"invalid_request_error","message":"speed: fast mode is not supported for this model"}}`},
		"fake-a": {Status: http.StatusBadRequest, Body: `{"error":{"message":"fast mode is not available for this model","type":"invalid_request_error"}}`},
	}
	for _, c := range []struct{ fast, standard string }{{"claude", "fake-a"}, {"fake-a", "claude"}} {
		s.putModel(t, "small-1", fastModel(c.fast, c.standard))
		for _, stream := range []bool{false, true} {
			if c.fast == "claude" {
				s.b.Script(refuse["claude"])
			} else {
				s.a.Script(refuse["fake-a"])
			}
			body := `{"model":"small-1","stream":` + map[bool]string{false: "false", true: "true"}[stream] + `,"messages":[{"role":"user","content":"Say hi"}]}`
			callID := fastChat(t, s, body, c.standard)
			rows := s.rows(t, callID)
			if len(rows) != 2 {
				t.Fatalf("%s stream %v: %d rows, want 2: %+v", c.fast, stream, len(rows), rows)
			}
			if r := rows[0]; r.Vendor != c.fast || r.Status != "error" || r.ErrorKind != core.ErrUnavailable ||
				r.Usage.Facts[core.FactDeclined] != core.DeclinedSpeed || r.CostUSD != 0 {
				t.Errorf("%s stream %v: first row %s %s %s facts %v cost %g, want an unavailable error, declined speed, at 0",
					c.fast, stream, r.Vendor, r.Status, r.ErrorKind, r.Usage.Facts, r.CostUSD)
			}
			wantRow(t, rows[1], c.standard, syncCostUSD, core.CostPriceTable, "")
		}
	}
}

// A speed decline only moves the call on to the standard tier: it is not the caller's error, so the call never
// answers it as one, on either route. When the standard tier did not answer (here it is limited), the call answers
// the standard tier's own error: 503 limited, with Retry-After and x-should-retry true, not the fast vendor's 400.
// Only a standard tier that answers a 400 of its own makes the call answer 400, with that tier's error. And a model
// with no other tier answers the fast vendor's 4xx as a vendor failure: 502 server_error, x-should-retry false, not
// 400 bad_request, and not 404, which the Anthropic route answers unavailable with.
func TestFastEntryDeclineAnswersTheLastRealError(t *testing.T) {
	s := newFastSetup(t)
	fast400 := fakevendor.Reply{Status: http.StatusBadRequest, Body: `{"type":"error","error":{"type":"invalid_request_error","message":"messages.0: the fast vendor refuses it"}}`}
	routes := []struct{ path, body string }{
		{"/v1/chat/completions", `{"model":"small-1","messages":[{"role":"user","content":"Say hi"}]}`},
		{"/v1/messages", `{"model":"small-1","max_tokens":64,"messages":[{"role":"user","content":"Say hi"}]}`},
	}
	limited := `{"spec":{"types":["chat"],"price":{"input":1,"output":2},"capabilities":{"thinking_levels":["low","medium","high"]},"route":[` +
		`{"vendors":[{"vendor":"claude","vendor_model":"small-1","speed":"fast","price":{"input":8,"output":40}}]},` +
		`{"vendors":[{"vendor":"fake-a","vendor_model":"small-1","limits":{"rpm":1}}]}]}}`
	s.putModel(t, "small-1", limited)
	s.b.Script(fast400)
	fastChat(t, s, routes[0].body, "fake-a") // spends fake-a's one request a minute
	for _, c := range routes {
		s.b.Script(fast400)
		resp, body := s.srv.Do(t, "POST", c.path, c.body, core.HeaderOperation, "support.reply")
		if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get(core.HeaderShouldRetry) != "true" ||
			resp.Header.Get("Retry-After") == "" || !strings.Contains(string(body), "limited") ||
			strings.Contains(string(body), "the fast vendor refuses it") || strings.Contains(string(body), "bad_request") {
			t.Errorf("%s, the standard tier limited: %d, x-should-retry %q, Retry-After %q: %s; want 503 limited, retryable",
				c.path, resp.StatusCode, resp.Header.Get(core.HeaderShouldRetry), resp.Header.Get("Retry-After"), body)
		}
	}

	s.putModel(t, "small-1", fastModel("claude", "fake-a"))
	for _, c := range routes {
		s.b.Script(fast400)
		s.a.Script(fakevendor.Reply{Status: http.StatusBadRequest, Body: `{"error":{"message":"messages: the standard vendor refuses it","type":"invalid_request_error"}}`})
		resp, out := s.srv.Do(t, "POST", c.path, c.body, core.HeaderOperation, "support.reply")
		if resp.StatusCode != http.StatusBadRequest || resp.Header.Get(core.HeaderShouldRetry) != "false" ||
			!strings.Contains(string(out), "the standard vendor refuses it") || strings.Contains(string(out), "the fast vendor refuses it") {
			t.Errorf("%s, the standard tier's own 400: %d: %s; want 400 with the standard vendor's error", c.path, resp.StatusCode, out)
		}
	}

	s.putModel(t, "small-1", `{"spec":{"types":["chat"],"price":{"input":1,"output":2},"capabilities":{"thinking_levels":["low","medium","high"]},"route":[`+
		`{"vendors":[{"vendor":"claude","vendor_model":"small-1","speed":"fast","price":{"input":8,"output":40}}]}]}}`)
	for _, c := range routes {
		s.b.Script(fast400)
		resp, out := s.srv.Do(t, "POST", c.path, c.body, core.HeaderOperation, "support.reply")
		if resp.StatusCode != http.StatusBadGateway || resp.Header.Get(core.HeaderShouldRetry) != "false" ||
			!strings.Contains(string(out), "server_error") || !strings.Contains(string(out), "the fast vendor refuses it") ||
			strings.Contains(string(out), "bad_request") {
			t.Errorf("%s, no other tier: %d, x-should-retry %q: %s; want 502 server_error with the fast vendor's error",
				c.path, resp.StatusCode, resp.Header.Get(core.HeaderShouldRetry), out)
		}
	}
}
