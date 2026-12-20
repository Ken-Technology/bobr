// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The A/B store's stored reports and their hourly history. One row per project, experiment, phase and hour holds
// the newest report computed in that hour.

// SaveReport upserts r for its hour, the hour of r.ComputedAt in UTC. It first merges the alerts already stored
// for r's phase into r.Alerts, so an alert is recorded once even when two writers race. When the hour's stored
// report was computed after r, that one stays, with the merged alerts. Stale and Result are never stored.
func (s *PG) SaveReport(ctx context.Context, project string, r *core.Report) error {
	switch {
	case r == nil:
		return core.Errorf(core.ErrInvalid, "the report is missing")
	case r.Experiment == "":
		return core.Errorf(core.ErrInvalid, "the report has no experiment")
	case r.Phase < 1:
		return core.Errorf(core.ErrInvalid, "the report's phase must be at least 1, got %d", r.Phase)
	case r.ComputedAt.IsZero():
		return core.Errorf(core.ErrInvalid, "the report has no computed_at")
	}
	hour := r.ComputedAt.UTC().Truncate(time.Hour)

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// Two writers of one experiment's reports (the job and a fresh read) take turns.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('bobr.ab_report'), hashtext($1 || '/' || $2))`,
		project, r.Experiment); err != nil {
		return err
	}

	// The hour's stored report and the phase's newest one: the same row when the newest is of this hour.
	rows, err := tx.Query(ctx, `SELECT hour, report FROM ab_reports
		WHERE project = $1 AND experiment = $2 AND phase = $3
		  AND (hour = $4 OR hour = (SELECT max(hour) FROM ab_reports WHERE project = $1 AND experiment = $2 AND phase = $3))`,
		project, r.Experiment, r.Phase, hour)
	if err != nil {
		return err
	}
	var atHour, newest *core.Report
	var newestHour time.Time
	for rows.Next() {
		var h time.Time
		var raw []byte
		if err := rows.Scan(&h, &raw); err != nil {
			rows.Close()
			return err
		}
		var stored core.Report
		if err := json.Unmarshal(raw, &stored); err != nil {
			rows.Close()
			return err
		}
		if h.Equal(hour) {
			atHour = &stored
		}
		if newest == nil || h.After(newestHour) {
			newest, newestHour = &stored, h
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	// The alerts: the stored ones first (the newest report, then the hour's), then r's, the first of each type.
	// A stored report of an earlier experiment of the same name (another start) adds nothing.
	var merged []core.ReportAlert
	seen := map[string]bool{}
	add := func(alerts []core.ReportAlert) {
		for _, a := range alerts {
			if !seen[a.Type] {
				seen[a.Type] = true
				merged = append(merged, a)
			}
		}
	}
	for _, sr := range []*core.Report{newest, atHour} {
		if sr != nil && sr.Start.Equal(r.Start) {
			add(sr.Alerts)
		}
	}
	add(r.Alerts)
	r.Alerts = merged

	out := *r
	if atHour != nil && atHour.Start.Equal(r.Start) && atHour.ComputedAt.After(r.ComputedAt) {
		out = *atHour // a report computed later in this hour keeps its numbers
		out.Alerts = merged
	}
	out.Stale = false
	out.Result = nil // the report route works it out at each read
	raw, err := json.Marshal(&out)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO ab_reports (project, experiment, phase, hour, computed_at, report)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (project, experiment, phase, hour) DO UPDATE SET computed_at = EXCLUDED.computed_at, report = EXCLUDED.report`,
		project, r.Experiment, r.Phase, hour, out.ComputedAt, raw); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// LatestReport answers the newest stored report by computed_at: of any experiment of the project (experiment "",
// phase 0), of one experiment (phase 0), or of one phase. None answers ErrNotFound.
func (s *PG) LatestReport(ctx context.Context, project, experiment string, phase int) (*core.Report, error) {
	if phase < 0 || (experiment == "" && phase != 0) {
		return nil, core.Errorf(core.ErrInvalid, "a stored report's phase must be 0, or at least 1 with an experiment; got %d", phase)
	}
	// One fixed query per case, so each uses its index.
	var row pgx.Row
	switch {
	case experiment == "":
		row = s.pool.QueryRow(ctx, `SELECT report FROM ab_reports WHERE project = $1
			ORDER BY computed_at DESC LIMIT 1`, project)
	case phase == 0:
		row = s.pool.QueryRow(ctx, `SELECT report FROM ab_reports WHERE project = $1 AND experiment = $2
			ORDER BY computed_at DESC LIMIT 1`, project, experiment)
	default:
		row = s.pool.QueryRow(ctx, `SELECT report FROM ab_reports WHERE project = $1 AND experiment = $2 AND phase = $3
			ORDER BY hour DESC LIMIT 1`, project, experiment, phase)
	}
	var raw []byte
	if err := row.Scan(&raw); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			if experiment == "" {
				return nil, core.Errorf(core.ErrNotFound, "project %s has no stored report", project)
			}
			return nil, core.Errorf(core.ErrNotFound, "experiment %s has no stored report", experiment)
		}
		return nil, err
	}
	var r core.Report
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// ReportHistory answers one metric's hourly points of a phase, oldest first: one per hour whose stored report has
// the metric. None answers an empty slice.
func (s *PG) ReportHistory(ctx context.Context, project, experiment string, phase int, metric string) ([]core.ReportPoint, error) {
	if experiment == "" || phase < 1 {
		return nil, core.Errorf(core.ErrInvalid, "the history needs an experiment and a phase of at least 1")
	}
	rows, err := s.pool.Query(ctx, `SELECT hour, computed_at, report FROM ab_reports
		WHERE project = $1 AND experiment = $2 AND phase = $3 ORDER BY hour`, project, experiment, phase)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	points := []core.ReportPoint{}
	for rows.Next() {
		var hour, computed time.Time
		var raw []byte
		if err := rows.Scan(&hour, &computed, &raw); err != nil {
			return nil, err
		}
		var r struct {
			Metrics []core.MetricResult `json:"metrics"`
		}
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, err
		}
		for _, m := range r.Metrics {
			if m.Metric == metric {
				points = append(points, core.ReportPoint{Hour: hour.UTC(), ComputedAt: computed.UTC(), Phase: phase, Metric: metric,
					Arms: m.Arms, Comparisons: m.Comparisons})
				break
			}
		}
	}
	return points, rows.Err()
}
