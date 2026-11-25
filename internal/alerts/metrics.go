// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package alerts

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// How often Firing reads the store, and how long one read may take.
const (
	firingEvery   = 15 * time.Second
	firingTimeout = 2 * time.Second
)

// Firing is the metrics source of the alerts: one gauge per project and alert that has states, the number of its
// series firing now. It reads the stored states, so every process reports the same truth whichever one ran the
// pass. It reads the store at most once every 15 seconds and answers its last good result in between and on an
// error.
type Firing struct {
	Store core.Store

	mu     sync.Mutex
	readAt time.Time
	last   []core.Metric
	now    func() time.Time // nil is time.Now; tests set it
}

var _ core.MetricsSource = (*Firing)(nil)

// Metrics answers the bobr_alerts_firing gauges, by project then alert.
func (f *Firing) Metrics() []core.Metric {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now()
	if f.now != nil {
		now = f.now()
	}
	if f.readAt.IsZero() || now.Sub(f.readAt) >= firingEvery || now.Before(f.readAt) {
		f.readAt = now
		ctx, cancel := context.WithTimeout(context.Background(), firingTimeout)
		if m, err := f.read(ctx); err == nil {
			f.last = m
		}
		cancel()
	}
	return slices.Clone(f.last)
}

// read counts the firing series of each alert of each project.
func (f *Firing) read(ctx context.Context) ([]core.Metric, error) {
	projects, err := f.Store.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	out := []core.Metric{}
	for _, project := range projects {
		states, err := f.Store.AlertStates(ctx, project, "")
		if err != nil {
			return nil, err
		}
		firing := map[string]int{}
		var alerts []string
		for _, s := range states {
			if _, ok := firing[s.Alert]; !ok {
				firing[s.Alert] = 0
				alerts = append(alerts, s.Alert)
			}
			if s.State == StateFiring {
				firing[s.Alert]++
			}
		}
		slices.Sort(alerts)
		for _, a := range alerts {
			out = append(out, core.Metric{Name: "bobr_alerts_firing", Help: "Series of the alert that are firing now", Type: "gauge",
				Labels: map[string]string{"project": project, "alert": a}, Value: float64(firing[a])})
		}
	}
	return out, nil
}
