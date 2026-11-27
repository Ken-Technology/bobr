// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval_test

import (
	"context"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestEnqueuePositionFlipFirst: an output whose judge score has the code position_flip comes in first, with that
// reason.
func TestEnqueuePositionFlipFirst(t *testing.T) {
	ctx := context.Background()
	le := newLabelEnv(t, 6, 0)
	var c03 core.EvalResult
	for _, r := range le.Results(t, le.run.ID) {
		if r.CaseID == "c03" {
			c03 = r
		}
	}
	half := 0.5
	flip := core.Score{Project: le.Srv.Project, ResultID: c03.ID, RunID: le.run.ID, Name: "helpful", Criterion: "helpful",
		Source: core.ScoreSourceJudge, Rubric: "helpful", RubricVersion: 1, Judge: "helpful", JudgeVersion: 1,
		State: core.StateScored, Choice: "yes", Value: &half, Codes: []string{core.CodePositionFlip}}
	if err := le.Srv.Store.PutScores(ctx, le.Keys(), []core.Score{flip}); err != nil {
		t.Fatal(err)
	}
	if res := le.enqueueRun(t, le.run.ID); res.Added != 6 {
		t.Fatalf("enqueue: %+v", res)
	}
	task := le.next(t, "")
	if task == nil || task.CaseID != "c03" || task.Reason != "position_flip" {
		t.Fatalf("next: %+v, want c03 for position_flip", task)
	}
}
