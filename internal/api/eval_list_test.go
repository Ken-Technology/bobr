// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"net/http"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
)

type rtListItems struct {
	Runs       []core.RunListItem `json:"runs"`
	NextCursor string             `json:"next_cursor"`
}

// TestListRunsOperationAndVerdict: each row names its operation and carries its headline verdict, and the list
// filters by operation.
func TestListRunsOperationAndVerdict(t *testing.T) {
	e := rtEnv(t, 2)
	e.Put(t, core.KindOperation, "support.classify", map[string]any{"group": "support", "type": "chat", "settings": map[string]any{"model": "small-1"}})
	e.Dataset(t, "intents", "support.classify", evaltest.Cases(2)...)
	e.Put(t, core.KindSuite, "intents", core.SuiteSpec{Operation: "support.classify", Dataset: "intents",
		Scorers: []core.ScorerSpec{{Name: "good", Type: core.ScorerRegex, Pattern: "^GOOD"}}})
	reply := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"stable", "variant:default"}})
	classify := e.Run(t, core.StartRun{Suite: "intents", Candidates: []string{"variant:default"}})

	resp, body := e.Srv.Do(t, "GET", "/admin/v1/eval/runs?operation=support.classify", "")
	dsWant(t, "list support.classify", resp, body, http.StatusOK, `"operation":"support.classify"`, `"verdict":{`)
	page := dsDecode[rtListItems](t, body)
	if len(page.Runs) != 1 || page.Runs[0].ID != classify.ID {
		t.Fatalf("support.classify: %s, want only run %s", body, classify.ID)
	}
	// One candidate and no min in the suite: no bar.
	if v := page.Runs[0].Verdict; v == nil || v.Candidate != "variant:default" || v.Against != core.AgainstNone ||
		v.Result != core.RunResultUndecided {
		t.Errorf("support.classify verdict %+v", v)
	}

	resp, body = e.Srv.Do(t, "GET", "/admin/v1/eval/runs?operation=support.reply", "")
	dsWant(t, "list support.reply", resp, body, http.StatusOK)
	page = dsDecode[rtListItems](t, body)
	if len(page.Runs) != 1 || page.Runs[0].ID != reply.ID || page.Runs[0].Operation != "support.reply" {
		t.Fatalf("support.reply: %s, want only run %s", body, reply.ID)
	}
	// Two candidates: the headline is the candidate's, against the baseline.
	if v := page.Runs[0].Verdict; v == nil || v.Candidate != "variant:default" || v.Against != core.AgainstBaseline || v.Baseline != "stable" {
		t.Errorf("support.reply verdict %+v", v)
	}

	resp, body = e.Srv.Do(t, "GET", "/admin/v1/eval/runs", "")
	if page = dsDecode[rtListItems](t, body); resp.StatusCode != http.StatusOK || len(page.Runs) != 2 {
		t.Fatalf("no filter: %d %s, want both runs", resp.StatusCode, body)
	}

	resp, body = e.Srv.Do(t, "GET", "/admin/v1/eval/runs?operation=Not%20A%20Name", "")
	dsWant(t, "a bad operation", resp, body, http.StatusBadRequest, "operation must be an operation name")
}
