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
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// rcEnv runs variant:default (small-1: BAD reply on [q02], else "GOOD reply" and a second line) against
// model:large-1 (BAD reply on [q03] and [q04], else GOOD reply) over gold c01..c10, c01 expecting
// {"intent":"refund"}, with suite smoke (regex good, ^GOOD), on split all. Then large-1's c05 is made a generation
// error. Only c09 is held out.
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
	run := e.Run(t, core.StartRun{Suite: "smoke", Candidates: []string{"variant:default", "model:large-1"}, Split: core.SplitAll})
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
	if want := (core.RunCaseCounts{All: 10, Changed: 3, Failed: 3, Errors: 1}); page.Counts != want || len(page.Cases) != 10 || page.NextCursor != "" ||
		page.Measure != core.MeasureScore {
		t.Fatalf("cases: %s, want ten rows, counts %+v and measure score", body, want)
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

// While the suite's judge does not count, the run's result reads the code checks, and so do the cases: a case whose
// judge pulls the full score under item_pass while its code check passes is a pass, and the page says it read
// code_score.
func TestRunCasesOnTheCodeChecks(t *testing.T) {
	e := evaltest.Start(t)
	e.Model(t, "judge-1", 3, 6, core.Capabilities{JSONSchema: true})
	e.Rules(
		fakevendor.Rule{Model: "judge-1", Contains: "[q02]", Reply: fakevendor.Reply{Text: `{"helpful": {"reason": "does not answer", "choice": "no"}}`}},
		fakevendor.Rule{Model: "judge-1", Reply: fakevendor.Reply{Text: `{"helpful": {"reason": "answers it", "choice": "yes"}}`}},
		fakevendor.Rule{Model: "small-1", Reply: fakevendor.Reply{Text: "GOOD reply"}},
	)
	e.Dataset(t, "gold", "support.reply", evaltest.Cases(3)...)
	e.Put(t, core.KindRubric, "helpful", core.RubricSpec{Criteria: []core.Criterion{{Name: "helpful",
		Question: "Does the reply answer what the customer asked?", Choices: []core.Choice{{Key: "yes", Score: 1}, {Key: "no", Score: 0}}}}})
	e.Put(t, core.KindJudge, "helpful", core.JudgeSpec{Rubric: "helpful", Kind: core.JudgeClassify, Model: "judge-1", Reasoning: true})
	e.Put(t, core.KindSuite, "mixed", core.SuiteSpec{Operation: "support.reply", Dataset: "gold", ItemPass: 0.8,
		Scorers: []core.ScorerSpec{{Name: "good", Type: core.ScorerRegex, Pattern: "^GOOD"}, {Name: "helpful", Type: core.ScorerJudge, Judge: "helpful"}}})
	run := e.Run(t, core.StartRun{Suite: "mixed", Candidates: []string{"stable", "variant:default"}})
	for _, r := range e.Results(t, run.ID) {
		if r.CaseID == "c02" && (r.Score == nil || *r.Score >= 0.8 || r.CodeScore == nil || *r.CodeScore != 1) {
			t.Fatalf("c02 of %s: score %v code score %v, want the judge to pull the score under 0.8 and the code score 1", r.Candidate, r.Score, r.CodeScore)
		}
	}
	resp, body := e.Srv.Do(t, "GET", "/admin/v1/eval/runs/"+run.ID, "")
	dsWant(t, "the run", resp, body, http.StatusOK)
	if d := dsDecode[core.EvalRunDetail](t, body); len(d.Verdicts) != 2 || d.Verdicts[1].Measure != core.MeasureCodeScore {
		t.Fatalf("verdicts %+v, want the result read on the code score", d.Verdicts)
	}

	path := "/admin/v1/eval/runs/" + run.ID + "/cases"
	resp, body = e.Srv.Do(t, "GET", path, "")
	dsWant(t, "cases", resp, body, http.StatusOK, `"measure":"code_score"`)
	page := dsDecode[core.RunCasePage](t, body)
	if want := (core.RunCaseCounts{All: 3}); page.Counts != want || page.Measure != core.MeasureCodeScore || len(page.Cases) != 3 {
		t.Fatalf("cases: %s, want three, none failed, on code_score", body)
	}
	for _, a := range page.Cases[1].Answers {
		if a.Score == nil || *a.Score != 1 || a.Passed == nil || !*a.Passed || !slices.Equal(a.Failed, []string{"helpful/helpful"}) {
			t.Errorf("c02 of %s: %+v, want a pass at 1 on the code check, with the judge it did not pass named", a.Candidate, a)
		}
	}
	resp, body = e.Srv.Do(t, "GET", path+"?show=failed", "")
	dsWant(t, "failed cases", resp, body, http.StatusOK)
	if got := dsDecode[core.RunCasePage](t, body); len(got.Cases) != 0 {
		t.Errorf("show=failed: %v, want none", rcCaseIDs(got))
	}
	if out := e.Srv.MustCLI(t, "eval", "cases", run.ID); !strings.HasPrefix(out, "all 3  changed 0  failed 0  errors 0  on the code checks\n") {
		t.Errorf("bobr eval cases printed %q, want its counts on the code checks", out)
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

// bobr eval cases against the server prints the counts, each case's rows and the next page's command, and that
// command answers the rest.
func TestRunCasesCLI(t *testing.T) {
	e, run := rcEnv(t)
	out := e.Srv.MustCLI(t, "eval", "cases", run.ID, "--show", "changed", "--limit", "2")
	want := "all 10  changed 3  failed 3  errors 1\n" +
		"c02  dev  [q02] question 02\n" +
		"  variant:default: fail 0.000  BAD reply  (failed: good)\n" +
		"  model:large-1: pass 1.000  GOOD reply\n" +
		"c03  dev  [q03] question 03\n" +
		"  variant:default: pass 1.000  GOOD reply\n" +
		"  model:large-1: fail 0.000  BAD reply  (failed: good)\n" +
		"next: bobr eval cases " + run.ID + " --show changed --limit 2 --cursor Y2FzZXxjMDM\n"
	if out != want {
		t.Fatalf("bobr eval cases printed:\n%s\nwant:\n%s", out, want)
	}
	rest := e.Srv.MustCLI(t, "eval", "cases", run.ID, "--show", "changed", "--limit", "2", "--cursor", "Y2FzZXxjMDM")
	if want := "all 10  changed 3  failed 3  errors 1\n" +
		"c04  dev  [q04] question 04\n" +
		"  variant:default: pass 1.000  GOOD reply\n" +
		"  model:large-1: fail 0.000  BAD reply  (failed: good)\n"; rest != want {
		t.Errorf("the next page printed:\n%s\nwant:\n%s", rest, want)
	}
}

// A case's score is the mean of its scored repeats against the suite's item_pass, not 0.5; a repeat after 0 that
// errored makes the side an error and an errors case, while its first line and error kind stay repeat 0's.
func TestRunCasesRepeatsAndItemPass(t *testing.T) {
	e := evaltest.Start(t)
	e.Rules(fakevendor.Rule{Model: "small-1", Reply: fakevendor.Reply{Text: "GOOD reply"}})
	e.Dataset(t, "gold", "support.reply", evaltest.Cases(3)...)
	e.Put(t, core.KindSuite, "twice", core.SuiteSpec{Operation: "support.reply", Dataset: "gold", Repeats: 2, ItemPass: 0.8,
		Scorers: []core.ScorerSpec{{Name: "good", Type: core.ScorerRegex, Pattern: "^GOOD"}}})
	run := e.Run(t, core.StartRun{Suite: "twice", Candidates: []string{"variant:default"}})
	ctx, pool := context.Background(), e.Srv.Store.Pool()
	c01, c02 := core.ResultID(run.ID, "c01", "variant:default", 1), core.ResultID(run.ID, "c02", "variant:default", 1)
	if _, err := pool.Exec(ctx, `UPDATE eval_results SET score = 0 WHERE id = $1`, c01); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM eval_scores WHERE result_id = $1`, c02); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE eval_results SET status = 'error', error_kind = 'vendor_error', state = '', score = NULL,
		code_score = NULL WHERE id = $1`, c02); err != nil {
		t.Fatal(err)
	}

	resp, body := e.Srv.Do(t, "GET", "/admin/v1/eval/runs/"+run.ID+"/cases", "")
	dsWant(t, "cases", resp, body, http.StatusOK)
	page := dsDecode[core.RunCasePage](t, body)
	if want := (core.RunCaseCounts{All: 3, Failed: 1, Errors: 1}); page.Counts != want || len(page.Cases) != 3 {
		t.Fatalf("cases: %s, want counts %+v", body, want)
	}
	if a := page.Cases[0].Answers[0]; a.Score == nil || *a.Score != 0.5 || a.Passed == nil || *a.Passed || len(a.Failed) != 0 ||
		a.Result != core.ResultID(run.ID, "c01", "variant:default", 0) {
		t.Errorf("c01: %+v, want the mean 0.5 failing item_pass 0.8 with repeat 0's checks all passed", a)
	}
	if a := page.Cases[1].Answers[0]; a.Status != core.ResultError || a.Error != "" || a.FirstLine != "GOOD reply" ||
		a.Score == nil || *a.Score != 1 || a.Passed == nil || !*a.Passed {
		t.Errorf("c02: %+v, want an error side with repeat 0's first line and its score 1", a)
	}
	for show, want := range map[string][]string{"failed": {"c01"}, "errors": {"c02"}, "changed": nil} {
		resp, body := e.Srv.Do(t, "GET", "/admin/v1/eval/runs/"+run.ID+"/cases?show="+show, "")
		dsWant(t, "show="+show, resp, body, http.StatusOK)
		if got := rcCaseIDs(dsDecode[core.RunCasePage](t, body)); !slices.Equal(got, want) {
			t.Errorf("show=%s: %v, want %v", show, got, want)
		}
	}
}

// A judged answer past its expiry keeps its score and the checks it failed but loses its first line and the
// judge's reason; a person's score on it is in neither failed nor reasons.
func TestRunCasesJudgeReasonsExpireAndPeopleLeftOut(t *testing.T) {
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
	ctx, pool := context.Background(), e.Srv.Store.Pool()
	// A person's failing score with a reason on c01 and c02: the judge's reason, copied, opens as the same field.
	if _, err := pool.Exec(ctx, `INSERT INTO eval_scores (id, project, result_id, run_id, name, source, labeler, state, value, reason, created_at)
		SELECT gen_random_uuid(), project, result_id, run_id, 'people', 'human', 'labeler-1', 'scored', 0, reason, created_at + interval '1 second'
		FROM eval_scores WHERE run_id = $1 AND source = 'judge'`, run.ID); err != nil {
		t.Fatal(err)
	}
	path := "/admin/v1/eval/runs/" + run.ID + "/cases"
	resp, body := e.Srv.Do(t, "GET", path, "")
	dsWant(t, "cases", resp, body, http.StatusOK)
	page := dsDecode[core.RunCasePage](t, body)
	if len(page.Cases) != 3 {
		t.Fatalf("cases: %s, want three", body)
	}
	if a := page.Cases[0].Answers[0]; len(a.Failed) != 0 || !reflect.DeepEqual(a.Reasons,
		[]core.JudgeReason{{Judge: "helpful", Criterion: "helpful", Choice: "yes", Reason: "answers it"}}) {
		t.Errorf("c01: %+v, want no failed check and the judge's reason alone", a)
	}
	if a := page.Cases[1].Answers[0]; !slices.Equal(a.Failed, []string{"helpful/helpful"}) || len(a.Reasons) != 1 || a.Reasons[0].Judge != "helpful" {
		t.Errorf("c02: %+v, want failed helpful/helpful and the judge's reason alone", a)
	}

	if _, err := pool.Exec(ctx, `UPDATE eval_results SET output_expires_at = now() - interval '5 minutes'
		WHERE run_id = $1 AND case_id = 'c02'`, run.ID); err != nil {
		t.Fatal(err)
	}
	resp, body = e.Srv.Do(t, "GET", path+"?show=failed", "")
	dsWant(t, "an expired c02", resp, body, http.StatusOK)
	page = dsDecode[core.RunCasePage](t, body)
	if len(page.Cases) != 1 || page.Cases[0].Case != "c02" {
		t.Fatalf("failed cases: %s, want c02 alone", body)
	}
	if a := page.Cases[0].Answers[0]; a.FirstLine != "" || len(a.Reasons) != 0 || !slices.Equal(a.Failed, []string{"helpful/helpful"}) ||
		a.Score == nil || *a.Score != 0 || a.Passed == nil || *a.Passed {
		t.Errorf("expired c02: %+v, want no first line and no reason, its failed check and score 0 kept", a)
	}
}

// The cases list leaves explain as it was: one case's full answer, every line of it, stays there.
func TestRunCasesLeaveExplainWhole(t *testing.T) {
	e, run := rcEnv(t)
	resp, body := e.Srv.Do(t, "GET", "/admin/v1/eval/runs/"+run.ID+"/cases?limit=1", "")
	dsWant(t, "cases", resp, body, http.StatusOK)
	if a := dsDecode[core.RunCasePage](t, body).Cases[0].Answers[0]; a.FirstLine != "GOOD reply" {
		t.Fatalf("c01 variant:default first line %q, want GOOD reply", a.FirstLine)
	}
	resp, body = e.Srv.Do(t, "GET", "/admin/v1/eval/runs/"+run.ID+"/results/c01", "")
	dsWant(t, "explain c01", resp, body, http.StatusOK)
	var ex struct {
		Case    core.Case         `json:"case"`
		Results []core.EvalResult `json:"results"`
	}
	if err := json.Unmarshal(body, &ex); err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(ex.Results, func(r core.EvalResult) bool { return r.Candidate == "variant:default" })
	if i < 0 || ex.Results[i].Output == nil || ex.Results[i].Output.Content[0].Text != "GOOD reply\nsecond line" ||
		len(ex.Case.Input.Messages) != 1 {
		t.Errorf("explain c01: %s, want the whole answer and the case's input", body)
	}
}
