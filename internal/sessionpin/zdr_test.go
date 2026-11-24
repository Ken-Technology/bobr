// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package sessionpin

import (
	"context"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestSensitiveCallGetsNoSessionKey: a sensitive call (a zdr requirement, or the operation's sensitive flag) is
// still pinned by its session, but bobr adds no prompt-cache key of its own to it.
func TestSensitiveCallGetsNoSessionKey(t *testing.T) {
	r, _, _ := pinTest()
	var states []*callState
	res := resolvedWith(routeOf([]string{"v1"}))
	res.Model.Capabilities.PromptCache = true
	res.Sensitive = true
	err := r.Do(context.Background(), testSnap, res, core.RouteHints{SessionID: "s-1"}, okSend(&states), func(core.Attempt) {})
	if err != nil {
		t.Fatal(err)
	}
	if len(states) != 1 || states[0] == nil || states[0].key != "" || !states[0].modelCache {
		t.Fatalf("call state = %+v, want no key", states)
	}
	wantPin(t, r, "s-1", "v1", 0)

	// The adapter wrapper then leaves the request as the caller sent it: no prompt_cache_key, no affinity header.
	inner := &fakeAdapter{name: "openai"}
	if _, err := CacheKeys(inner).Chat(stateCtx(states[0]), core.Target{Vendor: "v1"}, keyReq()); err != nil {
		t.Fatal(err)
	}
	if inner.req.PromptCacheKey != "" || inner.target.Headers[headerSessionAffinity] != "" {
		t.Fatalf("a sensitive call got a cache key: %q, headers %v", inner.req.PromptCacheKey, inner.target.Headers)
	}

	// The same call, not sensitive, gets the session's key.
	states = nil
	res.Sensitive = false
	if err := r.Do(context.Background(), testSnap, res, core.RouteHints{SessionID: "s-1"}, okSend(&states), func(core.Attempt) {}); err != nil {
		t.Fatal(err)
	}
	if len(states) != 1 || states[0].key != CacheKey("p", "m", "s-1") {
		t.Fatalf("call state = %+v, want the session's key", states)
	}
}
