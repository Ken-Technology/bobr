// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// TestStartRunRefusesMissing: a suite may be written before its operation, but a run of it is refused with 400
// invalid naming the operation, and writes no run; once the operation exists, the run starts. Start refuses a
// suite whose dataset was never created by itself, before the start checks, with "dataset <name> does not exist":
// TestStartRefuses in internal/eval covers that answer.
func TestStartRunRefusesMissing(t *testing.T) {
	e := evaltest.Start(t)
	e.Rules(fakevendor.Rule{Model: "small-1", Reply: fakevendor.Reply{Text: "GOOD reply"}})
	e.Dataset(t, "gold", "support.reply", evaltest.Cases(2)...)
	e.Put(t, core.KindSuite, "later", core.SuiteSpec{Operation: "support.later", Dataset: "gold",
		Scorers: []core.ScorerSpec{{Name: "good", Type: core.ScorerRegex, Pattern: "^GOOD"}}})

	start := `{"suite":"later","candidates":["variant:default"]}`
	resp, out := e.Srv.Do(t, "POST", "/admin/v1/eval/runs", start)
	var ans struct {
		Error struct{ Code, Message string } `json:"error"`
	}
	_ = json.Unmarshal(out, &ans)
	want := "this run names objects that do not exist: operation support.later"
	if resp.StatusCode != http.StatusBadRequest || ans.Error.Code != "invalid" || ans.Error.Message != want {
		t.Fatalf("start a run of a suite on a missing operation: %d %s, want 400 invalid %q", resp.StatusCode, out, want)
	}
	resp, out = e.Srv.Do(t, "GET", "/admin/v1/eval/runs", "")
	var list struct {
		Runs []core.EvalRun `json:"runs"`
	}
	if err := json.Unmarshal(out, &list); resp.StatusCode != http.StatusOK || err != nil || len(list.Runs) != 0 {
		t.Fatalf("list runs after the refused start: %d %s (%v), want no run", resp.StatusCode, out, err)
	}

	e.Put(t, core.KindOperation, "support.later", map[string]any{"group": "support", "type": "chat", "settings": map[string]any{"model": "small-1"}})
	if run := e.Run(t, core.StartRun{Suite: "later", Candidates: []string{"variant:default"}}); run.Status != core.RunDone {
		t.Fatalf("the run once support.later exists: status %s (%s), want done", run.Status, run.StopReason)
	}
}
