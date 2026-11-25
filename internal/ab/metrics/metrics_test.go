// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package metrics_test

import (
	"slices"
	"testing"

	"github.com/Ken-Technology/bobr/internal/ab"
	"github.com/Ken-Technology/bobr/internal/ab/metrics"
	"github.com/Ken-Technology/bobr/internal/core"
)

// TestCostRegistered: cost_per_call is a call metric over cost and calls, lower is better, and it decides.
func TestCostRegistered(t *testing.T) {
	m, ok := metrics.Default.Lookup("cost_per_call")
	if !ok {
		t.Fatal("cost_per_call is not registered")
	}
	c, ok := m.(ab.CallMetric)
	if !ok {
		t.Fatalf("cost_per_call is a %T, want a call metric", m)
	}
	if num, den := c.Columns(); num != core.UnitColCost || den != core.UnitColCalls || c.Better() != core.BetterLower || c.Descriptive() {
		t.Fatalf("cost_per_call = %s / %s, better %s, descriptive %v; want cost / calls, lower, deciding", num, den, c.Better(), c.Descriptive())
	}
	if !slices.ContainsFunc(metrics.Default.Calls(), func(c ab.CallMetric) bool { return c.Name() == "cost_per_call" }) {
		t.Fatal("Calls does not list cost_per_call")
	}
	// Every registered call metric is one the experiment spec accepts.
	for _, c := range metrics.Default.Calls() {
		if !slices.Contains(core.CallMetricNames, c.Name()) {
			t.Errorf("call metric %s is not in core.CallMetricNames", c.Name())
		}
	}
}

func TestDescriptiveCall(t *testing.T) {
	d := metrics.DescriptiveCall("calls_per_unit", core.UnitColCalls, core.UnitColOne)
	if num, den := d.Columns(); d.Name() != "calls_per_unit" || d.Better() != core.BetterNone || !d.Descriptive() ||
		num != core.UnitColCalls || den != core.UnitColOne {
		t.Fatalf("DescriptiveCall = %+v", d)
	}
}
