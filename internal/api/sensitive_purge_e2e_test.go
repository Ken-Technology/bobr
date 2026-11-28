// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// TestSensitiveFlagPurgesStoredText makes a captured call of support.reply, with a response cache entry, and one of
// support.triage, then marks support.reply sensitive: its capture answers not_found, its row says has_capture
// false, no response cache entry of it is left, and support.triage's capture is untouched. Clearing the flag
// brings nothing back.
func TestSensitiveFlagPurgesStoredText(t *testing.T) {
	srv, _ := slice(t)
	srv.MustCLI(t, "op", "set", "support.reply", "--temperature", "0", "--cache-response", "on", "--cache-ttl", "1h", "--reason", "t")
	srv.MustCLI(t, "op", "add", "support.triage", "--group", "support", "--model", "small-1")

	reply, body := chat(t, srv, sayHi, core.HeaderTenant, "t1") // with no tenant the cache is bypassed: no_tenant
	if reply.StatusCode != http.StatusOK || reply.Header.Get(core.HeaderCache) != "miss" {
		t.Fatalf("support.reply: %d, X-Bobr-Cache %q %q, %s", reply.StatusCode, reply.Header.Get(core.HeaderCache),
			reply.Header.Get(core.HeaderCacheReason), body)
	}
	triage, body := chat(t, srv, sayHi, core.HeaderOperation, "support.triage")
	if triage.StatusCode != http.StatusOK {
		t.Fatalf("support.triage: %d %s", triage.StatusCode, body)
	}
	replyID, triageID := reply.Header.Get(core.HeaderCallID), triage.Header.Get(core.HeaderCallID)
	for _, id := range []string{replyID, triageID} {
		srv.MustCLI(t, "calls", "capture", id)
	}
	cacheEntriesOf(t, srv, "support.reply", 1)

	srv.MustCLI(t, "op", "set", "support.reply", "--sensitive", "--reason", "t")
	wantNoCapture := func() {
		t.Helper()
		if _, stderr, code := srv.CLI(t, "calls", "capture", replyID); code != 5 || !strings.Contains(stderr, "not_found") {
			t.Errorf("calls capture of support.reply's call: exit %d, stderr %q; want 5 and not_found", code, stderr)
		}
	}
	wantNoCapture()
	if row := oneRow(t, srv, reply); row.HasCapture {
		t.Errorf("support.reply's row still says has_capture: %+v", row)
	}
	cacheEntriesOf(t, srv, "support.reply", 0)
	srv.MustCLI(t, "calls", "capture", triageID)

	srv.MustCLI(t, "op", "set", "support.reply", "--sensitive=false", "--reason", "t")
	wantNoCapture()
}

// TestSensitiveFlagHoldsACallInFlight starts a call of support.reply that the vendor answers 3 seconds later, marks
// the operation sensitive while the vendor holds it, and lets it finish. The call was resolved before the flag (its
// row says sensitive false), yet neither its capture nor its response cache entry is stored: each write checks the
// flag in the store, not in the snapshot the call was resolved on.
func TestSensitiveFlagHoldsACallInFlight(t *testing.T) {
	srv, fv := slice(t)
	srv.MustCLI(t, "op", "set", "support.reply", "--temperature", "0", "--cache-response", "on", "--cache-ttl", "1h", "--reason", "t")
	fv.Script(fakevendor.Reply{Delay: 3 * time.Second})
	seen := len(fv.Requests())
	srv.Settle(t)

	type answer struct {
		resp *http.Response
		err  error
	}
	done := make(chan answer, 1)
	go func() { // srv.Do may stop the test, which only the test's goroutine may do
		req, err := http.NewRequest("POST", srv.URL+"/v1/chat/completions", strings.NewReader(sayHi))
		if err != nil {
			done <- answer{err: err}
			return
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+srv.AdminKey)
		req.Header.Set(core.HeaderOperation, "support.reply")
		req.Header.Set(core.HeaderTenant, "t1") // with no tenant the cache is bypassed: no_tenant
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			_, err = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}
		done <- answer{resp, err}
	}()
	for deadline := time.Now().Add(5 * time.Second); len(fv.Requests()) == seen; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the call did not reach the vendor within 5 seconds")
		}
	}
	srv.MustCLI(t, "op", "set", "support.reply", "--sensitive", "--reason", "t")
	a := <-done
	if a.err != nil || a.resp.StatusCode != http.StatusOK || a.resp.Header.Get(core.HeaderCache) != "miss" {
		t.Fatalf("the call: %v, %+v", a.err, a.resp)
	}

	// Write everything the call left in the capturer's queue and the cache's write-behind buffer.
	srv.Settle(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	srv.Parts.Cache.(interface{ Close(context.Context) }).Close(ctx)

	if row := oneRow(t, srv, a.resp); row.Sensitive || row.HasCapture {
		t.Errorf("the call's row: sensitive %v, has_capture %v; want it resolved before the flag, with no capture", row.Sensitive, row.HasCapture)
	}
	if _, stderr, code := srv.CLI(t, "calls", "capture", a.resp.Header.Get(core.HeaderCallID)); code != 5 || !strings.Contains(stderr, "not_found") {
		t.Errorf("calls capture of the call: exit %d, stderr %q; want 5 and not_found", code, stderr)
	}
	cacheEntriesOf(t, srv, "support.reply", 0)
}

// cacheEntriesOf waits until response_cache holds n entries of op: the cache writes an answer a moment after the
// call, from its write-behind buffer.
func cacheEntriesOf(t *testing.T, srv *servertest.Server, op string, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var got int
		if err := srv.Store.Pool().QueryRow(context.Background(),
			`SELECT count(*) FROM response_cache WHERE project = $1 AND operation = $2`, srv.Project, op).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got == n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("response_cache holds %d entries of %s, want %d", got, op, n)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
