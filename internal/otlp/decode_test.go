// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import (
	"bytes"
	"encoding/hex"
	"os"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"

	coltracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/collector/trace/v1"
	commonpb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/common/v1"
	tracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/trace/v1"
)

func readFixture(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("../../examples/otel/fixtures/genai-chat.json")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// OTLP JSON's hex ids decode to their bytes, and the message is the same as its protobuf form.
func TestDecodeJSONHexIDs(t *testing.T) {
	req, err := DecodeJSON(readFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	sp := req.GetResourceSpans()[0].GetScopeSpans()[0].GetSpans()
	if len(sp) != 2 {
		t.Fatalf("%d spans, want 2", len(sp))
	}
	wantTrace, _ := hex.DecodeString("5b8efff798038103d269b633813fc60c")
	if !bytes.Equal(sp[1].GetTraceId(), wantTrace) || hex.EncodeToString(sp[1].GetSpanId()) != "eee19b7ec3c1b174" ||
		hex.EncodeToString(sp[1].GetParentSpanId()) != "eee19b7ec3c1b173" || len(sp[0].GetParentSpanId()) != 0 {
		t.Fatalf("ids: trace %x span %x parent %x, root parent %x", sp[1].GetTraceId(), sp[1].GetSpanId(),
			sp[1].GetParentSpanId(), sp[0].GetParentSpanId())
	}
	b, err := proto.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Decode(b, false)
	if err != nil || !proto.Equal(req, again) {
		t.Fatalf("protobuf round trip: %v, equal %v", err, proto.Equal(req, again))
	}
	// Upper-case hex reads too, and the snake_case names protojson also accepts.
	upper := strings.Replace(string(readFixture(t)), `"traceId": "5b8efff798038103d269b633813fc60c"`,
		`"trace_id": "5B8EFFF798038103D269B633813FC60C"`, 1)
	req2, err := DecodeJSON([]byte(upper))
	if err != nil || !bytes.Equal(req2.GetResourceSpans()[0].GetScopeSpans()[0].GetSpans()[0].GetTraceId(), wantTrace) {
		t.Fatalf("upper-case snake_case trace id: %v", err)
	}
}

// A body that is not an export answers the "not an OTLP trace export" error, in JSON and in protobuf.
func TestDecodeRefusesGarbage(t *testing.T) {
	for name, c := range map[string]struct {
		body []byte
		json bool
	}{
		"resourceSpans a number": {[]byte(`{"resourceSpans": 3}`), true},
		"two JSON values":        {[]byte(`{} {}`), true},
		"not JSON":               {[]byte(`resourceSpans`), true},
		"bytes as protobuf":      {bytes.Repeat([]byte{0xff}, 16), false},
		"bad wire type":          {[]byte("not a protobuf"), false},
	} {
		if _, err := Decode(c.body, c.json); err == nil || !strings.HasPrefix(err.Error(), "the body is not an OTLP trace export: ") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func kv(key string, v *commonpb.AnyValue) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: key, Value: v}
}

func str(s string) *commonpb.AnyValue {
	return &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: s}}
}

