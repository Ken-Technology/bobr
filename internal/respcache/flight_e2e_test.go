// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package respcache_test

import (
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// answer is one response of a parallel send, its body read.
type answer struct {
	resp *http.Response
	body []byte
	err  error
}

// atOnce posts body to /v1/chat/completions n times in parallel, for support.reply as tenant, and wants n 200s.
func atOnce(t *testing.T, srv *servertest.Server, n int, tenant, body string) []answer {
	t.Helper()
	srv.Settle(t)
	out := make([]answer, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range out {
		wg.Go(func() {
			req, err := http.NewRequest("POST", srv.URL+"/v1/chat/completions", strings.NewReader(body))
			if err != nil {
				out[i].err = err
				return
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+srv.AdminKey)
			req.Header.Set(core.HeaderOperation, "support.reply")
			req.Header.Set(core.HeaderTenant, tenant)
			<-start
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				out[i].err = err
				return
			}
			defer resp.Body.Close()
			out[i].resp = resp
			out[i].body, out[i].err = io.ReadAll(resp.Body)
		})
	}
	close(start)
	wg.Wait()
	for i, a := range out {
		if a.err != nil {
			t.Fatalf("call %d: %v", i, a.err)
		}
		if a.resp.StatusCode != http.StatusOK {
			t.Fatalf("call %d: %d %s", i, a.resp.StatusCode, a.body)
		}
	}
	return out
}

// byCache groups answers by their X-Bobr-Cache.
func byCache(answers []answer) map[string][]answer {
	out := map[string][]answer{}
	for _, a := range answers {
		s := a.resp.Header.Get(core.HeaderCache)
		out[s] = append(out[s], a)
	}
	return out
}

// TestIdenticalCallsAtOnce is acceptance step 6: ten identical calls at once reach the vendor once.
func TestIdenticalCallsAtOnce(t *testing.T) {
	srv, a := cachedSlice(t)
	a.Script(fakevendor.Reply{Text: "Coalesced answer.", Delay: 500 * time.Millisecond})
	answers := atOnce(t, srv, 10, "t1", `{"model":"small-1","messages":[{"role":"user","content":"Tell Ana her order shipped"}]}`)

	if n := sent(a); n != 1 {
		t.Errorf("fake-a received %d requests, want 1", n)
	}
	groups := byCache(answers)
	if len(groups["miss"]) != 1 || len(groups["hit"]) != 9 {
		t.Fatalf("%d misses and %d hits (all: %v), want 1 and 9", len(groups["miss"]), len(groups["hit"]), len(groups))
	}
	miss := groups["miss"][0]
	wantCache(t, miss.resp, "miss", "not_found")
	missID := miss.resp.Header.Get(core.HeaderCallID)
	ids := map[string]bool{}
	for _, ans := range answers {
		text, id := openAIText(t, ans.body)
		if text != "Coalesced answer." {
			t.Errorf("text %q, want Coalesced answer.", text)
		}
		ids[id] = true
	}
	if len(ids) != 10 {
		t.Errorf("%d response ids, want 10", len(ids))
	}

	src := rowOf(t, srv, miss.resp)
	if src.CacheStatus != core.CacheMiss || src.CacheReason != "not_found" || src.CostUSD <= 0 {
		t.Errorf("miss row: cache %s %s, cost %v", src.CacheStatus, src.CacheReason, src.CostUSD)
	}
	for _, hit := range groups["hit"] {
		row := rowOf(t, srv, hit.resp)
		if row.CacheStatus != core.CacheHit || row.CacheHitOf != missID || row.SavedUSD != src.CostUSD || row.CostUSD != 0 || row.Vendor != "" {
			t.Errorf("hit row %s: cache %s, hit of %q (want %q), saved %v (want %v), cost %v, vendor %q",
				row.CallID, row.CacheStatus, row.CacheHitOf, missID, row.SavedUSD, src.CostUSD, row.CostUSD, row.Vendor)
		}
	}
}

// TestFailedLeaderSendsWaitersOn: when the leader's answer is not stored, its waiters each call the vendor.
func TestFailedLeaderSendsWaitersOn(t *testing.T) {
	srv, a := cachedSlice(t)
	a.Script(fakevendor.Reply{FinishReason: "length", Delay: 300 * time.Millisecond})
	answers := atOnce(t, srv, 3, "t1", `{"model":"small-1","messages":[{"role":"user","content":"Write Ana a long story"}]}`)

	if n := sent(a); n != 3 {
		t.Errorf("fake-a received %d requests, want 3", n)
	}
	for _, ans := range answers {
		wantCache(t, ans.resp, "miss", "not_found")
	}
}

// TestStreamsDoNotWait: identical streamed calls never wait for each other.
func TestStreamsDoNotWait(t *testing.T) {
	srv, a := cachedSlice(t)
	slow := fakevendor.Reply{Delay: 300 * time.Millisecond}
	a.Script(slow, slow, slow) // none of the three answers before the last one looks up
	answers := atOnce(t, srv, 3, "t1", `{"model":"small-1","stream":true,"messages":[{"role":"user","content":"Tell Bo the plan"}]}`)

	if n := sent(a); n != 3 {
		t.Errorf("fake-a received %d requests, want 3", n)
	}
	for _, ans := range answers {
		wantCache(t, ans.resp, "miss", "not_found")
		if text, done := streamText(t, ans.body); text == "" || !done {
			t.Errorf("stream: %s", ans.body)
		}
	}
}
