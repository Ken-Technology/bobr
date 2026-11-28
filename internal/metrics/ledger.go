// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package metrics

import (
	"maps"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/ledger"
)

// Ledger serves the ledger writer's counters. Stats is usually (*ledger.Writer).Stats; nil serves nothing.
type Ledger struct{ Stats func() ledger.Stats }

var _ core.MetricsSource = Ledger{}

// Metrics answers the five counters for the whole process, with no labels and Instance set, then the same five
// for each project that has rows, with the project label, projects sorted. GET /metrics shows the first only to
// the catalog admin project's keys, and every other key its own project's. The health job reads
// bobr_ledger_spilled_total and bobr_ledger_lost_total by name, in the same way: the totals for the admin
// project, each project's own for any other.
func (l Ledger) Metrics() []core.Metric {
	if l.Stats == nil {
		return nil
	}
	s := l.Stats()
	out := ledgerCounters(s.Counts, nil, true)
	for _, project := range slices.Sorted(maps.Keys(s.Projects)) {
		out = append(out, ledgerCounters(s.Projects[project], map[string]string{"project": project}, false)...)
	}
	return out
}

// ledgerCounters is the five counters of c, each with labels and instance.
func ledgerCounters(c ledger.Counts, labels map[string]string, instance bool) []core.Metric {
	counter := func(name, help string, v int64) core.Metric {
		return core.Metric{Name: name, Help: help, Type: "counter", Labels: labels, Value: float64(v), Instance: instance}
	}
	return []core.Metric{
		counter("bobr_ledger_recorded_total", "Rows the ledger writer was given", c.Recorded),
		counter("bobr_ledger_written_total", "Rows written to the database, from the queue or the spill file", c.Written),
		counter("bobr_ledger_spilled_total", "Rows appended to the spill file", c.Spilled),
		counter("bobr_ledger_replayed_total", "Rows written from a spill file", c.Replayed),
		counter("bobr_ledger_lost_total", "Rows neither written nor spilled", c.Lost),
	}
}
