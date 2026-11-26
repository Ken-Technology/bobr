// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptcache

import (
	"context"
	"maps"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/adapter/openai"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/sessionpin"
)

// affinityRecorder is an adapter that keeps the target and request each call got.
type affinityRecorder struct {
	targets []core.Target
	reqs    []*core.Request
	embed   *core.EmbedRequest
	rerank  *core.RerankRequest
}

func (a *affinityRecorder) Name() string { return "recorder" }

func (a *affinityRecorder) Chat(_ context.Context, t core.Target, req *core.Request) (*core.Response, error) {
	a.targets, a.reqs = append(a.targets, t), append(a.reqs, req)
	return &core.Response{}, nil
}

func (a *affinityRecorder) ChatStream(_ context.Context, t core.Target, req *core.Request) (core.Stream, error) {
	a.targets, a.reqs = append(a.targets, t), append(a.reqs, req)
	return nil, nil
}

func (a *affinityRecorder) Embed(_ context.Context, t core.Target, req *core.EmbedRequest) (*core.EmbedResponse, error) {
	a.targets, a.embed = append(a.targets, t), req
	return &core.EmbedResponse{}, nil
}

func (a *affinityRecorder) Rerank(_ context.Context, t core.Target, req *core.RerankRequest) (*core.RerankResponse, error) {
	a.targets, a.rerank = append(a.targets, t), req
	return &core.RerankResponse{}, nil
}

// affinityTarget is an openai target whose route vendor sends the key in x-affinity.
func affinityTarget(headers map[string]string) core.Target {
	return core.Target{Vendor: "fake-a", Adapter: "openai", VendorModel: "small-1", Headers: headers,
		Route: core.RouteVendor{Vendor: "fake-a", PromptCacheRules: &core.PromptCacheRules{Mode: core.PromptCacheAuto,
			Affinity: "header:x-affinity"}}}
}

func affinityReq(key string) *core.Request {
	return &core.Request{PromptCacheKey: key,
		Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "hi"}}}}}
}

// affinityBoth calls Chat and ChatStream through the wrapper and returns what the inner adapter got.
func affinityBoth(t *testing.T, tg core.Target, req *core.Request) *affinityRecorder {
	t.Helper()
	rec := &affinityRecorder{}
	ad := AffinityHeaders(rec)
	if _, err := ad.Chat(context.Background(), tg, req); err != nil {
		t.Fatal(err)
	}
	if _, err := ad.ChatStream(context.Background(), tg, req); err != nil {
		t.Fatal(err)
	}
	if len(rec.targets) != 2 {
		t.Fatalf("the inner adapter got %d calls, want 2", len(rec.targets))
	}
	for i, r := range rec.reqs {
		if r != req {
			t.Fatalf("call %d: the inner adapter got another request", i)
		}
	}
	return rec
}

func TestAffinityHeaderSent(t *testing.T) {
	headers := map[string]string{"x-keep": "1"}
	rec := affinityBoth(t, affinityTarget(headers), affinityReq("k1"))
	want := map[string]string{"x-keep": "1", "x-affinity": "k1"}
	for i, got := range rec.targets {
		if !maps.Equal(got.Headers, want) {
			t.Errorf("call %d: headers %v, want %v", i, got.Headers, want)
		}
	}
	if len(headers) != 1 || headers["x-keep"] != "1" {
		t.Errorf("the caller's headers changed: %v", headers)
	}
}

func TestAffinityHeaderReplacesOtherCase(t *testing.T) {
	headers := map[string]string{"X-Affinity": "old"}
	rec := affinityBoth(t, affinityTarget(headers), affinityReq("k1"))
	want := map[string]string{"x-affinity": "k1"}
	for i, got := range rec.targets {
		if !maps.Equal(got.Headers, want) {
			t.Errorf("call %d: headers %v, want %v", i, got.Headers, want)
		}
	}
	if len(headers) != 1 || headers["X-Affinity"] != "old" {
		t.Errorf("the caller's headers changed: %v", headers)
	}
}

func TestAffinityNoKeyNoHeader(t *testing.T) {
	headers := map[string]string{"x-keep": "1"}
	rec := affinityBoth(t, affinityTarget(headers), affinityReq(""))
	for i, got := range rec.targets {
		if reflect.ValueOf(got.Headers).Pointer() != reflect.ValueOf(headers).Pointer() || len(got.Headers) != 1 {
			t.Errorf("call %d: headers %v, want the caller's own map unchanged", i, got.Headers)
		}
	}

	// A nil request passes through too.
	rec = &affinityRecorder{}
	if _, err := AffinityHeaders(rec).Chat(context.Background(), affinityTarget(headers), nil); err != nil {
		t.Fatal(err)
	}
	if len(rec.targets) != 1 || len(rec.targets[0].Headers) != 1 {
		t.Errorf("a nil request: headers %v", rec.targets[0].Headers)
	}
}

func TestAffinityOtherRules(t *testing.T) {
	for _, c := range []struct {
		name  string
		rules *core.PromptCacheRules
	}{
		{"the openai defaults (prompt_cache_key)", nil},
		{"affinity none", &core.PromptCacheRules{Mode: core.PromptCacheAuto, Affinity: core.AffinityNone}},
		{"affinity unset", &core.PromptCacheRules{Mode: core.PromptCacheAuto}},
	} {
		tg := affinityTarget(map[string]string{"x-keep": "1"})
		tg.Route.PromptCacheRules = c.rules
		rec := affinityBoth(t, tg, affinityReq("k1"))
		for i, got := range rec.targets {
			if !maps.Equal(got.Headers, map[string]string{"x-keep": "1"}) {
				t.Errorf("%s, call %d: headers %v, want x-keep only", c.name, i, got.Headers)
			}
		}
	}
}

