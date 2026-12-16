// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// TestGetRunDetailKeepsRunFields: GET /admin/v1/eval/runs/{id} answers every field of the run at the top level with
// the value the run has, and nothing else beside tested and verdicts; the answer validates against EvalRunDetail.
func TestGetRunDetailKeepsRunFields(t *testing.T) {
	e := rtEnv(t, 2)
	run := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default"}})
	resp, body := e.Srv.Do(t, "GET", "/admin/v1/eval/runs/"+run.ID, "")
	dsWant(t, "get", resp, body, http.StatusOK)

	var got map[string]any
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	asRun, err := json.Marshal(dsDecode[core.EvalRun](t, body))
	if err != nil {
		t.Fatal(err)
	}
	var want map[string]any
	if err := json.Unmarshal(asRun, &want); err != nil {
		t.Fatal(err)
	}
	for k, v := range want {
		if !reflect.DeepEqual(got[k], v) {
			t.Errorf("%s: answered %v, the run has %v", k, got[k], v)
		}
	}
	for k := range got {
		if _, ok := want[k]; !ok && k != "tested" && k != "verdicts" {
			t.Errorf("the answer has %s, which is neither a run field nor tested or verdicts", k)
		}
	}

	doc, err := openapi3.NewLoader().LoadFromFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var x any
	if err := json.Unmarshal(body, &x); err != nil {
		t.Fatal(err)
	}
	if err := doc.Components.Schemas["EvalRunDetail"].Value.VisitJSON(x); err != nil {
		t.Errorf("the answer does not validate against EvalRunDetail: %v", err)
	}
}

// TestGetRunVerdictsDecide: on a suite whose gate decides, GET /admin/v1/eval/runs/{id} holds the baseline to the
// suite's min and the candidate to the baseline, both passed, and the answer with every field of both verdicts
// validates against EvalRunDetail.
func TestGetRunVerdictsDecide(t *testing.T) {
	e := rtEnv(t, 6)
	e.Put(t, core.KindSuite, "gated", core.SuiteSpec{Operation: "support.reply", Dataset: "gold",
		Scorers: []core.ScorerSpec{{Name: "good", Type: core.ScorerRegex, Pattern: "^GOOD"}},
		Gate:    core.GateSpec{Split: core.SplitAll, Min: new(0.5), MinN: 6}})
	run := e.Run(t, core.StartRun{Suite: "gated", Candidates: []string{"stable", "variant:default"}})
	resp, body := e.Srv.Do(t, "GET", "/admin/v1/eval/runs/"+run.ID, "")
	dsWant(t, "get", resp, body, http.StatusOK, `"against":"min"`, `"against":"baseline"`, `"code":"score_vs_min"`)
	d := dsDecode[core.EvalRunDetail](t, body)
	if len(d.Verdicts) != 2 {
		t.Fatalf("%d verdicts, want 2: %s", len(d.Verdicts), body)
	}
	b, c := d.Verdicts[0], d.Verdicts[1]
	if b.Candidate != "stable" || b.Against != core.AgainstMin || b.Result != core.RunResultPassed || b.N != 6 || *b.Min != 0.5 {
		t.Errorf("baseline verdict %+v, want passed against min 0.5 on 6 cases", b)
	}
	if c.Candidate != "variant:default" || c.Against != core.AgainstBaseline || c.Result != core.RunResultPassed || c.N != 6 ||
		c.Diff == nil || c.MaxDrop == nil || c.BaselineScore == nil || c.Measure != core.MeasureScore {
		t.Errorf("candidate verdict %+v, want passed against the baseline on 6 cases", c)
	}

	doc, err := openapi3.NewLoader().LoadFromFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var x any
	if err := json.Unmarshal(body, &x); err != nil {
		t.Fatal(err)
	}
	if err := doc.Components.Schemas["EvalRunDetail"].Value.VisitJSON(x); err != nil {
		t.Errorf("the answer does not validate against EvalRunDetail: %v", err)
	}
}

