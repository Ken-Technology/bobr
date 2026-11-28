// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// cacheWords is n bytes of invented words that start with lead.
func cacheWords(lead string, n int) string {
	words := []string{"amber", "birch", "cobalt", "dune", "ember", "fjord", "garnet", "heron", "iris", "juniper"}
	var b strings.Builder
	b.WriteString(lead)
	for i := 0; b.Len() < n; i++ {
		b.WriteString(" " + words[i%len(words)])
	}
	return b.String()[:n]
}

// ceil4 is the tokens of n bytes of prompt, as the fake counts them.
func ceil4(n int) int { return (n + 3) / 4 }

// chatBody is an OpenAI chat body with a system text and a user text; fields adds top-level string fields,
// name, value pairs.
func chatBody(system, user string, fields ...string) string {
	body := map[string]any{"model": "m-1", "messages": []any{
		map[string]any{"role": "system", "content": system},
		map[string]any{"role": "user", "content": user},
	}}
	for i := 0; i+1 < len(fields); i += 2 {
		body[fields[i]] = fields[i+1]
	}
	b, _ := json.Marshal(body)
	return string(b)
}

// chatBlockLen is the bytes of one string-content chat message as the fake's prompt holds it.
func chatBlockLen(role, content string) int {
	return len(role + "\x00" + `{"content":"` + content + `"}` + "\n")
}

var (
	shortMark = map[string]any{"type": "ephemeral"}
	longMark  = map[string]any{"type": "ephemeral", "ttl": "1h"}
	userHi    = []any{map[string]any{"role": "user", "content": "hi"}}
)

// textPart is an Anthropic text block, with cache_control cc unless it is nil.
func textPart(text string, cc any) map[string]any {
	p := map[string]any{"type": "text", "text": text}
	if cc != nil {
		p["cache_control"] = cc
	}
	return p
}

// textPartLen is the bytes of a text block as the fake's prompt holds it: its marker is not among them.
func textPartLen(prefix, text string) int {
	return len(prefix + `{"text":"` + text + `","type":"text"}` + "\n")
}

// messagesBody is an Anthropic messages body; top, unless nil, is a top-level cache_control.
func messagesBody(system []any, messages []any, top any) string {
	body := map[string]any{"model": "m-2", "max_tokens": 64, "system": system, "messages": messages}
	if top != nil {
		body["cache_control"] = top
	}
	b, _ := json.Marshal(body)
	return string(b)
}

// chatCounts posts body to the chat path and returns the answer's prompt_tokens and cached_tokens.
func chatCounts(t *testing.T, v *Vendor, body string, header ...string) (prompt, cached int) {
	t.Helper()
	status, _, b := fakeCall(t, v, "POST", "/v1/chat/completions", body, header...)
	if status != http.StatusOK {
		t.Fatalf("status %d: %s", status, b)
	}
	u := fakeJSON(t, b)["usage"].(map[string]any)
	return int(u["prompt_tokens"].(float64)), int(u["prompt_tokens_details"].(map[string]any)["cached_tokens"].(float64))
}

// anthCounts is what an Anthropic answer's usage reports about the prompt.
type anthCounts struct{ input, read, creation, write5m, write1h int }

// messagesCounts posts body to the messages path and returns its usage's prompt counts.
func messagesCounts(t *testing.T, v *Vendor, body string) anthCounts {
	t.Helper()
	status, _, b := fakeCall(t, v, "POST", "/v1/messages", body)
	if status != http.StatusOK {
		t.Fatalf("status %d: %s", status, b)
	}
	u := fakeJSON(t, b)["usage"].(map[string]any)
	n := func(m map[string]any, k string) int { return int(m[k].(float64)) }
	cc := u["cache_creation"].(map[string]any)
	return anthCounts{n(u, "input_tokens"), n(u, "cache_read_input_tokens"), n(u, "cache_creation_input_tokens"),
		n(cc, "ephemeral_5m_input_tokens"), n(cc, "ephemeral_1h_input_tokens")}
}

