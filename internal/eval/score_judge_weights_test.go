// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval_test

import (
	"math"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// TestJudgeWeightsAndTemplate: a judge with its own template sends that template, and an item's value is the
// mean of its criteria's values weighted by each weight, a weight of 0 counting as 1: yes on a criterion of
// weight 3 and no on one of weight 0 is 0.75.
func TestJudgeWeightsAndTemplate(t *testing.T) {
	e := evaltest.Start(t)
	e.Model(t, "judge-1", 3, 6, core.Capabilities{JSONSchema: true})
	e.Rules(smokeRules(fakevendor.Rule{Model: "judge-1", Reply: fakevendor.Reply{
		Text: `{"helpful": {"reason": "answers it", "choice": "yes"}, "polite": {"reason": "curt", "choice": "no"}}`}})...)
	e.Dataset(t, "gold", "support.reply", evaltest.Cases(1)...)
	yesNo := []core.Choice{{Key: "yes", Score: 1}, {Key: "no", Score: 0}}
	e.Put(t, core.KindRubric, "helpful", core.RubricSpec{Criteria: []core.Criterion{
		{Name: "helpful", Question: "Does the reply answer what the customer asked?", Choices: yesNo, Weight: 3},
		{Name: "polite", Question: "Is the reply polite?", Choices: yesNo},
	}})
	j := helpfulJudge()
	j.Template = "MARKER-ZEBRA grades this reply.\n{{output}}\n{{criteria}}"
	e.Put(t, core.KindJudge, "helpful", j)
	e.Suite(t, "judged", "gold", helpfulScorer)

	run := e.Run(t, core.StartRun{Suite: "judged", Candidates: []string{"variant:default"}, Split: core.SplitAll})
	if run.Status != core.RunDone {
		t.Fatalf("status %s (%s), want done", run.Status, run.StopReason)
	}
	results := e.Results(t, run.ID)
	if len(results) != 1 {
		t.Fatalf("%d results, want 1", len(results))
	}
	r := results[0]
	if r.State != core.StateScored || r.Score == nil || math.Abs(*r.Score-0.75) > 1e-12 || len(r.Scores) != 2 {
		t.Fatalf("state %s score %v scores %+v; want scored 0.75 with two criteria", r.State, r.Score, r.Scores)
	}
	texts, _ := judgeRequests(t, e)
	if len(texts) != 1 || !strings.Contains(texts[0], "MARKER-ZEBRA grades this reply.") || strings.Contains(texts[0], "You grade one reply") {
		t.Fatalf("the judge requests %q; want one sent with the judge's own template", texts)
	}
}

// TestPanelTextModeMember: a panel member with no JSON schema is asked for GRADE lines and its answer counts in
// the majority: judge-1 says yes and judge-2 no on every case, so judge-3's text answer decides each one.
func TestPanelTextModeMember(t *testing.T) {
	e := evaltest.Start(t)
	e.Model(t, "judge-1", 3, 6, core.Capabilities{JSONSchema: true})
	e.Model(t, "judge-2", 3, 6, core.Capabilities{JSONSchema: true})
	e.Model(t, "judge-3", 3, 6, core.Capabilities{})
	e.Rules(smokeRules(
		says("judge-1", "", "yes"), says("judge-2", "", "no"),
		fakevendor.Rule{Model: "judge-3", Contains: "GOOD", Reply: fakevendor.Reply{Text: "REASON helpful: judge-3 says yes\nGRADE helpful: yes"}},
		fakevendor.Rule{Model: "judge-3", Reply: fakevendor.Reply{Text: "REASON helpful: judge-3 says no\nGRADE helpful: no"}},
	)...)
	e.Dataset(t, "gold", "support.reply", evaltest.Cases(3)...)
	e.Put(t, core.KindRubric, "helpful", judgeRubric)
	e.Put(t, core.KindJudge, "panel3", core.JudgeSpec{Rubric: "helpful", Kind: core.JudgeClassify, Panel: panelModels})
	e.Suite(t, "judged", "gold", core.ScorerSpec{Name: "helpful", Type: core.ScorerJudge, Judge: "panel3"})

	run := e.Run(t, core.StartRun{Suite: "judged", Candidates: []string{"variant:default"}, Split: core.SplitAll})
	if run.Status != core.RunDone {
		t.Fatalf("status %s (%s), want done", run.Status, run.StopReason)
	}
	results := byCase(e.Results(t, run.ID))
	for id, want := range map[string]float64{"c01": 1, "c02": 0, "c03": 1} {
		r := results[id]
		if r.State != core.StateScored || r.Score == nil || *r.Score != want {
			t.Errorf("%s: state %s score %v scores %+v; want %v, judge-3's choice", id, r.State, r.Score, r.Scores, want)
		}
	}
	text := requestsTo(t, e, "judge-3")
	if len(text) != 3 {
		t.Fatalf("the vendor saw %d requests for judge-3, want 3", len(text))
	}
	for _, body := range text {
		if strings.Contains(body, `"response_format"`) || !strings.Contains(body, "GRADE ") {
			t.Fatalf("a request for judge-3 is in JSON mode or asks for no GRADE lines: %s", body)
		}
	}
	if n := len(requestsTo(t, e, "judge-1", "judge-2")); n != 6 {
		t.Fatalf("the vendor saw %d requests for judge-1 and judge-2, want 6", n)
	}
}
