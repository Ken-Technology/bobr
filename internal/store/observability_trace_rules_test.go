// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// ruleSpan is a minimal span of trace in project with span id span, ids unique across the test.
func ruleSpan(project, trace, span string, n int, sensitive bool) core.SpanRecord {
	r := minimalSpan(project, n)
	r.ID = fmt.Sprintf("0190a000-0000-7000-8000-%012x", 0x500+n)
	r.TraceID, r.SpanID, r.Sensitive = trace, span, sensitive
	return r
}

// SpanCounts counts each trace's stored spans in the project only; a trace with none is absent.
func TestSpanCounts(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	const a, b, c = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "cccccccccccccccccccccccccccccccc"
	in := []core.SpanRecord{
		ruleSpan("p", a, "0000000000000001", 1, false), ruleSpan("p", a, "0000000000000002", 2, false),
		ruleSpan("p", a, "0000000000000003", 3, false), ruleSpan("p", b, "0000000000000001", 4, false),
		ruleSpan("q", a, "0000000000000001", 5, false), ruleSpan("q", a, "0000000000000002", 6, false),
	}
	if n, err := st.PutSpans(ctx, in, nil); err != nil || n != len(in) {
		t.Fatalf("PutSpans: %d %v", n, err)
	}
	got, err := st.SpanCounts(ctx, "p", []string{a, b, c})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]int{a: 3, b: 1}; !reflect.DeepEqual(got, want) {
		t.Fatalf("p: %v, want %v", got, want)
	}
	if got, err := st.SpanCounts(ctx, "p", nil); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("no trace ids: %v %v, want an empty map", got, err)
	}
}

// SensitiveSpans answers only the stored sensitive spans of the project among the keys.
func TestSensitiveSpans(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	const a = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const s1, s2, missing = "0000000000000001", "0000000000000002", "0000000000000009"
	in := []core.SpanRecord{
		ruleSpan("p", a, s1, 1, true), ruleSpan("p", a, s2, 2, false),
		ruleSpan("q", a, s2, 3, true), // the same ids in another project
	}
	if n, err := st.PutSpans(ctx, in, nil); err != nil || n != len(in) {
		t.Fatalf("PutSpans: %d %v", n, err)
	}
	got, err := st.SensitiveSpans(ctx, "p", [][2]string{{a, s1}, {a, s2}, {a, missing}})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[[2]string]bool{{a, s1}: true}; !reflect.DeepEqual(got, want) {
		t.Fatalf("p: %v, want %v", got, want)
	}
	if got, err := st.SensitiveSpans(ctx, "p", nil); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("no keys: %v %v, want an empty map", got, err)
	}
}

// CaptureOffTraces answers the traces of the project among the ids with a stored span with capture_off, and
// TraceSpans reads capture_off back. PutSpans stores every span of a trace with a capture-off span with capture off,
// one that came with capture on through its filter (none: no free text), and a trace with capture off in another
// project only as it came.
func TestCaptureOffTraces(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	const a, b, c = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "cccccccccccccccccccccccccccccccc"
	off := func(r core.SpanRecord) core.SpanRecord {
		r.CaptureOff = true
		return r
	}
	in := []core.SpanRecord{
		ruleSpan("p", a, "0000000000000001", 1, false), off(ruleSpan("p", a, "0000000000000002", 2, false)),
		ruleSpan("p", b, "0000000000000001", 3, false),
		off(ruleSpan("q", b, "0000000000000001", 4, false)), // trace b has capture off in another project only
	}
	if n, err := st.PutSpans(ctx, in, nil); err != nil || n != len(in) {
		t.Fatalf("PutSpans: %d %v", n, err)
	}
	got, err := st.CaptureOffTraces(ctx, "p", []string{a, b, c})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]bool{a: true}; !reflect.DeepEqual(got, want) {
		t.Fatalf("p: %v, want %v", got, want)
	}
	if got, err := st.CaptureOffTraces(ctx, "p", nil); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("no trace ids: %v %v, want an empty map", got, err)
	}
	spans, err := st.TraceSpans(ctx, "p", a)
	if err != nil || len(spans) != 2 || !spans[0].CaptureOff || !spans[1].CaptureOff || spans[0].Name != spans[0].Type ||
		spans[0].DroppedAttributes != 1 {
		t.Fatalf("TraceSpans: %+v %v, want both with capture_off, the first through the filter", spans, err)
	}
	if spans, err := st.TraceSpans(ctx, "p", b); err != nil || len(spans) != 1 || spans[0].CaptureOff {
		t.Fatalf("TraceSpans of b in p: %+v %v, want its span with capture on", spans, err)
	}
}