// cacheAt runs v's usage func on a request to pattern received at received and answered at answered.
func cacheAt(t *testing.T, v *Vendor, pattern, body string, received, answered time.Time) Usage {
	t.Helper()
	pc := cacheOf(v)
	pc.mu.Lock()
	pc.now = func() time.Time { return answered }
	pc.mu.Unlock()
	u := v.UsageFor(Request{Method: "POST", Path: pattern, Pattern: pattern, Header: http.Header{}, Body: []byte(body),
		ReceivedAt: received})
	if u == nil {
		t.Fatal("the cache gave no usage")
	}
	return *u
}

// cacheVendor is a vendor with no server and the cache c, for tests that call its usage func directly.
func cacheVendor(t *testing.T, c CacheConfig) *Vendor {
	t.Helper()
	v := &Vendor{}
	if err := v.SetCache(c); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { caches.Delete(v) })
	return v
}

func setCache(t *testing.T, v *Vendor, c CacheConfig) {
	t.Helper()
	if err := v.SetCache(c); err != nil {
		t.Fatal(err)
	}
}

var t0 = time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)

func at(d time.Duration) time.Time { return t0.Add(d) }

func TestCacheOffByDefault(t *testing.T) {
	v := Start(t)
	status, _, b := fakeCall(t, v, "POST", "/v1/chat/completions", chatBody(cacheWords("system", 2000), "hi"))
	u := fakeJSON(t, b)["usage"].(map[string]any)
	if status != 200 || u["prompt_tokens"] != 12.0 || u["completion_tokens"] != 5.0 {
		t.Fatalf("%d %s", status, b)
	}
	status, _, b = fakeCall(t, v, "GET", "/_fake/cache", "")
	want := map[string]any{"mode": "off", "replicas": 0.0, "requests": 0.0, "prompt_tokens": 0.0, "read_tokens": 0.0,
		"write_tokens": 0.0, "write_long_tokens": 0.0, "read_share": 0.0}
	if got := fakeJSON(t, b); status != 200 || !reflect.DeepEqual(got, want) {
		t.Fatalf("%d %v", status, got)
	}

	// The zero config turns a cache off again: the answers go back to 12 and 5.
	v = Start(t)
	setCache(t, v, CacheConfig{Mode: "auto", MinTokens: 1})
	setCache(t, v, CacheConfig{})
	if prompt, cached := chatCounts(t, v, chatBody(cacheWords("system", 2000), "hi")); prompt != 12 || cached != 0 {
		t.Fatalf("prompt %d, cached %d", prompt, cached)
	}
	if st := v.CacheStats(); st.Mode != "off" || st.Requests != 0 {
		t.Fatalf("%+v", st)
	}
}

func TestAutoReadsSharedPrefix(t *testing.T) {
	v := Start(t)
	setCache(t, v, CacheConfig{Mode: "auto", BlockTokens: 64, MinTokens: 256, TTL: time.Hour})
	sys := cacheWords("system", 2000)
	userA, userB := cacheWords("alpha", 300), cacheWords("bravo", 300)
	lenA := chatBlockLen("system", sys) + chatBlockLen("user", userA)
	lenB := chatBlockLen("system", sys) + chatBlockLen("user", userB)
	shared := chatBlockLen("system", sys) + len("user\x00"+`{"content":"`) // the user texts differ from their first byte

	p1, c1 := chatCounts(t, v, chatBody(sys, userA))
	if p1 != ceil4(lenA) || c1 != 0 {
		t.Fatalf("first: prompt %d (want %d), cached %d", p1, ceil4(lenA), c1)
	}
	p2, c2 := chatCounts(t, v, chatBody(sys, userB))
	if p2 != ceil4(lenB) || c2 != shared/256*64 || c2 <= 0 || c2%64 != 0 || c2*4 > shared {
		t.Fatalf("second: prompt %d (want %d), cached %d (want %d)", p2, ceil4(lenB), c2, shared/256*64)
	}

	_, _, b := fakeCall(t, v, "GET", "/_fake/cache", "")
	var st CacheStats
	if err := json.Unmarshal(b, &st); err != nil {
		t.Fatal(err)
	}
	want := CacheStats{Mode: "auto", Replicas: 1, Requests: 2, PromptTokens: p1 + p2, ReadTokens: c1 + c2,
		WriteTokens: lenA/256*64 + lenB/256*64 - c2, ReadShare: float64(c1+c2) / float64(p1+p2)}
	if st != want {
		t.Fatalf("stats %+v, want %+v", st, want)
	}

	// The same prompt to another model shares nothing.
	other := strings.Replace(chatBody(sys, userA), `"model":"m-1"`, `"model":"m-9"`, 1)
	if _, cached := chatCounts(t, v, other); cached != 0 {
		t.Fatalf("another model read %d", cached)
	}
}

