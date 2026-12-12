// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package traces

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The limits of a trace summary.
const (
	maxTags          = 20   // tags a summary keeps
	maxMetadataKeys  = 50   // metadata keys a summary keeps
	maxMetadataBytes = 8192 // the sum of len(key) + len(value) over the metadata a summary keeps
	maxListValues    = 200  // values each of operations, models, names, tools, agents and failed_steps keeps
)

// Summarize builds a trace's summary from its stored spans and every ledger row with its trace id
// (any order), by requirement 1's field rules. listed is false when the trace has no span and
// no row with a parent span: a lone gateway call is not a listed trace. maxSpans is the project's
// max_spans_per_trace. Pure: it reads nothing and keeps nothing. Task 47 calls it for a stale summary.
//
// When a span of the trace was stored with capture off, the trace has capture off: its name, names, failed steps,
// tools, agents, tags and metadata come only from the spans stored with capture off, whose names ingest kept only
// when name-shaped and whose metadata only when allowlisted. A span stored before capture turned off for its trace,
// or by an older bobr, gives its type as its step's name and nothing else of those.
func Summarize(project, traceID string, spans []core.SpanRecord, rows []core.CallRow, maxSpans int, now time.Time) (s core.TraceSummary, listed bool) {
	if len(spans) == 0 && len(rows) == 0 {
		return core.TraceSummary{}, false
	}
	spans, rows = slices.Clone(spans), slices.Clone(rows)
	slices.SortFunc(spans, earlier)
	slices.SortFunc(rows, func(a, b core.CallRow) int {
		return cmp.Or(a.StartedAt.Compare(b.StartedAt), strings.Compare(a.ID, b.ID))
	})
	// byRoot is the spans the root first, then the others by start time and span id.
	byRoot := spans
	root, hasRoot := Root(spans)
	if hasRoot {
		i := slices.IndexFunc(spans, func(x core.SpanRecord) bool { return x.SpanID == root.SpanID })
		byRoot = slices.Concat(spans[i:i+1], spans[:i], spans[i+1:])
	}
	off := slices.ContainsFunc(spans, func(x core.SpanRecord) bool { return x.CaptureOff })
	kept := func(x core.SpanRecord) bool { return !off || x.CaptureOff } // its names and metadata go in the summary
	first := func(field func(core.SpanRecord) string) string {
		for _, x := range byRoot {
			if v := field(x); v != "" {
				return v
			}
		}
		return ""
	}

	s = core.TraceSummary{Project: project, TraceID: traceID, RootSpanID: root.SpanID, Spans: int64(len(spans)),
		Status: core.SpanStatusOK, UpdatedAt: now.UTC(), Metadata: map[string]string{}}
	listed = len(spans) > 0
	named := map[string]bool{} // the call ids a span names
	operations, models, names, tools, agents, failed := set{}, set{}, set{}, set{}, set{}, set{}
	var start, end time.Time
	widen := func(a, b time.Time) {
		if start.IsZero() || a.Before(start) {
			start = a
		}
		if end.IsZero() || b.After(end) {
			end = b
		}
	}
	for _, x := range spans {
		widen(x.StartedAt, x.EndedAt)
		if x.CallID != "" {
			named[x.CallID] = true
		}
		name, tool, agent := x.Name, x.Tool, x.Agent
		if !kept(x) {
			name, tool, agent = x.Type, "", ""
		}
		if x.Status == core.SpanStatusError {
			s.Errors++
			failed.add(name, tool, agent)
		}
		operations.add(x.Operation)
		models.add(x.Model)
		names.add(name)
		tools.add(tool)
		agents.add(agent)
		s.Sensitive = s.Sensitive || x.Sensitive
	}

	last := map[string]core.CallRow{} // each call's last attempt: the highest attempt, then the latest start
	unpriced := map[string]bool{}
	for _, r := range rows {
		widen(r.StartedAt, r.StartedAt.Add(time.Duration(r.LatencyMS)*time.Millisecond))
		listed = listed || r.ParentSpanID != ""
		if l, ok := last[r.CallID]; !ok || r.Attempt > l.Attempt || r.Attempt == l.Attempt && !r.StartedAt.Before(l.StartedAt) {
			last[r.CallID] = r
		}
		u := r.Usage
		s.InputTokens += u.InputTokens
		s.CacheReadTokens += u.CacheReadTokens
		s.CacheWriteTokens += u.CacheWriteTokens + u.CacheWriteLongTokens
		s.ReasoningTokens += u.ReasoningTokens
		s.OutputTokens += u.OutputTokens
		if unpricedRow(r) {
			unpriced[r.CallID] = true
		}
		operations.add(r.Operation)
		models.add(r.Model)
		s.Sensitive = s.Sensitive || r.Sensitive
	}
	for id, r := range last {
		if named[id] {
			continue // a model-call span and its row are one step
		}
		names.add(r.Operation) // a call node is a step named by its operation
		if r.Status != "ok" {
			s.Errors++
			failed.add(r.Operation)
		}
	}
	if s.Errors > 0 {
		s.Status = core.SpanStatusError
	}
	s.Calls, s.UnpricedCalls = int64(len(last)), int64(len(unpriced))
	s.CostUSD = float64(CostNanos(rows)) / 1e9
	s.StartedAt, s.EndedAt = start.UTC(), end.UTC()
	s.DurationMS = max(0, end.Sub(start).Milliseconds())

	firstOp := ""
	if len(rows) > 0 {
		firstOp = rows[0].Operation
	}
	rootName := root.Name
	if !kept(root) {
		rootName = ""
	}
	s.Name = cmp.Or(first(func(x core.SpanRecord) string {
		if !kept(x) {
			return ""
		}
		return x.TraceName
	}), rootName, firstOp)
	s.UserID = first(func(x core.SpanRecord) string { return x.UserID })
	s.Tenant = first(func(x core.SpanRecord) string { return x.Tenant })
	s.Environment = first(func(x core.SpanRecord) string { return x.Environment })
	s.Release = first(func(x core.SpanRecord) string { return x.Release })
	s.SessionID = first(func(x core.SpanRecord) string { return x.SessionID })
	for _, r := range rows {
		s.SessionID = cmp.Or(s.SessionID, r.SessionID)
	}

	tags := set{}
	metaBytes := 0
	for _, x := range byRoot {
		if !kept(x) {
			continue
		}
		for _, t := range x.Tags {
			if len(tags) < maxTags {
				tags.add(t)
			}
		}
		for _, k := range slices.Sorted(maps.Keys(x.TraceMetadata)) {
			v := x.TraceMetadata[k]
			if _, seen := s.Metadata[k]; seen || len(s.Metadata) >= maxMetadataKeys || metaBytes+len(k)+len(v) > maxMetadataBytes {
				continue
			}
			s.Metadata[k] = v
			metaBytes += len(k) + len(v)
		}
	}
	s.Tags = tags.sorted(maxTags)
	s.Operations, s.Models, s.Names = operations.sorted(maxListValues), models.sorted(maxListValues), names.sorted(maxListValues)
	s.Tools, s.Agents, s.FailedSteps = tools.sorted(maxListValues), agents.sorted(maxListValues), failed.sorted(maxListValues)
	s.Truncated = maxSpans > 0 && len(spans) >= maxSpans
	return s, listed
}

