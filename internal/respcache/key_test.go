// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package respcache

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"testing"

	"github.com/Ken-Technology/bobr/internal/adapter/anthropic"
	"github.com/Ken-Technology/bobr/internal/adapter/openai"
	"github.com/Ken-Technology/bobr/internal/core"
)

// testMaster is a fixed 32-byte master key.
var testMaster = bytes.Repeat([]byte{7}, 32)

func testKeyer(t *testing.T) *Keyer {
	t.Helper()
	k, err := NewKeyer(testMaster)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// testResolved is support.reply's config with the response cache on and one ignored extra field.
func testResolved() *core.Resolved {
	return &core.Resolved{Operation: "support.reply", Variant: "default", ModelName: "small-1",
		Settings: core.Settings{Cache: &core.CachePolicy{Response: true, IgnoreFields: []string{"trace_ref"}}}}
}

// testRequest is a new chat request at temperature 0, as the pipeline hands it to the cache.
func testRequest() *core.Request {
	temp := 0.0
	return &core.Request{
		System:      []core.ContentPart{{Type: core.PartText, Text: "Be brief."}},
		Messages:    []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "Hi"}}}},
		MaxTokens:   512,
		Temperature: &temp,
	}
}

func ptr[T any](v T) *T { return &v }

func TestKeyLeavesOutTransport(t *testing.T) {
	k := testKeyer(t)
	rs := testResolved()
	key := func(change func(r *core.Request)) []byte {
		r := testRequest()
		change(r)
		return k.Key("demo", "t:t1", rs, r)
	}
	base := key(func(*core.Request) {})
	if len(base) != 32 {
		t.Fatalf("key length %d, want 32", len(base))
	}
	changes := map[string]func(r *core.Request){
		"stream":           func(r *core.Request) { r.Stream = true },
		"prompt_cache_key": func(r *core.Request) { r.PromptCacheKey = "pk-1" },
		"session_id":       func(r *core.Request) { r.SessionID = "s-1" },
		"format":           func(r *core.Request) { r.Format = "anthropic" },
		"cache hints": func(r *core.Request) {
			r.System[0].Cache = &core.CacheHint{TTLSeconds: 3600}
			r.Messages[0].Content[0].Cache = &core.CacheHint{}
		},
		"ignored field": func(r *core.Request) { r.Extra = map[string]json.RawMessage{"trace_ref": json.RawMessage(`"abc"`)} },
	}
	for _, name := range []string{"user", "metadata", "store", "service_tier", "stream_options", "prompt_cache_retention"} {
		changes["extra "+name] = func(r *core.Request) { r.Extra = map[string]json.RawMessage{name: json.RawMessage(`{"a":1}`)} }
	}
	for name, change := range changes {
		if got := key(change); !bytes.Equal(got, base) {
			t.Errorf("%s changed the key", name)
		}
	}
}

func TestKeyChangesWithEachInput(t *testing.T) {
	k := testKeyer(t)
	base := k.Key("demo", "t:t1", testResolved(), testRequest())
	seen := map[string]string{string(base): "base"}
	check := func(name string, key []byte) {
		t.Helper()
		if prev, ok := seen[string(key)]; ok {
			t.Errorf("%s gives the same key as %s", name, prev)
		}
		seen[string(key)] = name
	}
	withRS := func(change func(rs *core.Resolved)) []byte {
		rs := testResolved()
		change(rs)
		return k.Key("demo", "t:t1", rs, testRequest())
	}
	withReq := func(change func(r *core.Request)) []byte {
		r := testRequest()
		change(r)
		return k.Key("demo", "t:t1", testResolved(), r)
	}
	check("project", k.Key("other", "t:t1", testResolved(), testRequest()))
	check("scope", k.Key("demo", "t:t2", testResolved(), testRequest()))
	check("shared scope", k.Key("demo", core.CacheSharedScope, testResolved(), testRequest()))
	check("operation", withRS(func(rs *core.Resolved) { rs.Operation = "support.triage" }))
	check("variant", withRS(func(rs *core.Resolved) { rs.Variant = "b" }))
	check("model name", withRS(func(rs *core.Resolved) { rs.ModelName = "small-2" }))
	check("resolved thinking", withRS(func(rs *core.Resolved) { rs.Settings.Thinking = core.ThinkingLow }))
	check("system text", withReq(func(r *core.Request) { r.System[0].Text = "Be kind." }))
	check("message text", withReq(func(r *core.Request) { r.Messages[0].Content[0].Text = "Hello" }))
	check("trailing space", withReq(func(r *core.Request) { r.Messages[0].Content[0].Text = "Hi " }))
	check("response_format", withReq(func(r *core.Request) { r.ResponseFormat = &core.ResponseFormat{Type: "json_object"} }))
	check("max_tokens", withReq(func(r *core.Request) { r.MaxTokens = 256 }))
	check("temperature", withReq(func(r *core.Request) { r.Temperature = ptr(0.5) }))
	check("no temperature", withReq(func(r *core.Request) { r.Temperature = nil }))
	check("top_p", withReq(func(r *core.Request) { r.TopP = ptr(0.9) }))
	check("stop", withReq(func(r *core.Request) { r.Stop = []string{"END"} }))
	check("request thinking", withReq(func(r *core.Request) { r.Thinking = core.ThinkingHigh }))
	check("extra field", withReq(func(r *core.Request) { r.Extra = map[string]json.RawMessage{"seed": json.RawMessage(`7`)} }))

	// The resolved thinking wins over the request's: the request's level then changes nothing.
	both := func(asked core.ThinkingLevel) []byte {
		rs := testResolved()
		rs.Settings.Thinking = core.ThinkingLow
		r := testRequest()
		r.Thinking = asked
		return k.Key("demo", "t:t1", rs, r)
	}
	if !bytes.Equal(both(core.ThinkingHigh), both(core.ThinkingMedium)) {
		t.Error("the request's thinking changed the key while the resolved thinking was set")
	}
	if !bytes.Equal(both(""), withRS(func(rs *core.Resolved) { rs.Settings.Thinking = core.ThinkingLow })) {
		t.Error("the resolved thinking keys differently with and without a request level")
	}
}