func TestInFlightMisses(t *testing.T) {
	v := cacheVendor(t, CacheConfig{Mode: "auto", BlockTokens: 64, MinTokens: 256, TTL: time.Hour})
	body := chatBody(cacheWords("system", 2000), "hi")
	const path = "/v1/chat/completions"
	a := cacheAt(t, v, path, body, at(0), at(300*time.Millisecond))
	if a.Cached != 0 || a.CacheWrite == 0 {
		t.Fatalf("A: %+v", a)
	}
	// B arrived while A was still answering: A's write was not there yet.
	if b := cacheAt(t, v, path, body, at(100*time.Millisecond), at(350*time.Millisecond)); b.Cached != 0 {
		t.Fatalf("B read %d while A was in flight", b.Cached)
	}
	if c := cacheAt(t, v, path, body, at(400*time.Millisecond), at(450*time.Millisecond)); c.Cached != a.CacheWrite {
		t.Fatalf("C read %d, want %d", c.Cached, a.CacheWrite)
	}
}

func TestLifetimeRenewedByRead(t *testing.T) {
	v := cacheVendor(t, CacheConfig{Mode: "auto", BlockTokens: 64, MinTokens: 256, TTL: time.Second})
	body := chatBody(cacheWords("system", 2000), "hi")
	const path = "/v1/chat/completions"
	first := cacheAt(t, v, path, body, at(0), at(0))
	for _, d := range []time.Duration{800 * time.Millisecond, 1600 * time.Millisecond, 2400 * time.Millisecond} {
		if u := cacheAt(t, v, path, body, at(d), at(d)); u.Cached != first.CacheWrite {
			t.Fatalf("at +%v: read %d, want %d", d, u.Cached, first.CacheWrite)
		}
	}
	if u := cacheAt(t, v, path, body, at(6400*time.Millisecond), at(6400*time.Millisecond)); u.Cached != 0 {
		t.Fatalf("4 s after the last read: read %d", u.Cached)
	}

	// The write when a call answers renews a live entry too: B's read keeps the entry to +1.5 s, its write at
	// +0.9 s to +1.9 s.
	v = cacheVendor(t, CacheConfig{Mode: "auto", BlockTokens: 64, MinTokens: 256, TTL: time.Second})
	cacheAt(t, v, path, body, at(0), at(0))
	cacheAt(t, v, path, body, at(500*time.Millisecond), at(900*time.Millisecond))
	if u := cacheAt(t, v, path, body, at(1700*time.Millisecond), at(1700*time.Millisecond)); u.Cached != first.CacheWrite {
		t.Fatalf("at +1.7 s: read %d, want %d", u.Cached, first.CacheWrite)
	}

	// In breakpoints mode a read alone keeps an entry: B reads A's block through the lookback but writes only
	// its own later block, so A's block lives on at +1.6 s only because B read it.
	v = cacheVendor(t, CacheConfig{Mode: "breakpoints", MinTokens: 256, TTL: time.Second})
	sys := cacheWords("system", 3000)
	bodyA := messagesBody([]any{textPart(sys, shortMark)}, userHi, nil)
	bodyB := messagesBody([]any{textPart(sys, nil), textPart("more words", shortMark)}, userHi, nil)
	tokens := ceil4(textPartLen("", sys))
	const messages = "/v1/messages"
	if u := cacheAt(t, v, messages, bodyA, at(0), at(0)); u.CacheWrite != tokens {
		t.Fatalf("A wrote %d, want %d", u.CacheWrite, tokens)
	}
	if u := cacheAt(t, v, messages, bodyB, at(800*time.Millisecond), at(800*time.Millisecond)); u.Cached != tokens {
		t.Fatalf("B read %d, want %d", u.Cached, tokens)
	}
	if u := cacheAt(t, v, messages, bodyA, at(1600*time.Millisecond), at(1600*time.Millisecond)); u.Cached != tokens {
		t.Fatalf("A again read %d, want %d", u.Cached, tokens)
	}
}