// CostNanos is the cost of rows in nano-dollars: each row's cost_usd rounded to the nano-dollar, then summed, so
// the sum equals the rows' to the nano-dollar. The store writes a summary's cost_usd from it.
func CostNanos(rows []core.CallRow) int64 {
	var nanos int64
	for _, r := range rows {
		nanos += int64(math.Round(r.CostUSD * 1e9))
	}
	return nanos
}

// unpricedRow is the Go form of spendUnpriced in internal/store/spend.go: a row that ran but has no cost.
func unpricedRow(r core.CallRow) bool {
	u := r.Usage
	return r.CostSource == core.CostNone && (u.Units > 0 ||
		u.InputTokens+u.CacheReadTokens+u.CacheWriteTokens+u.CacheWriteLongTokens+u.ReasoningTokens+u.OutputTokens > 0 ||
		r.Status == "ok" && r.CacheStatus != core.CacheHit)
}

// set is a set of non-empty strings.
type set map[string]bool

func (s set) add(values ...string) {
	for _, v := range values {
		if v != "" {
			s[v] = true
		}
	}
}

// sorted is the values in sort order, the first n of them; never nil.
func (s set) sorted(n int) []string {
	out := slices.Sorted(maps.Keys(s))
	if out == nil {
		return []string{}
	}
	return out[:min(n, len(out))]
}

// SampleKeeps reports whether a trace is kept at the sample rate: rate >= 1 keeps every trace, rate <= 0
// none, else sampleValue(traceID) < rate, where sampleValue is the first 8 bytes of SHA-256 of the
// 32-character lowercase hex trace id, as a big-endian uint64, shifted right by 11, divided by 2^53 (the
// hash of task 06's exporter sampler and task 43's span sampler, so every part agrees).
func SampleKeeps(traceID string, rate float64) bool {
	switch {
	case rate >= 1:
		return true
	case rate <= 0 || math.IsNaN(rate):
		return false
	}
	return sampleValue(traceID) < rate
}

// sampleValue is the trace id's place in [0, 1), as SampleKeeps defines it.
func sampleValue(traceID string) float64 {
	sum := sha256.Sum256([]byte(traceID))
	return float64(binary.BigEndian.Uint64(sum[:8])>>11) / (1 << 53)
}

// RefreshLimit is the most dirty marks one RefreshTraces call of the summary job takes.
const RefreshLimit = 1000

// refreshBudget bounds one round of the summary job. A test shortens it.
var refreshBudget = 4 * time.Second

// RefreshRound is one round of the job observability.traces: RefreshTraces(ctx, 1000) until it answers
// fewer than 1000, an error, or refreshBudget has passed since the round began.
func RefreshRound(ctx context.Context, st core.Store) error {
	start := time.Now()
	for {
		n, err := st.RefreshTraces(ctx, RefreshLimit)
		if err != nil || n < RefreshLimit || time.Since(start) >= refreshBudget {
			return err
		}
	}
}
