// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package metrics

import (
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/ledger"
)

// TestLedgerAdapter: the ledger writer's five counters, with no labels, under the names the health job reads.
func TestLedgerAdapter(t *testing.T) {
	var src core.MetricsSource = Ledger{Stats: func() ledger.Stats {
		return ledger.Stats{Recorded: 5, Written: 4, Spilled: 1, Replayed: 0, Lost: 0}
	}}
	got := map[string]core.Metric{}
	for _, m := range src.Metrics() {
		if m.Type != "counter" || len(m.Labels) != 0 || m.Help == "" {
			t.Errorf("%s: type %q, labels %v, help %q", m.Name, m.Type, m.Labels, m.Help)
		}
		got[m.Name] = m
	}
	want := map[string]float64{
		"bobr_ledger_recorded_total": 5, "bobr_ledger_written_total": 4, "bobr_ledger_spilled_total": 1,
		"bobr_ledger_replayed_total": 0, "bobr_ledger_lost_total": 0,
	}
	if len(got) != len(want) {
		t.Fatalf("Metrics = %+v, want the five counters", got)
	}
	for name, v := range want {
		if m, ok := got[name]; !ok || m.Value != v {
			t.Errorf("%s = %+v, want %v", name, m, v)
		}
	}
	if ms := (Ledger{}).Metrics(); ms != nil {
		t.Errorf("Ledger with no Stats = %+v, want nil", ms)
	}
}
