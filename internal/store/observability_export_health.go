// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Each exporter's health as each process sees it: one row per project, exporter and process, which the
// process writes once a minute.

// exportHealthAge is how long a row counts: a process that stopped writing ages out of ExportHealth.
const exportHealthAge = 24 * time.Hour

// PutExportHealth writes the health of exporters: each row replaces the one of its project, exporter and
// instance. A zero LastSuccessAt or LastErrorAt writes NULL. An empty slice does nothing.
func (s *PG) PutExportHealth(ctx context.Context, h []core.ExportHealth) error {
	if len(h) == 0 {
		return nil
	}
	b := &pgx.Batch{}
	for _, r := range h {
		b.Queue(`INSERT INTO export_health (project, exporter, instance, last_success_at, last_error_at, last_error,
				sent, dropped, failed, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
			ON CONFLICT (project, exporter, instance) DO UPDATE SET last_success_at = excluded.last_success_at,
				last_error_at = excluded.last_error_at, last_error = excluded.last_error, sent = excluded.sent,
				dropped = excluded.dropped, failed = excluded.failed, updated_at = excluded.updated_at`,
			r.Project, r.Exporter, r.Instance, healthTime(r.LastSuccessAt), healthTime(r.LastErrorAt), r.LastError,
			r.Sent, r.Dropped, r.Failed, r.UpdatedAt)
	}
	return s.writeTx(ctx, nil, func(tx pgx.Tx) error { return tx.SendBatch(ctx, b).Close() })
}

// ExportHealth returns the project's exporter health, one row per exporter and process, ordered by exporter
// then instance: the rows written in the last 24 hours. Never nil.
func (s *PG) ExportHealth(ctx context.Context, project string) ([]core.ExportHealth, error) {
	rows, _ := s.pool.Query(ctx, `SELECT project, exporter, instance, last_success_at, last_error_at, last_error,
			sent, dropped, failed, updated_at
		FROM export_health
		WHERE project = $1 AND updated_at > now() - make_interval(secs => $2)
		ORDER BY exporter, instance`, project, exportHealthAge.Seconds())
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.ExportHealth, error) {
		var h core.ExportHealth
		var success, failure *time.Time
		if err := row.Scan(&h.Project, &h.Exporter, &h.Instance, &success, &failure, &h.LastError,
			&h.Sent, &h.Dropped, &h.Failed, &h.UpdatedAt); err != nil {
			return h, err
		}
		if success != nil {
			h.LastSuccessAt = success.UTC()
		}
		if failure != nil {
			h.LastErrorAt = failure.UTC()
		}
		h.UpdatedAt = h.UpdatedAt.UTC()
		return h, nil
	})
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []core.ExportHealth{}
	}
	return out, nil
}

// healthTime is t, or nil (NULL) when t is zero.
func healthTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}
