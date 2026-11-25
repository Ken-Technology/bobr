// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package alerts

import (
	"context"
	"errors"
	"maps"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// metricsStore answers the stored states, or err, and counts its reads.
type metricsStore struct {
	core.Store
	states []core.AlertState
	err    error
	reads  int
}

func (m *metricsStore) ListProjects(context.Context) ([]string, error) {
	m.reads++
	return []string{"demo", "empty"}, m.err
}

func (m *metricsStore) AlertStates(_ context.Context, project, alert string) ([]core.AlertState, error) {
	if alert != "" {
		return nil, errors.New("want every alert")
	}
	var out []core.AlertState
	for _, s := range m.states {
		if s.Project == project {
			out = append(out, s)
		}
	}
	return out, nil
}

func TestFiringMetrics(t *testing.T) {
	st := &metricsStore{states: []core.AlertState{
		{Project: "demo", Alert: "support-errors", Series: "fake-a", State: StateFiring},
		{Project: "demo", Alert: "support-errors", Series: "fake-b", State: StateFiring},
		{Project: "demo", Alert: "support-errors", Series: "fake-c", State: StatePending},
		{Project: "demo", Alert: "spend", Series: "", State: StateOK},
	}}
	now := t0
	f := &Firing{Store: st, now: func() time.Time { return now }}
	got := f.Metrics()
	if len(got) != 2 {
		t.Fatalf("metrics %+v, want one gauge per alert with states", got)
	}
	want := []struct {
		alert string
		value float64
	}{{"spend", 0}, {"support-errors", 2}}
	for i, m := range got {
		if m.Name != "bobr_alerts_firing" || m.Type != "gauge" || m.Help != "Series of the alert that are firing now" ||
			!maps.Equal(m.Labels, map[string]string{"project": "demo", "alert": want[i].alert}) || m.Value != want[i].value {
			t.Errorf("metric %d: %+v, want %s at %v", i, m, want[i].alert, want[i].value)
		}
	}

	// Within 15 seconds the store is not read again.
	st.states = nil
	now = t0.Add(14 * time.Second)
	if again := f.Metrics(); st.reads != 1 || len(again) != 2 || again[1].Value != 2 {
		t.Fatalf("a second call within 15s: %d reads, %+v", st.reads, again)
	}

	// After 15 seconds it reads again; a store error answers the last good result.
	st.err = errors.New("database down")
	now = t0.Add(15 * time.Second)
	if failed := f.Metrics(); st.reads != 2 || len(failed) != 2 || failed[1].Value != 2 {
		t.Fatalf("on a store error: %d reads, %+v; want the last good result", st.reads, failed)
	}

	// The next good read replaces it.
	st.err = nil
	now = t0.Add(31 * time.Second)
	if fresh := f.Metrics(); st.reads != 3 || len(fresh) != 0 {
		t.Fatalf("after the error: %d reads, %+v; want no gauges", st.reads, fresh)
	}
}
