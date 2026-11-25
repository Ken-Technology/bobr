// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otel

import (
	"context"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Health returns this process's view of every lane, as export_health rows: today's counts, the last success
// and the last error. A lane whose day is not today (UTC) reports zero counts and keeps its last times. An
// exporter deleted or disabled since gets no row, so its last one stops being refreshed and ages out.
func (e *Exporter) Health() []core.ExportHealth {
	now := e.d.Clock.Now()
	lanes := e.q.sortedLanes()
	out := make([]core.ExportHealth, 0, len(lanes))
	enabled := map[string][]string{} // each project's enabled exporters, read once
	for _, l := range lanes {
		names, ok := enabled[l.key.Project]
		if !ok {
			names = e.enabledExporters(l.key.Project)
			enabled[l.key.Project] = names
		}
		if !slices.Contains(names, l.key.Exporter) {
			continue
		}
		l.mu.Lock()
		l.roll(now)
		out = append(out, core.ExportHealth{
			Project: l.key.Project, Exporter: l.key.Exporter, Instance: e.d.Instance,
			LastSuccessAt: l.lastSuccessAt, LastErrorAt: l.lastErrorAt, LastError: l.lastError,
			Sent: l.sent, Dropped: l.dropped, Failed: l.failed, UpdatedAt: now,
		})
		l.mu.Unlock()
	}
	return out
}

// WriteHealth writes Health to the store: the round of the observability.export_health job. A process with no
// lane writes nothing.
func (e *Exporter) WriteHealth(ctx context.Context) error {
	h := e.Health()
	if len(h) == 0 {
		return nil
	}
	return e.d.Store.PutExportHealth(ctx, h)
}
