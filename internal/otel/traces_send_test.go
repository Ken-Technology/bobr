// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otel

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/otel/oteltest"
	coltracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/collector/trace/v1"
	tracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/trace/v1"
)

// CallSpans builds a trace's gateway call as replay does: the same ids and attributes, bobr.call_id on each span,
// and nothing for a row bobr did not write.
func TestCallSpansMatchReplay(t *testing.T) {
	e, _, _ := newTestExporter(t, nil, nil)
	r1 := okRow(testCall, 1)
	r1.Status, r1.ErrorKind, r1.HTTPStatus, r1.TraceID, r1.ParentSpanID = "error", core.ErrServer, 500, testTrace, testParent
	r2 := okRow("0195f0a8-7c3e-7000-8000-000000000002", 2)
	r2.StartedAt, r2.FellBack, r2.TraceID, r2.ParentSpanID, r2.Vendor = t0.Add(time.Second), true, testTrace, testParent, "fake-b"
	app := okRow("0195f0a8-7c3e-7000-8000-000000000003", 1)
	app.CallID, app.Source, app.TraceID = app.ID, core.SourceOTel, testTrace

	rs, err := e.CallSpans(context.Background(), "demo", core.ContentNone, false, []core.CallRow{r2, app, r1})
	if err != nil || rs == nil {
		t.Fatalf("CallSpans: %v %v", rs, err)
	}
	got := rs.GetScopeSpans()[0].GetSpans()
	want := BuildSpans(replayEnd("demo", []core.CallRow{r1, r2}), SpanInput{Vendors: testVendors})
	if len(got) != 3 || len(want) != 3 {
		t.Fatalf("%d spans, want 3 (replay builds %d)", len(got), len(want))
	}
	for i := range want {
		if !bytes.Equal(got[i].SpanId, want[i].SpanId) || !bytes.Equal(got[i].ParentSpanId, want[i].ParentSpanId) ||
			!bytes.Equal(got[i].TraceId, want[i].TraceId) {
			t.Errorf("span %d: %x/%x, replay %x/%x", i, got[i].SpanId, got[i].ParentSpanId, want[i].SpanId, want[i].ParentSpanId)
		}
		g, w := attrsOf(got[i]), attrsOf(want[i])
		if len(g) != len(w) {
			t.Errorf("span %d: %d attributes, replay %d", i, len(g), len(w))
		}
		wantAttrs(t, got[i].Name, g, w)
		if g["bobr.call_id"] != testCall {
			t.Errorf("span %d: bobr.call_id %v", i, g["bobr.call_id"])
		}
	}
	if res := attrsOf(&tracepb.Span{Attributes: rs.GetResource().GetAttributes()}); res[AttrServiceName] != "bobr" || res["bobr.project"] != "demo" {
		t.Errorf("resource %v", res)
	}

	// ref puts the capture reference on each attempt span; legacy adds the older names there.
	rs, _ = e.CallSpans(context.Background(), "demo", core.ContentRef, true, []core.CallRow{r1, r2})
	a := attrsOf(rs.GetScopeSpans()[0].GetSpans()[2])
	if a["gen_ai.input.messages_ref"] != "/admin/v1/calls/"+testCall+"/capture" || a[attrLegacySystem] == nil {
		t.Errorf("attempt span with ref and legacy: %v", a)
	}
	if rs, err := e.CallSpans(context.Background(), "demo", core.ContentRef, false, []core.CallRow{app}); rs != nil || err != nil {
		t.Errorf("an otel row alone: %v %v, want nil", rs, err)
	}
}

func TestTargetRefusals(t *testing.T) {
	e, _, _ := newTestExporter(t, map[string]core.ExporterSpec{
		"off":   {Endpoint: "http://127.0.0.1:9/v1/traces", Disabled: true},
		"local": {Endpoint: "http://127.0.0.1:9/v1/traces", Content: core.ContentFull, Legacy: true},
		"plain": {Endpoint: "http://127.0.0.1:9/v1/traces"},
	}, nil)
	if _, _, err := e.Target("demo", "nope"); !errors.Is(err, core.ErrNotFound) || err.Error() != `exporter "nope" does not exist` {
		t.Errorf("unknown: %v", err)
	}
	_, _, err := e.Target("demo", "off")
	if !errors.Is(err, core.ErrInvalid) || err.Error() != `exporter "off" is disabled; enable it with bobr otel exporter set first` {
		t.Errorf("disabled: %v", err)
	}
	if _, err := e.Send(context.Background(), "demo", "off", &coltracepb.ExportTraceServiceRequest{}); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("Send to a disabled exporter: %v", err)
	}
	if c, legacy, err := e.Target("demo", "local"); c != core.ContentFull || !legacy || err != nil {
		t.Errorf("local: %q %v %v", c, legacy, err)
	}
	if c, legacy, err := e.Target("demo", "plain"); c != core.ContentRef || legacy || err != nil {
		t.Errorf("plain: %q %v %v, want ref", c, legacy, err)
	}
}

// 1,100 spans of one request go out in three POSTs of at most 512.
func TestSendBatches(t *testing.T) {
	rcv := oteltest.Start(t)
	e, _, _ := newTestExporter(t, map[string]core.ExporterSpec{"local": {Endpoint: rcv.URL}}, nil)
	trace := []byte("0123456789abcdef")
	spans := make([]*tracepb.Span, 1100)
	for i := range spans {
		spans[i] = &tracepb.Span{TraceId: trace, SpanId: []byte{0, 0, 0, 0, 0, 0, byte(i >> 8), byte(i)}, Name: "step",
			StartTimeUnixNano: uint64(t0.UnixNano()), EndTimeUnixNano: uint64(t0.UnixNano())}
	}
	req := &coltracepb.ExportTraceServiceRequest{ResourceSpans: []*tracepb.ResourceSpans{
		{ScopeSpans: []*tracepb.ScopeSpans{{Spans: spans}}}}}
	n, err := e.Send(context.Background(), "demo", "local", req)
	if n != 1100 || err != nil {
		t.Fatalf("Send: %d %v", n, err)
	}
	reqs := rcv.Requests()
	if len(reqs) != 3 || reqs[0].Spans != 512 || reqs[1].Spans != 512 || reqs[2].Spans != 76 {
		t.Fatalf("%d POSTs: %+v", len(reqs), reqs)
	}
	if len(rcv.Spans()) != 1100 {
		t.Fatalf("the receiver holds %d spans", len(rcv.Spans()))
	}
	rcv.Answer(500)
	if n, err := e.Send(context.Background(), "demo", "local", req); n != 0 || err == nil {
		t.Fatalf("a failing exporter: %d %v", n, err)
	}
}
