// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package traces holds the agent trace store's rules that are not storage: a trace's tree of spans.
package traces

import (
	"cmp"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// ValidTraceID reports whether s is 32 lowercase hex characters, not all zeros; ValidSpanID the same for 16.
func ValidTraceID(s string) bool { return validID(s, 32) }

func ValidSpanID(s string) bool { return validID(s, 16) }

func validID(s string, n int) bool {
	return len(s) == n && strings.Trim(s, "0") != "" && strings.Trim(s, "0123456789abcdef") == ""
}

// earlier orders spans by start time, then span id.
func earlier(a, b core.SpanRecord) int {
	return cmp.Or(a.StartedAt.Compare(b.StartedAt), strings.Compare(a.SpanID, b.SpanID))
}

// Root picks a trace's root: among the spans whose parent is "" or not among spans, the one that
// started first (the lower span id on a tie). ok is false for no spans. When every span has a stored
// parent (a parent cycle), the span that started first is the root.
func Root(spans []core.SpanRecord) (root core.SpanRecord, ok bool) {
	i := rootIndex(spans, spanIndex(spans))
	if i < 0 {
		return core.SpanRecord{}, false
	}
	return spans[i], true
}

func spanIndex(spans []core.SpanRecord) map[string]int {
	at := make(map[string]int, len(spans))
	for i, s := range spans {
		if _, seen := at[s.SpanID]; !seen {
			at[s.SpanID] = i
		}
	}
	return at
}

func rootIndex(spans []core.SpanRecord, at map[string]int) int {
	best, bestAny := -1, -1
	for i, s := range spans {
		if bestAny < 0 || earlier(s, spans[bestAny]) < 0 {
			bestAny = i
		}
		if _, stored := at[s.ParentSpanID]; s.ParentSpanID != "" && stored {
			continue
		}
		if best < 0 || earlier(s, spans[best]) < 0 {
			best = i
		}
	}
	if best < 0 {
		return bestAny
	}
	return best
}

// Ordered answers the spans parents before children, depth first from the root, siblings by start
// time then span id, with each span's depth (the root 0). A span whose parent is not stored, every
// other parentless span, and any span a parent cycle hides hang under the root.
func Ordered(spans []core.SpanRecord) (ordered []core.SpanRecord, depth []int) {
	at := spanIndex(spans)
	root := rootIndex(spans, at)
	if root < 0 {
		return []core.SpanRecord{}, []int{}
	}
	children := make([][]int, len(spans))
	for i, s := range spans {
		if i == root {
			continue
		}
		p, stored := at[s.ParentSpanID]
		if s.ParentSpanID == "" || !stored || p == i {
			p = root
		}
		children[p] = append(children[p], i)
	}
	byStart := func(a, b int) int { return earlier(spans[a], spans[b]) }
	for _, c := range children {
		slices.SortFunc(c, byStart)
	}
	ordered, depth = make([]core.SpanRecord, 0, len(spans)), make([]int, 0, len(spans))
	seen := make([]bool, len(spans))
	type item struct{ i, depth int }
	walk := func(start item) {
		stack := []item{start}
		for len(stack) > 0 {
			it := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if seen[it.i] {
				continue
			}
			seen[it.i] = true
			ordered, depth = append(ordered, spans[it.i]), append(depth, it.depth)
			for _, c := range slices.Backward(children[it.i]) {
				stack = append(stack, item{c, it.depth + 1})
			}
		}
	}
	walk(item{root, 0})
	if len(ordered) < len(spans) { // spans in a parent cycle: each cycle hangs under the root
		var hidden []int
		for i := range spans {
			if !seen[i] {
				hidden = append(hidden, i)
			}
		}
		slices.SortFunc(hidden, byStart)
		for _, i := range hidden {
			walk(item{i, 1})
		}
	}
	return ordered, depth
}

// Parents answers, for spans in Ordered's order with their depths, the index of each span's parent in
// that order: the nearest earlier span one level up; -1 at depth 0.
func Parents(ordered []core.SpanRecord, depth []int) []int {
	parent := make([]int, len(ordered))
	var stack []int // stack[d] is the index of the last span seen at depth d
	for i, d := range depth[:len(ordered)] {
		stack = append(stack[:min(d, len(stack))], i)
		parent[i] = -1
		if d > 0 && len(stack) > 1 {
			parent[i] = stack[len(stack)-2]
		}
	}
	return parent
}
