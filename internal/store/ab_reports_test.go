// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// reportStore is a test store with projects demo and other.
func reportStore(t *testing.T) *store.PG {
	t.Helper()
	st := testdb.Store(t)
	for _, p := range []string{"demo", "other"} {
		if _, err := st.CreateProject(context.Background(), p, adminKey(p), "hash-"+p, false); err != nil {
			t.Fatal(err)
		}
	}
	return st
}

// reportStart is the start of the experiment the report tests store reports of.
var reportStart = time.Date(2026, 11, 24, 9, 30, 0, 0, time.UTC)

func f64(v float64) *float64 { return &v }

// storedReport is a report of draft-concise at phase, computed at at, with cost_per_call's control value cost.
func storedReport(phase int, at time.Time, cost float64) *core.Report {
	return &core.Report{Project: "demo", Experiment: "draft-concise", Operation: "support.draft", Phase: phase, Phases: phase,
		Start: reportStart, ComputedAt: at, State: core.ExperimentRunning, Control: "default",
		SplitCheck: core.SplitCheck{Status: core.SplitOK},
		Metrics: []core.MetricResult{{Metric: "cost_per_call", Better: core.BetterLower, Role: core.MetricDecides,
			Arms:        []core.ArmValue{{Variant: "default", Value: f64(cost), N: 10}, {Variant: "concise", Value: f64(cost / 10), N: 9}},
			Comparisons: []core.Comparison{{Variant: "concise", Change: f64(-cost * 0.9), Verdict: core.VerdictBetter}}}},
		Verdict: core.Verdict{Status: core.StatusBetter, Winner: "concise"}}
}

func saveReport(t *testing.T, st *store.PG, project string, r *core.Report) {
	t.Helper()
	if err := st.SaveReport(context.Background(), project, r); err != nil {
		t.Fatalf("save phase %d at %s: %v", r.Phase, r.ComputedAt, err)
	}
}

func latest(t *testing.T, st *store.PG, project, experiment string, phase int) *core.Report {
	t.Helper()
	r, err := st.LatestReport(context.Background(), project, experiment, phase)
	if err != nil {
		t.Fatalf("latest report of %s/%s phase %d: %v", project, experiment, phase, err)
	}
	return r
}

