// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otel

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"

	"google.golang.org/protobuf/encoding/protojson"

	coltracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/collector/trace/v1"
)

// encodeJSON encodes req as OTLP JSON: lowerCamelCase field names, enum values as integers, 64-bit integers as
// strings, and traceId, spanId and parentSpanId (in spans and in span links) as lowercase hex, not base64.
func encodeJSON(req *coltracepb.ExportTraceServiceRequest) ([]byte, error) {
	b, err := protojson.MarshalOptions{UseEnumNumbers: true}.Marshal(req)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber() // numbers go back out exactly as protojson wrote them
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	for _, rs := range jsonObjects(doc["resourceSpans"]) {
		for _, ss := range jsonObjects(rs["scopeSpans"]) {
			for _, s := range jsonObjects(ss["spans"]) {
				if err := hexIDs(s); err != nil {
					return nil, err
				}
				for _, l := range jsonObjects(s["links"]) {
					if err := hexIDs(l); err != nil {
						return nil, err
					}
				}
			}
		}
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(doc); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(out.Bytes(), []byte("\n")), nil
}

// hexIDs rewrites the traceId, spanId and parentSpanId of one span or link from base64 to lowercase hex. An id
// protojson left out (empty) stays out.
func hexIDs(m map[string]any) error {
	for _, k := range []string{"traceId", "spanId", "parentSpanId"} {
		if s, ok := m[k].(string); ok {
			raw, err := base64.StdEncoding.DecodeString(s)
			if err != nil {
				return err
			}
			m[k] = hex.EncodeToString(raw)
		}
	}
	return nil
}

// jsonObjects is the objects of a decoded JSON array; nil for anything else.
func jsonObjects(v any) []map[string]any {
	arr, _ := v.([]any)
	out := make([]map[string]any, 0, len(arr))
	for _, e := range arr {
		if m, ok := e.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}
