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
	"fmt"
	"iter"
	"maps"
	"math"
	"strconv"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	coltracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/collector/trace/v1"
	commonpb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/common/v1"
	tracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/trace/v1"
)

// Decode reads one OTLP trace export: OTLP JSON when json is true, else protobuf. It refuses a body of more
// than maxObjects objects before decoding it.
func Decode(body []byte, json bool) (*coltracepb.ExportTraceServiceRequest, error) {
	sh, err := scan(body, json)
	if err != nil {
		return nil, err
	}
	if sh.objects > maxObjects {
		return nil, tooManyObjects(sh.objects)
	}
	return unmarshal(sh.body, json)
}

// DecodeJSON reads OTLP JSON. OTLP JSON writes trace and span ids as hex; protojson reads bytes as base64,
// so the ids are turned into base64 before parsing.
func DecodeJSON(body []byte) (*coltracepb.ExportTraceServiceRequest, error) {
	return Decode(body, true)
}

// unmarshal decodes a body scan has read: protojson for JSON, whose ids scan turned into base64.
func unmarshal(body []byte, json bool) (*coltracepb.ExportTraceServiceRequest, error) {
	req := &coltracepb.ExportTraceServiceRequest{}
	var err error
	if json {
		err = protojson.UnmarshalOptions{DiscardUnknown: true}.Unmarshal(body, req)
	} else {
		err = proto.Unmarshal(body, req)
	}
	if err != nil {
		return nil, notExport(err)
	}
	return req, nil
}

func notExport(err error) error { return fmt.Errorf("the body is not an OTLP trace export: %w", err) }

// maxObjects is the most OTLP objects one request may hold: the request, each resource, scope, span, status,
// event, link, attribute and attribute value, and each string of a string list. scan counts them before
// anything is decoded, because decoding takes about 100 bytes an object: a 64 MiB protobuf body of empty
// messages, 64 KB gzipped, would otherwise take more than 3 GB.
const maxObjects = 1_000_000

func tooManyObjects(n int) error {
	return fmt.Errorf("a request holds at most 1,000,000 OTLP objects (spans, events, links, attributes and their values); "+
		"this one holds %d; send smaller batches", n)
}

// shape is what scan learns of a body without decoding it.
type shape struct {
	body    []byte // what to decode: the body, or for JSON a copy with its hex ids as base64
	spans   int    // the spans
	objects int    // the objects maxObjects counts
}

// errTooDeep refuses a body that nests deeper than the decoders read (they refuse it too).
var errTooDeep = notExport(fmt.Errorf("objects nest deeper than %d levels", protowire.DefaultRecursionLimit))

// scan reads an OTLP body once without decoding it: it counts the spans and the objects, and in JSON turns
// every hex id into base64. It checks no syntax but the nesting depth; the decoder checks the rest after it,
// so the counts of a body that does not decode do not matter.
func scan(body []byte, json bool) (shape, error) {
	if json {
		return scanJSON(body)
	}
	sh := shape{body: body}
	err := scanProto(body, exportDesc, &sh, 0)
	return sh, err
}

var (
	exportDesc   = (&coltracepb.ExportTraceServiceRequest{}).ProtoReflect().Descriptor()
	spanFullName = (&tracepb.Span{}).ProtoReflect().Descriptor().FullName()
)

// scanProto counts into sh the objects and spans in b, the protobuf form of one message of type md: the
// message, the messages in it and the items of its other lists. Bytes it cannot read end their message's
// count; proto.Unmarshal refuses them.
func scanProto(b []byte, md protoreflect.MessageDescriptor, sh *shape, depth int) error {
	if depth > protowire.DefaultRecursionLimit {
		return errTooDeep
	}
	sh.objects++
	if md.FullName() == spanFullName {
		sh.spans++
	}
	fields := md.Fields()
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return nil
		}
		b = b[n:]
		fd := fields.ByNumber(num)
		if fd != nil && fd.Message() != nil && typ == protowire.BytesType {
			v, n := protowire.ConsumeBytes(b)
			if n < 0 {
				return nil
			}
			if err := scanProto(v, fd.Message(), sh, depth+1); err != nil {
				return err
			}
			b = b[n:]
			continue
		}
		if fd != nil && fd.IsList() {
			sh.objects++
		}
		if n = protowire.ConsumeFieldValue(num, typ, b); n < 0 {
			return nil
		}
		b = b[n:]
	}
	return nil
}

// idKeys are the JSON keys whose values OTLP JSON writes as hex, in both of the names protojson reads.
var idKeys = map[string]bool{"traceId": true, "spanId": true, "parentSpanId": true,
	"trace_id": true, "span_id": true, "parent_span_id": true}

