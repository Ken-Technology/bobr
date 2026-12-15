// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// countingStore counts the calibrations asked for; it has none.
type countingStore struct {
	core.Store
	cals int
}

func (c *countingStore) LatestCalibration(context.Context, string, string, int64) (*core.Calibration, error) {
	c.cals++
	return nil, core.Errorf(core.ErrNotFound, "no calibration")
}

// TestRunListItemsAskEachCalibrationOnce: a page of runs on one suite asks the store once per judge version.
func TestRunListItemsAskEachCalibrationOnce(t *testing.T) {
	run := core.EvalRun{ID: "11111111-1111-4111-8111-111111111111", Project: "demo", Kind: core.RunKindRun, Status: core.RunDone,
		Split: core.SplitHoldout,
		Specs: core.RunSpecs{
			Suite:  &core.SuiteSpec{Operation: "support.reply", Scorers: []core.ScorerSpec{{Name: "helpful", Type: core.ScorerJudge, Judge: "helpful"}}},
			Judges: map[string]core.RunJudge{"helpful": {Version: 2}},
		},
		Candidates: []core.Candidate{{Kind: core.CandidateStable, Raw: "stable"}, {Kind: core.CandidateVariant, Raw: "variant:b", Variant: "b"}},
	}
	st := &countingStore{}
	items, err := runListItems(context.Background(), st, []core.EvalRun{run, run, run}, core.Principal{Project: "demo", Role: core.RoleAdmin})
	if err != nil || len(items) != 3 {
		t.Fatalf("runListItems: %d items, %v", len(items), err)
	}
	if st.cals != 1 {
		t.Errorf("LatestCalibration asked %d times, want once", st.cals)
	}
	if it := items[0]; it.Operation != "support.reply" || it.Verdict == nil || it.Verdict.Candidate != "variant:b" {
		t.Errorf("row %+v", it)
	}
}
