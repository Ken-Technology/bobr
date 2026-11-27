// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package traces

import "github.com/Ken-Technology/bobr/internal/core"

// Subtree is what a span's subtree holds: the rows its span names, and those of every span and call
// node under it.
type Subtree struct {
	CostUSD                                                                       float64
	InputTokens, CacheReadTokens, CacheWriteTokens, ReasoningTokens, OutputTokens int64
	Calls                                                                         int64 // distinct calls: the call ids its spans name, plus its call nodes
}

func (s *Subtree) add(o Subtree) {
	s.InputTokens += o.InputTokens
	s.CacheReadTokens += o.CacheReadTokens
	s.CacheWriteTokens += o.CacheWriteTokens
	s.ReasoningTokens += o.ReasoningTokens
	s.OutputTokens += o.OutputTokens
	s.Calls += o.Calls
}

// Rollups answers each ordered span's Subtree, index for index. parent is Parents' answer. Cost is summed in
// nano-dollars, so a subtree's cost equals the sum of its rows to the nano-dollar.
func Rollups(ordered []core.SpanRecord, parent []int, spanRows map[string][]core.CallRow, nodes []CallNode) []Subtree {
	sub, nanos := make([]Subtree, len(ordered)), make([]int64, len(ordered))
	at := make(map[string]int, len(ordered))
	for i, s := range ordered {
		if _, seen := at[s.SpanID]; seen {
			continue
		}
		at[s.SpanID] = i
		calls := map[string]bool{}
		for _, r := range spanRows[s.SpanID] {
			u := r.Usage
			sub[i].add(Subtree{InputTokens: u.InputTokens, CacheReadTokens: u.CacheReadTokens,
				CacheWriteTokens: u.CacheWriteTokens + u.CacheWriteLongTokens, ReasoningTokens: u.ReasoningTokens, OutputTokens: u.OutputTokens})
			calls[r.CallID] = true
		}
		sub[i].Calls, nanos[i] = int64(len(calls)), CostNanos(spanRows[s.SpanID])
	}
	for _, n := range nodes {
		if i, ok := at[n.ParentSpanID]; ok {
			sub[i].add(Subtree{InputTokens: n.InputTokens, CacheReadTokens: n.CacheReadTokens, CacheWriteTokens: n.CacheWriteTokens,
				ReasoningTokens: n.ReasoningTokens, OutputTokens: n.OutputTokens, Calls: 1})
			nanos[i] += n.costNanos
		}
	}
	// Pre-order puts every child after its parent: from the last span up, each subtree is whole when added.
	for i := len(ordered) - 1; i >= 0; i-- {
		if p := parent[i]; p >= 0 {
			sub[p].add(sub[i])
			nanos[p] += nanos[i]
		}
	}
	for i := range sub {
		sub[i].CostUSD = float64(nanos[i]) / 1e9
	}
	return sub
}
