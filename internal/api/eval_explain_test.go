// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// exHoldout is the held-out cases among c01..c40.
var exHoldout = []string{"c09", "c25", "c27", "c28", "c32", "c40"}

// exEnv is evaltest's env whose small-1 answers GOOD reply, and BAD reply when the request holds [q12] (rules
// given first win), with dataset gold of c01..c40, suite support-quality with the required regex scorer good,
// and a key of role change, answered.
func exEnv(t *testing.T, first ...fakevendor.Rule) (*evaltest.Env, string) {
	t.Helper()
	var held []string
	for _, c := range evaltest.Cases(40) {
		if core.CaseSplit(c.ID) == core.SplitHoldout {
			held = append(held, c.ID)
		}
	}
	if !slices.Equal(held, exHoldout) {
		t.Fatalf("the held-out cases of c01..c40 are %v, want %v", held, exHoldout)
	}
	e := evaltest.Start(t)
	e.Rules(append(first,
		fakevendor.Rule{Model: "small-1", Contains: "[q12]", Reply: fakevendor.Reply{Text: "BAD reply"}},
		fakevendor.Rule{Model: "small-1", Reply: fakevendor.Reply{Text: "GOOD reply"}})...)
	e.Dataset(t, "gold", "support.reply", evaltest.Cases(40)...)
	e.Suite(t, "support-quality", "gold", core.ScorerSpec{Name: "good", Type: core.ScorerRegex, Pattern: "^GOOD", Required: true})
	var created struct {
		Key string `json:"key"`
	}
	out := e.Srv.MustCLI(t, "key", "create", "ex-change", "--role", "change", "--json")
	if err := json.Unmarshal([]byte(out), &created); err != nil || created.Key == "" {
		t.Fatalf("key create: %v: %s", err, out)
	}
	return e, created.Key
}

type exExplain struct {
	Case    core.Case         `json:"case"`
	Results []core.EvalResult `json:"results"`
}

type exDiff struct {
	RunID     string                 `json:"run_id"`
	Diffs     []core.PairedDiff      `json:"diffs"`
	CodeDiffs []core.PairedDiff      `json:"code_diffs"`
	Pairwise  []core.PairwiseSummary `json:"pairwise"`
}

func exText(r core.EvalResult) string {
	if r.Output == nil || len(r.Output.Content) == 0 {
		return ""
	}
	return r.Output.Content[0].Text
}

func exPath(runID string, rest ...string) string {
	return "/admin/v1/eval/runs/" + strings.Join(append([]string{runID}, rest...), "/")
}

func TestExplainResult(t *testing.T) {
	e, change := exEnv(t)
	run := e.Run(t, core.StartRun{Suite: "support-quality", Candidates: []string{"variant:default"}, Split: core.SplitDev})
	asChange := []string{"Authorization", "Bearer " + change}

	resp, body := e.Srv.Do(t, "GET", exPath(run.ID, "results", "c12"), "", asChange...)
	dsWant(t, "explain c12", resp, body, http.StatusOK)
	ex := dsDecode[exExplain](t, body)
	if ex.Case.ID != "c12" || ex.Case.Split != core.SplitDev || len(ex.Case.Input.Messages) != 1 ||
		!strings.Contains(ex.Case.Input.Messages[0].Content[0].Text, "[q12]") {
		t.Fatalf("case %+v, want c12 with its input", ex.Case)
	}
	if len(ex.Results) != 1 {
		t.Fatalf("%d results, want 1", len(ex.Results))
	}
	r := ex.Results[0]
	if r.Candidate != "variant:default" || r.Repeat != 0 || r.Split != core.SplitDev || r.Status != core.ResultOK ||
		exText(r) != "BAD reply" || r.Score == nil || *r.Score != 0 || r.State != core.StateScored || r.DecidedBy != "good" ||
		r.ConfigHash == "" || r.CostUSD <= 0 {
		t.Fatalf("result %+v, want BAD reply scored 0, decided by good", r)
	}
	if len(r.Scores) != 1 {
		t.Fatalf("scores %+v, want one", r.Scores)
	}
	if sc := r.Scores[0]; sc.Name != "good" || sc.State != core.StateScored || sc.Value == nil || *sc.Value != 0 ||
		sc.Source != core.ScoreSourceCode || sc.Reason == "" {
		t.Fatalf("score %+v, want good scored 0 with a reason", sc)
	}

	resp, body = e.Srv.Do(t, "GET", exPath(run.ID, "results", "c01"), "", asChange...)
	dsWant(t, "explain c01", resp, body, http.StatusOK)
	if ex := dsDecode[exExplain](t, body); len(ex.Results) != 1 || exText(ex.Results[0]) != "GOOD reply" || *ex.Results[0].Score != 1 {
		t.Fatalf("c01: %+v, want GOOD reply scored 1", ex.Results)
	}
}

