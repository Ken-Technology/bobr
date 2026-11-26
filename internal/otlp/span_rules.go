// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The trace store's rules: sensitivity, sampling, limits and the time window. Observability task 43 fills it.

// spanSensitivity sets s.sensitive on each span of list (every span that passed the check, in
// request order) before the row step. A span is sensitive when ownSensitive says so, or when a
// parent of it is: in the request at any depth, or already stored (one SensitiveSpans read for
// the request). The rule runs downward only: a sensitive child leaves its parent as it is.
func (in *Ingester) spanSensitivity(ctx context.Context, project string, snap *core.Snapshot, list []*spanIn) error {
	zdr := zdrTenants(snap)
	own := make([]bool, len(list))
	idx := make(map[[2]string]int, len(list)) // (trace id, span id) to the first span of the request with them
	for j, s := range list {
		own[j] = ownSensitive(snap, project, zdr, s)
		k := [2]string{s.span.TraceID, s.span.SpanID}
		if first, ok := idx[k]; ok {
			own[first] = own[first] || own[j] // a span sent twice is sensitive when either copy is
		} else {
			idx[k] = j
		}
	}
	parent := func(j int) (int, bool) {
		p, ok := idx[[2]string{list[j].span.TraceID, list[j].span.ParentID}]
		return p, ok && list[j].span.ParentID != ""
	}

	// For each span, memoized and iterative (a chain of 10,000 spans is no deeper on the stack than one):
	// anc, whether it or a parent of it in the request is sensitive, and top, the stored parent its chain
	// starts under ("" span id when none). A parent cycle is one group: each member is sensitive when any is.
	const unseen, onPath, done = 0, 1, 2
	state, anc, top := make([]int8, len(list)), make([]bool, len(list)), make([][2]string, len(list))
	var path []int
	for j := range list {
		path = path[:0]
		x := j
		for state[x] == unseen {
			state[x] = onPath
			path = append(path, x)
			p, ok := parent(x)
			if !ok {
				anc[x] = own[x]
				if id := list[x].span.ParentID; id != "" {
					top[x] = [2]string{list[x].span.TraceID, id}
				}
				state[x] = done
				break
			}
			if state[p] == onPath { // a cycle: path from p on
				from := len(path) - 1
				for path[from] != p {
					from--
				}
				group := false
				for _, c := range path[from:] {
					group = group || own[c]
				}
				for _, c := range path[from:] {
					anc[c], state[c] = group, done
				}
				break
			}
			x = p
		}
		for i := len(path) - 1; i >= 0; i-- { // parents before children
			c := path[i]
			if state[c] == done {
				continue
			}
			p, _ := parent(c)
			anc[c], top[c], state[c] = own[c] || anc[p], top[p], done
		}
	}

	var stored map[[2]string]bool
	seen := map[[2]string]bool{}
	var keys [][2]string
	for j := range list {
		if k := top[j]; k[1] != "" && !anc[j] && !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	if len(keys) > 0 {
		readCtx, cancel := context.WithTimeout(ctx, in.o.InsertTimeout)
		var err error
		stored, err = in.st.SensitiveSpans(readCtx, project, keys)
		cancel()
		if err != nil {
			return err
		}
	}
	for j, s := range list {
		s.sensitive = anc[j] || stored[top[j]]
		if first := idx[[2]string{s.span.TraceID, s.span.SpanID}]; first != j {
			s.sensitive = s.sensitive || anc[first] || stored[top[first]]
		}
	}
	return nil
}

// operationOf answers a span's operation: its row's when it has one, else the name a row would take from the
// span's attributes (own, then the resource's): the first value nameOf keeps of the project's
// operation_attributes when set, else of bobr.operation, then ai.telemetry.functionId (every family's operation
// attributes by rank, as resolve reads them). "" when none holds one.
func operationOf(snap *core.Snapshot, s *spanIn) string {
	if s.row != nil {
		return s.row.Operation
	}
	if o := snap.Settings.Observability; o != nil && len(o.Ingest.OperationAttributes) > 0 {
		return firstName(s, o.Ingest.OperationAttributes)
	}
	for _, f := range families() {
		if n := firstName(s, f.Fields[FieldOperation]); n != "" {
			return n
		}
	}
	return ""
}

// firstName is the first value of attrs that nameOf keeps, each read as read does on the span's attributes
// (own over the resource's, the attr#key form included); "" when none.
func firstName(s *spanIn, attrs []string) string {
	for _, a := range attrs {
		name, _, _ := strings.Cut(a, "#")
		from := s.resource
		if _, ok := s.own[name]; ok {
			from = s.own
		}
		if n := nameOf(read(from, a)); n != "" {
			return n
		}
	}
	return ""
}

// tenantOf answers a span's tenant: its row's when it has one, else bobr.tenant, else
// traceloop.association.properties.customer_id (own attributes, then the resource's).
func tenantOf(s *spanIn) string {
	if s.row != nil {
		return s.row.Tenant
	}
	return cmp.Or(s.attr("bobr.tenant"), s.attr("traceloop.association.properties.customer_id"))
}

// zdrTenants is the set of tenants a privacy override requires zdr for, whatever operation or group the
// override names: a span's operation may not be registered.
func zdrTenants(snap *core.Snapshot) map[string]bool {
	out := map[string]bool{}
	for _, o := range snap.Overrides {
		if o.Tenant != "" && o.Settings.Privacy != nil && o.Settings.Privacy.ZDR {
			out[o.Tenant] = true
		}
	}
	return out
}

// ownSensitive answers rules 1 to 4 for one span: its row is sensitive, or its operation is sensitive as
// resolve decides it for a row (registered sensitive, or the snapshot cannot rule it out: not the project's,
// or an operation, group, override or settings object skipped); the settings merged for its operation (the
// project defaults when it has none registered) require zdr; an override for its tenant requires zdr (zdr is
// zdrTenants(snap)); or it carries bobr.sensitive true.
func ownSensitive(snap *core.Snapshot, project string, zdr map[string]bool, s *spanIn) bool {
	name := operationOf(snap, s)
	if (s.row != nil && s.row.Sensitive) || sensitiveOperation(snap, project, name) {
		return true
	}
	op, ok := snap.Operations[name]
	merged := snap.Settings.Defaults
	if ok {
		merged = core.MergeSettings(core.MergeSettings(snap.Settings.Defaults, snap.Groups[op.Group].Settings), op.Settings)
	}
	if merged.Privacy != nil && merged.Privacy.ZDR {
		return true
	}
	if t := tenantOf(s); t != "" && zdr[t] {
		return true
	}
	return s.attr("bobr.sensitive") == "true"
}

// filterSpans applies the trace settings to the spans that may be stored: it sets s.drop on each
// span sampling, the time window or the per-trace limit drops, in that order, and counts it once.
// The limit reads the stored counts once per request (SpanCounts), so two requests at once can pass
// it by at most one request's spans. Sampling, the window and the limit never drop a ledger row:
// the rows are written before.
func (in *Ingester) filterSpans(ctx context.Context, project string, ts core.TraceSettings, now time.Time, list []*spanIn, counts map[string]int64) error {
	rate := 1.0
	if ts.Sample != nil {
		rate = *ts.Sample
	}
	oldest, newest := now.Add(-time.Duration(ts.KeepDays)*24*time.Hour), now.Add(time.Hour)
	var ids []string         // the traces that hold spans left, in request order
	room := map[string]int{} // how many more spans each of them may store
	for _, s := range list {
		switch {
		case !SampleKeeps(s.span.TraceID, rate):
			s.drop = true
			counts[core.OutcomeSpanDroppedSampled]++
		case s.span.End.Before(oldest) || s.span.Start.After(newest):
			s.drop = true
			counts[core.OutcomeSpanDroppedTime]++
		default:
			if _, ok := room[s.span.TraceID]; !ok {
				ids, room[s.span.TraceID] = append(ids, s.span.TraceID), 0
			}
		}
	}
	if len(ids) == 0 {
		return nil
	}
	// Not the request's context alone: the rows are written, so an app that hangs up still gets its spans kept.
	readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), in.o.InsertTimeout)
	stored, err := in.st.SpanCounts(readCtx, project, ids)
	cancel()
	if err != nil {
		return err
	}
	for _, id := range ids {
		room[id] = ts.MaxSpansPerTrace - stored[id]
	}
	for _, s := range list {
		if s.drop {
			continue
		}
		if room[s.span.TraceID] <= 0 {
			s.drop = true
			counts[core.OutcomeSpanDroppedLimit]++
			continue
		}
		room[s.span.TraceID]--
	}
	return nil
}