// scanJSON is scan for OTLP JSON, in one pass over the bytes. Every object counts, and every string that is
// a list item; the spans are the objects of a "spans" list. A string of 32 or 16 hex characters (either case)
// under an id key becomes the standard base64 of its bytes, in a copy of the body made at the first one;
// "" stays "".
func scanJSON(body []byte) (shape, error) {
	sh := shape{body: body}
	var (
		out      []byte // the body with its ids rewritten, made at the first id
		copied   int    // body[:copied] is in out
		open     []byte // the open containers: '{', '[', or 's' for a "spans" list
		spansKey bool   // the key just read is "spans"
	)
	for i := 0; i < len(body); i++ {
		switch c := body[i]; c {
		case '{', '[':
			if len(open) >= protowire.DefaultRecursionLimit {
				return shape{}, errTooDeep
			}
			if c == '{' {
				sh.objects++
				if len(open) > 0 && open[len(open)-1] == 's' {
					sh.spans++
				}
			} else if spansKey {
				c = 's'
			}
			open = append(open, c)
			spansKey = false
		case '}', ']':
			if len(open) > 0 {
				open = open[:len(open)-1]
			}
			spansKey = false
		case '"':
			end := stringEnd(body, i)
			if end == len(body) {
				i = end // not closed: protojson refuses it
				continue
			}
			if len(open) > 0 && open[len(open)-1] != '{' { // a list item
				sh.objects++
				i = end
				continue
			}
			colon := skipSpace(body, end+1)
			if colon == len(body) || body[colon] != ':' { // a value
				spansKey = false
				i = end
				continue
			}
			key := jsonString(body[i : end+1])
			spansKey = string(key) == "spans"
			i = colon
			v := skipSpace(body, colon+1)
			if !idKeys[string(key)] || v == len(body) || body[v] != '"' {
				continue
			}
			vend := stringEnd(body, v)
			if vend == len(body) {
				i = vend
				continue
			}
			if id, ok := hexID(jsonString(body[v : vend+1])); ok {
				if out == nil {
					out = make([]byte, 0, len(body)) // base64 is shorter than hex
				}
				out = append(append(out, body[copied:v]...), '"')
				out = append(base64.StdEncoding.AppendEncode(out, id), '"')
				copied = vend + 1
			}
			i = vend
		}
	}
	if out != nil {
		sh.body = append(out, body[copied:]...)
	}
	return sh, nil
}

// stringEnd is the index of the quote that closes the JSON string opening at b[i], or len(b) when none does.
func stringEnd(b []byte, i int) int {
	for i++; i < len(b); i++ {
		switch b[i] {
		case '\\':
			i++
		case '"':
			return i
		}
	}
	return len(b)
}

func skipSpace(b []byte, i int) int {
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\n' || b[i] == '\r') {
		i++
	}
	return i
}

// jsonString is the text of a quoted JSON string: the bytes between the quotes, or when it has escapes,
// what they read as ("" when they do not read).
func jsonString(quoted []byte) []byte {
	raw := quoted[1 : len(quoted)-1]
	if bytes.IndexByte(raw, '\\') < 0 {
		return raw
	}
	var s string
	if json.Unmarshal(quoted, &s) != nil {
		return nil
	}
	return []byte(s)
}

// hexID reads an OTLP JSON id: 32 or 16 hex characters, either case.
func hexID(s []byte) ([]byte, bool) {
	if len(s) != 32 && len(s) != 16 {
		return nil, false
	}
	id := make([]byte, len(s)/2)
	if _, err := hex.Decode(id, s); err != nil {
		return nil, false
	}
	return id, true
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
	for _, s := range eachSpan(req) {
		out = append(out, *s)
	}
	return out
}

// eachSpan yields the spans of an export as spans lists them, with their index, building one span's
// attributes at a time: the resource's attributes copied into every span of a list would hold them all at
// once (512 resource attributes over 10,000 spans are 5 million map entries).
func eachSpan(req *coltracepb.ExportTraceServiceRequest) iter.Seq2[int, *Span] {
	return func(yield func(int, *Span) bool) {
		i := 0
		for _, rs := range req.GetResourceSpans() {
			res := Attrs{}
			addAttrs(res, rs.GetResource().GetAttributes())
			for _, ss := range rs.GetScopeSpans() {
				for _, sp := range ss.GetSpans() {
					a := make(Attrs, len(res)+min(len(sp.GetAttributes()), maxAttrs))
					maps.Copy(a, res)
					addAttrs(a, sp.GetAttributes())
					s := &Span{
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
					if !yield(i, s) {
						return
					}
					i++
				}
			}
		}
	}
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
