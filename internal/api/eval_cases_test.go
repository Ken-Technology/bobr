// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// rcEnv runs variant:default (small-1: BAD reply on [q02], else "GOOD reply" and a second line) against
// model:large-1 (BAD reply on [q03] and [q04], else GOOD reply) over gold c01..c10, c01 expecting
// {"intent":"refund"}, with suite smoke (regex good, ^GOOD). Then large-1's c05 is made a generation error.
// Only c09 is held out.
func rcEnv(t *testing.T) (*evaltest.Env, *core.EvalRun) {
	t.Helper()
	e := evaltest.Start(t)
	e.Model(t, "large-1", 1, 2, core.Capabilities{})
	e.Rules(
		fakevendor.Rule{Model: "small-1", Contains: "[q02]", Reply: fakevendor.Reply{Text: "BAD reply"}},
		fakevendor.Rule{Model: "small-1", Reply: fakevendor.Reply{Text: "GOOD reply\nsecond line"}},
		fakevendor.Rule{Model: "large-1", Contains: "[q03]", Reply: fakevendor.Reply{Text: "BAD reply"}},
		fakevendor.Rule{Model: "large-1", Contains: "[q04]", Reply: fakevendor.Reply{Text: "BAD reply"}},
		fakevendor.Rule{Model: "large-1", Reply: fakevendor.Reply{Text: "GOOD reply"}},
	)
	cases := evaltest.Cases(10)
	cases[0].Expected = json.RawMessage(`{"intent":"refund"}`)
	e.Dataset(t, "gold", "support.reply", cases...)
	e.Suite(t, "smoke", "gold", core.ScorerSpec{Name: "good", Type: core.ScorerRegex, Pattern: "^GOOD"})
	run := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default", "model:large-1"}})
	ctx, id := context.Background(), core.ResultID(run.ID, "c05", "model:large-1", 0)
	if _, err := e.Srv.Store.Pool().Exec(ctx, `DELETE FROM eval_scores WHERE result_id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Srv.Store.Pool().Exec(ctx, `UPDATE eval_results SET status = 'error', error_kind = 'vendor_error', state = '',
		score = NULL, code_score = NULL WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	return e, run
}

func rcCaseIDs(p core.RunCasePage) []string {
	var ids []string
	for _, c := range p.Cases {
		ids = append(ids, c.Case)
	}
	return ids
}

func TestRunCases(t *testing.T) {
	e, run := rcEnv(t)
	path := "/admin/v1/eval/runs/" + run.ID + "/cases"
	resp, body := e.Srv.Do(t, "GET", path, "")
	dsWant(t, "cases", resp, body, http.StatusOK)
	page := dsDecode[core.RunCasePage](t, body)
	if want := (core.RunCaseCounts{All: 10, Changed: 3, Failed: 3, Errors: 1}); page.Counts != want || len(page.Cases) != 10 || page.NextCursor != "" {
		t.Fatalf("cases: %s, want ten rows and counts %+v", body, want)
	}
	c01 := page.Cases[0]
	if c01.Case != "c01" || c01.Split != core.SplitDev || c01.Input != "[q01] question 01" || c01.Expected != "intent: refund" ||
		c01.Changed || len(c01.Answers) != 2 {
		t.Fatalf("c01: %+v", c01)
	}
	if a := c01.Answers[0]; a.Candidate != "variant:default" || a.Status != core.ResultOK || a.FirstLine != "GOOD reply" ||
		a.Score == nil || *a.Score != 1 || a.Passed == nil || !*a.Passed || a.Result == "" || len(a.Failed) != 0 {
		t.Errorf("c01 baseline: %+v", a)
	}
	c03 := page.Cases[2]
	if b := c03.Answers[1]; !c03.Changed || b.Candidate != "model:large-1" || b.FirstLine != "BAD reply" || b.Score == nil ||
		*b.Score != 0 || b.Passed == nil || *b.Passed || !slices.Equal(b.Failed, []string{"good"}) {
		t.Errorf("c03: %+v", c03)
	}
	c05 := page.Cases[4]
	if b := c05.Answers[1]; c05.Changed || b.Status != core.ResultError || b.Error != "vendor_error" || b.Score != nil ||
		b.Passed != nil || b.FirstLine != "" {
		t.Errorf("c05: %+v", c05)
	}

	for show, want := range map[string][]string{
		"changed": {"c02", "c03", "c04"}, "failed": {"c02", "c03", "c04"}, "errors": {"c05"},
		"all": {"c01", "c02", "c03", "c04", "c05", "c06", "c07", "c08", "c09", "c10"},
	} {
		resp, body := e.Srv.Do(t, "GET", path+"?show="+show, "")
		dsWant(t, "show="+show, resp, body, http.StatusOK)
		if got := dsDecode[core.RunCasePage](t, body); !slices.Equal(rcCaseIDs(got), want) || got.Counts.All != 10 {
			t.Errorf("show=%s: %v counts %+v, want %v and the counts of every case", show, rcCaseIDs(got), got.Counts, want)
		}
	}

	resp, body = e.Srv.Do(t, "GET", path+"?show=changed&limit=2", "")
	dsWant(t, "a page of 2", resp, body, http.StatusOK)
	first := dsDecode[core.RunCasePage](t, body)
	if !slices.Equal(rcCaseIDs(first), []string{"c02", "c03"}) || first.NextCursor == "" {
		t.Fatalf("first page: %s, want c02 c03 and a cursor", body)
	}
	resp, body = e.Srv.Do(t, "GET", path+"?show=changed&limit=2&cursor="+url.QueryEscape(first.NextCursor), "")
	dsWant(t, "the next page", resp, body, http.StatusOK)
	if rest := dsDecode[core.RunCasePage](t, body); !slices.Equal(rcCaseIDs(rest), []string{"c04"}) || rest.NextCursor != "" {
		t.Fatalf("next page: %s, want c04 and no cursor", body)
	}

	resp, body = e.Srv.Do(t, "GET", path+"?show=nope", "")
	dsWant(t, "show=nope", resp, body, http.StatusBadRequest, "show must be one of all, changed, failed or errors")
	resp, body = e.Srv.Do(t, "GET", path+"?limit=201", "")
	dsWant(t, "limit 201", resp, body, http.StatusBadRequest, "limit must be 1 to 200")
	resp, body = e.Srv.Do(t, "GET", path+"?cursor=c03", "")
	dsWant(t, "a cursor the server did not write", resp, body, http.StatusBadRequest)
	resp, body = e.Srv.Do(t, "GET", "/admin/v1/eval/runs/"+core.NewID()+"/cases", "")
	dsWant(t, "a missing run", resp, body, http.StatusNotFound)
}

// A change key sees no held-out case, only how many are hidden; an expired output keeps its score but not its text.
func TestRunCasesHoldoutAndExpiry(t *testing.T) {
	e, run := rcEnv(t)
	var created struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal([]byte(e.Srv.MustCLI(t, "key", "create", "rc-change", "--role", "change", "--json")), &created); err != nil {
		t.Fatal(err)
	}
	path := "/admin/v1/eval/runs/" + run.ID + "/cases"
	resp, body := e.Srv.Do(t, "GET", path, "", "Authorization", "Bearer "+created.Key)
	dsWant(t, "a change key's cases", resp, body, http.StatusOK)
	page := dsDecode[core.RunCasePage](t, body)
	if want := (core.RunCaseCounts{All: 9, Changed: 3, Failed: 3, Errors: 1, Hidden: 1}); page.Counts != want || slices.Contains(rcCaseIDs(page), "c09") {
		t.Fatalf("a change key: counts %+v cases %v, want %+v and no c09", page.Counts, rcCaseIDs(page), want)
	}

	if _, err := e.Srv.Store.Pool().Exec(context.Background(), `UPDATE eval_results SET output_expires_at = now() - interval '5 minutes'
		WHERE run_id = $1 AND case_id = 'c01'`, run.ID); err != nil {
		t.Fatal(err)
	}
	resp, body = e.Srv.Do(t, "GET", path+"?limit=1", "")
	dsWant(t, "an expired c01", resp, body, http.StatusOK)
	c01 := dsDecode[core.RunCasePage](t, body).Cases[0]
	for _, a := range c01.Answers {
		if a.FirstLine != "" || a.Score == nil || *a.Score != 1 || a.Passed == nil || !*a.Passed {
			t.Errorf("expired c01 %s: %+v, want no first line and its score 1 kept", a.Candidate, a)
		}
	}
}

// A judge's reason comes with the answer it judged, labelled with the judge, its criterion and its choice.
func TestRunCasesJudgeReasons(t *testing.T) {
	e := evaltest.Start(t)
	e.Model(t, "judge-1", 3, 6, core.Capabilities{JSONSchema: true})
	e.Rules(
		fakevendor.Rule{Model: "judge-1", Contains: "GOOD", Reply: fakevendor.Reply{Text: `{"helpful": {"reason": "answers it", "choice": "yes"}}`}},
		fakevendor.Rule{Model: "judge-1", Reply: fakevendor.Reply{Text: `{"helpful": {"reason": "does not answer", "choice": "no"}}`}},
		fakevendor.Rule{Model: "small-1", Contains: "[q02]", Reply: fakevendor.Reply{Text: "BAD reply"}},
		fakevendor.Rule{Model: "small-1", Reply: fakevendor.Reply{Text: "GOOD reply"}},
	)
	e.Dataset(t, "gold", "support.reply", evaltest.Cases(3)...)
	e.Put(t, core.KindRubric, "helpful", core.RubricSpec{Criteria: []core.Criterion{{Name: "helpful",
		Question: "Does the reply answer what the customer asked?", Choices: []core.Choice{{Key: "yes", Score: 1}, {Key: "no", Score: 0}}}}})
	e.Put(t, core.KindJudge, "helpful", core.JudgeSpec{Rubric: "helpful", Kind: core.JudgeClassify, Model: "judge-1", Reasoning: true})
	e.Suite(t, "judged", "gold", core.ScorerSpec{Name: "helpful", Type: core.ScorerJudge, Judge: "helpful"})
	run := e.Run(t, core.StartRun{Suite: "judged", Candidates: []string{"variant:default"}})

	resp, body := e.Srv.Do(t, "GET", "/admin/v1/eval/runs/"+run.ID+"/cases?show=failed", "")
	dsWant(t, "failed cases", resp, body, http.StatusOK)
	page := dsDecode[core.RunCasePage](t, body)
	if len(page.Cases) != 1 || page.Cases[0].Case != "c02" || len(page.Cases[0].Answers) != 1 {
		t.Fatalf("failed cases: %s, want c02 alone", body)
	}
	a := page.Cases[0].Answers[0]
	want := []core.JudgeReason{{Judge: "helpful", Criterion: "helpful", Choice: "no", Reason: "does not answer"}}
	if a.FirstLine != "BAD reply" || !slices.Equal(a.Failed, []string{"helpful/helpful"}) || !reflect.DeepEqual(a.Reasons, want) {
		t.Errorf("c02: %+v, want BAD reply, failed helpful/helpful and the judge's reason %+v", a, want)
	}
}

// A run with no dataset, as a backfill over calls, lists its cases with their answers but no question or expected.
func TestRunCasesWithNoDataset(t *testing.T) {
	e, run := rcEnv(t)
	if _, err := e.Srv.Store.Pool().Exec(context.Background(), `UPDATE eval_runs SET dataset = '', dataset_as_of = NULL WHERE id = $1`,
		run.ID); err != nil {
		t.Fatal(err)
	}
	resp, body := e.Srv.Do(t, "GET", "/admin/v1/eval/runs/"+run.ID+"/cases?limit=1", "")
	dsWant(t, "cases of a run with no dataset", resp, body, http.StatusOK)
	page := dsDecode[core.RunCasePage](t, body)
	if len(page.Cases) != 1 || page.Counts.All != 10 || page.NextCursor == "" {
		t.Fatalf("cases: %s, want c01 of ten and a cursor", body)
	}
	if c01 := page.Cases[0]; c01.Case != "c01" || c01.Input != "" || c01.Expected != "" || len(c01.Answers) != 2 ||
		c01.Answers[1].FirstLine != "GOOD reply" {
		t.Errorf("c01: %+v, want no input, no expected and both answers", c01)
	}
}
