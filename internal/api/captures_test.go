// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// The capture of an eval run's call that may hold a held-out case is refused to keys below admin, as explain
// refuses the case: 403 forbidden "held-out case". The admin key reads it, and a dev case's call stays readable.
func TestCaptureHeldOutCase(t *testing.T) {
	ctx := context.Background()
	e := evaltest.Start(t)
	e.Rules(fakevendor.Rule{Model: "small-1", Reply: fakevendor.Reply{Text: "GOOD reply"}})
	e.Dataset(t, "gold", "support.reply", evaltest.Cases(10)...) // c09 is the one held-out case
	e.Suite(t, "smoke", "gold", core.ScorerSpec{Name: "good", Type: core.ScorerRegex, Pattern: "^GOOD"})
	run := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}, Split: core.SplitAll})
	if run.Status != core.RunDone {
		t.Fatalf("status %s (%s), want done", run.Status, run.StopReason)
	}
	var heldCall, devCall string
	for _, r := range e.Results(t, run.ID) {
		switch {
		case r.Split == core.SplitHoldout:
			heldCall = r.GenCallID
		case devCall == "":
			devCall = r.GenCallID
		}
	}
	if heldCall == "" || devCall == "" {
		t.Fatalf("held-out call %q, dev call %q", heldCall, devCall)
	}

	// The run keeps no capture of a held-out case's call; store one, as a capture kept from before that, or from a
	// call the CLI made for a client run, would be.
	row, err := e.Srv.Store.GetCall(ctx, e.Srv.Project, heldCall)
	if err != nil {
		t.Fatal(err)
	}
	req, err := json.Marshal(evaltest.Case("c09", "[q09] question 09").Input)
	if err != nil {
		t.Fatal(err)
	}
	if !e.Srv.Parts.Capturer.Capture(ctx, *row, req, []byte(`{"content":[{"type":"text","text":"GOOD reply"}]}`)) {
		t.Fatal("the capture writer refused the capture")
	}

	for _, role := range []string{"read", "change"} {
		key := eiKey(t, e, role)
		resp, body := e.Srv.Do(t, "GET", "/admin/v1/calls/"+heldCall+"/capture", "", key...)
		var ans struct {
			Error struct{ Code, Message string } `json:"error"`
		}
		_ = json.Unmarshal(body, &ans)
		if resp.StatusCode != http.StatusForbidden || ans.Error.Code != "forbidden" || ans.Error.Message != "held-out case" {
			t.Errorf("a %s key reads the held-out call's capture: %d %s, want 403 held-out case", role, resp.StatusCode, body)
		}
		if resp, body := e.Srv.Do(t, "GET", "/admin/v1/calls/"+devCall+"/capture", "", key...); resp.StatusCode != http.StatusOK {
			t.Errorf("a %s key reads a dev call's capture: %d %s, want 200", role, resp.StatusCode, body)
		}
	}
	resp, body := e.Srv.Do(t, "GET", "/admin/v1/calls/"+heldCall+"/capture", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "[q09]") {
		t.Errorf("the admin key reads the held-out call's capture: %d %s, want 200 with its input", resp.StatusCode, body)
	}
}