// An output past its expiry is gone before the hourly expire loop clears it: explain answers the result's
// score without the output or its scores' reasons, the fields ExpireOutputs clears.
func TestExplainExpiredOutput(t *testing.T) {
	e, _ := exEnv(t)
	run := e.Run(t, core.StartRun{Suite: "support-quality", Candidates: []string{"variant:default"}, Split: core.SplitDev})
	if _, err := e.Srv.Store.Pool().Exec(context.Background(), `UPDATE eval_results SET output_expires_at = now() - interval '5 minutes'
		WHERE run_id = $1 AND case_id = 'c12'`, run.ID); err != nil {
		t.Fatal(err)
	}

	resp, body := e.Srv.Do(t, "GET", exPath(run.ID, "results", "c12"), "")
	dsWant(t, "explain an expired c12", resp, body, http.StatusOK)
	ex := dsDecode[exExplain](t, body)
	if len(ex.Results) != 1 || ex.Results[0].Output != nil || ex.Results[0].Score == nil || *ex.Results[0].Score != 0 ||
		len(ex.Results[0].Scores) != 1 || ex.Results[0].Scores[0].Reason != "" || strings.Contains(string(body), "BAD reply") {
		t.Fatalf("expired c12: %s, want its score 0 with no output and no reason", body)
	}

	resp, body = e.Srv.Do(t, "GET", exPath(run.ID, "results", "c01"), "")
	dsWant(t, "explain c01, not expired", resp, body, http.StatusOK)
	if ex := dsDecode[exExplain](t, body); len(ex.Results) != 1 || exText(ex.Results[0]) != "GOOD reply" ||
		len(ex.Results[0].Scores) != 1 || ex.Results[0].Scores[0].Reason != "matches" {
		t.Fatalf("c01: %s, want GOOD reply and the reason matches", body)
	}
}

func TestExplainHeldOutForbidden(t *testing.T) {
	e, change := exEnv(t)
	run := e.Run(t, core.StartRun{Suite: "support-quality", Candidates: []string{"variant:default"}, Split: core.SplitHoldout})
	path := exPath(run.ID, "results", "c09")

	resp, body := e.Srv.Do(t, "GET", path, "", "Authorization", "Bearer "+change)
	dsWant(t, "a change key explaining c09", resp, body, http.StatusForbidden, `"code":"forbidden"`, `"message":"held-out case"`)
	if strings.Contains(string(body), "reply") || strings.Contains(string(body), "q09") {
		t.Fatalf("the refusal holds eval text: %s", body)
	}

	resp, body = e.Srv.Do(t, "GET", path, "")
	dsWant(t, "the admin key explaining c09", resp, body, http.StatusOK)
	if ex := dsDecode[exExplain](t, body); ex.Case.ID != "c09" || len(ex.Results) != 1 || exText(ex.Results[0]) != "GOOD reply" ||
		ex.Results[0].Split != core.SplitHoldout {
		t.Fatalf("admin c09: %+v", ex)
	}
}

