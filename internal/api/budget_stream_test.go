// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// streamBudgetCall makes one streamed chat call of the operation and fails unless it answers 200. It answers
// the X-Bobr-Vendor and X-Bobr-Budget headers.
func streamBudgetCall(t *testing.T, srv *servertest.Server, op, model string) (vendor, budget string) {
	t.Helper()
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"model":"`+model+`","stream":true,"messages":[{"role":"user","content":"Say hi"}]}`,
		core.HeaderOperation, op)
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("streamed call: %d %s", resp.StatusCode, body)
	}
	return resp.Header.Get(core.HeaderVendor), resp.Header.Get(core.HeaderBudget)
}

// A streamed call carries the budget router's mark in X-Bobr-Budget, as a call that does not stream does:
// the headers go out before the router reports the attempt.
func TestBudgetStreamRerouted(t *testing.T) {
	srv, _ := runReroute(t)
	vendor, hdr := streamBudgetCall(t, srv, "support.metered", "metered-1")
	if vendor != "fake-b" || !strings.Contains(hdr, `name="fake-a-monthly"`) || !strings.Contains(hdr, "action=rerouted") {
		t.Fatalf("streamed call: vendor %q budget %q, want fake-b rerouted by fake-a-monthly", vendor, hdr)
	}
}

func TestBudgetStreamOver(t *testing.T) {
	srv, _, _ := budgetSlice(t)
	putBudget(t, srv, "metered-op", `{"match":{"operation":["support.metered"]},"limit":2}`)
	for call := 1; call <= 2; call++ {
		if resp, body := budgetCall(t, srv, "support.metered", "metered-1"); resp.StatusCode != http.StatusOK {
			t.Fatalf("call %d: %d %s", call, resp.StatusCode, body)
		}
	}
	if _, hdr := streamBudgetCall(t, srv, "support.metered", "metered-1"); !strings.Contains(hdr, `name="metered-op"`) || !strings.Contains(hdr, "action=over") {
		t.Fatalf("streamed call 3: budget %q, want over by metered-op", hdr)
	}
}