// Attribute values read as text by type, the span's over its resource's, and ids as lowercase hex.
func TestSpansAttrs(t *testing.T) {
	req, err := DecodeJSON(readFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	sp := req.GetResourceSpans()[0].GetScopeSpans()[0].GetSpans()[1]
	sp.Attributes = append(sp.Attributes,
		kv("b", &commonpb.AnyValue{Value: &commonpb.AnyValue_BoolValue{BoolValue: true}}),
		kv("raw", &commonpb.AnyValue{Value: &commonpb.AnyValue_BytesValue{BytesValue: []byte{1, 2, 3}}}),
		kv("kv", &commonpb.AnyValue{Value: &commonpb.AnyValue_KvlistValue{KvlistValue: &commonpb.KeyValueList{
			Values: []*commonpb.KeyValue{kv("input", &commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: 7}})}}}}),
		kv("service.name", str("checkout")),
	)
	const secret = "secret 7731"
	sp.Status = &tracepb.Status{Code: tracepb.Status_STATUS_CODE_ERROR, Message: secret}
	list := spans(req)
	if len(list) != 2 {
		t.Fatalf("%d spans", len(list))
	}
	s := list[1]
	for k, want := range map[string]string{
		"gen_ai.usage.input_tokens":      "1200",
		"gen_ai.usage.cost":              "0.0021",
		"gen_ai.response.finish_reasons": `["stop"]`,
		"b":                              "true",
		"raw":                            "AQID",
		"kv":                             `{"input":7}`,
		"service.name":                   "checkout", // the span's over the resource's
	} {
		if s.Attrs[k] != want {
			t.Errorf("%s = %q, want %q", k, s.Attrs[k], want)
		}
	}
	if list[0].Attrs["service.name"] != "shop-api" {
		t.Errorf("resource service.name on span 0: %q", list[0].Attrs["service.name"])
	}
	if s.TraceID != "5b8efff798038103d269b633813fc60c" || s.SpanID != "eee19b7ec3c1b174" || s.ParentID != "eee19b7ec3c1b173" ||
		list[0].ParentID != "" || !s.Error || s.Kind != 3 || s.End.Sub(s.Start).Milliseconds() != 1200 {
		t.Errorf("span: %+v", s)
	}
	for k, v := range s.Attrs {
		if strings.Contains(v, secret) {
			t.Errorf("the status message reached attribute %s", k)
		}
	}
}

// Only the first 512 attributes of a span are read.
func TestSpansAttrLimit(t *testing.T) {
	sp := &tracepb.Span{}
	for i := range 600 {
		sp.Attributes = append(sp.Attributes, kv("a"+strings.Repeat("x", i), str("v")))
	}
	list := spans(wrap(sp))
	if n := len(list[0].Attrs); n != 512 {
		t.Fatalf("%d attributes read, want 512", n)
	}
}

// check names why a span cannot be mapped.
func TestCheck(t *testing.T) {
	good := func() *tracepb.Span {
		return &tracepb.Span{TraceId: bytes.Repeat([]byte{1}, 16), SpanId: bytes.Repeat([]byte{2}, 8),
			StartTimeUnixNano: 1767225600000000000, EndTimeUnixNano: 1767225601200000000}
	}
	if why := check(good()); why != "" {
		t.Fatalf("good span: %s", why)
	}
	for want, change := range map[string]func(*tracepb.Span){
		"trace id must be 16 bytes, not 8":           func(s *tracepb.Span) { s.TraceId = s.TraceId[:8] },
		"trace id must not be all zero":              func(s *tracepb.Span) { s.TraceId = make([]byte, 16) },
		"span id must be 8 bytes, not 0":             func(s *tracepb.Span) { s.SpanId = nil },
		"span id must not be all zero":               func(s *tracepb.Span) { s.SpanId = make([]byte, 8) },
		"parent span id must be 0 or 8 bytes, not 4": func(s *tracepb.Span) { s.ParentSpanId = []byte{1, 2, 3, 4} },
		"start time must be above 0":                 func(s *tracepb.Span) { s.StartTimeUnixNano = 0 },
		"end time must not be before the start time": func(s *tracepb.Span) { s.EndTimeUnixNano = 1 },
		"start and end times must be before the year 2262": func(s *tracepb.Span) {
			s.EndTimeUnixNano = 1 << 63
		},
	} {
		s := good()
		change(s)
		if got := check(s); got != want {
			t.Errorf("check: %q, want %q", got, want)
		}
	}
}

// wrap puts spans in one export, under one resource and scope.
func wrap(sps ...*tracepb.Span) *coltracepb.ExportTraceServiceRequest {
	return &coltracepb.ExportTraceServiceRequest{ResourceSpans: []*tracepb.ResourceSpans{{
		ScopeSpans: []*tracepb.ScopeSpans{{Spans: sps}},
	}}}
}