func TestKeySameAcrossShapes(t *testing.T) {
	k := testKeyer(t)
	rs := &core.Resolved{Operation: "support.reply", Variant: "default", ModelName: "small-1",
		Settings: core.Settings{MaxTokens: 512, Temperature: ptr(0.0), Thinking: core.ThinkingLow,
			Cache: &core.CachePolicy{Response: true}}}
	// asSent applies the operation's max tokens and temperature, as the pipeline does before the lookup.
	asSent := func(r *core.Request) *core.Request {
		r.MaxTokens = rs.Settings.MaxTokens
		r.Temperature = ptr(*rs.Settings.Temperature)
		return r
	}

	oa, _, err := openai.DecodeRequest([]byte(`{"model":"small-1","messages":[{"role":"user","content":"Say hi to Ana"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	an, _, err := anthropic.DecodeRequest([]byte(`{"model":"small-1","max_tokens":512,"messages":[{"role":"user","content":"Say hi to Ana"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	var native core.Request
	if err := json.Unmarshal([]byte(`{"messages":[{"role":"user","content":[{"type":"text","text":"Say hi to Ana"}]}]}`), &native); err != nil {
		t.Fatal(err)
	}
	native.Format = "native"

	want := k.Key("demo", "t:t1", rs, asSent(oa))
	if got := k.Key("demo", "t:t1", rs, asSent(an)); !bytes.Equal(got, want) {
		t.Errorf("anthropic key differs from openai's:\n openai %+v\n anthropic %+v", *oa, *an)
	}
	if got := k.Key("demo", "t:t1", rs, asSent(&native)); !bytes.Equal(got, want) {
		t.Errorf("native key differs from openai's")
	}
}

func TestKeyIsKeyedByMaster(t *testing.T) {
	k1 := testKeyer(t)
	k2, err := NewKeyer(bytes.Repeat([]byte{8}, 32))
	if err != nil {
		t.Fatal(err)
	}
	rs, req := testResolved(), testRequest()
	key := k1.Key("demo", "t:t1", rs, req)
	if bytes.Equal(key, k2.Key("demo", "t:t1", rs, req)) {
		t.Error("two master keys give one key")
	}
	material := bytes.Join([][]byte{[]byte(KeyVersion), []byte("demo"), []byte("t:t1"), []byte(rs.Operation),
		[]byte(rs.Variant), []byte(rs.ModelName), mustMarshal(canonicalFields(rs, req).request())}, []byte{0})
	plain := sha256.Sum256(material)
	if bytes.Equal(key, plain[:]) {
		t.Error("the key is the plain SHA-256 of the material")
	}
	if _, err := NewKeyer(make([]byte, 16)); err == nil {
		t.Error("a 16-byte master key was taken")
	}
	// NewMAC is keyed like the cache key: the same material gives the key.
	m := k1.NewMAC()
	m.Write(material)
	if !bytes.Equal(m.Sum(nil), key) {
		t.Error("NewMAC over the material does not give the key")
	}
}

func TestComponentHashes(t *testing.T) {
	k := testKeyer(t)
	base := k.ComponentHashes(testResolved(), testRequest())
	if base.System == 0 || base.Messages == 0 || base.Parameters == 0 || base.Extra == 0 || base.Model == 0 {
		t.Fatalf("a zero hash: %+v", base)
	}
	differs := func(name string, rs *core.Resolved, r *core.Request, want ...string) {
		t.Helper()
		got := base.Differs(k.ComponentHashes(rs, r))
		if len(got) != len(want) || (len(want) > 0 && got[0] != want[0]) {
			t.Errorf("%s: differs %v, want %v", name, got, want)
		}
	}
	r := testRequest()
	r.Messages[0].Content[0].Text = "Hello"
	differs("message", testResolved(), r, "messages")
	r = testRequest()
	r.Temperature = ptr(0.2)
	differs("temperature", testResolved(), r, "parameters")
	rs := testResolved()
	rs.ModelName = "small-2"
	differs("model", rs, testRequest(), "model")
	r = testRequest()
	r.Extra = map[string]json.RawMessage{"trace_ref": json.RawMessage(`"x"`), "user": json.RawMessage(`"u1"`)}
	differs("ignored extra", testResolved(), r)
	r = testRequest()
	r.Extra = map[string]json.RawMessage{"seed": json.RawMessage(`1`)}
	differs("extra", testResolved(), r, "extra")
}
