// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package report_test

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/ab/metrics"
	"github.com/Ken-Technology/bobr/internal/ab/phase"
	"github.com/Ken-Technology/bobr/internal/ab/report"
	"github.com/Ken-Technology/bobr/internal/core"
)

// The score metrics through Compute: the registered score:<name> family reads per-unit scores from the store,
// and a judge below gate never decides the verdict.

// scoreStore is the demo's store, whose ScoreSums answers rows and whose LatestCalibration answers status for
// every judge version (an error wrapping core.ErrNotFound when status is "").
type scoreStore struct {
	core.Store
	rows   []core.UnitScore
	status string
}

func (s scoreStore) ScoreSums(context.Context, string, core.SumsQuery, string) ([]core.UnitScore, error) {
	return s.rows, nil
}

func (s scoreStore) LatestCalibration(_ context.Context, _, judge string, version int64) (*core.Calibration, error) {
	if s.status == "" {
		return nil, core.Errorf(core.ErrNotFound, "judge %s version %d has no calibration", judge, version)
	}
	return &core.Calibration{Judge: judge, JudgeVersion: version, Status: s.status}, nil
}

// scoreDemo is the demo with an experiment whose primary metric is primary, started 50/50, with 40 units of
// calls, so both arms have units.
func scoreDemo(t *testing.T, primary string) demo {
	t.Helper()
	spec := `{"operation":"support.draft","primary":{"metric":"` + primary + `"}}`
	d := newDemo(t, spec)
	start := d.start(spec, 50, 50)
	d.calls(1, 40, 50, 50, start.CreatedAt, nil)
	return d
}

// scoreReport is the current phase's report, with st's scores and calibration status over the demo's store.
func (d demo) scoreReport(st scoreStore) *core.Report {
	d.t.Helper()
	ctx := context.Background()
	snap, err := d.srv.Store.LoadSnapshot(ctx, "demo")
	if err != nil {
		d.t.Fatal(err)
	}
	st.Store = d.srv.Parts.Store
	r, err := report.Compute(ctx, report.Env{Store: st, Phases: phase.New(d.srv.Parts.Store), Metrics: metrics.Default, Now: time.Now},
		snap, "draft-concise", 0)
	if err != nil {
		d.t.Fatalf("compute: %v", err)
	}
	return r
}

// scoreUnits is n units of arm, each with one scored call of source (and judge helpful version 2 when source is
// judge), whose score is value(i) for the i-th unit, i from 1.
func scoreUnits(arm, source string, n int, value func(i int) float64) []core.UnitScore {
	var rows []core.UnitScore
	for i := 1; i <= n; i++ {
		r := core.UnitScore{Unit: fmt.Sprintf("%s-%04d", arm, i), Variant: arm, Source: source, Sum: value(i), Count: 1}
		if source == "judge" {
			r.Judge, r.Version = "helpful", 2
		}
		rows = append(rows, r)
	}
	return rows
}

