// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package metrics

import (
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/ledger"
)

// TestLedgerAdapter: the ledger writer's five counters under the names the health job reads, first the whole
// process's with no labels and Instance set, then each project's with its project label and Instance unset.
func TestLedgerAdapter(t *testing.T) {
	var src core.MetricsSource = Ledger{Stats: func() ledger.Stats {
		return ledger.Stats{
			Counts: ledger.Counts{Recorded: 5, Written: 4, Spilled: 1, Replayed: 0, Lost: 0},
			Projects: map[string]ledger.Counts{
				"b": {Recorded: 2, Written: 2},
				"a": {Recorded: 3, Written: 2, Spilled: 1},
			},
		}
	}}
	type series struct{ name, project string }
	got := map[series]core.Metric{}
	var order []string // the project of each sample, in order
	for _, m := range src.Metrics() {
		project, labeled := m.Labels["project"]
		if m.Type != "counter" || m.Help == "" || len(m.Labels) > 1 || m.Instance == labeled {
			t.Errorf("%s %v: type %q, help %q, instance %v", m.Name, m.Labels, m.Type, m.Help, m.Instance)
		}
		got[series{m.Name, project}] = m
		order = append(order, project)
	}
	want := map[series]float64{
		{"bobr_ledger_recorded_total", ""}: 5, {"bobr_ledger_written_total", ""}: 4, {"bobr_ledger_spilled_total", ""}: 1,
		{"bobr_ledger_replayed_total", ""}: 0, {"bobr_ledger_lost_total", ""}: 0,
		{"bobr_ledger_recorded_total", "a"}: 3, {"bobr_ledger_written_total", "a"}: 2, {"bobr_ledger_spilled_total", "a"}: 1,
		{"bobr_ledger_replayed_total", "a"}: 0, {"bobr_ledger_lost_total", "a"}: 0,
		{"bobr_ledger_recorded_total", "b"}: 2, {"bobr_ledger_written_total", "b"}: 2, {"bobr_ledger_spilled_total", "b"}: 0,
		{"bobr_ledger_replayed_total", "b"}: 0, {"bobr_ledger_lost_total", "b"}: 0,
	}
	if len(got) != len(want) {
		t.Fatalf("Metrics = %+v, want the five counters for the process and for each project", got)
	}
	for s, v := range want {
		if m, ok := got[s]; !ok || m.Value != v {
			t.Errorf("%s{project=%q} = %+v, want %v", s.name, s.project, m, v)
		}
	}
	for i, p := range order {
		if want := []string{"", "a", "b"}[i/5]; p != want {
			t.Errorf("sample %d is project %q's, want %q's: the totals first, then the projects sorted", i, p, want)
		}
	}
	if ms := (Ledger{}).Metrics(); ms != nil {
		t.Errorf("Ledger with no Stats = %+v, want nil", ms)
	}
}