// splitEnv answers evaltest's env where small-1 answers GOOD reply, with dataset gold of 20 held-out cases and 5 dev
// ones, and suite open on it with a regex scorer and no gate block: its gate reads holdout, at least 20 cases, no drop.
func splitEnv(t *testing.T) *evaltest.Env {
	t.Helper()
	e := evaltest.Start(t)
	e.Rules(fakevendor.Rule{Model: "small-1", Reply: fakevendor.Reply{Text: "GOOD reply"}})
	var cases []core.Case
	held, dev := 0, 0
	for i := 1; held < 20 || dev < 5; i++ {
		id := fmt.Sprintf("s%03d", i)
		switch core.CaseSplit(id) {
		case core.SplitHoldout:
			if held++; held > 20 {
				continue
			}
		default:
			if dev++; dev > 5 {
				continue
			}
		}
		cases = append(cases, evaltest.Case(id, "question "+id))
	}
	e.Dataset(t, "gold", "support.reply", cases...)
	e.Suite(t, "open", "gold", core.ScorerSpec{Name: "good", Type: core.ScorerRegex, Pattern: "^GOOD"})
	return e
}

// listResult answers the result the runs list shows for run id.
func listResult(t *testing.T, e *evaltest.Env, id string) string {
	t.Helper()
	resp, body := e.Srv.Do(t, "GET", "/admin/v1/eval/runs?suite=open", "")
	dsWant(t, "list", resp, body, http.StatusOK)
	var page struct {
		Runs []core.RunListItem `json:"runs"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatal(err)
	}
	for _, r := range page.Runs {
		if r.ID == id && r.Verdict != nil {
			return r.Verdict.Result
		}
	}
	t.Fatalf("the list holds no result of run %s: %s", id, body)
	return ""
}

// TestGetRunVerdictsDecideOnTheDefaultSplit: a run started with no split, on a suite with no gate block, runs on the
// held-out cases the gate reads, so its candidate gets a result on the run's page and in the runs list. Its preview
// has nothing to warn of.
func TestGetRunVerdictsDecideOnTheDefaultSplit(t *testing.T) {
	e := splitEnv(t)
	start := core.StartRun{Suite: "open", Candidates: []string{"stable", "variant:default"}}
	resp, body := e.Srv.Do(t, "POST", "/admin/v1/eval/runs?dry_run=true", `{"suite":"open","candidates":["stable","variant:default"]}`)
	dsWant(t, "preview", resp, body, http.StatusOK)
	if pv := dsDecode[core.EvalRunPreview](t, body); pv.Run.Split != core.SplitHoldout || pv.Tested.Cases != 20 || len(pv.Notes) != 0 {
		t.Errorf("preview: split %s, %d cases, notes %q, want holdout, 20 and none", pv.Run.Split, pv.Tested.Cases, pv.Notes)
	}

	run := e.Run(t, start)
	if run.Split != core.SplitHoldout || run.Status != core.RunDone {
		t.Fatalf("run split %s status %s, want holdout and done", run.Split, run.Status)
	}
	resp, body = e.Srv.Do(t, "GET", "/admin/v1/eval/runs/"+run.ID, "")
	dsWant(t, "get", resp, body, http.StatusOK)
	d := dsDecode[core.EvalRunDetail](t, body)
	if len(d.Verdicts) != 2 {
		t.Fatalf("%d verdicts, want 2: %s", len(d.Verdicts), body)
	}
	if c := d.Verdicts[1]; c.Candidate != "variant:default" || c.Result != core.RunResultPassed || c.N != 20 {
		t.Errorf("candidate verdict %+v, want passed on 20 cases", c)
	}
	if got := listResult(t, e, run.ID); got != core.RunResultPassed {
		t.Errorf("the runs list's result %q, want passed", got)
	}
}

// TestGetRunVerdictsOnANamedSplit: the same start that names split all runs on every case, as it did before, and reads
// undecided; its preview says so. A dataset with no held-out case runs on all when no split is named, and its
// preview says why.
func TestGetRunVerdictsOnANamedSplit(t *testing.T) {
	e := splitEnv(t)
	body := `{"suite":"open","candidates":["stable","variant:default"],"split":"all"}`
	resp, out := e.Srv.Do(t, "POST", "/admin/v1/eval/runs?dry_run=true", body)
	dsWant(t, "preview", resp, out, http.StatusOK)
	wrong := "this run is on the all split, and the result reads the holdout split: the run will read undecided"
	if pv := dsDecode[core.EvalRunPreview](t, out); pv.Run.Split != core.SplitAll || pv.Tested.Cases != 25 || !slices.Equal(pv.Notes, []string{wrong}) {
		t.Errorf("preview: split %s, %d cases, notes %q, want all, 25 and %q", pv.Run.Split, pv.Tested.Cases, pv.Notes, wrong)
	}
	run := e.Run(t, core.StartRun{Suite: "open", Candidates: []string{"stable", "variant:default"}, Split: core.SplitAll})
	if run.Split != core.SplitAll {
		t.Fatalf("run split %s, want all", run.Split)
	}
	resp, out = e.Srv.Do(t, "GET", "/admin/v1/eval/runs/"+run.ID, "")
	dsWant(t, "get", resp, out, http.StatusOK)
	d := dsDecode[core.EvalRunDetail](t, out)
	want := "variant:default is undecided: the run is on the all split, and the result reads the holdout split."
	if len(d.Verdicts) != 2 || d.Verdicts[1].Result != core.RunResultUndecided || d.Verdicts[1].Sentence != want {
		t.Errorf("verdicts %+v, want the candidate undecided: %q", d.Verdicts, want)
	}
	if got := listResult(t, e, run.ID); got != core.RunResultUndecided {
		t.Errorf("the runs list's result %q, want undecided", got)
	}

	// Only dev cases: a start that names no split runs on all rather than on no case.
	e.Dataset(t, "devs", "support.reply", evaltest.Cases(3)...)
	resp, out = e.Srv.Do(t, "POST", "/admin/v1/eval/runs?dry_run=true", `{"suite":"open","dataset":"devs","candidates":["stable"]}`)
	dsWant(t, "preview on dev cases only", resp, out, http.StatusOK)
	notes := []string{"dataset devs has no case on the holdout split, so this run is on the all split", wrong,
		"this run scores 3 cases, fewer than the 20 its gate needs (min_n): the run will read undecided"}
	if pv := dsDecode[core.EvalRunPreview](t, out); pv.Run.Split != core.SplitAll || pv.Tested.Cases != 3 || !slices.Equal(pv.Notes, notes) {
		t.Errorf("preview on dev cases only: split %s, %d cases, notes %q, want all, 3 and %q", pv.Run.Split, pv.Tested.Cases, pv.Notes, notes)
	}
}

// TestStartOnTheGateSplitItNames: a suite whose gate reads dev, and a min_n its dev cases meet, starts a run that names
// no split on dev, with nothing to warn of; a start that names holdout runs on holdout as it did, and its preview says
// the result reads dev.
func TestStartOnTheGateSplitItNames(t *testing.T) {
	e := splitEnv(t)
	e.Put(t, core.KindSuite, "tuned", core.SuiteSpec{Operation: "support.reply", Dataset: "gold", Gate: core.GateSpec{Split: core.SplitDev, MinN: 5},
		Scorers: []core.ScorerSpec{{Name: "good", Type: core.ScorerRegex, Pattern: "^GOOD"}}})

	resp, out := e.Srv.Do(t, "POST", "/admin/v1/eval/runs?dry_run=true", `{"suite":"tuned","candidates":["stable","variant:default"]}`)
	dsWant(t, "preview", resp, out, http.StatusOK)
	if pv := dsDecode[core.EvalRunPreview](t, out); pv.Run.Split != core.SplitDev || pv.Tested.Cases != 5 || len(pv.Notes) != 0 {
		t.Errorf("preview: split %s, %d cases, notes %q, want dev, 5 and none", pv.Run.Split, pv.Tested.Cases, pv.Notes)
	}
	if run := e.StartRun(t, core.StartRun{Suite: "tuned", Candidates: []string{"stable", "variant:default"}}); run.Split != core.SplitDev {
		t.Errorf("a start that names no split: split %s, want the gate's dev", run.Split)
	}

	resp, out = e.Srv.Do(t, "POST", "/admin/v1/eval/runs?dry_run=true", `{"suite":"tuned","candidates":["stable","variant:default"],"split":"holdout"}`)
	dsWant(t, "preview on holdout", resp, out, http.StatusOK)
	want := []string{"this run is on the holdout split, and the result reads the dev split: the run will read undecided"}
	if pv := dsDecode[core.EvalRunPreview](t, out); pv.Run.Split != core.SplitHoldout || pv.Tested.Cases != 20 || !slices.Equal(pv.Notes, want) {
		t.Errorf("preview on holdout: split %s, %d cases, notes %q, want holdout, 20 and %q", pv.Run.Split, pv.Tested.Cases, pv.Notes, want)
	}
}

// TestRescoreKeepsItsParentsSplit: what must not change. A rescore runs on its parent's split, not on the default of a
// run that names none: a parent on all is re-scored on all, every case of it, and a start of kind rescore that names no
// split is on all.
func TestRescoreKeepsItsParentsSplit(t *testing.T) {
	e := splitEnv(t)
	parent := e.Run(t, core.StartRun{Suite: "open", Candidates: []string{"stable", "variant:default"}, Split: core.SplitAll})
	resp, out := e.Srv.Do(t, "POST", "/admin/v1/eval/runs/"+parent.ID+"/rescore", "")
	dsWant(t, "rescore", resp, out, http.StatusCreated)
	rescore := e.Wait(t, dsDecode[core.EvalRun](t, out).ID)
	if rescore.Split != core.SplitAll || rescore.Summary == nil || len(rescore.Summary.Candidates) != 2 || rescore.Summary.Candidates[1].N != 25 {
		t.Errorf("rescore of a run on all: split %s summary %+v, want all and the 25 cases", rescore.Split, rescore.Summary)
	}

	body := fmt.Sprintf(`{"kind":"rescore","suite":"open","candidates":["stable","variant:default"],"parent":%q}`, parent.ID)
	resp, out = e.Srv.Do(t, "POST", "/admin/v1/eval/runs", body)
	dsWant(t, "rescore start", resp, out, http.StatusCreated)
	if run := e.Wait(t, dsDecode[core.EvalRun](t, out).ID); run.Split != core.SplitAll {
		t.Errorf("a start of kind rescore that names no split: split %s, want all", run.Split)
	}
}

// TestPreviewSaysWhenTheRunCannotDecide: a preview says a run will read undecided when it scores fewer cases than its
// gate's min_n, one case worded as one, and when no check of its suite counts.
func TestPreviewSaysWhenTheRunCannotDecide(t *testing.T) {
	e := splitEnv(t)
	for _, tc := range []struct {
		sample int
		note   string
	}{
		{4, "this run scores 4 cases, fewer than the 20 its gate needs (min_n): the run will read undecided"},
		{1, "this run scores 1 case, fewer than the 20 its gate needs (min_n): the run will read undecided"},
	} {
		resp, out := e.Srv.Do(t, "POST", "/admin/v1/eval/runs?dry_run=true",
			fmt.Sprintf(`{"suite":"open","candidates":["stable","variant:default"],"sample":%d}`, tc.sample))
		dsWant(t, "preview", resp, out, http.StatusOK)
		if pv := dsDecode[core.EvalRunPreview](t, out); pv.Tested.Cases != tc.sample || !slices.Equal(pv.Notes, []string{tc.note}) {
			t.Errorf("sample %d: %d cases, notes %q, want %q", tc.sample, pv.Tested.Cases, pv.Notes, tc.note)
		}
	}

	// A suite of one judge no one calibrated has no check that counts.
	e.Model(t, "judge-1", 3, 6, core.Capabilities{JSONSchema: true})
	e.Put(t, core.KindRubric, "helpful", core.RubricSpec{Criteria: []core.Criterion{{Name: "helpful",
		Question: "Does the reply answer what the customer asked?", Choices: []core.Choice{{Key: "yes", Score: 1}, {Key: "no", Score: 0}}}}})
	e.Put(t, core.KindJudge, "helpful", core.JudgeSpec{Rubric: "helpful", Kind: core.JudgeClassify, Model: "judge-1", Reasoning: true})
	e.Suite(t, "judged", "gold", core.ScorerSpec{Name: "helpful", Type: core.ScorerJudge, Judge: "helpful"})
	resp, out := e.Srv.Do(t, "POST", "/admin/v1/eval/runs?dry_run=true", `{"suite":"judged","candidates":["stable","variant:default"]}`)
	dsWant(t, "preview of a judged suite", resp, out, http.StatusOK)
	none := "no score counts: no judge is trusted yet and the suite has no code check, so the run will read undecided"
	if pv := dsDecode[core.EvalRunPreview](t, out); pv.Tested.Cases != 20 || !slices.Equal(pv.Notes, []string{none}) {
		t.Errorf("preview of a judged suite: %d cases, notes %q, want 20 and %q", pv.Tested.Cases, pv.Notes, none)
	}
}
