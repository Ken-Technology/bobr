// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package traces

import (
	"cmp"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The agent graph (observability task 71): a trace drawn as steps and edges, from what the trace view builds.

// graphItem is one run the graph draws: a kept span (with its one call node when it went through bobr), or a call
// node of its own.
type graphItem struct {
	id, typ, name                     string
	start                             time.Time
	latency                           int64
	failed                            bool
	ownNanos, inTok, outTok, subNanos int64
	parent                            int // the item index; -1 at the top
}

// graphNode is a node being summed: its runs' latencies and its costs in nano-dollars.
type graphNode struct {
	core.GraphNode
	latencies []int64
	own, sub  int64
}

// Graph builds a trace's graph from what the trace view builds: the spans in Ordered's order, their Parents, the
// rows spans name and the call nodes. mode is core.GraphModeAggregated or core.GraphModeExpanded. It reads no text
// and no store. The caller sets TraceID and Stale, and ORs its own truncation into Truncated.
func Graph(ordered []core.SpanRecord, parent []int, spanRows map[string][]core.CallRow, nodes []CallNode, mode string) core.TraceGraph {
	g := core.TraceGraph{Mode: mode, Nodes: []core.GraphNode{}, Edges: []core.GraphEdge{}}
	items := graphItems(ordered, parent, spanRows, nodes)

	// Tree order: siblings by start, then id, walked pre-order. Every item's parent has a lower index.
	kids, top := make([][]int, len(items)), []int{}
	for i, it := range items {
		if it.parent < 0 {
			top = append(top, i)
		} else {
			kids[it.parent] = append(kids[it.parent], i)
		}
	}
	byStart := func(a, b int) int {
		return cmp.Or(items[a].start.Compare(items[b].start), strings.Compare(items[a].id, items[b].id))
	}
	slices.SortFunc(top, byStart)
	for _, k := range kids {
		slices.SortFunc(k, byStart)
	}
	order, stack := make([]int, 0, len(items)), slices.Clone(top)
	slices.Reverse(stack)
	for len(stack) > 0 {
		i := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		order = append(order, i)
		for _, c := range slices.Backward(kids[i]) {
			stack = append(stack, c)
		}
	}

	// Node keys: a run's id expanded, its step's "type:name" aggregated, past GraphMaxNodes folded per type.
	key, in, took := make([]string, len(items)), make([]bool, len(items)), map[string]int{}
	if mode == core.GraphModeExpanded {
		if len(order) > core.GraphMaxRuns {
			order, g.Truncated = order[:core.GraphMaxRuns], true // a pre-order prefix keeps every parent
		}
		for _, i := range order {
			key[i], in[i] = items[i].id, true
		}
	} else {
		g.Folded = foldKeys(items, key, took)
		for i := range in {
			in[i] = true
		}
	}

	// Nodes, in tree order: open counts the runs of each key above the current run, so a step nested in itself
	// adds its subtree once.
	acc, open, path := map[string]*graphNode{}, map[string]int{}, []int{}
	for _, i := range order {
		it, k := items[i], key[i]
		for len(path) > 0 && path[len(path)-1] != it.parent {
			open[key[path[len(path)-1]]]--
			path = path[:len(path)-1]
		}
		n := acc[k]
		if n == nil {
			n = &graphNode{GraphNode: core.GraphNode{ID: k, Type: it.typ, Name: it.name, FirstStartedAt: it.start, SpanIDs: []string{}, Folded: took[k]}}
			if took[k] > 0 {
				n.Name = "other " + it.typ
			}
			acc[k] = n
		}
		n.Count++
		if it.failed {
			n.Errors++
		}
		n.TotalMS += it.latency
		n.latencies = append(n.latencies, it.latency)
		n.own, n.InputTokens, n.OutputTokens = n.own+it.ownNanos, n.InputTokens+it.inTok, n.OutputTokens+it.outTok
		if open[k] == 0 {
			n.sub += it.subNanos
		}
		if it.start.Before(n.FirstStartedAt) {
			n.FirstStartedAt = it.start
		}
		if len(n.SpanIDs) < core.GraphSpanIDs {
			n.SpanIDs = append(n.SpanIDs, it.id)
		}
		path = append(path, i)
		open[k]++
	}

	// A run failed below: it or a run under it failed.
	below := make([]bool, len(items))
	for i := len(items) - 1; i >= 0; i-- {
		below[i] = below[i] || items[i].failed
		if p := items[i].parent; p >= 0 && below[i] {
			below[p] = true
		}
	}

	// Runs per parent run and edges: each run's children in order, and the top as one group with no calls edges.
	edges := map[[3]string]*core.GraphEdge{}
	add := func(from, to, kind string, back, failing bool) {
		e := edges[[3]string{from, to, kind}]
		if e == nil {
			e = &core.GraphEdge{From: from, To: to, Kind: kind}
			edges[[3]string{from, to, kind}] = e
		}
		e.Count++
		e.Back, e.Failing = e.Back || back, e.Failing || failing
	}
	per, first := map[string]int{}, map[string]int{}
	for _, p := range append([]int{-1}, order...) {
		group := top
		if p >= 0 {
			group = kids[p]
		}
		clear(per)
		clear(first)
		run, prev := 0, -1
		for j, c := range group {
			if !in[c] {
				continue
			}
			k := key[c]
			if _, seen := first[k]; !seen {
				first[k] = j
			}
			per[k]++
			run++
			if prev >= 0 && key[prev] != k {
				run = 1
			}
			n := acc[k]
			n.MaxInParent, n.MaxInARow = max(n.MaxInParent, per[k]), max(n.MaxInARow, run)
			if p >= 0 {
				add(key[p], k, core.GraphEdgeCalls, false, below[c])
			}
			if prev >= 0 { // a fold's runs in a row are different steps: no back step
				add(key[prev], k, core.GraphEdgeNext, k == key[prev] && took[k] == 0 || first[k] < first[key[prev]], false)
			}
			prev = c
		}
	}

	for _, n := range acc {
		n.P95MS = p95(n.latencies)
		n.CostUSD, n.SubtreeCostUSD = float64(n.own)/1e9, float64(n.sub)/1e9
		n.Loop = n.Folded == 0 && (n.MaxInParent > core.LoopMaxInParent || n.MaxInARow > core.LoopMaxInARow) // a fold repeats no step
		g.Nodes = append(g.Nodes, n.GraphNode)
	}
	slices.SortFunc(g.Nodes, func(a, b core.GraphNode) int {
		return cmp.Or(a.FirstStartedAt.Compare(b.FirstStartedAt), strings.Compare(a.ID, b.ID))
	})
	place := make(map[string]int, len(g.Nodes))
	for i, n := range g.Nodes {
		place[n.ID] = i
	}
	for _, e := range edges {
		g.Edges = append(g.Edges, *e)
	}
	if len(g.Edges) > core.GraphMaxEdges {
		slices.SortFunc(g.Edges, func(a, b core.GraphEdge) int {
			return cmp.Or(cmp.Compare(b.Count, a.Count), strings.Compare(a.From, b.From), strings.Compare(a.To, b.To), strings.Compare(a.Kind, b.Kind))
		})
		g.Edges, g.Truncated = g.Edges[:core.GraphMaxEdges], true
	}
	slices.SortFunc(g.Edges, func(a, b core.GraphEdge) int {
		return cmp.Or(cmp.Compare(place[a.From], place[b.From]), cmp.Compare(place[a.To], place[b.To]), strings.Compare(a.Kind, b.Kind))
	})
	return g
}

// graphItems answers one item per kept span and per call node no span took, each span item before the items under
// it. Events are left out: spans of type event, and spans with no length and nothing under them; what they hold
// hangs from their nearest kept ancestor. A span through bobr with exactly one call node under it takes that node.
func graphItems(ordered []core.SpanRecord, parent []int, spanRows map[string][]core.CallRow, nodes []CallNode) []graphItem {
	at, held := make(map[string]int, len(ordered)), make([]int, len(ordered))
	for i, s := range ordered {
		if _, seen := at[s.SpanID]; !seen {
			at[s.SpanID] = i
		}
		if parent[i] >= 0 {
			held[parent[i]]++
		}
	}
	under := map[int][]int{} // a span's call nodes
	for j, n := range nodes {
		if i, ok := at[n.ParentSpanID]; ok {
			held[i]++
			under[i] = append(under[i], j)
		}
	}
	sub := Rollups(ordered, parent, spanRows, nodes)
	items, used := make([]graphItem, 0, len(ordered)+len(nodes)), make([]bool, len(nodes))
	kept := make([]int, len(ordered)) // the item of each span's nearest kept ancestor, itself included; -1 for none
	for i, s := range ordered {
		kept[i] = -1
		if parent[i] >= 0 {
			kept[i] = kept[parent[i]]
		}
		if s.Type == core.SpanTypeEvent || s.StartedAt.Equal(s.EndedAt) && held[i] == 0 {
			continue
		}
		rows := spanRows[s.SpanID]
		it := graphItem{id: s.SpanID, typ: s.Type, name: s.Name, start: s.StartedAt, latency: s.LatencyMS, failed: s.Status == core.SpanStatusError,
			ownNanos: CostNanos(rows), subNanos: int64(math.Round(sub[i].CostUSD * 1e9)), parent: kept[i]}
		for _, r := range rows {
			it.inTok, it.outTok = it.inTok+r.Usage.InputTokens, it.outTok+r.Usage.OutputTokens
		}
		if u := under[i]; s.ViaGateway && len(u) == 1 {
			n := nodes[u[0]]
			used[u[0]] = true
			it.typ, it.name, it.failed = core.SpanTypeGeneration, n.Operation, it.failed || n.Status != "ok"
			it.ownNanos, it.inTok, it.outTok = it.ownNanos+n.costNanos, it.inTok+n.InputTokens, it.outTok+n.OutputTokens
		}
		kept[i] = len(items)
		items = append(items, it)
	}
	for j, n := range nodes {
		if used[j] {
			continue
		}
		up := -1
		if i, ok := at[n.ParentSpanID]; ok {
			up = kept[i]
		}
		items = append(items, graphItem{id: n.NodeID, typ: core.SpanTypeGeneration, name: n.Operation, start: n.StartedAt, latency: n.LatencyMS,
			failed: n.Status != "ok", ownNanos: n.costNanos, inTok: n.InputTokens, outTok: n.OutputTokens, subNanos: n.costNanos, parent: up})
	}
	return items
}

// foldKeys sets each item's aggregated key, "type:name". Past GraphMaxNodes keys it keeps the keys with the most runs
// (then the first to start, then by key) and folds every other into "type:other type", counting in took the keys each
// fold took. It answers how many keys were folded.
func foldKeys(items []graphItem, key []string, took map[string]int) int {
	runs, first, typ := map[string]int{}, map[string]time.Time{}, map[string]string{}
	for i, it := range items {
		k := it.typ + ":" + it.name
		key[i], typ[k] = k, it.typ
		if runs[k] == 0 || it.start.Before(first[k]) {
			first[k] = it.start
		}
		runs[k]++
	}
	if len(runs) <= core.GraphMaxNodes {
		return 0
	}
	keys := slices.Collect(maps.Keys(runs))
	slices.SortFunc(keys, func(a, b string) int {
		return cmp.Or(cmp.Compare(runs[b], runs[a]), first[a].Compare(first[b]), strings.Compare(a, b))
	})
	into := map[string]string{}
	for _, k := range keys[core.GraphMaxNodes:] {
		into[k] = typ[k] + ":other " + typ[k]
		took[into[k]]++
	}
	// A kept step really named "other <type>" shares its key with that type's fold: it joins the fold, and counts in it.
	for _, k := range keys[:core.GraphMaxNodes] {
		if took[k] > 0 {
			into[k] = k
			took[k]++
		}
	}
	for i := range key {
		key[i] = cmp.Or(into[key[i]], key[i])
	}
	return len(into)
}

// p95 is the nearest-rank 95th percentile of ms, which it sorts; 0 for none.
func p95(ms []int64) int64 {
	if len(ms) == 0 {
		return 0
	}
	slices.Sort(ms)
	return ms[int(math.Ceil(0.95*float64(len(ms))))-1]
}
