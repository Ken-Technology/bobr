// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"context"
	"fmt"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Scoring one item: the cascade. Cheap checks settle an item before a judge is asked.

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

// scoreItem runs the cascade on one output. An entry whose type has no item scorer (pairwise) is not
// there, and an item with no item scorer is unscored. In suite order, until the item is settled:
//
//   - a scorer that answers grader_error or unscored settles the item in that state, with no score;
//   - a required scorer that does not pass ends the item at 0; one that passes adds nothing;
//   - a sufficient scorer that passes ends the item at 1; one that does not pass adds nothing;
//   - every other scorer adds its value to a weighted mean (a weight of 0 or less counts as 1).
//
// A scorer passes when it answers scored with a value of at least the suite's item_pass. At the end
// the score is the weighted mean, decided by the last scorer that added to it; with nothing added it
// is 1, or 0 when a sufficient scorer ran (and none passed), decided by the last scorer that ran.
//
// The code score is the same cascade over the code scorers alone: nil when there are none or it
// settles other than scored. The code scorers run first; the full cascade reuses their answers, so
// no scorer runs twice and a judge runs only when the full cascade reaches it. Every score a scorer
// gave is recorded, in suite order.
func scoreItem(ctx context.Context, x *Exec, it *Item, out *core.Response, scorers []builtScorer) (itemScore, error) {
	var entries []builtScorer
	for _, b := range scorers {
		if _, ok := scorerFor(b.Spec.Type); ok && b.Scorer != nil {
			entries = append(entries, b)
		}
	}
	res := itemScore{State: core.StateUnscored}
	if len(entries) == 0 {
		return res, nil
	}
	pass := 0.5
	if x != nil && x.Run != nil && x.Run.Specs.Suite != nil {
		pass = x.Run.Specs.Suite.ItemPassOrDefault()
	}

	answers := make([]*Scored, len(entries))
	ask := func(i int) (Scored, error) {
		if a := answers[i]; a != nil {
			return *a, nil
		}
		b := entries[i]
		ans, err := b.Scorer.Score(ctx, x, it, out)
		if err != nil {
			return Scored{}, fmt.Errorf("result %s: scorer %s: %w", it.ResultID, b.Spec.Name, err)
		}
		switch ans.State {
		case core.StateScored, core.StateUnscored, core.StateGraderError:
		default:
			return Scored{}, fmt.Errorf("result %s: scorer %s answered the state %q", it.ResultID, b.Spec.Name, ans.State)
		}
		answers[i] = &ans
		return ans, nil
	}

	var code, all []int
	for i, b := range entries {
		all = append(all, i)
		if isCodeScorer(b.Spec.Type) {
			code = append(code, i)
		}
	}
	if len(code) > 0 {
		c, err := runCascade(entries, code, pass, ask)
		if err != nil {
			return itemScore{}, err
		}
		if c.State == core.StateScored {
			res.CodeScore = c.Score
		}
	}
	full, err := runCascade(entries, all, pass, ask)
	if err != nil {
		return itemScore{}, err
	}
	res.State, res.Score, res.DecidedBy = full.State, full.Score, full.DecidedBy
	for _, a := range answers {
		if a == nil {
			continue
		}
		res.Scores = append(res.Scores, a.Scores...)
		res.CostUSD += a.CostUSD
		if a.Budget != nil {
			res.Budgets = append(res.Budgets, *a.Budget)
		}
	}
	return res, nil
}

// runCascade runs the cascade over the entries at idx, in order, asking each scorer through ask. It
// answers State, Score and DecidedBy.
func runCascade(entries []builtScorer, idx []int, pass float64, ask func(int) (Scored, error)) (itemScore, error) {
	var sum, weights float64
	added, lastRan, sufficientRan := "", "", false
	for _, i := range idx {
		spec := entries[i].Spec
		ans, err := ask(i)
		if err != nil {
			return itemScore{}, err
		}
		lastRan = spec.Name
		if ans.State != core.StateScored {
			return itemScore{State: ans.State, DecidedBy: spec.Name}, nil
		}
		passed := ans.Value >= pass
		switch {
		case spec.Required && !passed:
			return settled(0, spec.Name), nil
		case spec.Sufficient && passed:
			return settled(1, spec.Name), nil
		case spec.Required || spec.Sufficient:
			sufficientRan = sufficientRan || spec.Sufficient
			continue
		}
		w := spec.Weight
		if w <= 0 {
			w = 1
		}
		sum += w * ans.Value
		weights += w
		added = spec.Name
	}
	if added != "" {
		return settled(sum/weights, added), nil
	}
	if sufficientRan {
		return settled(0, lastRan), nil
	}
	return settled(1, lastRan), nil
}

// settled answers a scored item of score v decided by name.
func settled(v float64, name string) itemScore {
	return itemScore{State: core.StateScored, Score: &v, DecidedBy: name}
}
