// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package metrics

import (
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/ledger"
)

// Ledger serves the ledger writer's counters. Stats is usually (*ledger.Writer).Stats; nil serves nothing.
type Ledger struct{ Stats func() ledger.Stats }

var _ core.MetricsSource = Ledger{}

// Metrics answers the five counters, with no labels. The health job reads bobr_ledger_spilled_total and
// bobr_ledger_lost_total by name.
func (l Ledger) Metrics() []core.Metric {
	if l.Stats == nil {
		return nil
	}
	s := l.Stats()
	counter := func(name, help string, v int64) core.Metric {
		return core.Metric{Name: name, Help: help, Type: "counter", Value: float64(v)}
	}
	return []core.Metric{
		counter("bobr_ledger_recorded_total", "Rows the ledger writer was given", s.Recorded),
		counter("bobr_ledger_written_total", "Rows written to the database, from the queue or the spill file", s.Written),
		counter("bobr_ledger_spilled_total", "Rows appended to the spill file", s.Spilled),
		counter("bobr_ledger_replayed_total", "Rows written from a spill file", s.Replayed),
		counter("bobr_ledger_lost_total", "Rows neither written nor spilled", s.Lost),
	}
}
