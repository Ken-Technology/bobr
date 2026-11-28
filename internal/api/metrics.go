// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/metrics"
)

// The Prometheus metrics, GET /metrics.

// metricsAdminEvery is how often GET /metrics reads which project is the catalog admin project, and
// metricsAdminTimeout how long one read may take.
const (
	metricsAdminEvery   = time.Minute
	metricsAdminTimeout = 2 * time.Second
)

// metricsAdmin is the catalog admin project as GET /metrics last read it. A failed read keeps the last good
// name, so while the database cannot answer the admin's scrape still has the ledger's spill counters, which
// rise just then.
type metricsAdmin struct {
	mu   sync.Mutex
	name string    // "" until a read succeeds
	at   time.Time // when the last read ran, good or not
}

// serveMetrics writes every Parts.Metrics source, in list order, and the Go runtime basics in the
// Prometheus text format, version 0.0.4. It keeps only the samples of the caller's project and those with
// no project label, so a key of one project never sees another's numbers. A sample that counts every
// project's numbers together (core.Metric.Instance) goes only to the keys of the catalog admin project,
// in place of their own project's samples of that name. The route's role answers 401 without a key and
// 403 below read.
func (a *API) serveMetrics(w http.ResponseWriter, r *http.Request) {
	project := principal(r).Project
	var all []core.Metric
	for _, src := range a.p.Metrics {
		if src != nil {
			all = append(all, src.Metrics()...)
		}
	}
	instance := map[string]bool{} // the names whose instance-wide samples the caller sees: none unless an admin
	if slices.ContainsFunc(all, func(m core.Metric) bool { return m.Instance }) && a.instanceAdmin(r.Context(), project) {
		for _, m := range all {
			if m.Instance {
				instance[m.Name] = true
			}
		}
	}
	var ms []core.Metric
	for _, m := range all {
		p, labeled := m.Labels["project"]
		switch {
		case m.Instance:
			if instance[m.Name] {
				ms = append(ms, m)
			}
		case instance[m.Name]:
			// An admin sees the name's instance-wide sample instead.
		case !labeled || p == project:
			ms = append(ms, m)
		}
	}
	ms = append(ms, metrics.Runtime()...)
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_ = metrics.Write(w, ms) // the status is out: a failed write is the client gone
}

// instanceAdmin reports whether project is the catalog admin project. It reads that at most once every
// metricsAdminEvery; with no catalog, or before a read has succeeded, it answers false.
func (a *API) instanceAdmin(ctx context.Context, project string) bool {
	if a.p.Catalog == nil {
		return false
	}
	m := &a.metricsAdmin
	m.mu.Lock()
	defer m.mu.Unlock()
	if now := a.p.Clock.Now(); m.at.IsZero() || now.Sub(m.at) >= metricsAdminEvery || now.Before(m.at) {
		m.at = now
		ctx, cancel := context.WithTimeout(ctx, metricsAdminTimeout)
		if name, err := a.p.Catalog.AdminProject(ctx); err == nil {
			m.name = name
		}
		cancel()
	}
	return m.name != "" && m.name == project
}
