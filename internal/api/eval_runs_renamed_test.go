// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"net/http"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
)

// TestRunDetailNamesTheRenamedOperation: a run keeps the operation name it ran under, and once the operation is
// renamed its detail names it as it is now (tested.operation_now), so the run page's actions read the operation.
func TestRunDetailNamesTheRenamedOperation(t *testing.T) {
	e := rtEnv(t, 2)
	e.Put(t, core.KindOperation, "support.classify", map[string]any{"group": "support", "type": "chat", "settings": map[string]any{"model": "small-1"}})
	e.Dataset(t, "intents", "support.classify", evaltest.Cases(2)...)
	e.Put(t, core.KindSuite, "intents", core.SuiteSpec{Operation: "support.classify", Dataset: "intents",
		Scorers: []core.ScorerSpec{{Name: "good", Type: core.ScorerRegex, Pattern: "^GOOD"}}})
	run := e.Run(t, core.StartRun{Suite: "intents", Candidates: []string{"variant:default"}})
	detail := func() core.EvalRunDetail {
		t.Helper()
		resp, body := e.Srv.Do(t, "GET", "/admin/v1/eval/runs/"+run.ID, "")
		dsWant(t, "the run", resp, body, http.StatusOK)
		return dsDecode[core.EvalRunDetail](t, body)
	}
	if d := detail(); d.Tested == nil || d.Tested.Operation != "support.classify" || d.Tested.OperationNow != "" {
		t.Fatalf("before the rename: tested %+v, want support.classify and no operation_now", d.Tested)
	}
	if code, _, raw := rename(t, e.Srv, "operation", "support.classify", "support.triage", ""); code != http.StatusOK {
		t.Fatalf("rename: %d %s", code, raw)
	}
	d := detail()
	if d.Tested == nil || d.Tested.OperationNow != "support.triage" {
		t.Fatalf("after the rename: tested %+v, want operation_now support.triage", d.Tested)
	}
	if d.Tested.Operation != "support.classify" || d.Specs.Suite.Operation != "support.classify" {
		t.Errorf("after the rename: tested.operation %q, specs %q, want both support.classify, the name it ran under",
			d.Tested.Operation, d.Specs.Suite.Operation)
	}
}
