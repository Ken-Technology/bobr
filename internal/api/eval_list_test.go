// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"net/http"
	"reflect"
	"slices"
	"strings"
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

// classifySuite adds the operation support.classify, its dataset intents and suite intents beside rtEnv's smoke.
func classifySuite(t *testing.T, e *evaltest.Env) {
	t.Helper()
	e.Put(t, core.KindOperation, "support.classify", map[string]any{"group": "support", "type": "chat", "settings": map[string]any{"model": "small-1"}})
	e.Dataset(t, "intents", "support.classify", evaltest.Cases(2)...)
	e.Put(t, core.KindSuite, "intents", core.SuiteSpec{Operation: "support.classify", Dataset: "intents",
		Scorers: []core.ScorerSpec{{Name: "good", Type: core.ScorerRegex, Pattern: "^GOOD"}}})
}

// TestListRunsByOperationPages: the operation filter pages with cursor and limit, skipping the runs of other
// operations, and narrows the other filters; a row whose run tests no operation, as a calibration run's, carries
// neither operation nor verdict.
func TestListRunsByOperationPages(t *testing.T) {
	e := rtEnv(t, 2)
	classifySuite(t, e)
	older := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}})
	e.Run(t, core.StartRun{Suite: "intents", Candidates: []string{"variant:default"}})
	newer := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"stable"}})

	resp, body := e.Srv.Do(t, "GET", "/admin/v1/eval/runs?operation=support.reply&limit=1", "")
	dsWant(t, "the first page", resp, body, http.StatusOK)
	page := dsDecode[rtListItems](t, body)
	if len(page.Runs) != 1 || page.Runs[0].ID != newer.ID || page.NextCursor != newer.ID {
		t.Fatalf("the first page: %s, want run %s and a cursor", body, newer.ID)
	}
	resp, body = e.Srv.Do(t, "GET", "/admin/v1/eval/runs?operation=support.reply&limit=1&cursor="+page.NextCursor, "")
	dsWant(t, "the second page", resp, body, http.StatusOK)
	if page = dsDecode[rtListItems](t, body); len(page.Runs) != 1 || page.Runs[0].ID != older.ID || page.NextCursor != "" {
		t.Fatalf("the second page: %s, want run %s, past the support.classify run, and no cursor", body, older.ID)
	}
	resp, body = e.Srv.Do(t, "GET", "/admin/v1/eval/runs?operation=support.reply&suite=intents", "")
	dsWant(t, "an operation and another operation's suite", resp, body, http.StatusOK)
	if page = dsDecode[rtListItems](t, body); len(page.Runs) != 0 {
		t.Fatalf("support.reply on suite intents: %s, want no run", body)
	}

	cal := &core.EvalRun{ID: core.NewID(), Project: e.Srv.Project, Kind: core.RunKindCalibration, Split: core.SplitDev, Repeats: 1,
		Executor: core.ExecutorServer, Status: core.RunDone, CreatedBy: "admin", CreatedByKind: "key"}
	if err := e.Srv.Store.CreateRun(context.Background(), cal); err != nil {
		t.Fatal(err)
	}
	resp, body = e.Srv.Do(t, "GET", "/admin/v1/eval/runs?kind=calibration", "")
	dsWant(t, "the calibration runs", resp, body, http.StatusOK, `"id":"`+cal.ID+`"`)
	if s := string(body); strings.Contains(s, `"operation"`) || strings.Contains(s, `"verdict"`) {
		t.Fatalf("a calibration run's row: %s, want no operation and no verdict", body)
	}
}

// TestListRunsHidesHeldOutFlips: the list hides held-out flips from a key that does not see held-out detail and
// counts them, as it did before its rows carried a verdict, and that key reads the same verdict as the admin key.
func TestListRunsHidesHeldOutFlips(t *testing.T) {
	e, change := exEnv(t)
	cand, base := "variant:concise", "variant:default"
	f := func(v float64) *float64 { return &v }
	summary := &core.RunSummary{
		Candidates: []core.CandidateSummary{{Candidate: base}, {Candidate: cand}},
		Diffs: []core.PairedDiff{{Candidate: cand, Baseline: base, N: 2, Diff: f(-0.5), Low: f(-1), High: f(0),
			Flips: []core.Flip{{CaseID: "c01", Split: core.SplitDev, Passes: base}, {CaseID: "c09", Split: core.SplitHoldout, Passes: base}}}},
	}
	run := &core.EvalRun{ID: core.NewID(), Project: e.Srv.Project, Kind: core.RunKindRun, Split: core.SplitAll, Repeats: 1,
		Specs:      core.RunSpecs{Suite: &core.SuiteSpec{Operation: "support.reply", Dataset: "gold"}},
		Candidates: []core.Candidate{{Kind: core.CandidateVariant, Raw: base, Variant: "default"}, {Kind: core.CandidateVariant, Raw: cand, Variant: "concise"}},
		Baseline:   base, Executor: core.ExecutorClient, Status: core.RunDone, Summary: summary, CreatedBy: "admin", CreatedByKind: "key"}
	if err := e.Srv.Store.CreateRun(context.Background(), run); err != nil {
		t.Fatal(err)
	}

	var verdicts []*core.RunVerdict
	for _, k := range []struct {
		name, key string
		flips     []string
		held      int
	}{
		{"a change key", change, []string{"c01"}, 1},
		{"the admin key", e.Srv.AdminKey, []string{"c01", "c09"}, 0},
	} {
		resp, body := e.Srv.Do(t, "GET", "/admin/v1/eval/runs", "", "Authorization", "Bearer "+k.key)
		dsWant(t, k.name, resp, body, http.StatusOK)
		page := dsDecode[rtListItems](t, body)
		if len(page.Runs) != 1 || page.Runs[0].Summary == nil || len(page.Runs[0].Summary.Diffs) != 1 {
			t.Fatalf("%s: %s, want the run with one diff", k.name, body)
		}
		d := page.Runs[0].Summary.Diffs[0]
		var got []string
		for _, fl := range d.Flips {
			got = append(got, fl.CaseID)
		}
		if !slices.Equal(got, k.flips) || d.HoldoutFlips != k.held {
			t.Errorf("%s sees flips %v and %d held out, want %v and %d", k.name, got, d.HoldoutFlips, k.flips, k.held)
		}
		if k.held > 0 && strings.Contains(string(body), `"c09"`) {
			t.Errorf("%s's list names held-out case c09: %s", k.name, body)
		}
		verdicts = append(verdicts, page.Runs[0].Verdict)
	}
	if verdicts[0] == nil || verdicts[0].Candidate != cand || !reflect.DeepEqual(verdicts[0], verdicts[1]) {
		t.Errorf("verdicts %+v and %+v, want the same verdict of %s for both keys", verdicts[0], verdicts[1], cand)
	}
}
