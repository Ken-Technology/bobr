// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// capsRoute routes small-1 to fake-a, fake-b and fake-c, one tier each, capped at 8000, 3000 and 2000 max tokens,
// with fake-b thinking high. fake-a and fake-b answer 500, so every call walks the whole route to fake-c.
// support.open sets no max tokens and no thinking level, so the caller's own reach the route.
func capsRoute(t *testing.T) (*servertest.Server, [3]*fakevendor.Vendor) {
	t.Helper()
	srv, fakeA, fakeB := routeTwoVendors(t)
	fakeC := fakevendor.Start(t)
	routePut(t, srv, "vendor", "fake-c", `{"adapter":"openai","base_url":"`+fakeC.URL+`/v1","key_ref":"fake-c"}`)
	srv.MustCLI(t, "vendor", "key", "set", "fake-c", "--value", "sk-fake-c")
	routePut(t, srv, "model", "small-1", `{"types":["chat"],"capabilities":{"thinking_levels":["low","medium","high"]},"price":{"input":1,"output":2},"route":[`+
		`{"vendors":[{"vendor":"fake-a","vendor_model":"small-1","max_tokens":8000}]},`+
		`{"vendors":[{"vendor":"fake-b","vendor_model":"small-1","max_tokens":3000,"reasoning":"high"}]},`+
		`{"vendors":[{"vendor":"fake-c","vendor_model":"small-1","max_tokens":2000}]}]}`)
	srv.MustCLI(t, "op", "add", "support.open", "--group", "support", "--model", "small-1")
	fakeA.SetDefault(fakevendor.Reply{Status: http.StatusInternalServerError})
	fakeB.SetDefault(fakevendor.Reply{Status: http.StatusInternalServerError})
	return srv, [3]*fakevendor.Vendor{fakeA, fakeB, fakeC}
}

// capsSent is the max_tokens and reasoning_effort ("" for none) of the last request each vendor got.
func capsSent(t *testing.T, fakes [3]*fakevendor.Vendor) (maxTokens [3]int, effort [3]string) {
	t.Helper()
	for i, f := range fakes {
		reqs := f.Requests()
		if len(reqs) == 0 {
			t.Fatalf("vendor %d got no request", i)
		}
		var body struct {
			MaxTokens int    `json:"max_tokens"`
			Effort    string `json:"reasoning_effort"`
		}
		if err := json.Unmarshal(reqs[len(reqs)-1].Body, &body); err != nil {
			t.Fatal(err)
		}
		maxTokens[i], effort[i] = body.MaxTokens, body.Effort
	}
	return maxTokens, effort
}

// capsRows checks the call's three attempts: one per vendor, the last answering, each with the thinking level
// the entry ran with and sent.
func capsRows(t *testing.T, srv *servertest.Server, callID string, thinking [3]core.ThinkingLevel) {
	t.Helper()
	rows := routeAttempts(t, srv, callID)
	if len(rows) != 3 || rows[2].Status != "ok" || rows[2].Vendor != "fake-c" {
		t.Fatalf("attempts = %+v", rows)
	}
	for i, r := range rows {
		if r.ThinkingAsked != thinking[i] || r.ThinkingSent != thinking[i] {
			t.Errorf("attempt %d (%s): thinking asked %q, sent %q; want %q", i+1, r.Vendor, r.ThinkingAsked, r.ThinkingSent, thinking[i])
		}
	}
}

