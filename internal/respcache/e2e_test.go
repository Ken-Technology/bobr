// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package respcache_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// sayHi is the chat body of the acceptance steps.
const sayHi = `{"model":"small-1","messages":[{"role":"user","content":"Say hi to Ana"}]}`

// cachedSlice starts bobr with the slice registered on fake-a and support.reply cached for an hour at temperature 0.
func cachedSlice(t *testing.T) (*servertest.Server, *fakevendor.Vendor) {
	t.Helper()
	srv := servertest.Start(t)
	a := fakevendor.Start(t)
	srv.RegisterSlice(t, a, nil)
	srv.MustCLI(t, "op", "set", "support.reply", "--temperature", "0", "--cache-response", "on", "--cache-ttl", "1h", "--reason", "t")
	return srv, a
}

// call posts body to path for support.reply as tenant ("" for none), with more header pairs, and wants a 200.
func call(t *testing.T, srv *servertest.Server, path, tenant, body string, header ...string) (*http.Response, []byte) {
	t.Helper()
	h := append([]string{core.HeaderOperation, "support.reply", core.HeaderTenant, tenant}, header...)
	resp, out := srv.Do(t, "POST", path, body, h...)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%s: %d %s", path, resp.StatusCode, out)
	}
	return resp, out
}

// chat is call on /v1/chat/completions.
func chat(t *testing.T, srv *servertest.Server, tenant, body string, header ...string) (*http.Response, []byte) {
	t.Helper()
	return call(t, srv, "/v1/chat/completions", tenant, body, header...)
}

// wantCache checks X-Bobr-Cache and X-Bobr-Cache-Reason.
func wantCache(t *testing.T, resp *http.Response, status, reason string) {
	t.Helper()
	if got, why := resp.Header.Get(core.HeaderCache), resp.Header.Get(core.HeaderCacheReason); got != status || why != reason {
		t.Fatalf("X-Bobr-Cache %q reason %q, want %q %q", got, why, status, reason)
	}
}

