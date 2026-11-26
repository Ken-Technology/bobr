// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import (
	"maps"
	"testing"

	coltracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/collector/trace/v1"
	commonpb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/common/v1"
	resourcepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/resource/v1"
	tracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/trace/v1"
)

// walk lists the spans spans() lists, index by index, with the resource's and the span's own attributes,
// which together are the span's Attrs.
func TestWalkOrder(t *testing.T) {
	kv := func(k, v string) *commonpb.KeyValue {
		return &commonpb.KeyValue{Key: k, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: v}}}
	}
	req := &coltracepb.ExportTraceServiceRequest{}
	n := 0
	for r := range 2 {
		rs := &tracepb.ResourceSpans{Resource: &resourcepb.Resource{Attributes: []*commonpb.KeyValue{
			kv("service.name", string(rune('a'+r))), kv("shared", "resource")}}}
		for range 2 {
			ss := &tracepb.ScopeSpans{}
			for range 2 {
				n++
				ss.Spans = append(ss.Spans, &tracepb.Span{Name: string(rune('0' + n)),
					Attributes: []*commonpb.KeyValue{kv("shared", "span"), kv("n", string(rune('0'+n)))}})
			}
			rs.ScopeSpans = append(rs.ScopeSpans, ss)
		}
		req.ResourceSpans = append(req.ResourceSpans, rs)
	}
	raws, resources, owns := walk(req)
	want := spans(req)
	if len(raws) != 8 || len(want) != 8 || len(resources) != 8 || len(owns) != 8 {
		t.Fatalf("walk %d %d %d, spans() %d, want 8", len(raws), len(resources), len(owns), len(want))
	}
	for i, w := range want {
		s := &spanIn{resource: resources[i], own: owns[i]}
		if raws[i] != w.raw || !maps.Equal(s.attrs(), w.Attrs) || s.attr("shared") != "span" ||
			resources[i]["service.name"] != string(rune('a'+i/4)) || len(owns[i]) != 2 {
			t.Errorf("span %d: %s %v %v, spans() %s %v", i, raws[i].GetName(), resources[i], owns[i], w.Name, w.Attrs)
		}
	}
}