// SampleKeeps reports whether a trace is kept at the given sample rate: rate >= 1 keeps every trace,
// rate <= 0 keeps none, else sampleValue(traceID) < rate. Task 45 writes the same function in
// internal/traces for the trace summary job, with the same hash.
func SampleKeeps(traceID string, rate float64) bool {
	switch {
	case rate >= 1:
		return true
	case rate <= 0:
		return false
	}
	return sampleValue(traceID) < rate // NaN keeps none
}

// sampleValue is the trace id's place in [0, 1), as task 06's exporter sampler computes it: the first 8
// bytes of SHA-256 of the 32-character lowercase hex trace id, as a big-endian uint64, shifted right by
// 11 (53 bits), divided by 2^53. Every process and every request agree on it.
func sampleValue(traceID string) float64 {
	sum := sha256.Sum256([]byte(traceID))
	return float64(binary.BigEndian.Uint64(sum[:8])>>11) / (1 << 53)
}

// stripSensitive clears what a sensitive span never keeps: attributes, trace metadata and event attributes.
func stripSensitive(rec *core.SpanRecord) {
	rec.Attributes, rec.TraceMetadata = nil, nil
	for i := range rec.Events {
		rec.Events[i].Attributes = nil
	}
}

// noteSpanOutcomes adds one request's trace-store outcomes to the process counters behind
// bobr_trace_spans_total.
func (in *Ingester) noteSpanOutcomes(project string, counts map[string]int64) {
	statsFor(in).add(project, counts)
}
