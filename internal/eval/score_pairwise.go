// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
	evaljudge "github.com/Ken-Technology/bobr/internal/eval/judge"
)

// The pairwise scorer: a pairwise judge compares a candidate's output with the baseline's on each
// criterion of its rubric, asked twice with the order swapped. When the two answers disagree once
// un-swapped, the criterion is a tie and a position flip. Pair scores go on the candidate's result and
// never decide an item or a gate; after the run, the summary counts each candidate's wins, losses,
// ties and flips against the baseline.

func init() {
	RegisterPairScorer(core.ScorerPairwise, newPairwiseScorer)
	RegisterEndHook(pairwiseSummaryHook)
}

// The choices of a pair score, from the candidate's side.
const (
	pairWin  = "win"
	pairLoss = "loss"
	pairTie  = "tie"
)

// pairwiseScorer is a pairwise scorer as built for one run. It is read by several pairs at once and never changed.
type pairwiseScorer struct {
	spec     core.ScorerSpec
	rj       core.RunJudge // the judge as the run copied it
	prj      core.RunJudge // rj with the rubric the judge answers: judge.PairRubric of its own
	model    string
	jsonMode bool   // the judge's model follows a JSON schema
	tmpl     string // the judge's template, or the built-in pairwise one
}

// newPairwiseScorer builds the pairwise scorer of a suite entry. A judge this version does not run as
// a pairwise judge fails the run, naming the scorer and the judge.
func newPairwiseScorer(x *Exec, spec core.ScorerSpec) (PairScorer, error) {
	rj, ok := x.Run.Specs.Judges[spec.Judge]
	switch {
	case !ok:
		return nil, fmt.Errorf("scorer %s: judge %s is not in the run's specs", spec.Name, spec.Judge)
	case rj.Spec.Kind != core.JudgePairwise:
		return nil, fmt.Errorf("scorer %s: judge %s is %s; a pairwise scorer runs pairwise judges", spec.Name, spec.Judge, rj.Spec.Kind)
	case len(rj.Spec.Panel) > 0:
		return nil, fmt.Errorf("scorer %s: judge %s has a panel; a pairwise judge runs one model", spec.Name, spec.Judge)
	case rj.Spec.Runner != "":
		return nil, fmt.Errorf("scorer %s: judge %s runs on a subscription runner, which only bobr eval run can start", spec.Name, spec.Judge)
	case len(rj.Rubric.Criteria) == 0:
		return nil, fmt.Errorf("scorer %s: the rubric %s of judge %s has no criteria", spec.Name, rj.Spec.Rubric, spec.Judge)
	}
	snap, err := x.Svc.registry.Snapshot(x.Run.Project)
	if err != nil {
		return nil, fmt.Errorf("scorer %s: %w", spec.Name, err)
	}
	m, ok := judgeModelSpec(snap, rj.Spec.Model)
	if !ok {
		return nil, fmt.Errorf("scorer %s: model %s does not exist", spec.Name, rj.Spec.Model)
	}
	prj := rj
	prj.Rubric = evaljudge.PairRubric(rj.Rubric)
	tmpl := cmp.Or(rj.Spec.Template, evaljudge.PairwiseTemplate)
	return &pairwiseScorer{spec: spec, rj: rj, prj: prj, model: rj.Spec.Model,
		jsonMode: m.Capabilities.JSONSchema || m.Capabilities.Tools, tmpl: tmpl}, nil
}