func countReports(t *testing.T, st *store.PG, project string, phase int) int {
	t.Helper()
	var n int
	if err := st.Pool().QueryRow(context.Background(), `SELECT count(*) FROM ab_reports WHERE project = $1 AND phase = $2`,
		project, phase).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func alertTypes(r *core.Report) []string {
	var out []string
	for _, a := range r.Alerts {
		out = append(out, a.Type)
	}
	return out
}

func TestSaveReportPerHour(t *testing.T) {
	ctx := context.Background()
	st := reportStore(t)
	hour := time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC)

	if _, err := st.LatestReport(ctx, "demo", "draft-concise", 0); !errors.Is(err, core.ErrNotFound) || errors.Is(err, store.ErrNotBuilt) {
		t.Fatalf("no report: %v, want not found", err)
	}
	if _, err := st.LatestReport(ctx, "demo", "", 0); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("no report in the project: %v, want not found", err)
	}

	// Two saves in one hour leave one row: the later one.
	saveReport(t, st, "demo", storedReport(1, hour.Add(5*time.Minute), 0.004))
	second := storedReport(1, hour.Add(20*time.Minute), 0.005)
	second.Stale = true
	saveReport(t, st, "demo", second)
	if n := countReports(t, st, "demo", 1); n != 1 {
		t.Fatalf("%d rows after two saves in one hour, want 1", n)
	}
	got := latest(t, st, "demo", "draft-concise", 1)
	if !got.ComputedAt.Equal(second.ComputedAt) || *got.Metrics[0].Arms[0].Value != 0.005 || got.Stale {
		t.Fatalf("stored = %+v, want the later one with stale false", got)
	}

	// An hour later adds a second row; each read answers the newest.
	third := storedReport(1, hour.Add(70*time.Minute), 0.006)
	saveReport(t, st, "demo", third)
	if n := countReports(t, st, "demo", 1); n != 2 {
		t.Fatalf("%d rows after a save an hour later, want 2", n)
	}
	for _, q := range []struct {
		experiment string
		phase      int
	}{{"draft-concise", 0}, {"draft-concise", 1}, {"", 0}} {
		if r := latest(t, st, "demo", q.experiment, q.phase); !r.ComputedAt.Equal(third.ComputedAt) {
			t.Errorf("latest(demo, %q, %d) computed at %s, want %s", q.experiment, q.phase, r.ComputedAt, third.ComputedAt)
		}
	}

	// Another project's rows never answer.
	other := storedReport(1, hour.Add(90*time.Minute), 0.009)
	other.Project = "other"
	saveReport(t, st, "other", other)
	if r := latest(t, st, "demo", "", 0); !r.ComputedAt.Equal(third.ComputedAt) {
		t.Errorf("latest(demo) computed at %s, want demo's newest %s", r.ComputedAt, third.ComputedAt)
	}
	if r := latest(t, st, "other", "draft-concise", 1); !r.ComputedAt.Equal(other.ComputedAt) {
		t.Errorf("latest(other) computed at %s, want %s", r.ComputedAt, other.ComputedAt)
	}

	// None answers not found; a phase without an experiment is invalid.
	for _, q := range []struct {
		experiment string
		phase      int
	}{{"draft-concise", 2}, {"nope", 0}} {
		if _, err := st.LatestReport(ctx, "demo", q.experiment, q.phase); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("latest(demo, %q, %d): %v, want not found", q.experiment, q.phase, err)
		}
	}
	if _, err := st.LatestReport(ctx, "demo", "", 2); !errors.Is(err, core.ErrInvalid) {
		t.Errorf(`latest(demo, "", 2): %v, want invalid`, err)
	}

	// SaveReport refuses a report it cannot place.
	for name, r := range map[string]*core.Report{
		"nil":           nil,
		"no experiment": {Phase: 1, ComputedAt: hour},
		"phase 0":       {Experiment: "draft-concise", ComputedAt: hour},
		"no time":       {Experiment: "draft-concise", Phase: 1},
	} {
		if err := st.SaveReport(ctx, "demo", r); !errors.Is(err, core.ErrInvalid) {
			t.Errorf("save %s: %v, want invalid", name, err)
		}
	}
}