func TestScorePrimaryBelowGateNeverDecides(t *testing.T) {
	d := scoreDemo(t, "score:helpful")
	rows := append(scoreUnits("default", "judge", 200, func(int) float64 { return 1 }),
		scoreUnits("concise", "judge", 200, func(int) float64 { return 0 })...)

	r := d.scoreReport(scoreStore{rows: rows, status: core.JudgeAdvisory})
	if r.Metrics[0].Metric != "score:helpful" {
		t.Fatalf("the first metric is %s, want the primary score:helpful", r.Metrics[0].Metric)
	}
	m := r.Metrics[0]
	if m.Role != core.MetricAdvisory || !strings.Contains(m.Note, "advisory") {
		t.Errorf("score:helpful role %s, note %q; want advisory, and a note that says so", m.Role, m.Note)
	}
	if a := armOf(t, m, "default"); a.N != 200 || digits(a.Value, 6) != "1" {
		t.Errorf("default = n %d, value %s; want 200 units at 1", a.N, digits(a.Value, 6))
	}
	c := comparison(t, r, "score:helpful")
	if c.Change == nil || *c.Change != -1 || c.Low == nil || c.High == nil || *c.High >= 0 {
		t.Errorf("concise = %+v, want a change of -1 with its interval below 0", c)
	}
	if c.Verdict != core.VerdictUndecided {
		t.Errorf("concise's verdict %s, want undecided: the judge is not at gate", c.Verdict)
	}
	want := &core.ScoreDetail{Sources: []string{"judge"}, Judge: "helpful", JudgeVersion: 2, Status: core.JudgeAdvisory}
	if !reflect.DeepEqual(m.Scores, want) {
		t.Errorf("detail = %+v, want %+v", m.Scores, want)
	}
	if v := r.Verdict; v.Status != core.StatusUndecided || v.Decided || v.Winner != "" || len(v.Arms) != 0 {
		t.Errorf("verdict = %+v, want undecided: an advisory primary never decides", v)
	}

	// No calibration at all reads the same: uncalibrated, advisory.
	r = d.scoreReport(scoreStore{rows: rows})
	if m := r.Metrics[0]; m.Role != core.MetricAdvisory || m.Scores == nil || m.Scores.Status != core.JudgeUncalibrated ||
		r.Verdict.Status != core.StatusUndecided {
		t.Errorf("uncalibrated: role %s, detail %+v, verdict %+v; want advisory and undecided", m.Role, m.Scores, r.Verdict)
	}

	// The same scores from a judge at gate decide: concise is worse.
	r = d.scoreReport(scoreStore{rows: rows, status: core.JudgeGate})
	if m := r.Metrics[0]; m.Role != core.MetricDecides || r.Verdict.Status != core.StatusWorse || !r.Verdict.Decided {
		t.Errorf("at gate: role %s, verdict %+v; want decides and worse", m.Role, r.Verdict)
	}
}

func TestScoreFeedbackDecidesWorse(t *testing.T) {
	d := scoreDemo(t, "score:thumbs")
	rows := append(scoreUnits("default", "feedback", 1000, func(int) float64 { return 1 }),
		scoreUnits("concise", "feedback", 1000, func(i int) float64 { return float64(i % 2) })...)
	// A judge also scored thumbs: shown, not read, and its status never asked for.
	rows = append(rows, scoreUnits("concise", "judge", 10, func(int) float64 { return 1 })...)

	r := d.scoreReport(scoreStore{rows: rows, status: core.JudgeAdvisory})
	m := r.Metrics[0]
	if m.Metric != "score:thumbs" || m.Role != core.MetricDecides || m.Better != core.BetterHigher {
		t.Fatalf("primary = %s, role %s, better %s; want score:thumbs deciding, higher", m.Metric, m.Role, m.Better)
	}
	if a := armOf(t, m, "default"); a.N != 1000 || digits(a.Value, 6) != "1" {
		t.Errorf("default = n %d, value %s; want 1,000 units at 1", a.N, digits(a.Value, 6))
	}
	if a := armOf(t, m, "concise"); a.N != 1000 || digits(a.Value, 6) != "0.5" || a.Low == nil || a.High == nil {
		t.Errorf("concise = n %d, value %s; want 1,000 units at 0.5, with an interval", a.N, digits(a.Value, 6))
	}
	if c := comparison(t, r, "score:thumbs"); c.Verdict != core.VerdictWorse {
		t.Errorf("concise = %+v, want worse", c)
	}
	if v := r.Verdict; v.Status != core.StatusWorse || !v.Decided || v.Arms["concise"] != core.VerdictWorse {
		t.Errorf("verdict = %+v, want worse", v)
	}
	want := &core.ScoreDetail{Sources: []string{"feedback"},
		Others: []core.ScoreGroup{{Source: "judge", Judge: "helpful", JudgeVersion: 2, Calls: 10}}}
	if !reflect.DeepEqual(m.Scores, want) {
		t.Errorf("detail = %+v, want %+v", m.Scores, want)
	}
	// The stored report carries the detail.
	b, err := json.Marshal(m)
	if err != nil || !strings.Contains(string(b), `"scores":{"sources":["feedback"],"others":[{"source":"judge","judge":"helpful","judge_version":2,"calls":10}]}`) {
		t.Errorf("the metric as JSON: %s, %v", b, err)
	}
}
