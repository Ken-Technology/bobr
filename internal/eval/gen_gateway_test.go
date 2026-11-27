// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// A held-out item's generation call keeps no capture, though the operation captures its calls, so a key that
// may read captures but not held-out detail cannot read the held-out set through them. A dev item's call is
// captured by the operation's own setting.
func TestGatewayHeldOutCallsNotCaptured(t *testing.T) {
	ctx := context.Background()
	e := smokeEnv(t, 10) // c09 is the one held-out case
	resp, out := e.Srv.Do(t, "POST", "/admin/v1/keys", `{"name":"agent","role":"change"}`, core.HeaderReason, "test")
	var key struct{ Key string }
	if err := json.Unmarshal(out, &key); err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("create a change key: %d %s", resp.StatusCode, out)
	}
	change := []string{"Authorization", "Bearer " + key.Key}

	resp, out = e.Srv.Do(t, "POST", "/admin/v1/eval/runs", `{"suite":"smoke","candidates":["variant:default"],"split":"all"}`, change...)
	var started core.EvalRun
	if err := json.Unmarshal(out, &started); err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("a change key starts a run: %d %s", resp.StatusCode, out)
	}
	if run := e.Wait(t, started.ID); run.Status != core.RunDone {
		t.Fatalf("status %s (%s), want done", run.Status, run.StopReason)
	}
	held, dev := 0, 0
	for _, r := range e.Results(t, started.ID) {
		row, err := e.Srv.Store.GetCall(ctx, e.Srv.Project, r.GenCallID)
		if err != nil {
			t.Fatalf("case %s: generation call %q: %v", r.CaseID, r.GenCallID, err)
		}
		// The admin key sees held-out detail: only a missing capture answers 404.
		path := "/admin/v1/calls/" + r.GenCallID + "/capture"
		resp, out := e.Srv.Do(t, "GET", path, "")
		if r.Split != core.SplitHoldout {
			dev++
			if !row.HasCapture || resp.StatusCode != http.StatusOK {
				t.Errorf("dev case %s: has_capture %v, capture %d %s, want a capture", r.CaseID, row.HasCapture, resp.StatusCode, out)
			}
			continue
		}
		held++
		if row.HasCapture || resp.StatusCode != http.StatusNotFound {
			t.Errorf("held-out case %s: has_capture %v, capture %d %s, want none", r.CaseID, row.HasCapture, resp.StatusCode, out)
		}
		if resp, out := e.Srv.Do(t, "GET", path, "", change...); resp.StatusCode != http.StatusNotFound && resp.StatusCode != http.StatusForbidden {
			t.Errorf("held-out case %s: the change key reads the capture: %d %s", r.CaseID, resp.StatusCode, out)
		}
	}
	if held != 1 || dev != 9 {
		t.Fatalf("%d held-out and %d dev results, want 1 and 9", held, dev)
	}
}