func TestSaveReportKeepsAlerts(t *testing.T) {
	st := reportStore(t)
	hour := time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC)
	srm := core.ReportAlert{Type: core.AlertSRM, At: hour.Add(time.Minute), Channels: []core.AlertDelivery{{Channel: "ops", Sent: true}}}

	first := storedReport(1, hour.Add(10*time.Minute), 0.004)
	first.Alerts = []core.ReportAlert{srm}
	saveReport(t, st, "demo", first)

	// A new report of the phase without alerts stores the stored alert, and the caller sees it.
	next := storedReport(1, hour.Add(70*time.Minute), 0.005)
	saveReport(t, st, "demo", next)
	if got := alertTypes(next); len(got) != 1 || got[0] != core.AlertSRM {
		t.Fatalf("the saved value's alerts = %v, want [ab.srm]", got)
	}
	if got := latest(t, st, "demo", "draft-concise", 1); len(got.Alerts) != 1 || got.Alerts[0].Type != core.AlertSRM ||
		!got.Alerts[0].At.Equal(srm.At) || len(got.Alerts[0].Channels) != 1 {
		t.Fatalf("stored alerts = %+v, want ab.srm as sent", got.Alerts)
	}

	// A report of the same hour computed before the stored one, holding a new alert: the stored numbers stay,
	// and the alert is added.
	early := storedReport(1, hour.Add(65*time.Minute), 0.001)
	early.Alerts = []core.ReportAlert{{Type: core.AlertDecided, At: hour.Add(66 * time.Minute)},
		{Type: core.AlertSRM, At: hour.Add(66 * time.Minute)}}
	saveReport(t, st, "demo", early)
	got := latest(t, st, "demo", "draft-concise", 1)
	if !got.ComputedAt.Equal(next.ComputedAt) || *got.Metrics[0].Arms[0].Value != 0.005 {
		t.Fatalf("stored = computed at %s, cost %v; want the later report's numbers", got.ComputedAt, *got.Metrics[0].Arms[0].Value)
	}
	if types := alertTypes(got); len(types) != 2 || types[0] != core.AlertSRM || types[1] != core.AlertDecided || !got.Alerts[0].At.Equal(srm.At) {
		t.Fatalf("stored alerts = %+v, want the first ab.srm then ab.decided", got.Alerts)
	}
	if n := countReports(t, st, "demo", 1); n != 2 {
		t.Fatalf("%d rows, want 2", n)
	}

	// A stored report of an earlier experiment of the same name (another start) adds no alert.
	restarted := storedReport(1, hour.Add(130*time.Minute), 0.003)
	restarted.Start = reportStart.Add(2 * time.Hour)
	saveReport(t, st, "demo", restarted)
	if len(restarted.Alerts) != 0 {
		t.Fatalf("the restarted experiment's alerts = %v, want none", alertTypes(restarted))
	}
	if got := latest(t, st, "demo", "draft-concise", 1); len(got.Alerts) != 0 || !got.Start.Equal(restarted.Start) {
		t.Fatalf("stored = start %s, alerts %v; want the new start and no alert", got.Start, alertTypes(got))
	}
}

func TestReportHistory(t *testing.T) {
	ctx := context.Background()
	st := reportStore(t)
	hour := time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC)

	saveReport(t, st, "demo", storedReport(1, hour.Add(-50*time.Minute), 0.009))
	for i, cost := range []float64{0.004, 0.005, 0.006} {
		r := storedReport(2, hour.Add(time.Duration(i)*time.Hour+15*time.Minute), cost)
		if i == 1 {
			r.Metrics[0].Metric = "latency_ms" // this hour has no cost_per_call
		}
		saveReport(t, st, "demo", r)
	}

	points, err := st.ReportHistory(ctx, "demo", "draft-concise", 2, "cost_per_call")
	if err != nil {
		t.Fatal(err)
	}
	if len(points) != 2 {
		t.Fatalf("%d points, want 2: %+v", len(points), points)
	}
	for i, want := range []struct {
		hour time.Time
		cost float64
	}{{hour, 0.004}, {hour.Add(2 * time.Hour), 0.006}} {
		p := points[i]
		if !p.Hour.Equal(want.hour) || !p.ComputedAt.Equal(want.hour.Add(15*time.Minute)) || p.Phase != 2 || p.Metric != "cost_per_call" ||
			len(p.Arms) != 2 || *p.Arms[0].Value != want.cost || len(p.Comparisons) != 1 || p.Comparisons[0].Variant != "concise" {
			t.Errorf("point %d = %+v, want hour %s with cost %v", i, p, want.hour, want.cost)
		}
	}

	points, err = st.ReportHistory(ctx, "demo", "draft-concise", 2, "nope")
	if err != nil || points == nil || len(points) != 0 {
		t.Fatalf("an unknown metric: %v, %v; want [] and no error", points, err)
	}
	for _, q := range []struct {
		experiment string
		phase      int
	}{{"", 2}, {"draft-concise", 0}} {
		if _, err := st.ReportHistory(ctx, "demo", q.experiment, q.phase, "cost_per_call"); !errors.Is(err, core.ErrInvalid) {
			t.Errorf("history(%q, %d): %v, want invalid", q.experiment, q.phase, err)
		}
	}
}