func TestBelowMinimum(t *testing.T) {
	v := Start(t)
	setCache(t, v, CacheConfig{Mode: "auto", BlockTokens: 64, MinTokens: 256, TTL: time.Hour})
	body := chatBody(cacheWords("system", 760), "hi")
	for i := range 2 {
		prompt, cached := chatCounts(t, v, body)
		if prompt < 190 || prompt >= 256 || cached != 0 {
			t.Fatalf("call %d: prompt %d, cached %d", i, prompt, cached)
		}
	}
	if st := v.CacheStats(); st.Requests != 2 || st.WriteTokens != 0 || st.ReadTokens != 0 {
		t.Fatalf("%+v", st)
	}

	// A long prompt is written, but one that shares only its first 600 bytes, two blocks of 64 tokens, reads 0.
	sys := cacheWords("system", 2000)
	chatCounts(t, v, chatBody(sys, "hi"))
	if _, cached := chatCounts(t, v, chatBody(sys[:600]+"x"+sys[601:], "hi")); cached != 0 {
		t.Fatalf("a 128-token shared prefix read %d", cached)
	}

	// A marked block below the minimum is not written either.
	v = Start(t)
	setCache(t, v, CacheConfig{Mode: "breakpoints", MinTokens: 256})
	body = messagesBody([]any{textPart(cacheWords("system", 760), longMark)}, userHi, nil)
	for i := range 2 {
		if got := messagesCounts(t, v, body); got.read != 0 || got.creation != 0 {
			t.Fatalf("call %d: %+v", i, got)
		}
	}
}

func TestReplicas(t *testing.T) {
	body := chatBody(cacheWords("system", 2000), "hi", "prompt_cache_key", "tenant-a")
	calls := func(t *testing.T, v *Vendor, body string, header ...string) []int {
		t.Helper()
		var got []int
		for range 20 {
			_, cached := chatCounts(t, v, body, header...)
			got = append(got, cached)
		}
		return got
	}
	misses := func(got []int) int {
		return len(got) - len(slices.DeleteFunc(slices.Clone(got), func(n int) bool { return n == 0 }))
	}
	cfg := CacheConfig{Mode: "auto", BlockTokens: 64, MinTokens: 256, TTL: time.Hour, Replicas: 4}

	t.Run("sticky", func(t *testing.T) {
		v := Start(t)
		setCache(t, v, cfg)
		if got := calls(t, v, body); got[0] != 0 || misses(got) != 1 {
			t.Fatalf("cached %v", got)
		}
		// With no key in the body, the x-session-affinity header is the key.
		v = Start(t)
		setCache(t, v, cfg)
		if got := calls(t, v, chatBody(cacheWords("system", 2000), "hi"), "x-session-affinity", "s-1"); got[0] != 0 || misses(got) != 1 {
			t.Fatalf("cached %v", got)
		}
	})
	t.Run("random", func(t *testing.T) {
		v := Start(t)
		v.Seed = 1
		random := cfg
		random.Affinity = "random"
		setCache(t, v, random)
		first := calls(t, v, body)
		if first[0] != 0 || misses(first) < 2 {
			t.Fatalf("cached %v", first)
		}
		if status, _, b := fakeCall(t, v, "POST", "/_fake/reset", ""); status != 200 {
			t.Fatalf("%d %s", status, b)
		}
		if again := calls(t, v, body); !slices.Equal(again, first) {
			t.Fatalf("after reset %v, before %v", again, first)
		}
	})
	t.Run("one replica", func(t *testing.T) {
		v := Start(t)
		one := cfg
		one.Replicas, one.Affinity = 1, "random"
		setCache(t, v, one)
		if got := calls(t, v, body); got[0] != 0 || misses(got) != 1 {
			t.Fatalf("cached %v", got)
		}
	})
}

