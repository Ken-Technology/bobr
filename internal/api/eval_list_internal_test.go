// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"errors"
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

// recordedStore counts the recorded runs asked for; it has none, and no calibration either.
type recordedStore struct {
	core.Store
	runs int
}

func (s *recordedStore) GetEvalRun(context.Context, string, string) (*core.EvalRun, error) {
	s.runs++
	return nil, core.Errorf(core.ErrNotFound, "no run")
}

func (s *recordedStore) LatestCalibration(context.Context, string, string, int64) (*core.Calibration, error) {
	return nil, core.Errorf(core.ErrNotFound, "no calibration")
}

// TestRunListItemsAskEachRecordedRunOnce: runs whose baseline is a recorded run's candidate ask the store for that run
// once a page, though the verdict of each of their candidates reads it.
func TestRunListItemsAskEachRecordedRunOnce(t *testing.T) {
	rec := "22222222-2222-4222-8222-222222222222"
	base := "recorded:" + rec + "/stable"
	run := core.EvalRun{ID: "11111111-1111-4111-8111-111111111111", Project: "demo", Kind: core.RunKindRun, Status: core.RunDone,
		Split: core.SplitHoldout, Specs: core.RunSpecs{Suite: &core.SuiteSpec{Operation: "support.reply"}}, Baseline: base,
		Candidates: []core.Candidate{{Kind: core.CandidateRecordedRun, Raw: base, RecordedRun: rec, RecordedCandidate: "stable"},
			{Kind: core.CandidateVariant, Raw: "variant:b", Variant: "b"}},
	}
	st := &recordedStore{}
	items, err := runListItems(context.Background(), st, []core.EvalRun{run, run, run}, core.Principal{Project: "demo", Role: core.RoleAdmin})
	if err != nil || len(items) != 3 {
		t.Fatalf("runListItems: %d items, %v", len(items), err)
	}
	if st.runs != 1 {
		t.Errorf("GetEvalRun asked %d times, want once", st.runs)
	}
	if v := items[2].Verdict; v == nil || v.Candidate != "variant:b" || v.Baseline != base {
		t.Errorf("verdict %+v, want variant:b against %s", v, base)
	}
}

// failingStore fails every calibration read, as a store that lost its database does.
type failingStore struct{ core.Store }

func (failingStore) LatestCalibration(context.Context, string, string, int64) (*core.Calibration, error) {
	return nil, errors.New("connection refused")
}

// TestRunListItemsStoreFailure: a store failure while reading a verdict fails the whole list, rather than answering
// rows with no verdict that pass for undecided ones.
func TestRunListItemsStoreFailure(t *testing.T) {
	run := core.EvalRun{ID: "11111111-1111-4111-8111-111111111111", Project: "demo", Kind: core.RunKindRun, Status: core.RunDone,
		Specs: core.RunSpecs{
			Suite:  &core.SuiteSpec{Operation: "support.reply", Scorers: []core.ScorerSpec{{Name: "helpful", Type: core.ScorerJudge, Judge: "helpful"}}},
			Judges: map[string]core.RunJudge{"helpful": {Version: 2}},
		},
		Candidates: []core.Candidate{{Kind: core.CandidateVariant, Raw: "variant:b", Variant: "b"}},
	}
	items, err := runListItems(context.Background(), failingStore{}, []core.EvalRun{run}, core.Principal{Project: "demo", Role: core.RoleAdmin})
	if err == nil || items != nil {
		t.Fatalf("runListItems on a failing store: %d items, err %v; want the store's error", len(items), err)
	}
}
