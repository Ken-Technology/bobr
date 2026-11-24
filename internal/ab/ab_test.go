// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package ab_test

import (
	"context"
	"testing"

	"github.com/Ken-Technology/bobr/internal/ab"
	"github.com/Ken-Technology/bobr/internal/core"
)

type callMetric struct{ name string }

func (m callMetric) Name() string                      { return m.name }
func (callMetric) Better() string                      { return core.BetterLower }
func (callMetric) Descriptive() bool                   { return false }
func (callMetric) Columns() (num, den core.UnitColumn) { return core.UnitColCost, core.UnitColCalls }

type unitMetric struct{ name string }

func (m unitMetric) Name() string    { return m.name }
func (unitMetric) Better() string    { return core.BetterHigher }
func (unitMetric) Descriptive() bool { return false }
func (unitMetric) UnitValues(context.Context, core.Store, string, core.SumsQuery) (ab.UnitResult, error) {
	return ab.UnitResult{}, nil
}

var (
	_ ab.CallMetric = callMetric{}
	_ ab.UnitMetric = unitMetric{}
)

func TestMetricSet(t *testing.T) {
	var s ab.MetricSet // the zero value is ready
	s.Register(callMetric{"error_rate"})
	s.Register(callMetric{"cost_per_call"})
	s.Register(unitMetric{"thumbs"})
	if m, ok := s.Lookup("cost_per_call"); !ok || m.Name() != "cost_per_call" {
		t.Errorf("lookup cost_per_call: %v %v", m, ok)
	}

	var args []string
	s.RegisterFamily("outcome:", func(arg string) ab.Metric {
		args = append(args, arg)
		return unitMetric{"outcome:" + arg}
	})
	s.RegisterFamily("outcome_value:", func(arg string) ab.Metric { return unitMetric{"outcome_value:" + arg} })
	if m, ok := s.Lookup("outcome:reply"); !ok || m.Name() != "outcome:reply" || len(args) != 1 || args[0] != "reply" {
		t.Errorf("lookup outcome:reply: %v %v, f called with %q", m, ok, args)
	}
	if m, ok := s.Lookup("outcome_value:deal"); !ok || m.Name() != "outcome_value:deal" {
		t.Errorf("lookup outcome_value:deal: %v %v", m, ok)
	}
	for _, name := range []string{"outcome:Bad Name", "outcome:", "latency_ms", "score:thumbs"} {
		if m, ok := s.Lookup(name); ok {
			t.Errorf("lookup %q: found %v", name, m)
		}
	}

	calls := s.Calls()
	if len(calls) != 2 || calls[0].Name() != "cost_per_call" || calls[1].Name() != "error_rate" {
		t.Errorf("calls: %v, want cost_per_call and error_rate", calls)
	}

	func() {
		defer func() {
			if recover() == nil {
				t.Error("a repeated name did not panic")
			}
		}()
		s.Register(unitMetric{"error_rate"})
	}()
}
