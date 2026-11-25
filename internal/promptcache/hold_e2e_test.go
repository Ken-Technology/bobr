// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptcache_test

import (
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// TestWarmFirstEndToEnd sends two calls with one prompt_cache_key at once through the gateway: with hold_ms
// set, the fake vendor receives the second only after it answered the first; with hold_ms 0 they overlap.
func TestWarmFirstEndToEnd(t *testing.T) {
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	fakeA.SetDefault(fakevendor.Reply{Delay: 300 * time.Millisecond})
	srv.RegisterSlice(t, fakeA, nil)

	srv.MustCLI(t, "op", "set", "support.reply", "--cache-hold", "2s", "--reason", "test")
	first, second := holdPair(t, srv, fakeA, "warm-1")
	if second.ReceivedAt.Before(first.AnsweredAt) {
		t.Fatalf("with hold_ms set, the second call reached the vendor at %v, before it answered the first at %v",
			second.ReceivedAt, first.AnsweredAt)
	}

	srv.MustCLI(t, "op", "set", "support.reply", "--cache-hold", "0s", "--reason", "test")
	first, second = holdPair(t, srv, fakeA, "warm-2")
	if !second.ReceivedAt.Before(first.AnsweredAt) {
		t.Fatalf("with hold_ms 0, the second call reached the vendor at %v, after it answered the first at %v",
			second.ReceivedAt, first.AnsweredAt)
	}
}

// holdPair sends two chat calls with prompt_cache_key key at once, wants both to answer 200, and returns the
// two requests they made to the vendor, in the order the vendor received them.
func holdPair(t *testing.T, srv *servertest.Server, vendor *fakevendor.Vendor, key string) (first, second fakevendor.Request) {
	t.Helper()
	before := len(holdChatRequests(vendor))
	srv.Settle(t)
	body := fmt.Sprintf(`{"model":"small-1","prompt_cache_key":%q,"messages":[{"role":"user","content":"Say hi"}]}`, key)
	start := make(chan struct{})
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs <- holdPost(srv, body)
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	reqs := holdChatRequests(vendor)[before:]
	if len(reqs) != 2 {
		t.Fatalf("the vendor received %d chat requests for %s, want 2", len(reqs), key)
	}
	slices.SortFunc(reqs, func(a, b fakevendor.Request) int { return a.ReceivedAt.Compare(b.ReceivedAt) })
	for _, r := range reqs {
		if r.AnsweredAt.IsZero() {
			t.Fatalf("a request for %s was never answered", key)
		}
	}
	return reqs[0], reqs[1]
}

// holdPost posts body to /v1/chat/completions for support.reply and wants a 200. It reports instead of
// failing the test, as it runs off the test's goroutine.
func holdPost(srv *servertest.Server, body string) error {
	req, err := http.NewRequest("POST", srv.URL+"/v1/chat/completions", strings.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+srv.AdminKey)
	req.Header.Set(core.HeaderOperation, "support.reply")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("chat call: %d %s", resp.StatusCode, out)
	}
	return nil
}

// holdChatRequests is every request the vendor received on its chat path, in order.
func holdChatRequests(v *fakevendor.Vendor) []fakevendor.Request {
	var out []fakevendor.Request
	for _, r := range v.Requests() {
		if r.Path == "/v1/chat/completions" {
			out = append(out, r)
		}
	}
	return out
}
