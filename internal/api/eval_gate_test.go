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
	"github.com/Ken-Technology/bobr/internal/server/servertest"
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

// A change key cannot lower the gate an operation inherits from its group: not by setting off over it, not by
// moving it to a group with no gate, and not by deleting it and creating it again set off. Raising it, and a
// move between two groups that require it, stay a change key's to do; an admin may lower it.
func TestEvalGateInheritedNeedsAdmin(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	srv.MustCLI(t, "set", "group", "support", "--patch", `{"settings":{"eval_gate":"required"}}`, "--reason", "test")
	srv.MustCLI(t, "group", "add", "misc", "--reason", "test")
	change := tenancyKey(t, srv, "agent-1", core.RoleChange)

	refused := "this change to operation support.reply needs the admin role"
	for _, patch := range []string{`{"settings":{"eval_gate":"off"}}`, `{"settings":{"eval_gate":"advisory"}}`, `{"group":"misc"}`} {
		_, stderr, code := cliAs(t, srv, change, "set", "operation", "support.reply", "--patch", patch, "--reason", "test")
		if code != 5 || !strings.Contains(stderr, "error: forbidden") || !strings.Contains(stderr, refused) {
			t.Errorf("a change key patches support.reply with %s: exit %d, stderr %q", patch, code, stderr)
		}
	}
	apply := `[{"kind":"operation","name":"support.new","spec":{"group":"support","type":"chat","settings":{"model":"small-1","eval_gate":"off"}}}]`
	resp, body := srv.Do(t, "POST", "/admin/v1/apply", apply, "Authorization", "Bearer "+change, core.HeaderReason, "test", core.HeaderOnBehalf, "OPS-1",
		"Content-Type", "application/json")
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "this change to operation support.new needs the admin role")

	gate := func() string {
		t.Helper()
		if err := srv.Parts.Registry.Refresh(context.Background(), srv.Project); err != nil {
			t.Fatal(err)
		}
		snap, err := srv.Parts.Registry.Snapshot(srv.Project)
		if err != nil {
			t.Fatal(err)
		}
		return core.EvalGateOf(snap, "support.reply")
	}
	if got := gate(); got != core.EvalGateRequired {
		t.Fatalf("support.reply reads %q after the refusals, want required", got)
	}

	srv.MustCLI(t, "set", "group", "misc", "--patch", `{"settings":{"eval_gate":"required"}}`, "--reason", "test")
	for _, patch := range []string{`{"settings":{"eval_gate":"required"}}`, `{"group":"misc"}`} {
		if _, stderr, code := cliAs(t, srv, change, "set", "operation", "support.reply", "--patch", patch, "--reason", "test"); code != 0 {
			t.Errorf("a change key patches support.reply with %s: exit %d, stderr %q", patch, code, stderr)
		}
	}
	if _, stderr, code := srv.CLI(t, "set", "operation", "support.reply", "--patch", `{"settings":{"eval_gate":"off"}}`, "--reason", "test"); code != 0 {
		t.Fatalf("the admin sets support.reply off: exit %d, stderr %q", code, stderr)
	}
	if got := gate(); got != core.EvalGateOff {
		t.Errorf("support.reply reads %q after the admin's write, want off", got)
	}
}