// scan counts the same spans and objects in an export's JSON and in its protobuf, without decoding either.
func TestScanCounts(t *testing.T) {
	js, err := scan(readFixture(t), true)
	if err != nil {
		t.Fatal(err)
	}
	req, err := DecodeJSON(readFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	b, err := proto.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	pb, err := scan(b, false)
	if err != nil {
		t.Fatal(err)
	}
	if js.spans != 2 || pb.spans != 2 || js.objects != pb.objects || js.objects < 30 {
		t.Fatalf("JSON %d spans %d objects, protobuf %d spans %d objects", js.spans, js.objects, pb.spans, pb.objects)
	}

	for body, want := range map[string]shape{
		`{"a":"{[\"x","b":[]}`:                                             {objects: 1},
		`{"spans":[{},{"spans":"x"}],"x":["a","b"]}`:                       {spans: 2, objects: 5},
		`{"resourceSpans":[{"scopeSpans":[{"spans" : [{"name":"[{"}]}]}]}`: {spans: 1, objects: 4},
		`{"x":[{"spans":1},[{}]]}`:                                         {objects: 3},
	} {
		got, err := scan([]byte(body), true)
		if err != nil || got.spans != want.spans || got.objects != want.objects {
			t.Errorf("%s: %d spans %d objects %v, want %d %d", body, got.spans, got.objects, err, want.spans, want.objects)
		}
	}
	// An id key or value written with escapes reads as what the escapes say.
	got, err := scan([]byte(`{"traceId" : "5B8EFFF798038103D269B633813FC60C","name":"5b8efff798038103"}`), true)
	if err != nil || string(got.body) != `{"traceId" : "W47/95gDgQPSabYzgT/GDA==","name":"5b8efff798038103"}` {
		t.Fatalf("escaped id: %s %v", got.body, err)
	}
}

// A body of more than 1,000,000 objects is refused before it is decoded: 2 MB of empty messages decode into
// about 100 MB, and 64 MiB of them into more than 3 GB.
func TestDecodeObjectLimit(t *testing.T) {
	var pb []byte
	for range maxObjects {
		pb = protowire.AppendTag(pb, 1, protowire.BytesType)
		pb = protowire.AppendVarint(pb, 0)
	}
	js := []byte(`{"resourceSpans":[{}` + strings.Repeat(`,{}`, maxObjects-1) + `]}`)
	for name, c := range map[string]struct {
		body []byte
		json bool
	}{"protobuf": {pb, false}, "JSON": {js, true}} {
		_, err := Decode(c.body, c.json)
		if err == nil || err.Error() != "a request holds at most 1,000,000 OTLP objects (spans, events, links, "+
			"attributes and their values); this one holds 1000001; send smaller batches" {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A list of strings counts each string.
	ids := []byte(`{"resourceSpans":[{"resource":{"entityRefs":[{"idKeys":[""` + strings.Repeat(`,""`, maxObjects) + `]}]}}]}`)
	if _, err := Decode(ids, true); err == nil || !strings.Contains(err.Error(), "send smaller batches") {
		t.Errorf("a long string list: %v", err)
	}
	// Nesting deeper than the decoders read is refused by the scan.
	deep := []byte(strings.Repeat("[", 10001) + strings.Repeat("]", 10001))
	if _, err := Decode(deep, true); err == nil || !strings.HasPrefix(err.Error(), "the body is not an OTLP trace export: ") {
		t.Errorf("too deep: %v", err)
	}
}

// OTLP JSON is read without a tree of the whole body: a list of 100,000 numbers in an unknown field costs a
// few allocations, not one or more per number.
func TestDecodeJSONHoldsNoTree(t *testing.T) {
	body := []byte(`{"x":[0` + strings.Repeat(`,0`, 100_000) + `],"resourceSpans":[]}`)
	allocs := testing.AllocsPerRun(1, func() {
		if _, err := DecodeJSON(body); err != nil {
			t.Fatal(err)
		}
	})
	if allocs > 100 {
		t.Fatalf("%v allocations", allocs)
	}
}
