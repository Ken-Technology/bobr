// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// cacheExplainSayHi is the chat body of the acceptance steps.
const cacheExplainSayHi = `{"model":"small-1","messages":[{"role":"user","content":"Say hi to Ana"}]}`

// TestCallCacheEndToEnd is acceptance step 19: a call that missed the response cache because the only entry was
// another tenant's is explained as a miss for not_found, with a prompt half and no text, by the route and the CLI.
func TestCallCacheEndToEnd(t *testing.T) {
	ctx := context.Background()
	a := fakevendor.Start(t)
	srv := servertest.Start(t)
	srv.RegisterSlice(t, a, nil)
	srv.MustCLI(t, "set", "model", "small-1", "--patch", `{"capabilities":{"prompt_cache":true}}`, "--reason", "t")
	resp, body := srv.Do(t, "GET", "/admin/v1/objects/model/small-1", "")
	var model struct {
		Spec core.ModelSpec `json:"spec"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &model) != nil ||
		!model.Spec.Capabilities.PromptCache || len(model.Spec.Capabilities.ThinkingLevels) != 3 {
		t.Fatalf("model small-1 after the patch: %d %s; want prompt_cache and the three thinking levels", resp.StatusCode, body)
	}
	srv.MustCLI(t, "op", "set", "support.reply", "--temperature", "0", "--cache-response", "on", "--reason", "t")

	var ids []string
	for _, tenant := range []string{"t1", "t2"} {
		resp, out := srv.Do(t, "POST", "/v1/chat/completions", cacheExplainSayHi, core.HeaderOperation, "support.reply", core.HeaderTenant, tenant)
		if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderCache) != "miss" {
			t.Fatalf("tenant %s: %d, X-Bobr-Cache %q: %s", tenant, resp.StatusCode, resp.Header.Get(core.HeaderCache), out)
		}
		ids = append(ids, resp.Header.Get(core.HeaderCallID))
	}
	id := ids[1]
	srv.Settle(t)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		_, err := srv.Store.GetFingerprint(ctx, "demo", id)
		if err == nil {
			break
		}
		if !errors.Is(err, core.ErrNotFound) || time.Now().After(deadline) {
			t.Fatalf("the t2 call's fingerprint: %v", err)
		}
	}

	resp, body = srv.Do(t, "GET", "/admin/v1/calls/"+id+"/cache", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("explain: %d %s", resp.StatusCode, body)
	}
	var got core.CacheExplanation
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if got.CallID != id || got.ResponseCache.Status != core.CacheMiss || got.ResponseCache.Reason != "not_found" {
		t.Errorf("response cache %+v of call %s, want a miss for not_found", got.ResponseCache, got.CallID)
	}
	if n := got.ResponseCache.Nearest; n != nil && n.SourceCallID == ids[0] {
		t.Errorf("nearest %+v: t1's entry is in another scope", n)
	}
	causes := []core.CacheMissCause{core.CauseFirstCall, core.CauseExpired, core.CauseInFlight, core.CauseOtherVendor,
		core.CauseOtherReplica, core.CauseBelowMinimum, core.CausePrefixChanged, core.CauseNoCache, core.CauseHit}
	pc := got.PromptCache
	if pc == nil || pc.Vendor != "fake-a" || !slices.Contains(causes, pc.Cause) {
		t.Fatalf("prompt cache %+v, want fake-a with one of the nine causes", pc)
	}
	if pc.PreviousCallID != ids[0] || pc.SharedTokens <= 0 || pc.FirstDifference == 0 {
		t.Errorf("prompt cache %+v, want t1's call as the previous call, with the shared tokens and first difference set", pc)
	}
	if strings.Contains(string(body), "Say hi to Ana") || strings.Contains(string(body), "Ana") {
		t.Errorf("the answer holds request text: %s", body)
	}

	// The CLI prints the same JSON.
	out := srv.MustCLI(t, "cache", "explain", id, "--json")
	var viaRoute, viaCLI any
	if err := json.Unmarshal(body, &viaRoute); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(out), &viaCLI); err != nil || !reflect.DeepEqual(viaCLI, viaRoute) {
		t.Errorf("bobr cache explain --json printed %s (%v), want %s", out, err, body)
	}
	if text := srv.MustCLI(t, "cache", "explain", id); !strings.Contains(text, "response cache: miss (not_found)") ||
		!strings.Contains(text, "prompt cache: fake-a") || strings.Contains(text, "Ana") {
		t.Errorf("bobr cache explain printed:\n%s", text)
	}

	for _, bad := range []string{core.NewID(), "abc"} {
		resp, body := srv.Do(t, "GET", "/admin/v1/calls/"+bad+"/cache", "")
		if resp.StatusCode != http.StatusNotFound || at(decode(t, body), "error", "code") != "not_found" {
			t.Errorf("call %s: %d %s, want 404 not_found", bad, resp.StatusCode, body)
		}
	}
}

func TestCallCacheNotBuiltWhenNil(t *testing.T) {
	srv := servertest.Start(t, func(p *api.Parts) { p.CacheExplainer = nil })
	resp, body := srv.Do(t, "GET", "/admin/v1/calls/"+core.NewID()+"/cache", "")
	if resp.StatusCode != http.StatusNotFound || at(decode(t, body), "error", "message") != "GET /admin/v1/calls/{id}/cache is not built yet" {
		t.Fatalf("%d %s, want 404 not built yet", resp.StatusCode, body)
	}
}
