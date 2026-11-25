// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package sessionpin

import (
	"context"
	"maps"
	"sync/atomic"

	"github.com/Ken-Technology/bobr/internal/core"
)

// headerSessionAffinity sends the requests of one session to the same replica of an OpenAI-format vendor,
// where their prompt cache is. A vendor that does not know it ignores it.
const headerSessionAffinity = "x-session-affinity"

// longCacheSeconds is the longest cache entry Anthropic keeps by default. A hint above it asks for the
// one-hour entry, and the call's pin lives LongTTL.
const longCacheSeconds = 300

// callState is what Do tells the adapter of each attempt, through the context, and what the adapter
// tells Do back.
type callState struct {
	key        string // the session's prompt-cache key; "" for a call with no session
	modelCache bool   // the model's capabilities.prompt_cache
	long       atomic.Bool
}

type stateKey struct{}

// stateFrom returns the call state Do put in ctx, or nil.
func stateFrom(ctx context.Context) *callState {
	s, _ := ctx.Value(stateKey{}).(*callState)
	return s
}

// CacheKeys wraps an adapter. For a call Do marked, Chat and ChatStream note whether the request asks for a
// cache entry of more than 5 minutes, and send a copy of the request with the session's key in
// PromptCacheKey when the call has a session, the request has no key of its own, and prompt caching is on
// for the target; an "openai" adapter then also gets the header x-session-affinity with the key.
// Name, Embed and Rerank pass through.
func CacheKeys(inner core.Adapter) core.Adapter {
	return cacheKeys{inner: inner}
}

type cacheKeys struct {
	inner core.Adapter
}

func (c cacheKeys) Name() string { return c.inner.Name() }

// Unwrap returns the adapter cacheKeys wraps, so core.AdapterAs finds its optional interfaces.
func (c cacheKeys) Unwrap() core.Adapter { return c.inner }

func (c cacheKeys) Chat(ctx context.Context, t core.Target, req *core.Request) (*core.Response, error) {
	t, req = c.prepare(ctx, t, req)
	return c.inner.Chat(ctx, t, req)
}

func (c cacheKeys) ChatStream(ctx context.Context, t core.Target, req *core.Request) (core.Stream, error) {
	t, req = c.prepare(ctx, t, req)
	return c.inner.ChatStream(ctx, t, req)
}

func (c cacheKeys) Embed(ctx context.Context, t core.Target, req *core.EmbedRequest) (*core.EmbedResponse, error) {
	return c.inner.Embed(ctx, t, req)
}

func (c cacheKeys) Rerank(ctx context.Context, t core.Target, req *core.RerankRequest) (*core.RerankResponse, error) {
	return c.inner.Rerank(ctx, t, req)
}

// prepare returns the target and request to send. It never writes into req or t.Headers: their slices and
// map are shared with the caller.
func (c cacheKeys) prepare(ctx context.Context, t core.Target, req *core.Request) (core.Target, *core.Request) {
	state := stateFrom(ctx)
	if state == nil || req == nil {
		return t, req
	}
	if asksLongCache(req) {
		state.long.Store(true)
	}
	on := state.modelCache
	if t.Route.Capabilities != nil {
		on = t.Route.Capabilities.PromptCache
	}
	if !on || state.key == "" || req.PromptCacheKey != "" {
		return t, req
	}
	cp := *req
	cp.PromptCacheKey = state.key
	if c.inner.Name() == "openai" {
		headers := make(map[string]string, len(t.Headers)+1)
		maps.Copy(headers, t.Headers)
		headers[headerSessionAffinity] = state.key
		t.Headers = headers
	}
	return t, &cp
}

// asksLongCache reports whether any cache hint of req asks for more than 5 minutes.
func asksLongCache(req *core.Request) bool {
	long := func(h *core.CacheHint) bool { return h != nil && h.TTLSeconds > longCacheSeconds }
	for _, p := range req.System {
		if long(p.Cache) {
			return true
		}
	}
	for _, m := range req.Messages {
		for _, p := range m.Content {
			if long(p.Cache) {
				return true
			}
		}
	}
	for _, tool := range req.Tools {
		if long(tool.Cache) {
			return true
		}
	}
	return false
}
