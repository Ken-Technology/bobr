// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package sessionpin

import (
	"context"
	"maps"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// fakeAdapter records the request and target it got, and answers to the name it is given.
type fakeAdapter struct {
	name    string
	req     *core.Request
	target  core.Target
	embed   *core.EmbedRequest
	rerank  *core.RerankRequest
	streams int
}

func (a *fakeAdapter) Name() string { return a.name }

func (a *fakeAdapter) Chat(ctx context.Context, t core.Target, req *core.Request) (*core.Response, error) {
	a.req, a.target = req, t
	return &core.Response{ID: "r-1"}, nil
}

func (a *fakeAdapter) ChatStream(ctx context.Context, t core.Target, req *core.Request) (core.Stream, error) {
	a.req, a.target = req, t
	a.streams++
	return nil, nil
}

func (a *fakeAdapter) Embed(ctx context.Context, t core.Target, req *core.EmbedRequest) (*core.EmbedResponse, error) {
	a.embed, a.target = req, t
	return &core.EmbedResponse{}, nil
}

func (a *fakeAdapter) Rerank(ctx context.Context, t core.Target, req *core.RerankRequest) (*core.RerankResponse, error) {
	a.rerank, a.target = req, t
	return &core.RerankResponse{}, nil
}

func keyReq() *core.Request {
	return &core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "hi"}}}}}
}

func stateCtx(st *callState) context.Context {
	return context.WithValue(context.Background(), stateKey{}, st)
}

func TestCacheKeysSetsTheKey(t *testing.T) {
	for _, name := range []string{"openai", "anthropic"} {
		for _, stream := range []bool{false, true} {
			inner := &fakeAdapter{name: name}
			ad := CacheKeys(inner)
			req := keyReq()
			target := core.Target{Vendor: "v1", Headers: map[string]string{"X-Bobr-Hop": "1"}}
			before := maps.Clone(target.Headers)
			ctx := stateCtx(&callState{key: "bobr-k", modelCache: true})
			var err error
			if stream {
				_, err = ad.ChatStream(ctx, target, req)
			} else {
				_, err = ad.Chat(ctx, target, req)
			}
			if err != nil {
				t.Fatal(err)
			}
			if inner.req == req || inner.req.PromptCacheKey != "bobr-k" || len(inner.req.Messages) != 1 {
				t.Fatalf("%s stream=%v: the inner adapter got %+v", name, stream, inner.req)
			}
			if req.PromptCacheKey != "" || !maps.Equal(target.Headers, before) {
				t.Fatalf("%s stream=%v: the caller's request or headers changed: %q %v", name, stream, req.PromptCacheKey, target.Headers)
			}
			got := inner.target.Headers["x-session-affinity"]
			if name == "openai" && got != "bobr-k" || name == "anthropic" && got != "" {
				t.Fatalf("%s stream=%v: x-session-affinity = %q", name, stream, got)
			}
			if inner.target.Headers["X-Bobr-Hop"] != "1" || inner.target.Vendor != "v1" {
				t.Fatalf("%s stream=%v: target = %+v", name, stream, inner.target)
			}
		}
	}
}

func TestCacheKeysFollowsTheTarget(t *testing.T) {
	off, on := &core.Capabilities{PromptCache: false}, &core.Capabilities{PromptCache: true}
	cases := []struct {
		name       string
		modelCache bool
		caps       *core.Capabilities
		want       string
	}{
		{"model on", true, nil, "bobr-k"},
		{"model off", false, nil, ""},
		{"route vendor off", true, off, ""},
		{"route vendor on", false, on, "bobr-k"},
	}
	for _, c := range cases {
		inner := &fakeAdapter{name: "openai"}
		target := core.Target{Route: core.RouteVendor{Vendor: "v1", Capabilities: c.caps}}
		if _, err := CacheKeys(inner).Chat(stateCtx(&callState{key: "bobr-k", modelCache: c.modelCache}), target, keyReq()); err != nil {
			t.Fatal(err)
		}
		if inner.req.PromptCacheKey != c.want || inner.target.Headers["x-session-affinity"] != c.want {
			t.Fatalf("%s: key %q, header %q", c.name, inner.req.PromptCacheKey, inner.target.Headers["x-session-affinity"])
		}
	}
	// No key in the state (a call pinned by its prefix): nothing is added.
	inner := &fakeAdapter{name: "openai"}
	req := keyReq()
	if _, err := CacheKeys(inner).Chat(stateCtx(&callState{modelCache: true}), core.Target{}, req); err != nil {
		t.Fatal(err)
	}
	if inner.req != req || inner.target.Headers != nil {
		t.Fatalf("a state with no key changed the call: %+v %v", inner.req, inner.target.Headers)
	}
}

