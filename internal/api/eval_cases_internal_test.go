// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestCaseAnswerLists: a check scored below item_pass is in failed and one that could not grade is in grader_errors,
// whatever the other checks scored; while the code score counts, a judge's checks are in neither list.
func TestCaseAnswerLists(t *testing.T) {
	v := func(x float64) *float64 { return &x }
	res := &core.EvalResult{ID: "res-1", Status: core.ResultOK, Scores: []core.Score{
		{Source: core.ScoreSourceCode, Name: "good", State: core.StateScored, Value: v(1)},
		{Source: core.ScoreSourceCode, Name: "schema", State: core.StateGraderError},
		{Source: core.ScoreSourceJudge, Name: "helpful", Criterion: "helpful", Judge: "helpful", State: core.StateScored, Value: v(0)},
		{Source: core.ScoreSourceJudge, Name: "tone", Criterion: "tone", Judge: "tone", State: core.StateGraderError},
	}}
	side := core.RunCaseSide{Candidate: "variant:default", Score: v(1), Status: core.ResultOK}
	now := time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC)

	all := caseAnswer(side, res, 0.8, core.MeasureScore, now)
	if !slices.Equal(all.Failed, []string{"helpful/helpful"}) || !slices.Equal(all.GraderErrors, []string{"schema", "tone/tone"}) {
		t.Errorf("on the full score: failed %q, grader errors %q", all.Failed, all.GraderErrors)
	}
	code := caseAnswer(side, res, 0.8, core.MeasureCodeScore, now)
	if len(code.Failed) != 0 || !slices.Equal(code.GraderErrors, []string{"schema"}) {
		t.Errorf("on the code checks: failed %q, grader errors %q, want only the code check that could not grade", code.Failed, code.GraderErrors)
	}
}
