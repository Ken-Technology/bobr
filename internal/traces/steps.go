// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package traces

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TraceStep is one line of the steps table: spans and call nodes of one (type, name).
type TraceStep struct {
	Type    string  `json:"type"`
	Name    string  `json:"name"`
	Count   int64   `json:"count"`
	Errors  int64   `json:"errors"`
	P95MS   int64   `json:"p95_ms"`
	TotalMS int64   `json:"total_ms"`
	CostUSD float64 `json:"cost_usd"`
}

// FailingStep is a failed span or call node, as an agent reads it first.
type FailingStep struct {
	ID        string    `json:"id"`   // a span id, or a call node's node_id
	Kind      string    `json:"kind"` // span or call
	Type      string    `json:"type"`
	Name      string    `json:"name"`
	ErrorType string    `json:"error_type"`
	Depth     int       `json:"depth"`
	ErrorText string    `json:"error_text,omitempty"` // set by the route; never on a sensitive step
	StartedAt time.Time `json:"-"`                    // for the order
}

// Steps groups spans and call nodes by (type, name): a call node is type generation named by its
// operation. A span's cost is the cost of the rows it names (its subtree is in Rollups). Lines are by
// total time, highest first, then type, then name. p95 is the nearest rank.
func Steps(ordered []core.SpanRecord, spanRows map[string][]core.CallRow, nodes []CallNode) []TraceStep {
	type line struct {
		step      TraceStep
		latencies []int64
		nanos     int64
	}
	by := map[[2]string]*line{}
	add := func(typ, name string, latency int64, failed bool, nanos int64) {
		l := by[[2]string{typ, name}]
		if l == nil {
			l = &line{step: TraceStep{Type: typ, Name: name}}
			by[[2]string{typ, name}] = l
		}
		l.step.Count++
		l.step.TotalMS += latency
		l.latencies = append(l.latencies, latency)
		l.nanos += nanos
		if failed {
			l.step.Errors++
		}
	}
	for _, s := range ordered {
		add(s.Type, s.Name, s.LatencyMS, s.Status == core.SpanStatusError, CostNanos(spanRows[s.SpanID]))
	}
	for _, n := range nodes {
		add(core.SpanTypeGeneration, n.Operation, n.LatencyMS, n.Status != "ok", n.costNanos)
	}
	out := make([]TraceStep, 0, len(by))
	for _, l := range by {
		slices.Sort(l.latencies)
		l.step.P95MS = l.latencies[int(math.Ceil(0.95*float64(len(l.latencies))))-1]
		l.step.CostUSD = float64(l.nanos) / 1e9
		out = append(out, l.step)
	}
	slices.SortFunc(out, func(a, b TraceStep) int {
		return cmp.Or(cmp.Compare(b.TotalMS, a.TotalMS), strings.Compare(a.Type, b.Type), strings.Compare(a.Name, b.Name))
	})
	return out
}

// Failing answers the spans with status error and the call nodes whose last attempt is not ok, deepest
// first, then by start, then by id. A node's depth is its parent span's plus 1, or 0 with no parent.
func Failing(ordered []core.SpanRecord, depth []int, nodes []CallNode) []FailingStep {
	out := []FailingStep{}
	depthOf := make(map[string]int, len(ordered))
	for i, s := range ordered {
		if _, seen := depthOf[s.SpanID]; !seen {
			depthOf[s.SpanID] = depth[i]
		}
		if s.Status == core.SpanStatusError {
			out = append(out, FailingStep{ID: s.SpanID, Kind: "span", Type: s.Type, Name: s.Name, ErrorType: s.ErrorType,
				Depth: depth[i], StartedAt: s.StartedAt})
		}
	}
	for _, n := range nodes {
		if n.Status == "ok" {
			continue
		}
		f := FailingStep{ID: n.NodeID, Kind: "call", Type: core.SpanTypeGeneration, Name: n.Operation, StartedAt: n.StartedAt}
		if len(n.Attempts) > 0 {
			f.ErrorType = n.Attempts[len(n.Attempts)-1].ErrorKind
		}
		if d, ok := depthOf[n.ParentSpanID]; ok {
			f.Depth = d + 1
		}
		out = append(out, f)
	}
	slices.SortStableFunc(out, func(a, b FailingStep) int {
		return cmp.Or(cmp.Compare(b.Depth, a.Depth), a.StartedAt.Compare(b.StartedAt), strings.Compare(a.ID, b.ID))
	})
	return out
}
