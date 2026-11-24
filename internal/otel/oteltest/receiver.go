// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package oteltest is an OTLP/HTTP trace receiver that runs in-process, for tests: it decodes every export it
// gets and keeps the spans.
package oteltest

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	coltracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/collector/trace/v1"
	commonpb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/common/v1"
)

// Span is one span the receiver got, decoded.
type Span struct {
	TraceID, SpanID, ParentSpanID string // lowercase hex; ParentSpanID "" for none
	Name, Kind, Status            string // Kind: SERVER, CLIENT, INTERNAL, ...; Status: OK, ERROR, UNSET
	StatusMessage                 string
	Start, End                    time.Time
	Attrs                         map[string]any // string, bool, int64, float64 or []any
	Resource                      map[string]any
	Scope                         string
}

// Request is one export the receiver got.
type Request struct {
	Header      http.Header
	ContentType string
	Gzip        bool
	Spans       int
}

// Receiver is an httptest server that takes OTLP/HTTP trace exports, protobuf or JSON (hex ids), gzipped or not,
// at /v1/traces. Requests holds every export; Spans holds the spans of the exports it answered 2xx.
type Receiver struct {
	URL string // the traces endpoint: <server URL>/v1/traces

	mu     sync.Mutex
	spans  []Span
	reqs   []Request
	status int
}

// Start starts a receiver, closed by t.Cleanup.
func Start(t testing.TB) *Receiver {
	r := &Receiver{}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/traces", r.serve)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	r.URL = srv.URL + "/v1/traces"
	return r
}

func (r *Receiver) serve(w http.ResponseWriter, req *http.Request) {
	var body io.Reader = req.Body
	gz := req.Header.Get("Content-Encoding") == "gzip"
	if gz {
		zr, err := gzip.NewReader(req.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		body = zr
	}
	b, err := io.ReadAll(body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ct := req.Header.Get("Content-Type")
	var msg coltracepb.ExportTraceServiceRequest
	if strings.HasPrefix(ct, "application/json") {
		if b, err = hexIDsToBase64(b); err == nil {
			err = protojson.Unmarshal(b, &msg)
		}
	} else {
		err = proto.Unmarshal(b, &msg)
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	spans := decode(&msg)
	r.mu.Lock()
	status := r.status
	if status == 0 {
		status = http.StatusOK
	}
	r.reqs = append(r.reqs, Request{Header: req.Header.Clone(), ContentType: ct, Gzip: gz, Spans: len(spans)})
	if status >= 200 && status <= 299 {
		r.spans = append(r.spans, spans...)
	}
	r.mu.Unlock()
	w.Header().Set("Content-Type", "application/x-protobuf")
	w.WriteHeader(status)
}

// Spans returns every span so far, in order.
func (r *Receiver) Spans() []Span {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Span(nil), r.spans...)
}

// Requests returns every export so far, in order.
func (r *Receiver) Requests() []Request {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Request(nil), r.reqs...)
}

// Trace returns the spans of one trace, in order.
func (r *Receiver) Trace(traceID string) []Span {
	var out []Span
	for _, s := range r.Spans() {
		if s.TraceID == traceID {
			out = append(out, s)
		}
	}
	return out
}

// Wait returns the spans once there are at least n, and fails t when fewer than n came within timeout.
func (r *Receiver) Wait(t testing.TB, n int, timeout time.Duration) []Span {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		spans := r.Spans()
		if len(spans) >= n {
			return spans
		}
		if time.Now().After(deadline) {
			t.Fatalf("oteltest: %d spans after %s, want %d", len(spans), timeout, n)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Answer sets the status the next requests get; 0 means 200.
func (r *Receiver) Answer(status int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.status = status
}

func decode(msg *coltracepb.ExportTraceServiceRequest) []Span {
	var out []Span
	for _, rs := range msg.GetResourceSpans() {
		res := attrMap(rs.GetResource().GetAttributes())
		for _, ss := range rs.GetScopeSpans() {
			for _, s := range ss.GetSpans() {
				out = append(out, Span{
					TraceID:       hex.EncodeToString(s.GetTraceId()),
					SpanID:        hex.EncodeToString(s.GetSpanId()),
					ParentSpanID:  hex.EncodeToString(s.GetParentSpanId()),
					Name:          s.GetName(),
					Kind:          strings.TrimPrefix(s.GetKind().String(), "SPAN_KIND_"),
					Status:        strings.TrimPrefix(s.GetStatus().GetCode().String(), "STATUS_CODE_"),
					StatusMessage: s.GetStatus().GetMessage(),
					Start:         time.Unix(0, int64(s.GetStartTimeUnixNano())),
					End:           time.Unix(0, int64(s.GetEndTimeUnixNano())),
					Attrs:         attrMap(s.GetAttributes()),
					Resource:      res,
					Scope:         ss.GetScope().GetName(),
				})
			}
		}
	}
	return out
}

func attrMap(kvs []*commonpb.KeyValue) map[string]any {
	m := make(map[string]any, len(kvs))
	for _, kv := range kvs {
		m[kv.GetKey()] = value(kv.GetValue())
	}
	return m
}

func value(v *commonpb.AnyValue) any {
	switch x := v.GetValue().(type) {
	case *commonpb.AnyValue_StringValue:
		return x.StringValue
	case *commonpb.AnyValue_BoolValue:
		return x.BoolValue
	case *commonpb.AnyValue_IntValue:
		return x.IntValue
	case *commonpb.AnyValue_DoubleValue:
		return x.DoubleValue
	case *commonpb.AnyValue_ArrayValue:
		out := []any{}
		for _, e := range x.ArrayValue.GetValues() {
			out = append(out, value(e))
		}
		return out
	case *commonpb.AnyValue_KvlistValue:
		return attrMap(x.KvlistValue.GetValues())
	case *commonpb.AnyValue_BytesValue:
		return x.BytesValue
	}
	return nil
}

// hexIDsToBase64 rewrites the traceId, spanId and parentSpanId of every span and span link from hex, as OTLP
// JSON writes them, to base64, as protojson reads bytes.
func hexIDsToBase64(b []byte) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	var rewrite func(m map[string]any) error
	rewrite = func(m map[string]any) error {
		for _, k := range []string{"traceId", "spanId", "parentSpanId"} {
			if s, ok := m[k].(string); ok {
				raw, err := hex.DecodeString(s)
				if err != nil {
					return err
				}
				m[k] = base64.StdEncoding.EncodeToString(raw)
			}
		}
		for _, l := range list(m["links"]) {
			if err := rewrite(l); err != nil {
				return err
			}
		}
		return nil
	}
	for _, rs := range list(doc["resourceSpans"]) {
		for _, ss := range list(rs["scopeSpans"]) {
			for _, s := range list(ss["spans"]) {
				if err := rewrite(s); err != nil {
					return nil, err
				}
			}
		}
	}
	return json.Marshal(doc)
}

// list is v's objects when v is a JSON array.
func list(v any) []map[string]any {
	arr, _ := v.([]any)
	var out []map[string]any
	for _, e := range arr {
		if m, ok := e.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}
