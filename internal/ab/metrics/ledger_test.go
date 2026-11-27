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

// TestLedgerMetricsRegistered: each ledger metric is a call metric with its columns and direction, and with
// cost_per_call they cover every call metric name but the three percentiles, which the report computes itself.
func TestLedgerMetricsRegistered(t *testing.T) {
	want := []struct {
		name     string
		num, den core.UnitColumn
		better   string
	}{
		{"cost_per_ok_call", core.UnitColCost, core.UnitColOKCalls, core.BetterLower},
		{"error_rate", core.UnitColErrorCalls, core.UnitColCalls, core.BetterLower},
		{"fallback_rate", core.UnitColFallbackCalls, core.UnitColCalls, core.BetterLower},
		{"latency_ms", core.UnitColLatencyMS, core.UnitColCalls, core.BetterLower},
		{"ttft_ms", core.UnitColTTFTMS, core.UnitColTTFTCalls, core.BetterLower},
		{"input_tokens", core.UnitColInputTokens, core.UnitColCalls, core.BetterLower},
		{"output_tokens", core.UnitColOutputTokens, core.UnitColCalls, core.BetterLower},
		{"reasoning_tokens", core.UnitColReasoningTokens, core.UnitColCalls, core.BetterLower},
		{"cache_read_share", core.UnitColCacheReadTokens, core.UnitColPromptTokens, core.BetterHigher},
		{"response_cache_hit_rate", core.UnitColCacheHits, core.UnitColCalls, core.BetterHigher},
		{"calls_per_unit", core.UnitColCalls, core.UnitColOne, core.BetterNone},
	}
	for _, w := range want {
		m, ok := metrics.Default.Lookup(w.name)
		if !ok {
			t.Errorf("%s is not registered", w.name)
			continue
		}
		c, ok := m.(ab.CallMetric)
		if !ok {
			t.Errorf("%s is a %T, want a call metric", w.name, m)
			continue
		}
		num, den := c.Columns()
		descriptive := w.better == core.BetterNone
		if num != w.num || den != w.den || c.Better() != w.better || c.Descriptive() != descriptive {
			t.Errorf("%s = %s / %s, better %s, descriptive %v; want %s / %s, %s, %v",
				w.name, num, den, c.Better(), c.Descriptive(), w.num, w.den, w.better, descriptive)
		}
	}

	var got []string
	for _, c := range metrics.Default.Calls() {
		got = append(got, c.Name())
	}
	for _, name := range core.CallMetricNames {
		percentile := name == "latency_p50" || name == "latency_p95" || name == "ttft_p95"
		if registered := slices.Contains(got, name); registered == percentile {
			t.Errorf("call metric %s registered %v; every one but the three percentiles is", name, registered)
		}
	}
}