// TestRouteEntryCaps: each route entry sends the caller's max tokens capped at its own max_tokens, or its own when
// the caller sets none, and an entry's reasoning replaces the caller's level at that entry only. Sync, streamed
// and native calls alike; the capture holds what the answering entry was sent.
func TestRouteEntryCaps(t *testing.T) {
	srv, fakes := capsRoute(t)
	const asked = `"messages":[{"role":"user","content":"Say hi"}]`

	// A caller's 6000: under fake-a's cap, over fake-b's and fake-c's.
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"model":"small-1","max_tokens":6000,"reasoning_effort":"low",`+asked+`}`,
		core.HeaderOperation, "support.open")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-c" {
		t.Fatalf("status %d vendor %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
	}
	if mt, eff := capsSent(t, fakes); mt != [3]int{6000, 3000, 2000} || eff != [3]string{"low", "high", "low"} {
		t.Fatalf("caller 6000, low: max_tokens %v, reasoning_effort %q", mt, eff)
	}
	low, high := core.ThinkingLow, core.ThinkingHigh
	capsRows(t, srv, resp.Header.Get(core.HeaderCallID), [3]core.ThinkingLevel{low, high, low})
	resp, body = srv.Do(t, "GET", "/admin/v1/calls/"+resp.Header.Get(core.HeaderCallID)+"/capture", "")
	var capture struct {
		Request string `json:"request"`
	}
	if err := json.Unmarshal(body, &capture); resp.StatusCode != http.StatusOK || err != nil ||
		!strings.Contains(capture.Request, `"max_tokens":2000`) || !strings.Contains(capture.Request, `"thinking":"low"`) {
		t.Fatalf("capture: %d %s", resp.StatusCode, body)
	}

	// No max tokens and no level from the caller: each entry's own cap, and fake-b's level only.
	resp, body = srv.Do(t, "POST", "/v1/chat/completions", `{"model":"small-1",`+asked+`}`, core.HeaderOperation, "support.open")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	if mt, eff := capsSent(t, fakes); mt != [3]int{8000, 3000, 2000} || eff != [3]string{"", "high", ""} {
		t.Fatalf("no caller value: max_tokens %v, reasoning_effort %q", mt, eff)
	}
	capsRows(t, srv, resp.Header.Get(core.HeaderCallID), [3]core.ThinkingLevel{"", high, ""})

	// Streamed: the same caps on every attempt.
	stream := streamPostWith(t, srv, `{"model":"small-1","stream":true,"max_tokens":6000,"reasoning_effort":"medium",`+asked+`}`,
		core.HeaderOperation, "support.open")
	if text, _, _ := streamText(t, streamEvents(t, stream)); text == "" || stream.Header.Get(core.HeaderVendor) != "fake-c" {
		t.Fatalf("stream: vendor %q", stream.Header.Get(core.HeaderVendor))
	}
	if mt, eff := capsSent(t, fakes); mt != [3]int{6000, 3000, 2000} || eff != [3]string{"medium", "high", "medium"} {
		t.Fatalf("stream: max_tokens %v, reasoning_effort %q", mt, eff)
	}
	medium := core.ThinkingMedium
	capsRows(t, srv, stream.Header.Get(core.HeaderCallID), [3]core.ThinkingLevel{medium, high, medium})

	// Native: the request's own max_tokens and thinking.
	resp, body = srv.Do(t, "POST", "/v1/calls", nativeBody("support.open", "", `,"max_tokens":2500,"thinking":"low"`))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("native: status %d: %s", resp.StatusCode, body)
	}
	if mt, eff := capsSent(t, fakes); mt != [3]int{2500, 2500, 2000} || eff != [3]string{"low", "high", "low"} {
		t.Fatalf("native: max_tokens %v, reasoning_effort %q", mt, eff)
	}
}

// TestRouteEntryCapsRegistry: the operation's max_tokens counts as the caller's, so an entry caps it too.
func TestRouteEntryCapsRegistry(t *testing.T) {
	srv, fakes := capsRoute(t)
	// support.reply sets max tokens 512 and thinking low: under every cap.
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"model":"small-1","max_tokens":9000,"messages":[{"role":"user","content":"Say hi"}]}`,
		core.HeaderOperation, "support.reply")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	if mt, eff := capsSent(t, fakes); mt != [3]int{512, 512, 512} || eff != [3]string{"low", "high", "low"} {
		t.Fatalf("max_tokens %v, reasoning_effort %q", mt, eff)
	}
}

// TestRouteEntryCapsWrite: a write with a cap out of range or an unknown level is refused 400 invalid; a cap of 0
// means no bound, as absent does, and the entry sends the caller's max tokens as they are.
func TestRouteEntryCapsWrite(t *testing.T) {
	srv, fakeA, _ := routeTwoVendors(t)
	for _, c := range []struct{ entry, want string }{
		{`"max_tokens":1000001`, "route[0].vendors[0].max_tokens: must be from 0 (no bound) to 1000000"},
		{`"max_tokens":-5`, "route[0].vendors[0].max_tokens: must be from 0 (no bound) to 1000000"},
		{`"reasoning":"extreme"`, `route[0].vendors[0].reasoning: unknown thinking level`},
		// Chat calls only: a realtime model's entry refuses both.
		{`"max_tokens":3000`, "route[0].vendors[0].max_tokens: applies to chat calls only, and the model's types include no chat"},
		{`"reasoning":"low"`, "route[0].vendors[0].reasoning: applies to chat calls only, and the model's types include no chat"},
	} {
		types := `"chat"`
		if strings.Contains(c.want, "chat calls only") {
			types = `"realtime"`
		}
		resp, body := srv.Do(t, "PUT", "/admin/v1/objects/model/small-1", `{"spec":{"types":[`+types+`],"route":[`+
			`{"vendors":[{"vendor":"fake-a","vendor_model":"small-1",`+c.entry+`}]}]}}`, core.HeaderReason, "caps test")
		if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), c.want) {
			t.Errorf("%s: %d %s", c.entry, resp.StatusCode, body)
		}
	}

	// max_tokens 0: no bound. The stored entry has none, and a call sends the caller's 6000.
	routePut(t, srv, "model", "small-1", `{"types":["chat"],"price":{"input":1,"output":2},"route":[`+
		`{"vendors":[{"vendor":"fake-a","vendor_model":"small-1","max_tokens":0}]}]}`)
	resp, body := srv.Do(t, "GET", "/admin/v1/objects/model/small-1", "")
	if resp.StatusCode != http.StatusOK || strings.Contains(string(body), "max_tokens") {
		t.Fatalf("stored entry: %d %s", resp.StatusCode, body)
	}
	srv.MustCLI(t, "op", "add", "support.open", "--group", "support", "--model", "small-1")
	resp, body = srv.Do(t, "POST", "/v1/chat/completions", `{"model":"small-1","max_tokens":6000,"messages":[{"role":"user","content":"Say hi"}]}`,
		core.HeaderOperation, "support.open")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	reqs := fakeA.Requests()
	var sent struct {
		MaxTokens int `json:"max_tokens"`
	}
	if len(reqs) == 0 || json.Unmarshal(reqs[len(reqs)-1].Body, &sent) != nil || sent.MaxTokens != 6000 {
		t.Fatalf("fake-a got max_tokens %d, want the caller's 6000", sent.MaxTokens)
	}
}

