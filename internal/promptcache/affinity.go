// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptcache

import (
	"context"
	"maps"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// AffinityHeaders wraps an adapter: for a chat request with a PromptCacheKey, on a target whose
// prompt_cache_rules say affinity "header:<name>", it sends the key in that header as well. It copies
// the target's headers before it adds one. Embed and Rerank pass through.
func AffinityHeaders(inner core.Adapter) core.Adapter {
	return affinityHeaders{inner: inner}
}

// affinityHeaders is the wrapper AffinityHeaders returns. It runs outside sessionpin.CacheKeys, so it
// sees only a key the request already carries: a key CacheKeys sets from the session inside the call is
// set after this wrapper runs and does not reach the header. CacheKeys already sends that session key
// as x-session-affinity on the "openai" adapter.
type affinityHeaders struct {
	inner core.Adapter
}

func (a affinityHeaders) Name() string { return a.inner.Name() }

// Unwrap returns the adapter affinityHeaders wraps, so core.AdapterAs finds its optional interfaces.
func (a affinityHeaders) Unwrap() core.Adapter { return a.inner }

func (a affinityHeaders) Chat(ctx context.Context, t core.Target, req *core.Request) (*core.Response, error) {
	return a.inner.Chat(ctx, withAffinity(t, req), req)
}

func (a affinityHeaders) ChatStream(ctx context.Context, t core.Target, req *core.Request) (core.Stream, error) {
	return a.inner.ChatStream(ctx, withAffinity(t, req), req)
}

func (a affinityHeaders) Embed(ctx context.Context, t core.Target, req *core.EmbedRequest) (*core.EmbedResponse, error) {
	return a.inner.Embed(ctx, t, req)
}

func (a affinityHeaders) Rerank(ctx context.Context, t core.Target, req *core.RerankRequest) (*core.RerankResponse, error) {
	return a.inner.Rerank(ctx, t, req)
}

// maxAffinityHeaderKey is the longest prompt-cache key sent in a header. A longer key goes in the body only.
const maxAffinityHeaderKey = 256

// withAffinity returns t with the request's prompt-cache key in the header the target's rules name, or
// t unchanged when there is no key or the rules name no header. It never writes into t.Headers, which
// is shared with the caller: the new header goes into a copy, and a header of the same name in another
// case is left out of the copy, so the vendor gets one value.
//
// The key comes from the caller, so t is also left unchanged when the key is not a plain header value
// (longer than 256 bytes, or a byte outside 0x20 to 0x7e: the HTTP client refuses a control character
// and fails the call before it leaves), and when the header is the one that carries the vendor key.
// The key still goes in the body.
func withAffinity(t core.Target, req *core.Request) core.Target {
	if req == nil || req.PromptCacheKey == "" {
		return t
	}
	rules := t.Route.CacheRules(t.Adapter)
	name, ok := strings.CutPrefix(rules.Affinity, core.AffinityHeaderPrefix)
	if !ok || name == "" || strings.EqualFold(name, vendorKeyHeader(t)) || !plainHeaderValue(req.PromptCacheKey) {
		return t
	}
	headers := make(map[string]string, len(t.Headers)+1)
	maps.Copy(headers, t.Headers)
	for k := range headers {
		if strings.EqualFold(k, name) {
			delete(headers, k)
		}
	}
	headers[name] = req.PromptCacheKey
	t.Headers = headers
	return t
}

// vendorKeyHeader is the header the target's vendor key goes in: the vendor's key_header, else the
// adapter's default, else Authorization.
func vendorKeyHeader(t core.Target) string {
	if t.KeyHeader != "" {
		return t.KeyHeader
	}
	if info, ok := core.LookupAdapter(t.Adapter); ok && info.KeyHeader != "" {
		return info.KeyHeader
	}
	return "Authorization"
}

// plainHeaderValue reports whether key is at most maxAffinityHeaderKey bytes of printable ASCII.
func plainHeaderValue(key string) bool {
	if len(key) > maxAffinityHeaderKey {
		return false
	}
	for i := 0; i < len(key); i++ {
		if key[i] < 0x20 || key[i] > 0x7e {
			return false
		}
	}
	return true
}