// ScorePair asks the judge twice, the candidate's output as reply A then as reply B, and answers one
// score per criterion for the candidate's result. A pair cut short by the run's end is not a judge
// failure: it answers the context's error and no scores.
func (s *pairwiseScorer) ScorePair(ctx context.Context, x *Exec, a, b *Item, outA, outB *core.Response) (PairScored, error) {
	cand, base := outputText(outA), outputText(outB)
	first, firstFailure, cost1, budget1 := s.ask(ctx, x, a, cand, base)
	if err := ctx.Err(); err != nil {
		return PairScored{}, err
	}
	second, secondFailure, cost2, budget2 := s.ask(ctx, x, a, base, cand)
	if err := ctx.Err(); err != nil {
		return PairScored{}, err
	}
	budget := keepBudget(budget1, budget2)
	noReason := a.NoStore || b.NoStore || s.sensitive(x)

	var scores []core.Score
	for _, pc := range combinePair(s.prj.Rubric, first, second) {
		sc := core.Score{
			Name: s.spec.Name, Criterion: pc.Name, Source: core.ScoreSourceJudge,
			Rubric: s.rj.Spec.Rubric, RubricVersion: s.rj.RubricVersion,
			Judge: s.spec.Judge, JudgeVersion: s.rj.Version, JudgeModelVersion: s.rj.ModelVersions[s.model],
			State: pc.State,
		}
		switch {
		case pc.State != core.StateScored:
			sc.Reason = cmp.Or(firstFailure, secondFailure, "no answer in the menu")
		case pc.Flip:
			v := pc.Value
			sc.Choice, sc.Value, sc.Codes, sc.Reason = pc.Choice, &v, []string{core.CodePositionFlip}, "the two orders disagreed"
		default:
			v := pc.Value
			sc.Choice, sc.Value, sc.Reason = pc.Choice, &v, first.Reasons[pc.Name]
		}
		if noReason {
			sc.Reason = ""
		}
		scores = append(scores, sc)
	}
	return PairScored{Scores: scores, CostUSD: cost1 + cost2, Budget: budget}, nil
}

// ask asks the judge once, with replyA as reply A and replyB as reply B, and reads its answer to the
// derived rubric. failure is why every criterion is missing ("" when the answer was read).
func (s *pairwiseScorer) ask(ctx context.Context, x *Exec, it *Item, replyA, replyB string) (v evaljudge.Verdict, failure string, cost float64, budget *core.BudgetMark) {
	prompt := evaljudge.Fill(s.tmpl, map[string]string{
		"input":        evaljudge.InputText(it.Case.Input),
		"output_a":     replyA,
		"output_b":     replyB,
		"expected":     evaljudge.ExpectedText(it.Case.Expected),
		"criteria":     evaljudge.CriteriaText(s.prj.Rubric),
		"instructions": s.rj.Rubric.Instructions,
		"nonce":        evaljudge.NewNonce(),
	}) + "\n\n" + evaljudge.AnswerText(s.prj.Rubric, s.rj.Spec.Reasoning, s.jsonMode)
	text, cost, budget, errKind := callJudge(ctx, x, s.spec.Judge, s.prj, s.model, prompt, s.jsonMode)
	v, failure = readVerdict(s.prj.Rubric, text, errKind, s.jsonMode)
	return v, failure, cost, budget
}

// sensitive reports whether the suite's operation is sensitive now; true when the registry cannot be read.
func (s *pairwiseScorer) sensitive(x *Exec) bool {
	suite := x.Run.Specs.Suite
	if suite == nil {
		return false
	}
	snap, err := x.Svc.registry.Snapshot(x.Run.Project)
	if err != nil {
		return true
	}
	return snap.Operations[suite.Operation].Sensitive
}

// pairCriterion is one criterion of a pair, from the candidate's side.
type pairCriterion struct {
	Name   string
	Choice string  // win, loss or tie; "" for a grader error
	Value  float64 // 1, 0 or 0.5
	Flip   bool    // the two orders disagreed
	State  string  // core.StateScored or StateGraderError
}

// combinePair combines the two orders' answers on the derived rubric pr: first with the candidate as
// reply A, second as the judge answered it with the candidate as reply B, still swapped. Per criterion
// in rubric order: both answered in the menu and agree once second is un-swapped, that answer; both
// answered and disagree, a tie and a flip; else a grader error.
func combinePair(pr core.RubricSpec, first, second evaljudge.Verdict) []pairCriterion {
	unswap := map[string]string{evaljudge.PairA: evaljudge.PairB, evaljudge.PairB: evaljudge.PairA, evaljudge.PairTie: evaljudge.PairTie}
	side := map[string]string{evaljudge.PairA: pairWin, evaljudge.PairB: pairLoss, evaljudge.PairTie: pairTie}
	out := make([]pairCriterion, 0, len(pr.Criteria))
	for _, c := range pr.Criteria {
		pc := pairCriterion{Name: c.Name, State: core.StateGraderError}
		k1, ok1 := verdictChoice(first, c.Name)
		k2, ok2 := verdictChoice(second, c.Name)
		k2 = unswap[k2]
		if ok1 && ok2 && side[k1] != "" && k2 != "" {
			key := k1
			if k1 != k2 {
				key, pc.Flip = evaljudge.PairTie, true
			}
			pc.State, pc.Choice, pc.Value = core.StateScored, side[key], choiceScore(c, key)
		}
		out = append(out, pc)
	}
	return out
}