// openAIText is the answer text of an OpenAI-shaped body, with its id.
func openAIText(t *testing.T, body []byte) (text, id string) {
	t.Helper()
	var out struct {
		ID      string `json:"id"`
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(body, &out); err != nil || len(out.Choices) != 1 {
		t.Fatalf("body %s: %v", body, err)
	}
	return out.Choices[0].Message.Content, out.ID
}

// rowOf reads the first row of a call through GET /admin/v1/calls/{id}.
func rowOf(t *testing.T, srv *servertest.Server, resp *http.Response) core.CallRow {
	t.Helper()
	id := resp.Header.Get(core.HeaderCallID)
	r, body := srv.Do(t, "GET", "/admin/v1/calls/"+id, "")
	var out struct {
		Attempts []core.CallRow `json:"attempts"`
	}
	if r.StatusCode != http.StatusOK || json.Unmarshal(body, &out) != nil || len(out.Attempts) == 0 {
		t.Fatalf("GET call %s: %d %s", id, r.StatusCode, body)
	}
	return out.Attempts[0]
}

// sent is how many requests the vendor received.
func sent(v *fakevendor.Vendor) int { return len(v.Requests()) }

func TestMissThenHit(t *testing.T) {
	srv, a := cachedSlice(t)
	first, body1 := chat(t, srv, "t1", sayHi)
	wantCache(t, first, "miss", "not_found")
	second, body2 := chat(t, srv, "t1", sayHi)
	wantCache(t, second, "hit", "")
	if second.Header.Get(core.HeaderCost) != "0" || second.Header.Get(core.HeaderCacheAge) == "" || second.Header.Get(core.HeaderVendor) != "" {
		t.Errorf("hit headers: %v", second.Header)
	}
	text1, id1 := openAIText(t, body1)
	text2, id2 := openAIText(t, body2)
	if text1 == "" || text1 != text2 || id1 == id2 {
		t.Errorf("answers %q (%s) and %q (%s): want the same text and two ids", text1, id1, text2, id2)
	}
	if n := sent(a); n != 1 {
		t.Errorf("fake-a received %d requests, want 1", n)
	}
	src, hit := rowOf(t, srv, first), rowOf(t, srv, second)
	if hit.CacheStatus != core.CacheHit || hit.CostUSD != 0 || hit.CostSource != core.CostNone || hit.Vendor != "" ||
		hit.CacheHitOf != first.Header.Get(core.HeaderCallID) || hit.SavedUSD != src.CostUSD || src.CostUSD <= 0 {
		t.Errorf("hit row: %+v\nsource row cost %v", hit, src.CostUSD)
	}
	if src.CacheStatus != core.CacheMiss || src.CacheReason != "not_found" {
		t.Errorf("source row: cache %s %s", src.CacheStatus, src.CacheReason)
	}
}

func TestOtherTenantAndShapes(t *testing.T) {
	srv, a := cachedSlice(t)
	resp, body := chat(t, srv, "t1", sayHi)
	wantCache(t, resp, "miss", "not_found")
	text, _ := openAIText(t, body)

	resp, _ = chat(t, srv, "t2", sayHi)
	wantCache(t, resp, "miss", "not_found")

	resp, body = call(t, srv, "/v1/messages", "t1", `{"model":"small-1","max_tokens":512,"messages":[{"role":"user","content":"Say hi to Ana"}]}`)
	wantCache(t, resp, "hit", "")
	var msg struct {
		Type    string `json:"type"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		StopReason string `json:"stop_reason"`
	}
	if err := json.Unmarshal(body, &msg); err != nil || msg.Type != "message" || len(msg.Content) != 1 || msg.Content[0].Text != text ||
		msg.StopReason != "end_turn" {
		t.Errorf("anthropic hit: %s", body)
	}

	resp, body = call(t, srv, "/v1/calls", "t1",
		`{"operation":"support.reply","request":{"messages":[{"role":"user","content":[{"type":"text","text":"Say hi to Ana"}]}]}}`)
	wantCache(t, resp, "hit", "")
	if !strings.Contains(string(body), text) {
		t.Errorf("native hit: %s", body)
	}
	if n := sent(a); n != 2 {
		t.Errorf("fake-a received %d requests, want 2", n)
	}
}

func TestNeverCached(t *testing.T) {
	srv, a := cachedSlice(t)
	before := sent(a)
	resp, _ := chat(t, srv, "t1", `{"model":"small-1","messages":[{"role":"user","content":"Say hi to Ana"}],`+
		`"tools":[{"type":"function","function":{"name":"lookup","parameters":{"type":"object"}}}]}`)
	wantCache(t, resp, "bypass", "tools")
	if row := rowOf(t, srv, resp); row.CacheStatus != core.CacheBypass || row.CacheReason != "tools" {
		t.Errorf("row cache %s %s", row.CacheStatus, row.CacheReason)
	}
	if sent(a) != before+1 {
		t.Errorf("fake-a received %d requests, want %d", sent(a), before+1)
	}

	resp, _ = chat(t, srv, "", sayHi)
	wantCache(t, resp, "bypass", "no_tenant")

	srv.MustCLI(t, "op", "set", "support.reply", "--temperature", "0.7", "--reason", "t")
	resp, _ = chat(t, srv, "t1", sayHi)
	wantCache(t, resp, "bypass", "sampling")
	srv.MustCLI(t, "op", "set", "support.reply", "--temperature", "0", "--reason", "t")

	srv.MustCLI(t, "op", "add", "support.secret", "--group", "support", "--model", "small-1", "--temperature", "0",
		"--sensitive", "--cache-response", "on")
	before = sent(a)
	for range 2 {
		resp, _ := call(t, srv, "/v1/chat/completions", "t1", sayHi, core.HeaderOperation, "support.secret")
		wantCache(t, resp, "bypass", "sensitive")
	}
	if sent(a) != before+2 {
		t.Errorf("fake-a received %d requests, want %d", sent(a), before+2)
	}
	srv.Settle(t)
	var n int
	if err := srv.Store.Pool().QueryRow(context.Background(),
		`SELECT count(*) FROM response_cache WHERE operation = 'support.secret'`).Scan(&n); err != nil || n != 0 {
		t.Errorf("response_cache rows of support.secret: %d %v", n, err)
	}

	// An unfinished answer is not stored.
	a.Script(fakevendor.Reply{FinishReason: "length"}, fakevendor.Reply{FinishReason: "length"})
	for range 2 {
		resp, _ := chat(t, srv, "t1", `{"model":"small-1","messages":[{"role":"user","content":"Write a long story"}]}`)
		wantCache(t, resp, "miss", "not_found")
	}
}

// streamText joins the content deltas of an OpenAI stream and reports whether it ends with data: [DONE].
func streamText(t *testing.T, body []byte) (string, bool) {
	t.Helper()
	var text strings.Builder
	var last string
	for line := range strings.SplitSeq(string(body), "\n") {
		data, ok := strings.CutPrefix(line, "data: ")
		if !ok {
			continue
		}
		last = data
		if data == "[DONE]" {
			continue
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			t.Fatalf("chunk %s: %v", data, err)
		}
		for _, c := range chunk.Choices {
			text.WriteString(c.Delta.Content)
		}
	}
	return text.String(), last == "[DONE]"
}

func TestStreamReplay(t *testing.T) {
	srv, a := cachedSlice(t)
	streamed := `{"model":"small-1","stream":true,"messages":[{"role":"user","content":"Say bye to Ana"}]}`
	resp, body := chat(t, srv, "t1", streamed)
	wantCache(t, resp, "miss", "not_found")
	streamedText, done := streamText(t, body)
	if !done || streamedText == "" {
		t.Fatalf("stream: %s", body)
	}
	resp, body = chat(t, srv, "t1", `{"model":"small-1","messages":[{"role":"user","content":"Say bye to Ana"}]}`)
	wantCache(t, resp, "hit", "")
	if text, _ := openAIText(t, body); text != streamedText {
		t.Errorf("plain hit %q, want the streamed answer %q", text, streamedText)
	}

	_, body = chat(t, srv, "t1", sayHi)
	plain, _ := openAIText(t, body)
	before := sent(a)
	resp, body = chat(t, srv, "t1", `{"model":"small-1","stream":true,"messages":[{"role":"user","content":"Say hi to Ana"}]}`)
	wantCache(t, resp, "hit", "")
	if text, done := streamText(t, body); text != plain || !done {
		t.Errorf("replayed stream %q (done %v), want %q:\n%s", text, done, plain, body)
	}
	if sent(a) != before {
		t.Errorf("a replay reached fake-a")
	}
}

func TestCallerControls(t *testing.T) {
	srv, a := cachedSlice(t)
	chat(t, srv, "t1", sayHi)
	before := sent(a)
	resp, _ := chat(t, srv, "t1", sayHi, core.HeaderCacheControl, "no-cache")
	wantCache(t, resp, "refresh", "no_cache")
	if sent(a) != before+1 {
		t.Errorf("no-cache: fake-a received %d requests, want %d", sent(a), before+1)
	}
	resp, _ = chat(t, srv, "t1", sayHi)
	wantCache(t, resp, "hit", "")
	if age, err := strconv.Atoi(resp.Header.Get(core.HeaderCacheAge)); err != nil || age > 1 {
		t.Errorf("age %q after a refresh, want 0 or 1", resp.Header.Get(core.HeaderCacheAge))
	}
	if row := rowOf(t, srv, resp); row.CacheHitOf == "" {
		t.Error("the hit has no source")
	}

	other := `{"model":"small-1","messages":[{"role":"user","content":"Say hi to Bo"}]}`
	resp, _ = chat(t, srv, "t1", other, core.HeaderCacheControl, "no-store")
	wantCache(t, resp, "miss", "not_found")
	resp, _ = chat(t, srv, "t1", other)
	wantCache(t, resp, "miss", "not_found")
}

func TestOpSetCacheShow(t *testing.T) {
	srv := servertest.Start(t)
	a := fakevendor.Start(t)
	srv.RegisterSlice(t, a, nil)
	out := srv.MustCLI(t, "op", "set", "support.reply", "--temperature", "0", "--cache-response", "on", "--cache-ttl", "1h", "--reason", "cache test")
	if strings.Contains(out, "warning:") {
		t.Errorf("op set with temperature 0 warns: %s", out)
	}
	show := func() map[string]any {
		t.Helper()
		var obj struct {
			Spec struct {
				Settings map[string]any `json:"settings"`
			} `json:"spec"`
		}
		if err := json.Unmarshal([]byte(srv.MustCLI(t, "op", "show", "support.reply", "--json")), &obj); err != nil {
			t.Fatal(err)
		}
		return obj.Spec.Settings
	}
	s := show()
	cache, _ := s["cache"].(map[string]any)
	if s["temperature"] != float64(0) || len(cache) != 2 || cache["response"] != true || cache["ttl_seconds"] != float64(3600) {
		t.Fatalf("settings after op set: %v", s)
	}
	srv.MustCLI(t, "op", "set", "support.reply", "--cache-ttl", "2s", "--reason", "t")
	if cache, _ := show()["cache"].(map[string]any); cache["response"] != true || cache["ttl_seconds"] != float64(2) {
		t.Fatalf("cache after --cache-ttl 2s: %v", cache)
	}

	// The human output warns after the write line; --json never does.
	out = srv.MustCLI(t, "op", "add", "support.draft", "--group", "support", "--model", "small-1", "--cache-response", "on",
		"--cache-scope", "project")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 3 || !strings.HasPrefix(lines[0], "operation support.draft is now version") ||
		!strings.HasPrefix(lines[1], "warning: the response cache is on") || !strings.HasPrefix(lines[2], "warning: cache scope project") {
		t.Errorf("op add output:\n%s", out)
	}
	out = srv.MustCLI(t, "op", "set", "support.draft", "--cache-ttl", "1h", "--reason", "t", "--json")
	if strings.Contains(out, "warning:") {
		t.Errorf("--json output warns: %s", out)
	}
	if _, errOut, code := srv.CLI(t, "op", "set", "support.reply", "--cache-response", "maybe", "--reason", "t"); code != 2 ||
		!strings.Contains(errOut, "--cache-response") {
		t.Errorf("--cache-response maybe: exit %d, %s", code, errOut)
	}
}
