// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	evaljudge "github.com/Ken-Technology/bobr/internal/eval/judge"
)

func TestCombinePair(t *testing.T) {
	pr := evaljudge.PairRubric(core.RubricSpec{Criteria: []core.Criterion{{Name: "helpful", Question: "Does it help?",
		Choices: []core.Choice{{Key: "yes", Score: 1}, {Key: "no", Score: 0}}}}})
	said := func(key string) evaljudge.Verdict {
		if key == "" {
			return evaljudge.Verdict{Missing: []string{"helpful"}}
		}
		return evaljudge.Verdict{Choices: map[string]string{"helpful": key}}
	}
	for _, tc := range []struct {
		first, second string
		want          pairCriterion
	}{
		{"a", "b", pairCriterion{Name: "helpful", Choice: "win", Value: 1, State: core.StateScored}},
		{"b", "a", pairCriterion{Name: "helpful", Choice: "loss", Value: 0, State: core.StateScored}},
		{"a", "a", pairCriterion{Name: "helpful", Choice: "tie", Value: 0.5, Flip: true, State: core.StateScored}},
		{"tie", "tie", pairCriterion{Name: "helpful", Choice: "tie", Value: 0.5, State: core.StateScored}},
		{"a", "", pairCriterion{Name: "helpful", State: core.StateGraderError}},
		{"", "b", pairCriterion{Name: "helpful", State: core.StateGraderError}},
	} {
		got := combinePair(pr, said(tc.first), said(tc.second))
		if len(got) != 1 || got[0] != tc.want {
			t.Errorf("first %q, second %q: %+v, want %+v", tc.first, tc.second, got, tc.want)
		}
	}
}
