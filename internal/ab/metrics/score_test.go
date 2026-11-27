// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package metrics_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/ab"
	"github.com/Ken-Technology/bobr/internal/ab/metrics"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// scStore answers ScoreSums with rows and LatestCalibration with status (an error wrapping core.ErrNotFound
// when status is ""), and records what it was asked. Any other method panics: the score metric reads only these.
type scStore struct {
	core.Store
	rows   []core.UnitScore
	err    error
	status map[string]string // by judge and version, such as "helpful v2"
	names  []string          // the score names ScoreSums was asked
	asked  []string          // the judge versions LatestCalibration was asked, such as "helpful v2"
}

func (s *scStore) ScoreSums(_ context.Context, project string, _ core.SumsQuery, name string) ([]core.UnitScore, error) {
	if project != "demo" {
		return nil, fmt.Errorf("project %s", project)
	}
	s.names = append(s.names, name)
	return s.rows, s.err
}

func (s *scStore) LatestCalibration(_ context.Context, project, judge string, version int64) (*core.Calibration, error) {
	key := fmt.Sprintf("%s v%d", judge, version)
	s.asked = append(s.asked, key)
	st, ok := s.status[key]
	if !ok || project != "demo" {
		return nil, core.Errorf(core.ErrNotFound, "judge %s has no calibration", key)
	}
	return &core.Calibration{Judge: judge, JudgeVersion: version, Status: st}, nil
}

// scT is when the scores of the metric tests were made.
var scT = time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)

// scRows is the per-unit scores of two units a side for one group: in default u1 (sum 2 over 2 calls) and u2
// (1 over 1); in concise u3 (1 over 2) and u4 (0 over 1). newest is minutes after scT.
func scRows(source, judge string, version int64, newest int) []core.UnitScore {
	at := scT.Add(time.Duration(newest) * time.Minute)
	row := func(unit, variant string, sum float64, count int64) core.UnitScore {
		return core.UnitScore{Unit: unit, Variant: variant, Source: source, Judge: judge, Version: version, Sum: sum,
			Count: count, Newest: at}
	}
	return []core.UnitScore{row("u1", "default", 2, 2), row("u2", "default", 1, 1), row("u3", "concise", 1, 2),
		row("u4", "concise", 0, 1)}
}

// scValues is what UnitValues answers from scRows: one value per unit, its sum over its calls.
var scValues = []ab.UnitValue{
	{Unit: "u1", Variant: "default", X: 2, Y: 2, Matured: true},
	{Unit: "u2", Variant: "default", X: 1, Y: 1, Matured: true},
	{Unit: "u3", Variant: "concise", X: 1, Y: 2, Matured: true},
	{Unit: "u4", Variant: "concise", X: 0, Y: 1, Matured: true},
}

// scRun looks name up in the registry and answers its unit values on st.
func scRun(t *testing.T, name string, st *scStore) ab.UnitResult {
	t.Helper()
	m := ocUnitMetric(t, name)
	res, err := m.UnitValues(context.Background(), st, "demo", core.SumsQuery{Experiment: "e1", Unit: core.UnitUnit})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return res
}

// wantValues checks res's values, in any order, against want.
func wantValues(t *testing.T, res ab.UnitResult, want []ab.UnitValue) {
	t.Helper()
	got := slices.Clone(res.Values)
	slices.SortFunc(got, func(a, b ab.UnitValue) int { return strings.Compare(a.Unit, b.Unit) })
	if !reflect.DeepEqual(got, want) {
		t.Errorf("values = %+v, want %+v", got, want)
	}
}

func TestScoreFeedbackDecides(t *testing.T) {
	st := &scStore{rows: scRows("feedback", "", 0, 0)}
	res := scRun(t, "score:thumbs", st)
	wantValues(t, res, scValues)
	if res.Advisory {
		t.Error("feedback scores are advisory, want deciding")
	}
	if !slices.Equal(st.names, []string{"thumbs"}) || len(st.asked) != 0 {
		t.Errorf("asked ScoreSums %v and LatestCalibration %v, want thumbs and no calibration", st.names, st.asked)
	}
	want := &core.ScoreDetail{Sources: []string{"feedback"}}
	if !reflect.DeepEqual(res.Scores, want) {
		t.Errorf("detail = %+v, want %+v", res.Scores, want)
	}
}

func TestScoreJudgeAtGateDecides(t *testing.T) {
	st := &scStore{rows: scRows("judge", "helpful", 2, 0), status: map[string]string{"helpful v2": core.JudgeGate}}
	res := scRun(t, "score:helpful", st)
	wantValues(t, res, scValues)
	if res.Advisory {
		t.Error("a judge at gate is advisory, want deciding")
	}
	want := &core.ScoreDetail{Sources: []string{"judge"}, Judge: "helpful", JudgeVersion: 2, Status: core.JudgeGate}
	if !reflect.DeepEqual(res.Scores, want) {
		t.Errorf("detail = %+v, want %+v", res.Scores, want)
	}
}

