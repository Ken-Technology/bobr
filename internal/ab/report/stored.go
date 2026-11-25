// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package report

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Two helpers for stored reports: the report job and the report route share them.

// Stale reports whether r, read from the store, is out of date: the report of a running experiment's
// current phase, computed more than two report intervals before now.
func Stale(r *core.Report, every time.Duration, now time.Time) bool {
	return r.End == nil && r.State == core.ExperimentRunning && now.Sub(r.ComputedAt) > 2*every
}

// CarryAlerts starts r with the alerts of the newest stored report of r's phase, so a fresh computation
// keeps the record of what was sent. A stored report with another Start (an earlier experiment of the
// same name) does not count. No stored report is not an error.
func CarryAlerts(ctx context.Context, st core.Store, r *core.Report) error {
	stored, err := st.LatestReport(ctx, r.Project, r.Experiment, r.Phase)
	switch {
	case errors.Is(err, core.ErrNotFound):
		return nil
	case err != nil:
		return err
	case !stored.Start.Equal(r.Start):
		return nil
	}
	var carried []core.ReportAlert
	for _, a := range append(slices.Clone(stored.Alerts), r.Alerts...) {
		if !slices.ContainsFunc(carried, func(c core.ReportAlert) bool { return c.Type == a.Type }) {
			carried = append(carried, a)
		}
	}
	r.Alerts = carried
	return nil
}
