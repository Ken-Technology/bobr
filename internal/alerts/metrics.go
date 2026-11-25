// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package alerts

import (
	"context"
	"encoding/json"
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

// Firing is the metrics source of the alerts: one gauge per project and live alert that has states, the number of
// its series firing now. It reads the stored states, so every process reports the same truth whichever one ran the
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

// read counts the firing series of each live alert of each project. A deleted alert's states stay in the store, so
// only alerts the registry still holds have a gauge; a disabled one, which no pass evaluates, reads 0. A series an
// alert no longer has (see Belongs) is not counted.
func (f *Firing) read(ctx context.Context) ([]core.Metric, error) {
	projects, err := f.Store.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	out := []core.Metric{}
	for _, project := range projects {
		objs, err := f.Store.ListObjects(ctx, project, core.KindAlert)
		if err != nil {
			return nil, err
		}
		if len(objs) == 0 {
			continue
		}
		type live struct {
			By       string `json:"by"`
			Disabled bool   `json:"disabled"`
		}
		specs := make(map[string]live, len(objs))
		for _, obj := range objs {
			var s live
			_ = json.Unmarshal(obj.Spec, &s) // the registry checked it on write
			specs[obj.Name] = s
		}
		states, err := f.Store.AlertStates(ctx, project, "")
		if err != nil {
			return nil, err
		}
		firing := map[string]int{}
		var alerts []string
		for _, s := range states {
			spec, ok := specs[s.Alert]
			if !ok || !Belongs(spec.By, s.Series) {
				continue
			}
			if _, ok := firing[s.Alert]; !ok {
				firing[s.Alert] = 0
				alerts = append(alerts, s.Alert)
			}
			if s.State == StateFiring && !spec.Disabled {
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
