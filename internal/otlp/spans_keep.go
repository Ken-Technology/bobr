// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import (
	"context"
	"maps"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	coltracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/collector/trace/v1"
	tracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/trace/v1"
)

// The trace store's part of ingest (observability task 41): every span that passed the check is kept in
// spans, beside the ledger rows of its model calls. Tasks 42, 43, 44 and 50 fill span_map.go, span_rules.go,
// span_text.go and span_scores.go; none of them edits this file or ingest.go.

// spanIn is one span of a request that passed task 08's check, as the trace store's steps see it.
type spanIn struct {
	i    int   // the span's index in the request
	span *Span // task 08's view: ids, times, error. Its Attrs are set only while ingest maps the span: read attrs or attr
	// raw is the OTLP span: kind, status, events.
	raw       *tracepb.Span
	resource  Attrs         // the resource's attributes alone, one map shared by the resource's spans
	own       Attrs         // the span's own attributes alone
	m         *mapped       // a model call: the mapped span; else nil
	row       *core.CallRow // a model call whose row ledger.Normalize took; else nil
	gateway   bool          // the loop guard matched it
	ownCall   bool          // it carries bobr.call_id: bobr's own span sent back, never stored
	sensitive bool          // decided by spanSensitivity
	drop      bool          // set by filterSpans
	// captureOff is set by traceCapture: capture is off for the span's trace, so for the span.
	captureOff bool
	keep       *keepSet // capture is off for the span: the attributes it keeps; nil keeps every one
}

// attrs is the span's attributes as task 08's Span holds them: the resource's, then the span's over them. The
// request's list keeps only resource and own: 512 resource attributes copied into each of 10,000 spans at
// once would be 5 million map entries (TestIngestOneSpanAtATime).
func (s *spanIn) attrs() Attrs {
	a := make(Attrs, len(s.resource)+len(s.own))
	maps.Copy(a, s.resource)
	maps.Copy(a, s.own)
	return a
}

// attr is one attribute of the span: its own value, else its resource's; "" when neither has it.
func (s *spanIn) attr(key string) string {
	if v, ok := s.own[key]; ok {
		return v
	}
	return s.resource[key]
}

// SetMediaBox sets the box that seals trace media (task 44 calls it from wire.go).
func (in *Ingester) SetMediaBox(b core.SecretBox) { in.media = b }

// walk lists the request's spans in the order spans() reads them, each with its OTLP span and its
// resource's and its own attributes (at most maxAttrs each, through the converter spans() uses).
func walk(req *coltracepb.ExportTraceServiceRequest) (raws []*tracepb.Span, resources, owns []Attrs) {
	n := spanCount(req)
	raws, resources, owns = make([]*tracepb.Span, 0, n), make([]Attrs, 0, n), make([]Attrs, 0, n)
	for _, rs := range req.GetResourceSpans() {
		res := Attrs{}
		addAttrs(res, rs.GetResource().GetAttributes())
		for _, ss := range rs.GetScopeSpans() {
			for _, sp := range ss.GetSpans() {
				own := Attrs{}
				addAttrs(own, sp.GetAttributes())
				raws, resources, owns = append(raws, sp), append(resources, res), append(owns, own)
			}
		}
	}
	return raws, resources, owns
}

// keepSpans writes one request's spans to the trace store (step 2 of the trace ingest) and adds
// their outcomes to counts. It answers an error only when the store did not take them; then it
// adds nothing to counts.
func (in *Ingester) keepSpans(ctx context.Context, req core.IngestInput, snap *core.Snapshot,
	ts core.TraceSettings, now time.Time, list []*spanIn, counts map[string]int64) error {
	sc := map[string]int64{}
	cands := make([]*spanIn, 0, len(list))
	for _, s := range list {
		if !s.ownCall {
			cands = append(cands, s)
		}
	}
	if err := in.filterSpans(ctx, req.Project, ts, now, cands, sc); err != nil {
		return err
	}
	written, recs := make([]*spanIn, 0, len(cands)), make([]core.SpanRecord, 0, len(cands))
	allow := newKeepSet(ts.KeepAttributes)
	for _, s := range cands {
		if s.drop {
			continue
		}
		if s.captureOff {
			s.keep = allow // capture off keeps no free text: only the allowlist's attributes and name-shaped names
		}
		rec := mapSpanRecord(s)
		rec.ID, rec.Project, rec.Caller = rowID(req.Project, s.span), req.Project, req.Caller
		rec.ReceivedAt, rec.ViaGateway, rec.CaptureOff = now.UTC().Truncate(time.Microsecond), s.gateway, s.captureOff
		rec.Sensitive = s.sensitive || (s.row != nil && s.row.Sensitive)
		if rec.Sensitive {
			stripSensitive(&rec)
		}
		if s.row != nil {
			rec.CallID, rec.HasText = s.row.ID, s.row.HasCapture // its text is the row's capture, under the same id
		} else {
			has, dropped := in.keepSpanText(ctx, snap, s, &rec)
			rec.HasText = has
			if dropped {
				sc[core.OutcomeSpanTextDroppedSensitive]++
			}
		}
		written, recs = append(written, s), append(recs, rec)
	}
	n := 0
	if len(recs) > 0 {
		// Not the request's context alone: the rows are written, so an app that hangs up still gets its spans kept.
		// The store decides capture off again under each trace's lock: another request of the trace may have stored
		// a capture-off span since traceCapture read, or may store one while this request writes. A span of a trace
		// that is capture off by then goes through captureOffStored, and what is stored of the trace goes through it.
		putCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), in.o.InsertTimeout)
		var err error
		n, err = in.st.PutSpans(putCtx, recs, captureOffStored(allow))
		cancel()
		if err != nil {
			return err
		}
		sc[core.OutcomeSpanStored] += int64(n)
		sc[core.OutcomeSpanDuplicate] += int64(len(recs) - n)
	}
	in.importScores(ctx, req.Project, written, recs, n, sc)
	for o, v := range sc {
		if v != 0 {
			counts[o] += v
		}
	}
	in.noteSpanOutcomes(req.Project, sc)
	return nil
}