// verdictChoice answers the verdict's choice on the criterion, when it gave one in the menu.
func verdictChoice(v evaljudge.Verdict, criterion string) (string, bool) {
	key, ok := v.Choices[criterion]
	if !ok || slices.Contains(v.Missing, criterion) {
		return "", false
	}
	return key, true
}

// pairTieWithin is how close to 0.5 a pair's weighted mean counts as a tie.
const pairTieWithin = 1e-9

// pairwiseSummaryHook puts in the run's summary one entry per pairwise scorer of the suite (in suite
// order) and candidate other than the baseline (in run order), counted from the pair scores on the
// finished results. A result kept from before a resume holds no scores in memory: its pair scores are
// read from the store, once. A pair is counted when every criterion is scored: a win when the weighted
// mean of its values is above 0.5, a loss below, else a tie, and a flip when any criterion flipped. A
// pair with any grader error counts only as a grader error.
func pairwiseSummaryHook(ctx context.Context, x *Exec) error {
	run := x.Run
	suite := run.Specs.Suite
	if run.Baseline == "" || suite == nil || !slices.ContainsFunc(suite.Scorers, func(sc core.ScorerSpec) bool { return sc.Type == core.ScorerPairwise }) {
		return nil
	}
	finished := x.Finished()
	var stored map[string][]core.Score // the judge scores in the store, by result id; read when first needed
	scoresOf := func(r core.EvalResult) ([]core.Score, error) {
		if len(r.Scores) > 0 || (r.Status != core.ResultOK && r.Status != core.ResultReused) {
			return r.Scores, nil
		}
		if stored == nil {
			scores, err := x.Svc.store.ListScores(ctx, x.Svc.keys, run.Project, core.ScoreFilter{RunID: run.ID, Source: core.ScoreSourceJudge})
			if err != nil {
				return nil, err
			}
			stored = map[string][]core.Score{}
			for _, sc := range scores {
				stored[sc.ResultID] = append(stored[sc.ResultID], sc)
			}
		}
		return stored[r.ID], nil
	}
	var entries []core.PairwiseSummary
	for _, spec := range suite.Scorers {
		if spec.Type != core.ScorerPairwise {
			continue
		}
		rubric := run.Specs.Judges[spec.Judge].Rubric
		for _, c := range run.Candidates {
			if c.Raw == run.Baseline {
				continue
			}
			ps := core.PairwiseSummary{Judge: spec.Judge, Candidate: c.Raw, Baseline: run.Baseline}
			for _, o := range finished {
				if o.Result.Candidate != c.Raw {
					continue
				}
				scores, err := scoresOf(o.Result)
				if err != nil {
					return err
				}
				var mine []core.Score
				for _, sc := range scores {
					if sc.Name == spec.Name {
						mine = append(mine, sc)
					}
				}
				if len(mine) == 0 {
					continue // not a pair: the baseline's side had no output, or the pair never ran
				}
				if slices.ContainsFunc(mine, func(sc core.Score) bool { return sc.State == core.StateGraderError }) {
					ps.GraderErrors++
					continue
				}
				state, mean := criteriaState(rubric, mine)
				if state != core.StateScored {
					continue
				}
				ps.Pairs++
				switch {
				case mean > 0.5+pairTieWithin:
					ps.Wins++
				case mean < 0.5-pairTieWithin:
					ps.Losses++
				default:
					ps.Ties++
				}
				if slices.ContainsFunc(mine, func(sc core.Score) bool { return slices.Contains(sc.Codes, core.CodePositionFlip) }) {
					ps.Flips++
				}
			}
			if ps.Pairs > 0 {
				rate := float64(ps.Flips) / float64(ps.Pairs)
				ps.FlipRate = &rate
			}
			entries = append(entries, ps)
		}
	}
	if run.Summary == nil {
		run.Summary = &core.RunSummary{}
	}
	run.Summary.Pairwise = entries
	return nil
}