func TestBreakpointsLongAndShort(t *testing.T) {
	sys := cacheWords("system", 3000)
	tokens := ceil4(textPartLen("", sys))
	cfg := CacheConfig{Mode: "breakpoints", MinTokens: 256}

	t.Run("long", func(t *testing.T) {
		v := Start(t)
		setCache(t, v, cfg)
		body := messagesBody([]any{textPart(sys, longMark)}, userHi, nil)
		if got := messagesCounts(t, v, body); got.write1h != tokens || got.write5m != 0 || got.read != 0 || got.input <= 0 {
			t.Fatalf("first %+v, want %d long writes", got, tokens)
		}
		if got := messagesCounts(t, v, body); got.read != tokens || got.creation != 0 {
			t.Fatalf("second %+v, want %d reads", got, tokens)
		}

		// The same block marked short, plus a later block: it reads the shared prefix, as a marker is not in
		// the bytes, and writes the rest at the short lifetime.
		user := cacheWords("question", 800)
		later := []any{map[string]any{"role": "user", "content": []any{textPart(user, shortMark)}}}
		end := ceil4(textPartLen("", sys) + textPartLen("user\x00", user))
		if got := messagesCounts(t, v, messagesBody([]any{textPart(sys, shortMark)}, later, nil)); got.read != tokens ||
			got.write5m != end-tokens || got.write1h != 0 || got.input != 0 {
			t.Fatalf("later block %+v, want %d reads and %d short writes", got, tokens, end-tokens)
		}
	})
	t.Run("short", func(t *testing.T) {
		v := Start(t)
		setCache(t, v, cfg)
		body := messagesBody([]any{textPart(sys, shortMark)}, userHi, nil)
		if got := messagesCounts(t, v, body); got.write5m != tokens || got.write1h != 0 || got.read != 0 {
			t.Fatalf("first %+v, want %d short writes", got, tokens)
		}
		if got := messagesCounts(t, v, body); got.read != tokens {
			t.Fatalf("second %+v, want %d reads", got, tokens)
		}
	})
	t.Run("no marker", func(t *testing.T) {
		v := Start(t)
		setCache(t, v, cfg)
		body := messagesBody([]any{textPart(sys, nil)}, userHi, nil)
		for i := range 2 {
			if got := messagesCounts(t, v, body); got.read != 0 || got.creation != 0 {
				t.Fatalf("call %d: %+v", i, got)
			}
		}
	})
}

func TestBreakpointsExpireByClass(t *testing.T) {
	sys := cacheWords("system", 3000)
	tokens := ceil4(textPartLen("", sys))
	cfg := CacheConfig{Mode: "breakpoints", MinTokens: 256, TTL: time.Second, LongTTL: 10 * time.Second}
	for _, c := range []struct {
		mark map[string]any
		want int
	}{{longMark, tokens}, {shortMark, 0}} {
		v := cacheVendor(t, cfg)
		body := messagesBody([]any{textPart(sys, c.mark)}, userHi, nil)
		cacheAt(t, v, "/v1/messages", body, at(0), at(0))
		if u := cacheAt(t, v, "/v1/messages", body, at(2*time.Second), at(2*time.Second)); u.Cached != c.want {
			t.Fatalf("marker %v: read %d 2 s later, want %d", c.mark, u.Cached, c.want)
		}
	}
}

