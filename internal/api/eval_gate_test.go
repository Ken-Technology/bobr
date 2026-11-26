// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// caseID matches a case id of evaltest.Cases.
var caseID = regexp.MustCompile(`\bc\d\d\b`)

// gtPath is the gate route of a run.
func gtPath(id string) string { return "/admin/v1/eval/runs/" + id + "/gate" }

// A done run of one regex scorer on the fake vendor: the gate answers 200 with an answer and reasons, and
// none of them names a case.
func TestGateRunAnswers(t *testing.T) {
	e := evaltest.Start(t)
	e.Rules(fakevendor.Rule{Model: "small-1", Reply: fakevendor.Reply{Text: "GOOD reply"}})
	e.Dataset(t, "gold", "support.reply", evaltest.Cases(40)...)
	e.Put(t, core.KindSuite, "gated", core.SuiteSpec{Operation: "support.reply", Dataset: "gold",
		Scorers: []core.ScorerSpec{{Name: "good", Type: core.ScorerRegex, Required: true, Pattern: "^GOOD"}},
		Gate:    core.GateSpec{MinN: 6, Min: new(0.5)}})
	e.Put(t, core.KindOperation, "support.reply", map[string]any{"group": "support", "type": "chat", "settings": map[string]any{"model": "small-1"},
		"variants": []map[string]any{{"name": "default", "weight": 100}, {"name": "concise", "weight": 0}}})
	run := e.Run(t, core.StartRun{Suite: "gated", Candidates: []string{"variant:concise"}, Baseline: "stable", Split: core.SplitHoldout})

	resp, body := e.Srv.Do(t, "GET", gtPath(run.ID), "")
	dsWant(t, "gate", resp, body, http.StatusOK, `"answer":"pass"`)
	d := dsDecode[core.GateDecision](t, body)
	if !slices.ContainsFunc(d.Reasons, func(r string) bool { return strings.HasPrefix(r, "diff 0.000 [0.000, 0.000] on 6 cases") }) {
		t.Errorf("reasons %q, want the diff on 6 cases", d.Reasons)
	}
	if caseID.Match(body) {
		t.Errorf("the gate names a case: %s", body)
	}

	// The candidate query names the candidate; the baseline or one the run does not have is refused.
	resp, body = e.Srv.Do(t, "GET", gtPath(run.ID)+"?candidate=variant:concise", "")
	dsWant(t, "gate of a named candidate", resp, body, http.StatusOK, `"answer":"pass"`)
	for _, c := range []string{"stable", "variant:other"} {
		resp, body = e.Srv.Do(t, "GET", gtPath(run.ID)+"?candidate="+c, "")
		dsWant(t, "gate of candidate "+c, resp, body, http.StatusBadRequest, `"code":"invalid"`)
	}

	// A run on the dev split is undecided against a held-out gate.
	dev := e.Run(t, core.StartRun{Suite: "gated", Candidates: []string{"variant:concise"}, Baseline: "stable", Split: core.SplitDev})
	resp, body = e.Srv.Do(t, "GET", gtPath(dev.ID), "")
	dsWant(t, "gate of a dev run", resp, body, http.StatusOK, `"answer":"undecided"`, "the run is on split dev; the gate reads holdout")
}

func TestGateRunOtherProject(t *testing.T) {
	e := evaltest.Start(t)
	ctx := context.Background()
	admin := core.APIKey{ID: core.NewID(), Project: "p2", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_p2"}
	if _, err := e.Srv.Store.CreateProject(ctx, "p2", admin, "hash-p2", false); err != nil {
		t.Fatal(err)
	}
	other := &core.EvalRun{ID: core.NewID(), Project: "p2", Kind: core.RunKindRun, Split: core.SplitHoldout, Repeats: 1,
		Candidates: []core.Candidate{{Kind: core.CandidateStable, Raw: "stable"}}, Executor: core.ExecutorClient,
		Status: core.RunDone, CreatedBy: "admin", CreatedByKind: "key"}
	if err := e.Srv.Store.CreateRun(ctx, other); err != nil {
		t.Fatal(err)
	}
	resp, body := e.Srv.Do(t, "GET", gtPath(other.ID), "")
	dsWant(t, "another project's run", resp, body, http.StatusNotFound, `"code":"not_found"`)
	resp, body = e.Srv.Do(t, "GET", gtPath(core.NewID()), "")
	dsWant(t, "a missing run", resp, body, http.StatusNotFound, `"code":"not_found"`)
}
