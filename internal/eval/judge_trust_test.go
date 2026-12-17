// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
)

// TestCarriedCalibrationKeepsTheListOfItsRun: after a price write is carried forward, the disagreements list stays
// that of the calibration run, with the time that run measured the judge, not the time of the copy.
func TestCarriedCalibrationKeepsTheListOfItsRun(t *testing.T) {
	de := newDriftEnv(t)
	putJudgeModel(t, de.Env, "judge-1", func(s *core.ModelSpec) { s.Price = core.Price{Input: 3, Output: 7} })
	de.demote(t)
	if cals := de.calibrations(t); len(cals) != 2 || cals[0].RunID != de.first.RunID || !cals[0].CreatedAt.After(de.first.CreatedAt) {
		t.Fatalf("calibrations %+v, want a later copy carried with run %s", cals, de.first.RunID)
	}
	code, out := de.do(t, "GET", "/admin/v1/eval/judges/helpful/disagreements", "")
	var d api.JudgeDisagreements
	if code != http.StatusOK || json.Unmarshal(out, &d) != nil || d.Run != de.first.RunID || d.Version != de.first.JudgeVersion ||
		d.CalibratedAt == nil || !d.CalibratedAt.Equal(de.first.CreatedAt) {
		t.Fatalf("disagreements after the carry: %d %s, want run %s measured at %s", code, out, de.first.RunID, de.first.CreatedAt)
	}
}

// TestPanelStatusNamesOnlyTheModelThatAnswersDifferently: a panel whose judge-2 got new limits reads gate before any
// demote round. When judge-1 is then sent something new, the panel reads uncalibrated at once, and the round names
// judge-1 alone: judge-2 moved too, but it answers as it did.
func TestPanelStatusNamesOnlyTheModelThatAnswersDifferently(t *testing.T) {
	de := newDriftEnv(t, "judge-1", "judge-2")
	putJudgeModel(t, de.Env, "judge-2", func(s *core.ModelSpec) { s.Route[0].Vendors[0].Limits = core.Limits{Concurrency: 2} })
	if ans := de.answer(t); ans.Status != core.JudgeGate || ans.Reason != "" {
		t.Fatalf("after new limits on judge-2, before a round: %s %q, want gate", ans.Status, ans.Reason)
	}
	putJudgeModel(t, de.Env, "judge-1", thinkHigh)
	if ans := de.answer(t); ans.Status != core.JudgeUncalibrated || ans.Reason != "" {
		t.Fatalf("after judge-1 is sent a new level, before a round: %s %q, want uncalibrated", ans.Status, ans.Reason)
	}
	de.demote(t)
	de.wantDemotion(t, thinkHighReason)
}

// TestRubricChoicesWithNewLimitsNameTheRubric: new limits on the model and new choices on the rubric at once demote
// for the rubric alone, onto the model's new version.
func TestRubricChoicesWithNewLimitsNameTheRubric(t *testing.T) {
	de := newDriftEnv(t)
	putJudgeModel(t, de.Env, "judge-1", func(s *core.ModelSpec) { s.Route[0].Vendors[0].Limits = core.Limits{Concurrency: 2} })
	r := calRubric(10)
	r.Criteria[0].Choices = append(r.Criteria[0].Choices, core.Choice{Key: "partly", Score: 0.5})
	de.Put(t, core.KindRubric, "helpful", r)
	de.demote(t)
	if cal := de.wantDemotion(t, "rubric helpful choices changed"); cal.JudgeModelVersion != de.first.JudgeModelVersion+1 {
		t.Fatalf("demotion on model version %d, want %d", cal.JudgeModelVersion, de.first.JudgeModelVersion+1)
	}
}

// TestUndoOfADemotingChangeKeepsTheDemotion: the undo of a change that ended a judge's trust does not bring it back
// (calibrate again, as before): the judge does not read gate, and later rounds write nothing.
func TestUndoOfADemotingChangeKeepsTheDemotion(t *testing.T) {
	de := newDriftEnv(t)
	putJudgeModel(t, de.Env, "judge-1", func(s *core.ModelSpec) { s.Route[0].Vendors[0].VendorModel = "judge-1-v2" })
	de.demote(t)
	de.wantDemotion(t, "model judge-1 changed: the vendor model at fake-a is now judge-1-v2")
	putJudgeModel(t, de.Env, "judge-1", func(*core.ModelSpec) {})
	if ans := de.answer(t); ans.Status == core.JudgeGate {
		t.Fatalf("after the undo: %s %q, want it not trusted", ans.Status, ans.Reason)
	}
	de.demoteNothing(t)
	if ans := de.answer(t); ans.Status == core.JudgeGate {
		t.Fatalf("after the undo and a round: %s %q, want it not trusted", ans.Status, ans.Reason)
	}
}
