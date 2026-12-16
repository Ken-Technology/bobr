// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evalgate"
)

// heldStore answers a judge version's newest calibration on rubric version 4, which the runs did not copy, and the
// one they ran under, on rubric version 3, from CalibrationFor; it counts both.
type heldStore struct {
	core.Store
	latest, fors int
}

func (s *heldStore) LatestCalibration(_ context.Context, project, judge string, version int64) (*core.Calibration, error) {
	s.latest++
	return &core.Calibration{Project: project, Judge: judge, JudgeVersion: version, RubricVersion: 4, Status: core.JudgeAdvisory,
		Reason: "its rubric changed"}, nil
}

func (s *heldStore) CalibrationFor(_ context.Context, project, judge string, version, rubricVersion, modelVersion int64) (*core.Calibration, error) {
	s.fors++
	return &core.Calibration{Project: project, Judge: judge, JudgeVersion: version, RubricVersion: rubricVersion,
		JudgeModelVersion: modelVersion, Status: core.JudgeGate}, nil
}

// TestRunListItemsAskEachHeldCalibrationOnce: a page of finished runs whose judge version has a newer calibration on
// another rubric version asks the store once for the calibration they ran under, and the list reads their judge at
// gate from it.
func TestRunListItemsAskEachHeldCalibrationOnce(t *testing.T) {
	at := time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC)
	run := core.EvalRun{ID: "11111111-1111-4111-8111-111111111111", Project: "demo", Kind: core.RunKindRun, Status: core.RunDone,
		Split: core.SplitHoldout, FinishedAt: &at,
		Specs: core.RunSpecs{
			Suite:  &core.SuiteSpec{Operation: "support.reply", Scorers: []core.ScorerSpec{{Name: "helpful", Type: core.ScorerJudge, Judge: "helpful"}}},
			Judges: map[string]core.RunJudge{"helpful": {Version: 2, RubricVersion: 3}},
		},
		Candidates: []core.Candidate{{Kind: core.CandidateStable, Raw: "stable"}, {Kind: core.CandidateVariant, Raw: "variant:b", Variant: "b"}},
	}
	st := &heldStore{}
	items, err := runListItems(context.Background(), st, []core.EvalRun{run, run, run}, core.Principal{Project: "demo", Role: core.RoleAdmin})
	if err != nil || len(items) != 3 {
		t.Fatalf("runListItems: %d items, %v", len(items), err)
	}
	if st.latest != 1 || st.fors != 1 {
		t.Errorf("LatestCalibration asked %d times and CalibrationFor %d times, want once each", st.latest, st.fors)
	}
	memo := newListMemo(st)
	if status, _, err := evalgate.JudgeStatus(context.Background(), memo, &run, "helpful"); err != nil || status != core.JudgeGate {
		t.Errorf("the finished run's judge through the list's store: %s %v, want gate", status, err)
	}
}
