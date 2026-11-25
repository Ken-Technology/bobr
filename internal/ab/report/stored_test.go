// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package report_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/ab/report"
	"github.com/Ken-Technology/bobr/internal/core"
)

func TestStale(t *testing.T) {
	now := time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC)
	every := 10 * time.Second
	ended := now.Add(-time.Hour)
	for _, tc := range []struct {
		name string
		r    core.Report
		want bool
	}{
		{"older than two intervals", core.Report{State: core.ExperimentRunning, ComputedAt: now.Add(-2*every - time.Second)}, true},
		{"two intervals old", core.Report{State: core.ExperimentRunning, ComputedAt: now.Add(-2 * every)}, false},
		{"an ended phase", core.Report{State: core.ExperimentRunning, End: &ended, ComputedAt: now.Add(-time.Hour)}, false},
		{"a stopped experiment", core.Report{State: core.ExperimentStopped, ComputedAt: now.Add(-time.Hour)}, false},
	} {
		if got := report.Stale(&tc.r, every, now); got != tc.want {
			t.Errorf("%s: stale %v, want %v", tc.name, got, tc.want)
		}
	}
}

// latestStore answers LatestReport from r and err.
type latestStore struct {
	core.Store
	r   *core.Report
	err error
}

func (s latestStore) LatestReport(context.Context, string, string, int) (*core.Report, error) {
	return s.r, s.err
}

func TestCarryAlerts(t *testing.T) {
	ctx := context.Background()
	start := time.Date(2026, 11, 24, 9, 0, 0, 0, time.UTC)
	stored := &core.Report{Experiment: "draft-concise", Phase: 1, Start: start,
		Alerts: []core.ReportAlert{{Type: core.AlertSRM, At: start.Add(time.Hour)}}}
	fresh := func() *core.Report { return &core.Report{Experiment: "draft-concise", Phase: 1, Start: start} }

	r := fresh()
	if err := report.CarryAlerts(ctx, latestStore{r: stored}, r); err != nil || len(r.Alerts) != 1 || r.Alerts[0].Type != core.AlertSRM {
		t.Fatalf("the same start: %v, alerts %+v; want ab.srm", err, r.Alerts)
	}

	r = fresh()
	r.Start = start.Add(2 * time.Hour)
	if err := report.CarryAlerts(ctx, latestStore{r: stored}, r); err != nil || len(r.Alerts) != 0 {
		t.Fatalf("another start: %v, alerts %+v; want none", err, r.Alerts)
	}

	r = fresh()
	if err := report.CarryAlerts(ctx, latestStore{err: core.Errorf(core.ErrNotFound, "experiment draft-concise has no stored report")}, r); err != nil || len(r.Alerts) != 0 {
		t.Fatalf("no stored report: %v, alerts %+v; want nil and none", err, r.Alerts)
	}

	boom := errors.New("connection refused")
	if err := report.CarryAlerts(ctx, latestStore{err: boom}, fresh()); !errors.Is(err, boom) {
		t.Fatalf("a store error: %v, want it returned", err)
	}
}