func TestLookbackTwentyBlocks(t *testing.T) {
	sys := cacheWords("system", 3000)
	tokens := ceil4(textPartLen("", sys))
	first := messagesBody([]any{textPart(sys, shortMark)}, userHi, nil)
	// more is the system block unmarked, then n more blocks with the last one marked.
	more := func(n int) string {
		system := []any{textPart(sys, nil)}
		for i := 1; i <= n; i++ {
			var cc any
			if i == n {
				cc = shortMark
			}
			system = append(system, textPart(cacheWords("part", 40+i), cc))
		}
		return messagesBody(system, userHi, nil)
	}
	for _, c := range []struct{ n, want int }{{19, tokens}, {20, 0}} {
		v := cacheVendor(t, CacheConfig{Mode: "breakpoints", MinTokens: 256})
		cacheAt(t, v, "/v1/messages", first, at(0), at(0))
		if u := cacheAt(t, v, "/v1/messages", more(c.n), at(time.Second), at(time.Second)); u.Cached != c.want {
			t.Fatalf("%d more blocks: read %d, want %d", c.n, u.Cached, c.want)
		}
	}
}

func TestTopLevelCacheControl(t *testing.T) {
	v := Start(t)
	setCache(t, v, CacheConfig{Mode: "breakpoints", MinTokens: 256})
	body := messagesBody([]any{textPart(cacheWords("system", 3000), nil)}, userHi, shortMark)
	first := messagesCounts(t, v, body)
	if first.write5m <= 0 || first.input != 0 || first.read != 0 {
		t.Fatalf("first %+v: want the whole prompt written", first)
	}
	if got := messagesCounts(t, v, body); got.read != first.write5m || got.input != 0 || got.creation != 0 {
		t.Fatalf("second %+v: want %d reads", got, first.write5m)
	}
}

func TestScriptedUsageWins(t *testing.T) {
	v := Start(t)
	setCache(t, v, CacheConfig{Mode: "auto", BlockTokens: 64, MinTokens: 256})
	body := chatBody(cacheWords("system", 2000), "hi")
	v.Script(Reply{Usage: &Usage{Prompt: 100, Completion: 20, Cached: 40}})
	if prompt, cached := chatCounts(t, v, body); prompt != 100 || cached != 40 {
		t.Fatalf("scripted: prompt %d, cached %d", prompt, cached)
	}
	v.SetRules([]Rule{{Reply: Reply{Usage: &Usage{Prompt: 70, Completion: 3}}, Contains: "rule please"}})
	if prompt, cached := chatCounts(t, v, chatBody(cacheWords("system", 2000), "rule please")); prompt != 70 || cached != 0 {
		t.Fatalf("rule: prompt %d, cached %d", prompt, cached)
	}
	if st := v.CacheStats(); st.Requests != 0 || st.PromptTokens != 0 {
		t.Fatalf("a scripted or rule usage was counted: %+v", st)
	}
	// Neither wrote to the cache: the first answer the cache gives misses.
	if _, cached := chatCounts(t, v, body); cached != 0 {
		t.Fatalf("cached %d", cached)
	}
}

