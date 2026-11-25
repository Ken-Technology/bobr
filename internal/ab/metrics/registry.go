// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package metrics holds the metrics a report reads. Each metric file registers its metrics into Default in
// init(): this task cost_per_call, task 05 the other ledger metrics, task 09 the outcome family and task 17
// the score family.
package metrics

import (
	"github.com/Ken-Technology/bobr/internal/ab"
	"github.com/Ken-Technology/bobr/internal/core"
)

// Default is the metric registry the report reads. Each metric file registers into it in init().
var Default = &ab.MetricSet{}

// callMetric is a ratio of two unit columns.
type callMetric struct {
	name, better string
	num, den     core.UnitColumn
}

func (m callMetric) Name() string                        { return m.name }
func (m callMetric) Better() string                      { return m.better }
func (m callMetric) Descriptive() bool                   { return m.better == core.BetterNone }
func (m callMetric) Columns() (num, den core.UnitColumn) { return m.num, m.den }

// Call makes a call metric from a name, a direction and two unit columns.
func Call(name, better string, num, den core.UnitColumn) ab.CallMetric {
	return callMetric{name: name, better: better, num: num, den: den}
}

// DescriptiveCall makes a call metric that never decides (Better "none").
func DescriptiveCall(name string, num, den core.UnitColumn) ab.CallMetric {
	return callMetric{name: name, better: core.BetterNone, num: num, den: den}
}
