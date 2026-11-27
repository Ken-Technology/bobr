// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval_test

import (
	"context"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// nonEmpty scores 1 for any output with a character that is not a space.
var nonEmpty = core.ScorerSpec{Name: "non-empty", Type: core.ScorerRegex, Pattern: `\S`}

// pairScorer is the suite's pairwise scorer on judge helpful-pair.
var pairScorer = core.ScorerSpec{Name: "pair", Type: core.ScorerPairwise, Judge: "helpful-pair"}

// pairJudge is the pairwise judge helpful-pair on model judge-pair.
func pairJudge() core.JudgeSpec {
	zero := 0.0
	return core.JudgeSpec{Rubric: "helpful", Kind: core.JudgePairwise, Model: "judge-pair", MaxTokens: 400, Temperature: &zero}
}

// pairRun is the run of the examples: candidate model:small-2 against baseline variant:default.
var pairRun = core.StartRun{Suite: "paired", Candidates: []string{"model:small-2"}, Baseline: "variant:default", Split: core.SplitAll}

// pairEnv is evaltest's env with models small-2 and judge-pair (JSON schema), the judge's rule first
// (small-2 answers GOOD two, small-1 GOOD reply), dataset gold of 4 cases, rubric helpful, judge
// helpful-pair of spec and suite paired (non-empty, then pair).
func pairEnv(t *testing.T, spec core.JudgeSpec, judgeRule fakevendor.Rule) *evaltest.Env {
	t.Helper()
	e := evaltest.Start(t)
	e.Model(t, "small-2", 1, 2, core.Capabilities{})
	e.Model(t, "judge-pair", 3, 6, core.Capabilities{JSONSchema: true})
	e.Rules(judgeRule,
		fakevendor.Rule{Model: "small-2", Reply: fakevendor.Reply{Text: "GOOD two"}},
		fakevendor.Rule{Model: "small-1", Reply: fakevendor.Reply{Text: "GOOD reply"}},
	)
	e.Dataset(t, "gold", "support.reply", evaltest.Cases(4)...)
	e.Put(t, core.KindRubric, "helpful", judgeRubric)
	e.Put(t, core.KindJudge, "helpful-pair", spec)
	e.Suite(t, "paired", "gold", nonEmpty, pairScorer)
	return e
}

// judgePairSays is a rule: judge-pair always answers text.
func judgePairSays(text string) fakevendor.Rule {
	return fakevendor.Rule{Model: "judge-pair", Reply: fakevendor.Reply{Text: text}}
}

// pairScores answers the scores named pair on each result of the candidate, by case.
func pairScores(t *testing.T, e *evaltest.Env, runID, candidate string) map[string][]core.Score {
	t.Helper()
	out := map[string][]core.Score{}
	for _, r := range e.Results(t, runID) {
		if r.Candidate != candidate {
			continue
		}
		out[r.CaseID] = nil
		for _, sc := range r.Scores {
			if sc.Name == "pair" {
				out[r.CaseID] = append(out[r.CaseID], sc)
			}
		}
	}
	return out
}

// onePairwise answers the run's only pairwise summary entry.
func onePairwise(t *testing.T, run *core.EvalRun) core.PairwiseSummary {
	t.Helper()
	if run.Summary == nil || len(run.Summary.Pairwise) != 1 {
		t.Fatalf("summary %+v, want one pairwise entry", run.Summary)
	}
	ps := run.Summary.Pairwise[0]
	if ps.Judge != "helpful-pair" || ps.Candidate != "model:small-2" || ps.Baseline != "variant:default" {
		t.Fatalf("pairwise entry %+v, want helpful-pair, model:small-2 against variant:default", ps)
	}
	return ps
}

// The acceptance case: a judge that always prefers the reply shown first flips on every pair.
func TestPairwiseFirstShownWins(t *testing.T) {
	e := pairEnv(t, pairJudge(), judgePairSays(`{"helpful": {"choice": "a"}}`))
	run := e.Run(t, pairRun)
	if run.Status != core.RunDone {
		t.Fatalf("status %s (%s), want done", run.Status, run.StopReason)
	}
	ps := onePairwise(t, run)
	if ps.Pairs != 4 || ps.Wins != 0 || ps.Losses != 0 || ps.Ties != 4 || ps.Flips != 4 || ps.FlipRate == nil || *ps.FlipRate != 1.0 || ps.GraderErrors != 0 {
		t.Fatalf("pairwise entry %+v (flip rate %v), want 4 pairs, 4 ties, 4 flips, flip rate 1", ps, ps.FlipRate)
	}

	rj := run.Specs.Judges["helpful-pair"]
	pairs := pairScores(t, e, run.ID, "model:small-2")
	if len(pairs) != 4 {
		t.Fatalf("%d candidate results, want 4", len(pairs))
	}
	for id, scores := range pairs {
		if len(scores) != 1 {
			t.Errorf("result %s: pair scores %+v, want one", id, scores)
			continue
		}
		sc := scores[0]
		if sc.State != core.StateScored || sc.Choice != "tie" || sc.Value == nil || *sc.Value != 0.5 ||
			!slices.Equal(sc.Codes, []string{core.CodePositionFlip}) || sc.Reason != "the two orders disagreed" {
			t.Errorf("result %s: pair score %+v, want a tie of 0.5 with position_flip", id, sc)
		}
		if sc.Criterion != "helpful" || sc.Source != core.ScoreSourceJudge || sc.Rubric != "helpful" || sc.RubricVersion != rj.RubricVersion ||
			sc.Judge != "helpful-pair" || sc.JudgeVersion != rj.Version || sc.JudgeModelVersion != rj.ModelVersions["judge-pair"] || sc.JudgeModelVersion == 0 {
			t.Errorf("result %s: pair score %+v", id, sc)
		}
	}
	for id, scores := range pairScores(t, e, run.ID, "variant:default") {
		if len(scores) != 0 {
			t.Errorf("baseline result %s has pair scores %+v", id, scores)
		}
	}
	for _, r := range e.Results(t, run.ID) {
		if r.State != core.StateScored || r.Score == nil || *r.Score != 1 || r.DecidedBy != "non-empty" {
			t.Errorf("result %s %s: state %s score %v decided by %q; want 1 by non-empty", r.CaseID, r.Candidate, r.State, r.Score, r.DecidedBy)
		}
	}

	bodies := requestsTo(t, e, "judge-pair")
	if len(bodies) != 8 {
		t.Fatalf("the vendor saw %d judge-pair requests, want 8", len(bodies))
	}
	candFirst := 0
	for _, body := range bodies {
		two, reply := strings.Index(body, "GOOD two"), strings.Index(body, "GOOD reply")
		if two < 0 || reply < 0 {
			t.Fatalf("a judge request does not hold both replies")
		}
		if two < reply {
			candFirst++
		}
	}
	if candFirst != 4 {
		t.Fatalf("%d judge requests show the candidate first, want 4 of 8", candFirst)
	}
}

func TestPairwiseTies(t *testing.T) {
	e := pairEnv(t, pairJudge(), judgePairSays(`{"helpful": {"reason": "both answer it", "choice": "tie"}}`))
	run := e.Run(t, pairRun)
	if run.Status != core.RunDone {
		t.Fatalf("status %s (%s), want done", run.Status, run.StopReason)
	}
	ps := onePairwise(t, run)
	if ps.Pairs != 4 || ps.Ties != 4 || ps.Flips != 0 || ps.FlipRate == nil || *ps.FlipRate != 0 || ps.GraderErrors != 0 {
		t.Fatalf("pairwise entry %+v (flip rate %v), want 4 ties, no flips, flip rate 0", ps, ps.FlipRate)
	}
	for id, scores := range pairScores(t, e, run.ID, "model:small-2") {
		if len(scores) != 1 || scores[0].Choice != "tie" || len(scores[0].Codes) != 0 || scores[0].Reason != "both answer it" {
			t.Errorf("result %s: pair scores %+v, want a tie with the first order's reason", id, scores)
		}
	}
}

func TestPairwiseGraderError(t *testing.T) {
	e := pairEnv(t, pairJudge(), judgePairSays("not json"))
	run := e.Run(t, pairRun)
	if run.Status != core.RunDone {
		t.Fatalf("status %s (%s), want done", run.Status, run.StopReason)
	}
	ps := onePairwise(t, run)
	if ps.Pairs != 0 || ps.GraderErrors != 4 || ps.FlipRate != nil || ps.Wins+ps.Losses+ps.Ties+ps.Flips != 0 {
		t.Fatalf("pairwise entry %+v (flip rate %v), want no pairs, 4 grader errors and no flip rate", ps, ps.FlipRate)
	}
	for id, scores := range pairScores(t, e, run.ID, "model:small-2") {
		if len(scores) != 1 || scores[0].State != core.StateGraderError || scores[0].Value != nil || scores[0].Choice != "" {
			t.Errorf("result %s: pair scores %+v, want one grader error", id, scores)
		}
	}
	for _, r := range e.Results(t, run.ID) {
		if r.State != core.StateScored || r.Score == nil || *r.Score != 1 {
			t.Errorf("result %s %s: state %s score %v; want 1, the pair decides nothing", r.CaseID, r.Candidate, r.State, r.Score)
		}
	}
}

func TestPairwiseRefusals(t *testing.T) {
	e := pairEnv(t, pairJudge(), judgePairSays(`{"helpful": {"choice": "a"}}`))
	classify := pairJudge()
	classify.Kind = core.JudgeClassify
	panel := pairJudge()
	panel.Model, panel.Panel = "", []string{"judge-pair", "small-2"}
	for name, spec := range map[string]core.JudgeSpec{"classify-judge": classify, "panel-pair": panel} {
		e.Put(t, core.KindJudge, name, spec)
		e.Suite(t, "s-"+name, "gold", nonEmpty, core.ScorerSpec{Name: "pair", Type: core.ScorerPairwise, Judge: name})
		run := e.Run(t, core.StartRun{Suite: "s-" + name, Candidates: []string{"model:small-2"}, Baseline: "variant:default", Split: core.SplitAll})
		if run.Status != core.RunFailed || !strings.Contains(run.StopReason, "scorer pair") || !strings.Contains(run.StopReason, "judge "+name) {
			t.Errorf("judge %s: status %s (%s), want failed naming the scorer and the judge", name, run.Status, run.StopReason)
		}
	}
	if bodies := requestsTo(t, e, "judge-pair"); len(bodies) != 0 {
		t.Fatalf("the vendor saw %d judge requests, want none", len(bodies))
	}
}

func TestPairwiseSensitiveKeepsNoReason(t *testing.T) {
	spec := pairJudge()
	spec.Reasoning = true
	e := pairEnv(t, spec, judgePairSays(`{"helpful": {"reason": "both answer it", "choice": "tie"}}`))
	e.Put(t, core.KindOperation, "support.reply", map[string]any{"group": "support", "type": "chat", "sensitive": true,
		"settings": map[string]any{"model": "small-1"}})
	run := e.Run(t, pairRun)
	if run.Status != core.RunDone {
		t.Fatalf("status %s (%s), want done", run.Status, run.StopReason)
	}
	if ps := onePairwise(t, run); ps.Pairs != 4 || ps.Ties != 4 {
		t.Fatalf("pairwise entry %+v, want 4 tied pairs", ps)
	}
	if bodies := requestsTo(t, e, "judge-pair"); len(bodies) != 8 || !strings.Contains(bodies[0], "Give a short reason") {
		t.Fatalf("the vendor saw %d judge requests, want 8 asking for a reason", len(bodies))
	}
	for id, scores := range pairScores(t, e, run.ID, "model:small-2") {
		if len(scores) != 1 || scores[0].Choice != "tie" || scores[0].Reason != "" {
			t.Errorf("result %s: pair scores %+v, want a tie with no reason", id, scores)
		}
	}
}

// After a resume, the pairwise summary counts the pairs scored before the pause too: their scores are in
// the store, not in the resumed execution's memory.
func TestPairwiseSummaryAfterResume(t *testing.T) {
	ctx := context.Background()
	// The run pauses at the first item of c03 or c04 to finish, a candidate's: by then the pairs of c01 and
	// c02 are scored, and no other pair is complete.
	var paused atomic.Bool
	eval.SwapStopRules(t, func(_ *eval.Exec, o *eval.Outcome) *eval.Stop {
		if id := o.Item.Case.ID; (id == "c03" || id == "c04") && paused.CompareAndSwap(false, true) {
			return &eval.Stop{Status: core.RunPaused, Reason: core.StopPrecision}
		}
		return nil
	})
	tie := judgePairSays(`{"helpful": {"choice": "tie"}}`)
	quick := []fakevendor.Rule{tie,
		{Model: "small-2", Reply: fakevendor.Reply{Text: "GOOD two"}},
		{Model: "small-1", Reply: fakevendor.Reply{Text: "GOOD reply"}},
	}
	late := func(model, q, text string, d time.Duration) fakevendor.Rule {
		return fakevendor.Rule{Model: model, Contains: q, Reply: fakevendor.Reply{Text: text, Delay: d}}
	}
	e := pairEnv(t, pairJudge(), tie)
	e.Rules(append([]fakevendor.Rule{
		late("small-2", "[q03]", "GOOD two", 2*time.Second), late("small-2", "[q04]", "GOOD two", 2*time.Second),
		late("small-1", "[q03]", "GOOD reply", time.Minute), late("small-1", "[q04]", "GOOD reply", time.Minute),
	}, quick...)...)
	run := e.Run(t, pairRun)
	if run.Status != core.RunPaused {
		t.Fatalf("status %s (%s), want paused", run.Status, run.StopReason)
	}
	pairs := pairScores(t, e, run.ID, "model:small-2")
	if len(pairs["c01"]) != 1 || len(pairs["c02"]) != 1 || len(pairs["c03"])+len(pairs["c04"]) != 0 {
		t.Fatalf("pair scores at the pause %+v, want one on c01 and c02 only", pairs)
	}

	e.Rules(quick...) // the resumed items answer at once
	svc := e.Srv.Parts.Evals.(*eval.Service)
	if err := svc.Resume(ctx, e.Srv.Project, run.ID); err != nil {
		t.Fatal(err)
	}
	run = e.Wait(t, run.ID)
	if run.Status != core.RunDone {
		t.Fatalf("after the resume: status %s (%s), want done", run.Status, run.StopReason)
	}
	if ps := onePairwise(t, run); ps.Pairs != 4 || ps.Ties != 4 || ps.GraderErrors != 0 {
		t.Fatalf("pairwise entry %+v, want the 4 pairs, 2 from before the pause, all ties", ps)
	}
}