func TestCacheRoute(t *testing.T) {
	v := Start(t)
	setCache(t, v, CacheConfig{Mode: "auto", BlockTokens: 64, MinTokens: 256})
	body := chatBody(cacheWords("system", 2000), "hi")
	chatCounts(t, v, body)
	if _, cached := chatCounts(t, v, body); cached == 0 {
		t.Fatal("the second call did not read")
	}

	status, _, b := fakeCall(t, v, "DELETE", "/_fake/cache", "")
	var st CacheStats
	if err := json.Unmarshal(b, &st); err != nil || status != 200 || st != (CacheStats{Mode: "auto", Replicas: 1}) {
		t.Fatalf("%d %s", status, b)
	}
	if _, cached := chatCounts(t, v, body); cached != 0 {
		t.Fatalf("read %d after DELETE", cached)
	}
	if st := v.CacheStats(); st.Requests != 1 {
		t.Fatalf("%+v", st)
	}

	status, h, b := fakeCall(t, v, "PUT", "/_fake/cache", "{}")
	if status != 405 || h.Get("Allow") != "GET, DELETE" || fakeJSON(t, b)["error"] != "use GET or DELETE /_fake/cache" {
		t.Fatalf("%d %q %s", status, h.Get("Allow"), b)
	}

	if _, cached := chatCounts(t, v, body); cached == 0 {
		t.Fatal("the call after the refill did not read")
	}
	if status, _, b := fakeCall(t, v, "POST", "/_fake/reset", ""); status != 200 {
		t.Fatalf("%d %s", status, b)
	}
	if st := v.CacheStats(); st != (CacheStats{Mode: "auto", Replicas: 1}) {
		t.Fatalf("after reset %+v", st)
	}
	if _, cached := chatCounts(t, v, body); cached != 0 {
		t.Fatalf("read %d after reset", cached)
	}
}

func TestCacheFlags(t *testing.T) {
	apply := defineAndParse(t, "-cache", "auto", "-cache-block", "64", "-cache-min", "256", "-cache-ttl", "2s",
		"-replicas", "4", "-affinity", "random")
	v := Start(t)
	if err := apply(v); err != nil {
		t.Fatal(err)
	}
	if st := v.CacheStats(); st.Mode != "auto" || st.Replicas != 4 {
		t.Fatalf("%+v", st)
	}
	want := CacheConfig{Mode: "auto", BlockTokens: 64, MinTokens: 256, TTL: 2 * time.Second, LongTTL: time.Hour,
		Replicas: 4, Affinity: "random"}
	if got := cacheOf(v).cfg; got != want {
		t.Fatalf("config %+v, want %+v", got, want)
	}

	v = Start(t)
	if err := defineAndParse(t, "-cache", "breakpoints", "-cache-long-ttl", "10s")(v); err != nil {
		t.Fatal(err)
	}
	if got := cacheOf(v).cfg; got.Mode != "breakpoints" || got.LongTTL != 10*time.Second || got.BlockTokens != 128 ||
		got.MinTokens != 1024 || got.TTL != 5*time.Minute || got.Replicas != 1 || got.Affinity != "sticky" {
		t.Fatalf("config %+v", got)
	}

	for _, c := range []struct {
		args []string
		err  string
	}{
		{[]string{"-replicas", "4"}, "fakevendor: -cache-block, -cache-min, -cache-ttl, -cache-long-ttl, -replicas and -affinity need -cache"},
		{[]string{"-cache", "sometimes"}, `fakevendor: cache mode must be auto or breakpoints, got "sometimes"`},
		{[]string{"-cache", "auto", "-affinity", "nearest"}, `fakevendor: affinity must be sticky or random, got "nearest"`},
		{[]string{"-cache", "auto", "-replicas", "-1"}, "fakevendor: cache Replicas cannot be negative"},
		// Its bytes would overflow the block loop and grow it until memory runs out.
		{[]string{"-cache", "auto", "-cache-block", "4611686018427387904"}, "fakevendor: cache BlockTokens 4611686018427387904 is too large"},
		// Each replica's map is made up front, so a huge count would use up memory before the first request.
		// 1025 goes first: without the cap it fails the test before the huge count is tried.
		{[]string{"-cache", "auto", "-replicas", "1025"}, "fakevendor: cache Replicas 1025 is too large, at most 1024"},
		{[]string{"-cache", "auto", "-replicas", "2147483647"}, "fakevendor: cache Replicas 2147483647 is too large, at most 1024"},
	} {
		v := Start(t)
		if err := defineAndParse(t, c.args...)(v); err == nil || err.Error() != c.err {
			t.Fatalf("%q: err %v, want %q", c.args, err, c.err)
		}
		if st := v.CacheStats(); st.Mode != "off" {
			t.Fatalf("%q: %+v", c.args, st)
		}
	}

	// No cache flag: nothing to apply, the cache stays off.
	v = Start(t)
	if err := defineAndParse(t)(v); err != nil || v.CacheStats().Mode != "off" {
		t.Fatalf("err %v, %+v", err, v.CacheStats())
	}
}