// A key that is not a plain header value (a control character, a byte above 0x7e, or more than 256 bytes) goes
// in the body only: the HTTP client refuses such a header and fails the call before it leaves.
func TestAffinityKeyNotAHeaderValue(t *testing.T) {
	for name, key := range map[string]string{
		"a control character": "a\x01b",
		"a newline":           "a\nb",
		"DEL":                 "a\x7fb",
		"a non-ASCII byte":    "caf\u00e9",
		"300 bytes":           strings.Repeat("k", 300),
	} {
		rec := affinityBoth(t, affinityTarget(map[string]string{"x-keep": "1"}), affinityReq(key))
		for i, got := range rec.targets {
			if !maps.Equal(got.Headers, map[string]string{"x-keep": "1"}) {
				t.Errorf("%s, call %d: headers %q, want x-keep only", name, i, got.Headers)
			}
		}
	}

	// 256 printable bytes are still sent.
	key := strings.Repeat("k", 256)
	rec := affinityBoth(t, affinityTarget(nil), affinityReq(key))
	for i, got := range rec.targets {
		if got.Headers["x-affinity"] != key {
			t.Errorf("a 256-byte key, call %d: headers %q, want it in x-affinity", i, got.Headers)
		}
	}
}

// The header that carries the vendor key is never replaced by the affinity key: the vendor's own key_header,
// or the adapter's default when it has none.
func TestAffinityNeverReplacesKeyHeader(t *testing.T) {
	tg := affinityTarget(map[string]string{"x-keep": "1"})
	tg.KeyHeader = "X-Vendor-Key"
	tg.Route.PromptCacheRules.Affinity = "header:x-vendor-key"
	rec := affinityBoth(t, tg, affinityReq("k1"))
	for i, got := range rec.targets {
		if !maps.Equal(got.Headers, map[string]string{"x-keep": "1"}) {
			t.Errorf("the vendor's key_header, call %d: headers %v, want x-keep only", i, got.Headers)
		}
	}

	// No key_header: the openai adapter's key goes in Authorization. (Validate refuses this rule; the wrapper
	// does not rely on it.)
	tg = affinityTarget(map[string]string{"x-keep": "1"})
	tg.Route.PromptCacheRules.Affinity = "header:authorization"
	rec = affinityBoth(t, tg, affinityReq("k1"))
	for i, got := range rec.targets {
		if !maps.Equal(got.Headers, map[string]string{"x-keep": "1"}) {
			t.Errorf("the adapter's default, call %d: headers %v, want x-keep only", i, got.Headers)
		}
	}
}

func TestAffinityPassesThrough(t *testing.T) {
	rec := &affinityRecorder{}
	ad := AffinityHeaders(rec)
	if ad.Name() != "recorder" {
		t.Errorf("Name %q", ad.Name())
	}
	tg := affinityTarget(map[string]string{"x-keep": "1"})
	er := &core.EmbedRequest{Input: []string{"a"}}
	if _, err := ad.Embed(context.Background(), tg, er); err != nil {
		t.Fatal(err)
	}
	rr := &core.RerankRequest{Query: "q", Documents: []string{"d"}}
	if _, err := ad.Rerank(context.Background(), tg, rr); err != nil {
		t.Fatal(err)
	}
	if rec.embed != er || rec.rerank != rr || len(rec.targets) != 2 {
		t.Fatalf("Embed and Rerank did not reach the inner adapter: %+v", rec)
	}
	for i, got := range rec.targets {
		if !maps.Equal(got.Headers, tg.Headers) {
			t.Errorf("call %d: headers %v, want %v", i, got.Headers, tg.Headers)
		}
	}
}

// affinityExtra is an optional interface an adapter may implement.
type affinityExtra interface{ AffinityTestMark() string }

type affinityMarked struct{ affinityRecorder }

func (affinityMarked) AffinityTestMark() string { return "found" }

func TestAffinityUnwraps(t *testing.T) {
	ad := AffinityHeaders(sessionpin.CacheKeys(&affinityMarked{}))
	got, ok := core.AdapterAs[affinityExtra](ad)
	if !ok || got.AffinityTestMark() != "found" {
		t.Fatalf("core.AdapterAs did not reach the inner adapter through both wrappers")
	}
}

func TestAffinityHeaderOnTheWire(t *testing.T) {
	fv := fakevendor.Start(t)
	tg := affinityTarget(nil)
	tg.BaseURL, tg.APIKey = fv.URL+"/v1", "sk-fake-a"
	if _, err := AffinityHeaders(openai.New(http.DefaultClient)).Chat(context.Background(), tg, affinityReq("k1")); err != nil {
		t.Fatal(err)
	}
	reqs := fv.Requests()
	if len(reqs) != 1 {
		t.Fatalf("the fake vendor got %d requests, want 1", len(reqs))
	}
	if got := reqs[0].Header.Get("x-affinity"); got != "k1" {
		t.Fatalf("x-affinity %q, want k1", got)
	}

	// A key with a control character still reaches the vendor, in the body only, and gets an answer.
	resp, err := AffinityHeaders(openai.New(http.DefaultClient)).Chat(context.Background(), tg, affinityReq("a\x01b"))
	if err != nil {
		t.Fatalf("a key with a control character: %v", err)
	}
	if resp == nil || len(resp.Content) == 0 {
		t.Fatalf("a key with a control character: no answer: %+v", resp)
	}
	reqs = fv.Requests()
	if len(reqs) != 2 {
		t.Fatalf("the fake vendor got %d requests, want 2", len(reqs))
	}
	if got, ok := reqs[1].Header["X-Affinity"]; ok {
		t.Fatalf("a key with a control character went in x-affinity: %q", got)
	}
}
