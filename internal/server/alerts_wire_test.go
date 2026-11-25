// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"log/slog"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/alerts"
	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// TestAlertsWired: one job observability.alerts a minute, under the job lock (not per process), and the firing
// gauge among the metrics sources.
func TestAlertsWired(t *testing.T) {
	p, err := Wire(config.Config{MasterKey: make([]byte, 32)}, testdb.Store(t), slog.New(slog.DiscardHandler), "test")
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, j := range p.Jobs {
		if j.Name != "observability.alerts" {
			continue
		}
		found++
		if j.Every != time.Minute || j.PerProcess || j.Run == nil {
			t.Errorf("job observability.alerts: every %v, per process %v, run set %v; want a minute, locked, a run", j.Every, j.PerProcess, j.Run != nil)
		}
	}
	if found != 1 {
		t.Fatalf("%d jobs named observability.alerts, want 1", found)
	}
	firing := 0
	for _, m := range p.Metrics {
		if f, ok := m.(*alerts.Firing); ok {
			firing++
			if f.Store == nil {
				t.Error("the firing gauge has no store")
			}
		}
	}
	if firing != 1 {
		t.Fatalf("%d *alerts.Firing among the metrics sources %T, want 1", firing, p.Metrics)
	}
}