func TestCacheKeysKeepsTheCallersKey(t *testing.T) {
	inner := &fakeAdapter{name: "openai"}
	req := keyReq()
	req.PromptCacheKey = "mine"
	if _, err := CacheKeys(inner).Chat(stateCtx(&callState{key: "bobr-k", modelCache: true}), core.Target{}, req); err != nil {
		t.Fatal(err)
	}
	if inner.req != req || inner.req.PromptCacheKey != "mine" || inner.target.Headers["x-session-affinity"] != "" {
		t.Fatalf("the inner adapter got %+v %v", inner.req, inner.target.Headers)
	}
}

func TestCacheKeysNotesALongCache(t *testing.T) {
	hint := func(ttl int) *core.CacheHint { return &core.CacheHint{TTLSeconds: ttl} }
	cases := []struct {
		name string
		edit func(r *core.Request)
		long bool
	}{
		{"no hint", func(r *core.Request) {}, false},
		{"5 minutes", func(r *core.Request) { r.Messages[0].Content[0].Cache = hint(300) }, false},
		{"default", func(r *core.Request) { r.Messages[0].Content[0].Cache = hint(0) }, false},
		{"system", func(r *core.Request) {
			r.System = []core.ContentPart{{Type: core.PartText, Text: "rules", Cache: hint(3600)}}
		}, true},
		{"message", func(r *core.Request) { r.Messages[0].Content[0].Cache = hint(301) }, true},
		{"tool", func(r *core.Request) { r.Tools = []core.Tool{{Name: "find", Cache: hint(3600)}} }, true},
	}
	for _, c := range cases {
		req := keyReq()
		c.edit(req)
		st := &callState{}
		if _, err := CacheKeys(&fakeAdapter{name: "anthropic"}).Chat(stateCtx(st), core.Target{}, req); err != nil {
			t.Fatal(err)
		}
		if st.long.Load() != c.long {
			t.Fatalf("%s: long = %v", c.name, st.long.Load())
		}
	}
}

func TestCacheKeysWithNoState(t *testing.T) {
	inner := &fakeAdapter{name: "openai"}
	req := keyReq()
	target := core.Target{Vendor: "v1", Headers: map[string]string{"a": "b"}}
	if _, err := CacheKeys(inner).Chat(context.Background(), target, req); err != nil {
		t.Fatal(err)
	}
	if inner.req != req || inner.target.Vendor != "v1" || len(inner.target.Headers) != 1 {
		t.Fatalf("the inner adapter got %+v %+v", inner.req, inner.target)
	}
	if _, err := CacheKeys(inner).ChatStream(context.Background(), target, req); err != nil || inner.req != req || inner.streams != 1 {
		t.Fatalf("stream: %v", err)
	}
}

func TestCacheKeysPassesTheRestThrough(t *testing.T) {
	inner := &fakeAdapter{name: "openai"}
	ad := CacheKeys(inner)
	if ad.Name() != "openai" {
		t.Fatalf("Name = %q", ad.Name())
	}
	ctx := stateCtx(&callState{key: "bobr-k", modelCache: true})
	target := core.Target{Vendor: "v1"}
	er := &core.EmbedRequest{}
	if _, err := ad.Embed(ctx, target, er); err != nil || inner.embed != er || inner.target.Vendor != "v1" || inner.target.Headers != nil {
		t.Fatalf("Embed: %v %+v", err, inner.target)
	}
	rr := &core.RerankRequest{}
	if _, err := ad.Rerank(ctx, target, rr); err != nil || inner.rerank != rr || inner.target.Headers != nil {
		t.Fatalf("Rerank: %v %+v", err, inner.target)
	}
}
