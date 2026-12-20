// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"strconv"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evalgate"
)

// listMemo is the store a runs list reads its verdicts through: it asks for each judge version's latest calibration,
// each calibration a finished run ran under, and each run once per request, so a page of runs on one suite asks once
// per judge. Every other method is st's.
type listMemo struct {
	core.Store
	cals map[string]memoCal
	fors map[string]memoCal
	runs map[string]memoRun
}

type memoCal struct {
	c   *core.Calibration
	err error
}

type memoRun struct {
	r   *core.EvalRun
	err error
}

func newListMemo(st core.Store) *listMemo {
	return &listMemo{Store: st, cals: map[string]memoCal{}, fors: map[string]memoCal{}, runs: map[string]memoRun{}}
}

func (m *listMemo) LatestCalibration(ctx context.Context, project, judge string, version int64) (*core.Calibration, error) {
	key := project + "\x00" + judge + "\x00" + strconv.FormatInt(version, 10)
	if a, ok := m.cals[key]; ok {
		return a.c, a.err
	}
	c, err := m.Store.LatestCalibration(ctx, project, judge, version)
	m.cals[key] = memoCal{c, err}
	return c, err
}

func (m *listMemo) CalibrationFor(ctx context.Context, project, judge string, version, rubricVersion, modelVersion int64) (*core.Calibration, error) {
	key := project + "\x00" + judge + "\x00" + strconv.FormatInt(version, 10) + "\x00" + strconv.FormatInt(rubricVersion, 10) +
		"\x00" + strconv.FormatInt(modelVersion, 10)
	if a, ok := m.fors[key]; ok {
		return a.c, a.err
	}
	c, err := m.Store.CalibrationFor(ctx, project, judge, version, rubricVersion, modelVersion)
	m.fors[key] = memoCal{c, err}
	return c, err
}

func (m *listMemo) GetEvalRun(ctx context.Context, project, id string) (*core.EvalRun, error) {
	key := project + "\x00" + id
	if a, ok := m.runs[key]; ok {
		return a.r, a.err
	}
	r, err := m.Store.GetEvalRun(ctx, project, id)
	m.runs[key] = memoRun{r, err}
	return r, err
}

// runListItems answers the rows of a runs list: each run redacted for p, with the operation its suite tests and its
// headline verdict. err is only a store failure.
func runListItems(ctx context.Context, st core.Store, runs []core.EvalRun, p core.Principal) ([]core.RunListItem, error) {
	memo := newListMemo(st)
	items := make([]core.RunListItem, 0, len(runs))
	for i := range runs {
		run := &runs[i]
		vs, err := evalgate.Verdicts(ctx, memo, run)
		if err != nil {
			return nil, err
		}
		item := core.RunListItem{Verdict: evalgate.Headline(vs)}
		if run.Specs.Suite != nil {
			item.Operation = run.Specs.Suite.Operation
		}
		item.EvalRun = *redactRun(run, p)
		items = append(items, item)
	}
	return items, nil
}
