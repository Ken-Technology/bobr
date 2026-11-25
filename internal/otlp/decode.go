// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package otlp takes in OTLP trace exports from apps that call AI vendors without bobr's gateway, and turns
// each leaf model-call span into one untrusted ledger row with source otel. Families of span attributes
// (bobr.*, gen_ai.*, ...) each say whether a span is a model call and where its row fields are, as data.
package otlp

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"strconv"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	coltracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/collector/trace/v1"
	commonpb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/common/v1"
	tracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/trace/v1"
)

// Decode reads one OTLP trace export: OTLP JSON when json is true, else protobuf.
func Decode(body []byte, json bool) (*coltracepb.ExportTraceServiceRequest, error) {
	if json {
		return DecodeJSON(body)
	}
	req := &coltracepb.ExportTraceServiceRequest{}
	if err := proto.Unmarshal(body, req); err != nil {
		return nil, notExport(err)
	}
	return req, nil
}

// DecodeJSON reads OTLP JSON. OTLP JSON writes trace and span ids as hex; protojson reads bytes as base64,
// so the ids are turned into base64 before parsing.
func DecodeJSON(body []byte) (*coltracepb.ExportTraceServiceRequest, error) {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var tree any
	if err := dec.Decode(&tree); err != nil {
		return nil, notExport(err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, notExport(errors.New("more than one JSON value"))
	}
	hexIDsToBase64(tree)
	b, err := json.Marshal(tree)
	if err != nil {
		return nil, notExport(err)
	}
	req := &coltracepb.ExportTraceServiceRequest{}
	if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(b, req); err != nil {
		return nil, notExport(err)
	}
	return req, nil
}

func notExport(err error) error { return fmt.Errorf("the body is not an OTLP trace export: %w", err) }

// idKeys are the JSON keys whose values OTLP JSON writes as hex, in both of the names protojson reads.
var idKeys = map[string]bool{"traceId": true, "spanId": true, "parentSpanId": true,
	"trace_id": true, "span_id": true, "parent_span_id": true}

// hexIDsToBase64 walks a decoded JSON tree and turns every id written as 32 or 16 hex characters into the
// standard base64 of its bytes, in place. "" stays "".
func hexIDsToBase64(v any) {
	switch v := v.(type) {
	case map[string]any:
		for k, x := range v {
			if s, ok := x.(string); ok && idKeys[k] && (len(s) == 32 || len(s) == 16) {
				if b, err := hex.DecodeString(s); err == nil {
					v[k] = base64.StdEncoding.EncodeToString(b)
				}
				continue
			}
			hexIDsToBase64(x)
		}
	case []any:
		for _, x := range v {
			hexIDsToBase64(x)
		}
	}
}

// Span is one OTLP span, as the engine reads it.
type Span struct {
	Name                      string
	Kind                      int32
	TraceID, SpanID, ParentID string // lowercase hex; ParentID "" for a root span
	Start, End                time.Time
	Error                     bool  // status code ERROR
	Attrs                     Attrs // the resource's attributes, then the span's over them

	raw *tracepb.Span // what check reads
}

// Attrs holds attribute values as text: a string as is, a bool "true" or "false", an int in decimal,
// a double by strconv.FormatFloat(v, 'g', -1, 64), bytes in standard base64, an array or a key-value
// list as JSON (an array of the converted values, an object of them: strings and bytes as JSON strings,
// bools, ints and finite doubles as JSON literals).
type Attrs map[string]string

const maxAttrs = 512 // attributes read per span, and per resource

// spanCount is the number of spans in an export, counted without reading them.
func spanCount(req *coltracepb.ExportTraceServiceRequest) int {
	n := 0
	for _, rs := range req.GetResourceSpans() {
		for _, ss := range rs.GetScopeSpans() {
			n += len(ss.GetSpans())
		}
	}
	return n
}

// spans lists the spans of an export with their resource's attributes. It reads at most maxAttrs
// attributes of each resource and of each span, in the order they come.
func spans(req *coltracepb.ExportTraceServiceRequest) []Span {
	out := make([]Span, 0, spanCount(req))
	for _, rs := range req.GetResourceSpans() {
		res := Attrs{}
		addAttrs(res, rs.GetResource().GetAttributes())
		for _, ss := range rs.GetScopeSpans() {
			for _, sp := range ss.GetSpans() {
				a := make(Attrs, len(res)+min(len(sp.GetAttributes()), maxAttrs))
				maps.Copy(a, res)
				addAttrs(a, sp.GetAttributes())
				s := Span{
					Name:    sp.GetName(),
					Kind:    int32(sp.GetKind()),
					Start:   unixNano(sp.GetStartTimeUnixNano()),
					End:     unixNano(sp.GetEndTimeUnixNano()),
					Error:   sp.GetStatus().GetCode() == tracepb.Status_STATUS_CODE_ERROR,
					Attrs:   a,
					raw:     sp,
					TraceID: hex.EncodeToString(sp.GetTraceId()),
					SpanID:  hex.EncodeToString(sp.GetSpanId()),
				}
				if !allZero(sp.GetParentSpanId()) {
					s.ParentID = hex.EncodeToString(sp.GetParentSpanId())
				}
				out = append(out, s)
			}
		}
	}
	return out
}

// addAttrs reads at most maxAttrs attributes into a, over what a holds.
func addAttrs(a Attrs, kvs []*commonpb.KeyValue) {
	for _, kv := range kvs[:min(len(kvs), maxAttrs)] {
		if kv.GetKey() == "" {
			continue
		}
		if v, ok := text(kv.GetValue()); ok {
			a[kv.GetKey()] = v
		}
	}
}

// text is an attribute value as Attrs holds it; false for an empty value.
func text(v *commonpb.AnyValue) (string, bool) {
	switch x := v.GetValue().(type) {
	case *commonpb.AnyValue_StringValue:
		return x.StringValue, true
	case *commonpb.AnyValue_BoolValue:
		return strconv.FormatBool(x.BoolValue), true
	case *commonpb.AnyValue_IntValue:
		return strconv.FormatInt(x.IntValue, 10), true
	case *commonpb.AnyValue_DoubleValue:
		return strconv.FormatFloat(x.DoubleValue, 'g', -1, 64), true
	case *commonpb.AnyValue_BytesValue:
		return base64.StdEncoding.EncodeToString(x.BytesValue), true
	case *commonpb.AnyValue_ArrayValue, *commonpb.AnyValue_KvlistValue:
		b, err := json.Marshal(jsonValue(v))
		if err != nil {
			return "", false
		}
		return string(b), true
	}
	return "", false
}

// jsonValue is an attribute value as a JSON value, for arrays and key-value lists.
func jsonValue(v *commonpb.AnyValue) any {
	switch x := v.GetValue().(type) {
	case *commonpb.AnyValue_StringValue:
		return x.StringValue
	case *commonpb.AnyValue_BoolValue:
		return x.BoolValue
	case *commonpb.AnyValue_IntValue:
		return x.IntValue
	case *commonpb.AnyValue_DoubleValue:
		if math.IsNaN(x.DoubleValue) || math.IsInf(x.DoubleValue, 0) {
			return strconv.FormatFloat(x.DoubleValue, 'g', -1, 64)
		}
		return x.DoubleValue
	case *commonpb.AnyValue_BytesValue:
		return base64.StdEncoding.EncodeToString(x.BytesValue)
	case *commonpb.AnyValue_ArrayValue:
		out := make([]any, 0, len(x.ArrayValue.GetValues()))
		for _, e := range x.ArrayValue.GetValues() {
			out = append(out, jsonValue(e))
		}
		return out
	case *commonpb.AnyValue_KvlistValue:
		out := make(map[string]any, len(x.KvlistValue.GetValues()))
		for _, kv := range x.KvlistValue.GetValues() {
			out[kv.GetKey()] = jsonValue(kv.GetValue())
		}
		return out
	}
	return nil
}

// unixNano is a span time; check has refused times that do not fit an int64.
func unixNano(ns uint64) time.Time {
	if ns > math.MaxInt64 {
		return time.Time{}
	}
	return time.Unix(0, int64(ns)).UTC()
}

func allZero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}

// check returns "" for a span the engine can map, else why not ("trace id must be 16 bytes, not 8"):
// a 16-byte trace id and an 8-byte span id, neither all zero; a parent of 0 or 8 bytes; a start
// time above 0 and an end not before it.
func check(s *tracepb.Span) string {
	switch t, id, p := s.GetTraceId(), s.GetSpanId(), s.GetParentSpanId(); {
	case len(t) != 16:
		return fmt.Sprintf("trace id must be 16 bytes, not %d", len(t))
	case allZero(t):
		return "trace id must not be all zero"
	case len(id) != 8:
		return fmt.Sprintf("span id must be 8 bytes, not %d", len(id))
	case allZero(id):
		return "span id must not be all zero"
	case len(p) != 0 && len(p) != 8:
		return fmt.Sprintf("parent span id must be 0 or 8 bytes, not %d", len(p))
	}
	switch start, end := s.GetStartTimeUnixNano(), s.GetEndTimeUnixNano(); {
	case start == 0:
		return "start time must be above 0"
	case start > math.MaxInt64 || end > math.MaxInt64:
		return "start and end times must be before the year 2262"
	case end < start:
		return "end time must not be before the start time"
	}
	return ""
}