func TestCacheUsageFallsBack(t *testing.T) {
	v := &Vendor{UsageFor: func(Request) *Usage { return &Usage{Prompt: 1, Completion: 9, Reasoning: 2} }}
	setCache(t, v, CacheConfig{Mode: "auto", BlockTokens: 64, MinTokens: 256})
	t.Cleanup(func() { caches.Delete(v) })

	// A chat call: the cache gives the prompt counts, the earlier UsageFor the rest.
	sys := cacheWords("system", 2000)
	u := cacheAt(t, v, "/v1/chat/completions", chatBody(sys, "hi"), t0, t0)
	if want := ceil4(chatBlockLen("system", sys) + chatBlockLen("user", "hi")); u.Prompt != want ||
		u.Completion != 9 || u.Reasoning != 2 {
		t.Fatalf("chat usage %+v, want prompt %d, completion 9 and reasoning 2", u, want)
	}

	// Another route, and a body that is not JSON: the earlier UsageFor alone, and the cache counts nothing.
	for _, c := range []struct{ pattern, body string }{
		{"/v1/embeddings", `{"model":"e-1","input":"` + sys + `"}`},
		{"/v1/chat/completions", "not json{"},
	} {
		got := v.UsageFor(Request{Method: "POST", Path: c.pattern, Pattern: c.pattern, Header: http.Header{},
			Body: []byte(c.body), ReceivedAt: t0})
		if got == nil || *got != (Usage{Prompt: 1, Completion: 9, Reasoning: 2}) {
			t.Fatalf("%s %q: usage %+v, want the earlier UsageFor's", c.pattern, c.body, got)
		}
	}
	if st := v.CacheStats(); st.Requests != 1 {
		t.Fatalf("the cache counted %d requests, want the chat call's 1", st.Requests)
	}
}

func TestCacheSweepsExpiredEntries(t *testing.T) {
	v := cacheVendor(t, CacheConfig{Mode: "auto", BlockTokens: 64, MinTokens: 256, TTL: time.Minute})
	const path = "/v1/chat/completions"
	entries := func() int {
		pc := cacheOf(v)
		pc.mu.Lock()
		defer pc.mu.Unlock()
		return len(pc.replicas[0])
	}
	cacheAt(t, v, path, chatBody(cacheWords("system", 2000), "hi"), t0, t0)
	written := entries()
	if written == 0 {
		t.Fatal("the first call wrote nothing")
	}
	// Calls below the minimum, after every entry expired: they neither read nor write. The sweep comes with
	// the 1,000th request.
	small := chatBody("s", "hi")
	for range sweepEvery - 2 {
		cacheAt(t, v, path, small, at(2*time.Minute), at(2*time.Minute))
	}
	if n := entries(); n != written {
		t.Fatalf("%d entries after 999 requests, want the %d expired ones still there", n, written)
	}
	cacheAt(t, v, path, small, at(2*time.Minute), at(2*time.Minute))
	if n := entries(); n != 0 {
		t.Fatalf("%d entries after the 1,000th request, want the sweep to drop every expired one", n)
	}
}

func TestCloseDropsTheCache(t *testing.T) {
	v, err := New("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	setCache(t, v, CacheConfig{Mode: "auto"})
	v.Close()
	if _, held := caches.Load(v); held {
		t.Fatal("caches still holds a closed vendor")
	}
}
