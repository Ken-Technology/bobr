// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/metrics"
)

// The Prometheus metrics, GET /metrics.

// serveMetrics writes every Parts.Metrics source, in list order, and the Go runtime basics in the
// Prometheus text format, version 0.0.4. It keeps only the samples of the caller's project and those with
// no project label, so a key of one project never sees another's numbers. The route's role answers 401
// without a key and 403 below read.
func (a *API) serveMetrics(w http.ResponseWriter, r *http.Request) {
	project := principal(r).Project
	var ms []core.Metric
	for _, src := range a.p.Metrics {
		if src == nil {
			continue
		}
		for _, m := range src.Metrics() {
			if p, ok := m.Labels["project"]; !ok || p == project {
				ms = append(ms, m)
			}
		}
	}
	ms = append(ms, metrics.Runtime()...)
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_ = metrics.Write(w, ms) // the status is out: a failed write is the client gone
}