func TestScoreJudgeBelowGateIsAdvisory(t *testing.T) {
	for _, c := range []struct {
		status map[string]string
		want   string
	}{
		{map[string]string{"helpful v2": core.JudgeAdvisory}, core.JudgeAdvisory},
		{nil, core.JudgeUncalibrated}, // LatestCalibration answers not found
		{map[string]string{"helpful v2": core.JudgeUncalibrated}, core.JudgeUncalibrated},
	} {
		st := &scStore{rows: scRows("judge", "helpful", 2, 0), status: c.status}
		res := scRun(t, "score:helpful", st)
		wantValues(t, res, scValues) // shown with its values all the same
		if !res.Advisory {
			t.Errorf("status %s: deciding, want advisory", c.want)
		}
		want := &core.ScoreDetail{Sources: []string{"judge"}, Judge: "helpful", JudgeVersion: 2, Status: c.want}
		if !reflect.DeepEqual(res.Scores, want) {
			t.Errorf("status %s: detail = %+v, want %+v", c.want, res.Scores, want)
		}
		if want := "judge helpful version 2 is " + c.want + ", below gate: advisory"; res.Note != want {
			t.Errorf("status %s: note %q, want %q", c.want, res.Note, want)
		}
	}
}

// Another error from LatestCalibration is the report's error: the metric never guesses a status.
func TestScoreCalibrationError(t *testing.T) {
	st := &scStore{rows: scRows("judge", "helpful", 2, 0)}
	m := ocUnitMetric(t, "score:helpful")
	bad := &calibrationErrStore{scStore: st, err: errors.New("connection reset")}
	if _, err := m.UnitValues(context.Background(), bad, "demo", core.SumsQuery{}); err == nil {
		t.Error("a calibration read error was swallowed")
	}
}

type calibrationErrStore struct {
	*scStore
	err error
}

func (s *calibrationErrStore) LatestCalibration(context.Context, string, string, int64) (*core.Calibration, error) {
	return nil, s.err
}

func TestScoreNewestJudgeVersionOnly(t *testing.T) {
	// Version 1 scored u1 to u4 with every score 0, version 2 as scRows; u5 has version 1 scores only.
	var rows []core.UnitScore
	for _, r := range scRows("judge", "helpful", 1, 30) {
		r.Sum = 0
		rows = append(rows, r)
	}
	rows = append(rows, core.UnitScore{Unit: "u5", Variant: "concise", Source: "judge", Judge: "helpful", Version: 1, Sum: 1,
		Count: 3, Newest: scT})
	rows = append(rows, scRows("judge", "helpful", 2, 10)...)
	st := &scStore{rows: rows, status: map[string]string{"helpful v1": core.JudgeGate, "helpful v2": core.JudgeGate}}

	res := scRun(t, "score:helpful", st)
	wantValues(t, res, scValues)
	if !slices.Equal(st.asked, []string{"helpful v2"}) {
		t.Errorf("LatestCalibration asked %v, want helpful v2 only", st.asked)
	}
	want := &core.ScoreDetail{Sources: []string{"judge"}, Judge: "helpful", JudgeVersion: 2, Status: core.JudgeGate,
		Others: []core.ScoreGroup{{Source: "judge", Judge: "helpful", JudgeVersion: 1, Calls: 9}}}
	if !reflect.DeepEqual(res.Scores, want) {
		t.Errorf("detail = %+v, want %+v", res.Scores, want)
	}
}

// Two judges score the same name: the one whose newest score in the phase is later is read, at its highest
// version; the other judge's versions are shown.
func TestScoreTwoJudgesNewestWins(t *testing.T) {
	rows := append(scRows("judge", "brief", 7, 5), scRows("judge", "helpful", 2, 20)...)
	rows = append(rows, scRows("judge", "helpful", 1, 50)...) // helpful's newest score is the latest of all
	st := &scStore{rows: rows, status: map[string]string{"helpful v2": core.JudgeGate}}

	res := scRun(t, "score:helpful", st)
	wantValues(t, res, scValues)
	if !slices.Equal(st.asked, []string{"helpful v2"}) {
		t.Errorf("LatestCalibration asked %v, want helpful v2 only", st.asked)
	}
	want := &core.ScoreDetail{Sources: []string{"judge"}, Judge: "helpful", JudgeVersion: 2, Status: core.JudgeGate,
		Others: []core.ScoreGroup{
			{Source: "judge", Judge: "brief", JudgeVersion: 7, Calls: 6},
			{Source: "judge", Judge: "helpful", JudgeVersion: 1, Calls: 6},
		}}
	if !reflect.DeepEqual(res.Scores, want) {
		t.Errorf("detail = %+v, want %+v", res.Scores, want)
	}
}