// TestRouteEntryCapsThinkingBudget: an entry capped below the thinking budget of the level a call runs with there
// sends the highest level whose budget fits, and the row says which it ran with and which it sent. A write whose
// entry's own reasoning has a budget at or above its own max_tokens is refused: a call there could never send it.
func TestRouteEntryCapsThinkingBudget(t *testing.T) {
	srv, fakeA, _ := routeTwoVendors(t)
	const caps = `"capabilities":{"thinking_levels":["low","medium","high"],"thinking_budgets":{"low":1024,"medium":2048,"high":4096}}`
	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/model/small-1", `{"spec":{"types":["chat"],`+caps+`,"route":[`+
		`{"vendors":[{"vendor":"fake-a","vendor_model":"small-1","max_tokens":3000,"reasoning":"high"}]}]}}`, core.HeaderReason, "caps test")
	const refused = "route[0].vendors[0].reasoning: level high has a thinking budget of 4096 tokens, at or above the entry's max_tokens 3000"
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), refused) {
		t.Fatalf("own reasoning over its budget: %d %s", resp.StatusCode, body)
	}

	routePut(t, srv, "model", "small-1", `{"types":["chat"],`+caps+`,"price":{"input":1,"output":2},"route":[`+
		`{"vendors":[{"vendor":"fake-a","vendor_model":"small-1","max_tokens":3000}]}]}`)
	srv.MustCLI(t, "op", "add", "support.open", "--group", "support", "--model", "small-1")
	resp, body = srv.Do(t, "POST", "/v1/chat/completions", `{"model":"small-1","max_tokens":6000,"reasoning_effort":"high",`+
		`"messages":[{"role":"user","content":"Say hi"}]}`, core.HeaderOperation, "support.open")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	reqs := fakeA.Requests()
	var sent struct {
		MaxTokens int    `json:"max_tokens"`
		Effort    string `json:"reasoning_effort"`
	}
	if len(reqs) == 0 {
		t.Fatal("fake-a got no request")
	}
	if err := json.Unmarshal(reqs[len(reqs)-1].Body, &sent); err != nil {
		t.Fatal(err)
	}
	if sent.MaxTokens != 3000 || sent.Effort != "medium" {
		t.Fatalf("sent max_tokens %d, reasoning_effort %q; want 3000 and medium (high's 4096 is over the cap)", sent.MaxTokens, sent.Effort)
	}
	rows := routeAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
	if len(rows) != 1 || rows[0].ThinkingAsked != core.ThinkingHigh || rows[0].ThinkingSent != core.ThinkingMedium {
		t.Fatalf("attempts = %+v; want one, asked high, sent medium", rows)
	}
}