func TestExplainNotFound(t *testing.T) {
	ctx := context.Background()
	e, _ := exEnv(t)
	run := e.Run(t, core.StartRun{Suite: "support-quality", Candidates: []string{"variant:default"}, Split: core.SplitDev})
	for _, c := range []string{"c09", "c99"} { // c09 is held out, so not in a dev run
		resp, body := e.Srv.Do(t, "GET", exPath(run.ID, "results", c), "")
		dsWant(t, "a case with no result: "+c, resp, body, http.StatusNotFound, `"code":"not_found"`)
	}

	admin := core.APIKey{ID: core.NewID(), Project: "p2", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_p2"}
	if _, err := e.Srv.Store.CreateProject(ctx, "p2", admin, "hash-p2", false); err != nil {
		t.Fatal(err)
	}
	other := &core.EvalRun{ID: core.NewID(), Project: "p2", Kind: core.RunKindRun, Split: core.SplitAll, Repeats: 1,
		Candidates: []core.Candidate{{Kind: core.CandidateStable, Raw: "stable"}}, Executor: core.ExecutorClient,
		Status: core.RunDone, CreatedBy: "admin", CreatedByKind: "key"}
	if err := e.Srv.Store.CreateRun(ctx, other); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{exPath(other.ID, "results", "c01"), exPath(other.ID, "diff")} {
		resp, body := e.Srv.Do(t, "GET", p, "")
		dsWant(t, "another project's run: "+p, resp, body, http.StatusNotFound, `"code":"not_found"`)
	}
}

// small-2 answers BAD reply on four of the six held-out cases: the diff is -4/6, and only callers that see
// held-out detail get those four cases' ids.
func TestDiffRunHidesHeldOutFlips(t *testing.T) {
	var first []fakevendor.Rule
	for _, q := range []string{"[q09]", "[q25]", "[q27]", "[q28]"} {
		first = append(first, fakevendor.Rule{Model: "small-2", Contains: q, Reply: fakevendor.Reply{Text: "BAD reply"}})
	}
	first = append(first, fakevendor.Rule{Model: "small-2", Reply: fakevendor.Reply{Text: "GOOD reply"}})
	e, change := exEnv(t, first...)
	e.Model(t, "small-2", 1, 2, core.Capabilities{})
	run := e.Run(t, core.StartRun{Suite: "support-quality", Candidates: []string{"model:small-2"}, Baseline: "variant:default",
		Split: core.SplitHoldout})
	if run.Status != core.RunDone {
		t.Fatalf("status %s (%s), want done", run.Status, run.StopReason)
	}
	flipped := []string{"c09", "c25", "c27", "c28"}

	resp, body := e.Srv.Do(t, "GET", exPath(run.ID, "diff"), "", "Authorization", "Bearer "+change)
	dsWant(t, "a change key's diff", resp, body, http.StatusOK)
	ans := dsDecode[exDiff](t, body)
	if ans.RunID != run.ID || len(ans.Diffs) != 1 || ans.Pairwise == nil {
		t.Fatalf("diff %s, want one diff and a pairwise list", body)
	}
	d := ans.Diffs[0]
	if d.Candidate != "model:small-2" || d.Baseline != "variant:default" || d.N != 6 || d.Diff == nil ||
		math.Abs(*d.Diff+4.0/6) > 1e-9 || d.High == nil || *d.High >= 0 {
		t.Fatalf("diff %+v, want model:small-2 vs variant:default, -0.667 on 6 cases with high below 0", d)
	}
	if len(d.Flips) != 0 || d.HoldoutFlips != 4 {
		t.Fatalf("a change key sees flips %+v and %d held out, want none listed and 4 counted", d.Flips, d.HoldoutFlips)
	}
	for _, c := range flipped {
		if strings.Contains(string(body), `"`+c+`"`) {
			t.Fatalf("a change key's diff names held-out case %s: %s", c, body)
		}
	}

	resp, body = e.Srv.Do(t, "GET", exPath(run.ID, "diff"), "")
	dsWant(t, "the admin key's diff", resp, body, http.StatusOK)
	d = dsDecode[exDiff](t, body).Diffs[0]
	var got []string
	for _, f := range d.Flips {
		if f.Split != core.SplitHoldout || f.Passes != "variant:default" {
			t.Fatalf("flip %+v, want a held-out case the baseline passes", f)
		}
		got = append(got, f.CaseID)
	}
	if !slices.Equal(got, flipped) || d.HoldoutFlips != 4 || d.N != 6 {
		t.Fatalf("the admin key sees flips %v (%d held out), want %v", got, d.HoldoutFlips, flipped)
	}

	// The suite's one scorer is a code scorer: the code diff is the same, its held-out flips too.
	if cd := dsDecode[exDiff](t, body).CodeDiffs; len(cd) != 1 || !reflect.DeepEqual(cd[0], d) {
		t.Fatalf("the admin key's code diffs %+v, want the diff %+v", cd, d)
	}

	for _, key := range []string{change, e.Srv.AdminKey} {
		resp, body = e.Srv.Do(t, "GET", exPath(run.ID), "", "Authorization", "Bearer "+key)
		dsWant(t, "get the run", resp, body, http.StatusOK, `"holdout_flips":4`)
		for _, c := range flipped {
			if strings.Contains(string(body), `"`+c+`"`) {
				t.Fatalf("the stored summary names held-out case %s: %s", c, body)
			}
		}
	}
}

// The gate reads the code score while a judge is below gate, so the diff answers the code diffs beside the
// score's: the summary's to every key, and with their held-out flips, read from the code scores, to the admin
// key. On c25 the full score passes both sides, as a judge can, and only the code score flips.
func TestDiffRunCodeDiffs(t *testing.T) {
	ctx := context.Background()
	e, change := exEnv(t)
	cand, base := "variant:concise", "variant:default"
	f := func(v float64) *float64 { return &v }
	pair := func(n int, diff float64, flips []core.Flip, held int) core.PairedDiff {
		return core.PairedDiff{Candidate: cand, Baseline: base, N: n, Diff: f(diff), Low: f(diff - 0.5), High: f(diff + 0.5),
			Flips: flips, HoldoutFlips: held}
	}
	summary := &core.RunSummary{
		Candidates: []core.CandidateSummary{{Candidate: base}, {Candidate: cand}},
		Diffs:      []core.PairedDiff{pair(4, -0.25, []core.Flip{{CaseID: "c01", Split: core.SplitDev, Passes: base}}, 1)},
		CodeDiffs:  []core.PairedDiff{pair(4, -0.5, []core.Flip{{CaseID: "c02", Split: core.SplitDev, Passes: base}}, 2)},
	}
	run := &core.EvalRun{ID: core.NewID(), Project: e.Srv.Project, Kind: core.RunKindRun, Split: core.SplitAll, Repeats: 1,
		Candidates: []core.Candidate{{Kind: core.CandidateVariant, Raw: cand, Variant: "concise"}, {Kind: core.CandidateVariant, Raw: base, Variant: "default"}},
		Baseline:   base, Executor: core.ExecutorClient, Status: core.RunDone, Summary: summary, CreatedBy: "admin", CreatedByKind: "key"}
	if err := e.Srv.Store.CreateRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	var results []core.EvalResult
	for _, r := range []struct {
		caseID, candidate string
		score, code       float64
	}{
		{"c09", cand, 0, 0}, {"c09", base, 1, 1}, // flips on both
		{"c25", cand, 1, 0}, {"c25", base, 1, 1}, // flips on the code score only
		{"c27", cand, 1, 1}, {"c27", base, 1, 1},
	} {
		results = append(results, core.EvalResult{ID: core.ResultID(run.ID, r.caseID, r.candidate, 0), RunID: run.ID,
			Project: run.Project, CaseID: r.caseID, Candidate: r.candidate, Split: core.SplitHoldout, ConfigHash: "h",
			Status: core.ResultOK, Score: f(r.score), CodeScore: f(r.code), State: core.StateScored})
	}
	if _, err := e.Srv.Store.PutResults(ctx, e.Keys(), results); err != nil {
		t.Fatal(err)
	}

	resp, body := e.Srv.Do(t, "GET", exPath(run.ID, "diff"), "", "Authorization", "Bearer "+change)
	dsWant(t, "a change key's diff", resp, body, http.StatusOK)
	ans := dsDecode[exDiff](t, body)
	if !reflect.DeepEqual(ans.Diffs, summary.Diffs) || !reflect.DeepEqual(ans.CodeDiffs, summary.CodeDiffs) {
		t.Fatalf("a change key's diff %s, want the summary's diffs %+v and code diffs %+v", body, summary.Diffs, summary.CodeDiffs)
	}
	for _, c := range []string{"c09", "c25", "c27"} {
		if strings.Contains(string(body), `"`+c+`"`) {
			t.Fatalf("a change key's diff names held-out case %s: %s", c, body)
		}
	}

	resp, body = e.Srv.Do(t, "GET", exPath(run.ID, "diff"), "")
	dsWant(t, "the admin key's diff", resp, body, http.StatusOK)
	ans = dsDecode[exDiff](t, body)
	flipIDs := func(d []core.PairedDiff) []string {
		if len(d) != 1 {
			t.Fatalf("diffs %+v, want one", d)
		}
		var ids []string
		for _, fl := range d[0].Flips {
			ids = append(ids, fl.CaseID+" "+fl.Split+" "+fl.Passes)
		}
		return ids
	}
	if got, want := flipIDs(ans.Diffs), []string{"c01 dev " + base, "c09 holdout " + base}; !slices.Equal(got, want) {
		t.Fatalf("the admin key's diff flips %v, want %v", got, want)
	}
	want := []string{"c02 dev " + base, "c09 holdout " + base, "c25 holdout " + base}
	if got := flipIDs(ans.CodeDiffs); !slices.Equal(got, want) || ans.CodeDiffs[0].HoldoutFlips != 2 || *ans.CodeDiffs[0].Diff != -0.5 {
		t.Fatalf("the admin key's code diff %+v, want flips %v, 2 held out and the diff -0.5", ans.CodeDiffs[0], want)
	}
}

func TestDiffRunNoSummary(t *testing.T) {
	e := evaltest.Start(t)
	run := &core.EvalRun{ID: core.NewID(), Project: e.Srv.Project, Kind: core.RunKindRun, Split: core.SplitAll, Repeats: 1,
		Candidates: []core.Candidate{{Kind: core.CandidateStable, Raw: "stable"}, {Kind: core.CandidateVariant, Raw: "variant:default", Variant: "default"}},
		Executor:   core.ExecutorClient, Status: core.RunRunning, CreatedBy: "admin", CreatedByKind: "key"}
	if err := e.Srv.Store.CreateRun(context.Background(), run); err != nil {
		t.Fatal(err)
	}
	resp, body := e.Srv.Do(t, "GET", exPath(run.ID, "diff"), "")
	dsWant(t, "the diff of a run with no summary", resp, body, http.StatusOK)
	if strings.TrimSpace(string(body)) != `{"run_id":"`+run.ID+`","diffs":[],"code_diffs":[],"pairwise":[]}` {
		t.Fatalf("diff %s, want empty diffs, code diffs and pairwise", body)
	}
}
