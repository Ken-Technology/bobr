// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"context"
	"fmt"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Scoring one item. This plain weighted mean is replaced by the cascade (evals task 07).

// builtScorer is one suite entry with its item scorer, built once per run.
type builtScorer struct {
	Spec   core.ScorerSpec
	Scorer Scorer
}

// itemScore is what scoring one item decided.
type itemScore struct {
	State     string   // core.StateScored, StateUnscored or StateGraderError
	Score     *float64 // nil unless State is scored
	CodeScore *float64 // the score of the code scorers alone; nil when there are none
	DecidedBy string
	Scores    []core.Score // every score a scorer gave, in suite order
	CostUSD   float64
	Budgets   []core.BudgetMark
}

// isCodeScorer reports whether a scorer type is a code scorer: every type but judge and pairwise.
func isCodeScorer(typ string) bool { return typ != core.ScorerJudge && typ != core.ScorerPairwise }

// scoreItem runs the item scorers on one output and decides the item. Every scorer runs, in suite
// order. The first grader_error or unscored answer settles the item in that state with no score;
// else the score is the weighted mean of the answers (a weight of 0 counts as 1) and decided_by the
// last scorer. An item with no item scorer is unscored. Beside it, the code score is the same mean
// over the code scorers alone: nil when there are none or one answered other than scored.
func scoreItem(ctx context.Context, x *Exec, it *Item, out *core.Response, scorers []builtScorer) (itemScore, error) {
	res := itemScore{State: core.StateUnscored}
	if len(scorers) == 0 {
		return res, nil
	}
	var sum, weights, codeSum, codeWeights float64
	settled, codeOK, hasCode := "", true, false
	for _, b := range scorers {
		ans, err := b.Scorer.Score(ctx, x, it, out)
		if err != nil {
			return itemScore{}, fmt.Errorf("result %s: scorer %s: %w", it.ResultID, b.Spec.Name, err)
		}
		switch ans.State {
		case core.StateScored, core.StateUnscored, core.StateGraderError:
		default:
			return itemScore{}, fmt.Errorf("result %s: scorer %s answered the state %q", it.ResultID, b.Spec.Name, ans.State)
		}
		res.Scores = append(res.Scores, ans.Scores...)
		res.CostUSD += ans.CostUSD
		if ans.Budget != nil {
			res.Budgets = append(res.Budgets, *ans.Budget)
		}
		w := b.Spec.Weight
		if w == 0 {
			w = 1
		}
		if isCodeScorer(b.Spec.Type) {
			hasCode = true
			if ans.State == core.StateScored {
				codeSum += w * ans.Value
				codeWeights += w
			} else {
				codeOK = false
			}
		}
		if settled != "" {
			continue
		}
		res.DecidedBy = b.Spec.Name
		if ans.State != core.StateScored {
			settled = ans.State
			continue
		}
		sum += w * ans.Value
		weights += w
	}
	if hasCode && codeOK && codeWeights > 0 {
		v := codeSum / codeWeights
		res.CodeScore = &v
	}
	if settled != "" {
		res.State = settled
		return res, nil
	}
	res.State = core.StateScored
	if weights > 0 {
		v := sum / weights
		res.Score = &v
	} else {
		v := 0.0
		res.Score = &v
	}
	return res, nil
}
