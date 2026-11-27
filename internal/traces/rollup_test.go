// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package traces_test

import (
	"math"
	"testing"

	"github.com/Ken-Technology/bobr/internal/traces"
)

// nanosOf is a cost in nano-dollars.
func nanosOf(usd float64) int64 { return int64(math.Round(usd * 1e9)) }

// Acceptance step 2's rollups: the root's subtree holds every row of the trace, to the nano-dollar; S6's the gateway
// call's; S2's its own row; a leaf with no row nothing.
func TestRollups(t *testing.T) {
	spans, rows := callTrace()
	ordered, depth := traces.Ordered(spans)
	parent := traces.Parents(ordered, depth)
	nodes, spanRows := traces.CallNodes(ordered, rows, ordered[0].SpanID)
	sub := traces.Rollups(ordered, parent, spanRows, nodes)
	if len(sub) != len(ordered) {
		t.Fatalf("%d subtrees for %d spans", len(sub), len(ordered))
	}
	by := map[string]traces.Subtree{}
	for i, s := range ordered {
		by[s.SpanID] = sub[i]
	}

	var all int64
	for _, r := range rows {
		all += nanosOf(r.CostUSD)
	}
	if s1 := by[cS1]; s1.CostUSD != float64(all)/1e9 || nanosOf(s1.CostUSD) != 6_402_000 || s1.Calls != 5 ||
		s1.InputTokens != 60 || s1.CacheReadTokens != 12 || s1.CacheWriteTokens != 24 || s1.ReasoningTokens != 24 || s1.OutputTokens != 30 {
		t.Errorf("S1 %+v, want every row: %d nanos, 5 calls", s1, all)
	}
	if s6 := by[cS6]; nanosOf(s6.CostUSD) != nanosOf(0.0002)+nanosOf(0.003) || s6.Calls != 1 || s6.InputTokens != 20 || s6.CacheWriteTokens != 8 {
		t.Errorf("S6 %+v, want the gateway call's", s6)
	}
	if s2 := by[cS2]; s2.CostUSD != 0.000001 || s2.Calls != 1 || s2.OutputTokens != 5 {
		t.Errorf("S2 %+v, want its row", s2)
	}
	if s3 := by[cS3]; s3 != (traces.Subtree{}) {
		t.Errorf("leaf S3 %+v, want 0", s3)
	}
	if got := traces.Rollups(nil, nil, nil, nodes); len(got) != 0 {
		t.Errorf("no spans: %v", got)
	}
}