func TestScorePeopleBeforeJudge(t *testing.T) {
	// human scores on u1 to u4, feedback on u1 too, and judge helpful v2, at advisory, everywhere.
	rows := append(scRows("human", "", 0, 0), scRows("judge", "helpful", 2, 60)...)
	rows = append(rows, core.UnitScore{Unit: "u1", Variant: "default", Source: "feedback", Sum: 0, Count: 1, Newest: scT})
	st := &scStore{rows: rows, status: map[string]string{"helpful v2": core.JudgeAdvisory}}

	res := scRun(t, "score:helpful", st)
	want := slices.Clone(scValues)
	want[0].Y = 3 // u1: human 2 over 2 calls, and feedback 0 over 1
	wantValues(t, res, want)
	if res.Advisory {
		t.Error("people's scores are advisory, want deciding even with the judge at advisory")
	}
	if len(st.asked) != 0 {
		t.Errorf("LatestCalibration asked %v, want nothing: people's scores decide", st.asked)
	}
	detail := &core.ScoreDetail{Sources: []string{"feedback", "human"},
		Others: []core.ScoreGroup{{Source: "judge", Judge: "helpful", JudgeVersion: 2, Calls: 6}}}
	if !reflect.DeepEqual(res.Scores, detail) {
		t.Errorf("detail = %+v, want %+v", res.Scores, detail)
	}
}

// A unit's calls scored by both a person and the app come as one group, "feedback,human": they are people's
// scores, read with the other people's groups, and the detail names both sources.
func TestScoreBothPeopleSources(t *testing.T) {
	rows := append(scRows("feedback,human", "", 0, 0), scRows("judge", "helpful", 2, 60)...)
	st := &scStore{rows: rows, status: map[string]string{"helpful v2": core.JudgeGate}}

	res := scRun(t, "score:helpful", st)
	wantValues(t, res, scValues)
	if res.Advisory || len(st.asked) != 0 {
		t.Errorf("advisory %v, calibrations asked %v; want people's scores to decide", res.Advisory, st.asked)
	}
	detail := &core.ScoreDetail{Sources: []string{"feedback", "human"},
		Others: []core.ScoreGroup{{Source: "judge", Judge: "helpful", JudgeVersion: 2, Calls: 6}}}
	if !reflect.DeepEqual(res.Scores, detail) {
		t.Errorf("detail = %+v, want %+v", res.Scores, detail)
	}
}

// With no scores, or a store that has not built score sums, the metric answers no values.
func TestScoreNoScores(t *testing.T) {
	for _, st := range []*scStore{{}, {err: store.ErrNotBuilt}} {
		res := scRun(t, "score:thumbs", st)
		if len(res.Values) != 0 || res.Advisory || res.Scores == nil || res.Scores.Sources == nil || len(res.Scores.Sources) != 0 {
			t.Errorf("store err %v: %+v, want no values and a detail with no sources", st.err, res)
		}
	}
	st := &scStore{err: errors.New("connection reset")}
	if _, err := ocUnitMetric(t, "score:thumbs").UnitValues(context.Background(), st, "demo", core.SumsQuery{}); err == nil {
		t.Error("a score sums error was swallowed")
	}
}

func TestScoreRegistered(t *testing.T) {
	for _, name := range []string{"score:thumbs", "score:helpful", "score:tone.v2"} {
		m := ocUnitMetric(t, name)
		if m.Name() != name || m.Better() != core.BetterHigher || m.Descriptive() {
			t.Errorf("%s = name %s, better %s, descriptive %v; want its own name, higher, deciding", name, m.Name(), m.Better(), m.Descriptive())
		}
		if !core.ValidMetricName(name) {
			t.Errorf("the experiment spec refuses %s", name)
		}
	}
	for _, name := range []string{"score:", "score:Thumbs", "score:a b", "score", "scores:thumbs"} {
		if m, ok := metrics.Default.Lookup(name); ok {
			t.Errorf("%q found as %s, want not found", name, m.Name())
		}
	}
	// It asks the store for the name after the prefix.
	st := &scStore{}
	scRun(t, "score:tone.v2", st)
	if !slices.Equal(st.names, []string{"tone.v2"}) {
		t.Errorf("ScoreSums asked %v, want tone.v2", st.names)
	}
}
