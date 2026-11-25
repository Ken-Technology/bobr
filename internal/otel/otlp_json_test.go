// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otel

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/otel/oteltest"
	coltracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/collector/trace/v1"
	tracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/trace/v1"
)

func TestEncodeJSON(t *testing.T) {
	e, _, _ := newTestExporter(t, nil, nil)
	end := okEnd()
	spans := BuildSpans(end, SpanInput{Vendors: testVendors})
	spans[1].Status = &tracepb.Status{Code: tracepb.Status_STATUS_CODE_ERROR, Message: "the vendor said <no>"}
	linkTrace, _ := hex.DecodeString("0af7651916cd43dd8448eb211c80319c")
	linkSpan, _ := hex.DecodeString("b7ad6b7169203331")
	spans[1].Links = []*tracepb.Span_Link{{TraceId: linkTrace, SpanId: linkSpan}}
	batch := e.batchFor("demo", core.ExporterSpec{}, spans)

	b, err := encodeJSON(&coltracepb.ExportTraceServiceRequest{ResourceSpans: []*tracepb.ResourceSpans{batch}})
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	got := jsonObjects(jsonObjects(jsonObjects(doc["resourceSpans"])[0]["scopeSpans"])[0]["spans"])
	if len(got) != 2 {
		t.Fatalf("%d spans: %s", len(got), b)
	}
	call, attempt := got[0], got[1]
	ids := map[string][2]any{
		"call traceId":         {call["traceId"], testTrace},
		"call spanId":          {call["spanId"], hex.EncodeToString(spans[0].SpanId)},
		"call parentSpanId":    {call["parentSpanId"], testParent},
		"attempt parentSpanId": {attempt["parentSpanId"], hex.EncodeToString(spans[0].SpanId)},
		"attempt spanId":       {attempt["spanId"], hex.EncodeToString(spans[1].SpanId)},
		"link traceId":         {jsonObjects(attempt["links"])[0]["traceId"], "0af7651916cd43dd8448eb211c80319c"},
		"link spanId":          {jsonObjects(attempt["links"])[0]["spanId"], "b7ad6b7169203331"},
	}
	for what, v := range ids {
		if v[0] != v[1] {
			t.Errorf("%s = %v, want %v", what, v[0], v[1])
		}
	}
	status, _ := attempt["status"].(map[string]any)
	if call["kind"] != json.Number("2") || attempt["kind"] != json.Number("3") || status["code"] != json.Number("2") ||
		status["message"] != "the vendor said <no>" {
		t.Errorf("kind %v and %v, status %v: want integers", call["kind"], attempt["kind"], attempt["status"])
	}
	if _, ok := call["startTimeUnixNano"].(string); !ok {
		t.Errorf("startTimeUnixNano %v (%T), want a string", call["startTimeUnixNano"], call["startTimeUnixNano"])
	}

	// Through the receiver's JSON path, the same spans as the protobuf encoding.
	pb, js := oteltest.Start(t), oteltest.Start(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, to := range []core.ExporterSpec{{Endpoint: pb.URL}, {Endpoint: js.URL, Protocol: core.ProtocolJSON}} {
		if status, _, err := e.export(ctx, to, nil, batch); err != nil || status != 200 {
			t.Fatalf("export %s: %d %v", to.Protocol, status, err)
		}
	}
	if r := js.Requests(); len(r) != 1 || r[0].ContentType != "application/json" || !r[0].Gzip {
		t.Errorf("JSON request %+v", r)
	}
	if p, j := pb.Spans(), js.Spans(); len(p) != 2 || !reflect.DeepEqual(p, j) {
		t.Errorf("protobuf spans %+v\nJSON spans %+v", p, j)
	}
}
