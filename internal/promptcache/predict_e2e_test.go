// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptcache_test

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/store"
)

// predictE2EBody is one chat prompt, sent the same every time.
const predictE2EBody = `{"model":"small-1","messages":[{"role":"system","content":"You answer support mail for a bicycle shop. ` +
	`Keep answers short, kind and plain."},{"role":"user","content":"Where is my order?"}]}`

// TestRefreshAndReportEndToEnd is acceptance step 13 in small: calls through an automatic-cache fake vendor,
// then bobr cache refresh and bobr cache report over the same window.
func TestRefreshAndReportEndToEnd(t *testing.T) {
	srv := servertest.Start(t)
	now := time.Now()
	if _, err := srv.Store.PrefixCalls(context.Background(), core.PrefixQuery{Project: srv.Project, Operation: "support.reply",
		Since: now.Add(-time.Hour), Until: now}); errors.Is(err, store.ErrNotBuilt) {
		t.Skip("needs cache task 07")
	}
	fakeA := fakevendor.Start(t)
	fakeA.SetDefault(fakevendor.Reply{Text: "ok", Usage: &fakevendor.Usage{Prompt: 2000, Completion: 5, Cached: 1600}})
	srv.RegisterSlice(t, fakeA, nil)
	for range 60 {
		resp, out := srv.Do(t, "POST", "/v1/chat/completions", predictE2EBody, core.HeaderOperation, "support.reply")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("chat: %d %s", resp.StatusCode, out)
		}
	}
	srv.Settle(t)
	// Fingerprints are written off the call path, once a second, after the ledger: wait for all 60.
	deadline := time.Now().Add(5 * time.Second)
	for {
		got, err := srv.Store.PrefixCalls(context.Background(), core.PrefixQuery{Project: srv.Project, Operation: "support.reply"})
		if err != nil {
			t.Fatal(err)
		}
		if len(got) >= 60 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d fingerprinted calls after 5 s, want 60", len(got))
		}
		time.Sleep(100 * time.Millisecond)
	}

	srv.MustCLI(t, "cache", "refresh", "--op", "support.reply", "--since", "10m")
	out := srv.MustCLI(t, "cache", "report", "--op", "support.reply", "--since", "10m", "--json")
	var rep core.CacheReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("report: %v: %s", err, out)
	}
	if len(rep.Rows) != 1 {
		t.Fatalf("report %s, want one row", out)
	}
	r := rep.Rows[0]
	if r.Vendor != "fake-a" || r.Calls != 60 || r.AchievedRead == nil || math.Abs(*r.AchievedRead-0.8) > 1e-9 {
		t.Fatalf("row %s, want fake-a with 60 calls and achieved_read 0.8", out)
	}
	if r.ModeledRead == nil || r.PredictedRead == nil || r.ComputedAt == nil || r.Tier == "" {
		t.Fatalf("row %s, want modeled and predicted shares, a tier and computed_at", out)
	}
}