// TestRouteEntryCapsMaxOutput: an entry's max_tokens above the model's max output (a catalog build keeps the bound
// of the model it was written for) sends the max output, to a call that sets none or asks more; an entry with no
// bound sends the caller's as before.
func TestRouteEntryCapsMaxOutput(t *testing.T) {
	srv, fakeA, fakeB := routeTwoVendors(t)
	routePut(t, srv, "model", "small-1", `{"types":["chat"],"capabilities":{"max_output_tokens":4096},"price":{"input":1,"output":2},"route":[`+
		`{"vendors":[{"vendor":"fake-a","vendor_model":"small-1","max_tokens":32000}]},`+
		`{"vendors":[{"vendor":"fake-b","vendor_model":"small-1"}]}]}`)
	srv.MustCLI(t, "op", "add", "support.open", "--group", "support", "--model", "small-1")
	sent := func(f *fakevendor.Vendor) int {
		t.Helper()
		reqs := f.Requests()
		if len(reqs) == 0 {
			t.Fatal("the vendor got no request")
		}
		var body struct {
			MaxTokens int `json:"max_tokens"`
		}
		if err := json.Unmarshal(reqs[len(reqs)-1].Body, &body); err != nil {
			t.Fatal(err)
		}
		return body.MaxTokens
	}
	for _, c := range []struct {
		maxTokens string
		want      int
	}{{"", 4096}, {`"max_tokens":50000,`, 4096}, {`"max_tokens":2000,`, 2000}} {
		resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"model":"small-1",`+c.maxTokens+`"messages":[{"role":"user","content":"Say hi"}]}`,
			core.HeaderOperation, "support.open")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%q: status %d: %s", c.maxTokens, resp.StatusCode, body)
		}
		if got := sent(fakeA); got != c.want {
			t.Errorf("%q: fake-a got max_tokens %d, want %d", c.maxTokens, got, c.want)
		}
	}
	fakeA.SetDefault(fakevendor.Reply{Status: http.StatusInternalServerError})
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"model":"small-1","max_tokens":50000,"messages":[{"role":"user","content":"Say hi"}]}`,
		core.HeaderOperation, "support.open")
	if resp.StatusCode != http.StatusOK || sent(fakeB) != 50000 {
		t.Fatalf("fake-b, no bound of its own: status %d, max_tokens %d, want the caller's 50000: %s", resp.StatusCode, sent(fakeB), body)
	}
}

// TestRouteEntryCapsObserved: the observer hears the max tokens each attempt sent, after its entry's cap, so the
// attempt's span reports what went out: the call's 6000 at fake-a, then fake-c's own 2000.
func TestRouteEntryCapsObserved(t *testing.T) {
	rec := &hookRec{lookup: core.CacheLookup{Status: core.CacheMiss}}
	srv, a, c := twoVendors(t, rec.wire)
	put(t, srv, "model", "small-2", `{"types":["chat"],"price":{"input":1,"output":2},"route":[`+
		`{"vendors":[{"vendor":"fake-a","vendor_model":"a-small","max_tokens":8000}]},`+
		`{"vendors":[{"vendor":"fake-c","vendor_model":"c-small","max_tokens":2000}]}]}`)
	a.Script(fakevendor.Reply{Status: 429})
	resp, body := chat(t, srv, `{"model":"small-2","max_tokens":6000,"messages":[{"role":"user","content":"Say hi"}]}`,
		core.HeaderOperation, "support.two")
	if resp.StatusCode != http.StatusOK || len(c.Requests()) != 1 {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	ends := rec.callEnds()
	if len(ends) != 1 || len(ends[0].Rows) != 2 {
		t.Fatalf("observer heard %+v", ends)
	}
	rows, sent := ends[0].Rows, ends[0].MaxTokens
	if sent[rows[0].ID] != 6000 || sent[rows[1].ID] != 2000 || len(sent) != 2 {
		t.Fatalf("max tokens by row %v; want 6000 for %s and 2000 for %s", sent, rows[0].ID, rows[1].ID)
	}
}

// TestRouteEntryCapsOverride: an eval candidate's or a climb's explicit settings (the native body's, inside a run)
// win over the entries' own max_tokens and reasoning for that call, since a person asked for them; a setting it
// does not give keeps the entries'.
func TestRouteEntryCapsOverride(t *testing.T) {
	srv, fakes := capsRoute(t)
	low, medium := core.ThinkingLow, core.ThinkingMedium
	resp, body := srv.Do(t, "POST", "/v1/calls", nativeBody("support.open", `,"settings":{"thinking":"low","max_tokens":6000}`, ""),
		core.HeaderRun, "eval-run-1")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	if mt, eff := capsSent(t, fakes); mt != [3]int{6000, 6000, 6000} || eff != [3]string{"low", "low", "low"} {
		t.Fatalf("settings 6000, low: max_tokens %v, reasoning_effort %q", mt, eff)
	}
	capsRows(t, srv, resp.Header.Get(core.HeaderCallID), [3]core.ThinkingLevel{low, low, low})

	// Only the level: the entries still cap the max tokens, and fake-b's high gives way to the medium asked.
	resp, body = srv.Do(t, "POST", "/v1/calls", nativeBody("support.open", `,"settings":{"thinking":"medium"}`, ""),
		core.HeaderRun, "eval-run-1")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	if mt, eff := capsSent(t, fakes); mt != [3]int{8000, 3000, 2000} || eff != [3]string{"medium", "medium", "medium"} {
		t.Fatalf("settings medium: max_tokens %v, reasoning_effort %q", mt, eff)
	}
	capsRows(t, srv, resp.Header.Get(core.HeaderCallID), [3]core.ThinkingLevel{medium, medium, medium})
}
