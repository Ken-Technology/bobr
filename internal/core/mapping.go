// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// AdapterMapped is the adapter that reads Mapping and Samples (task 07).
const AdapterMapped = "mapped"

// Mapping is how the mapped adapter speaks one type to its vendor: CEL expressions over the
// canonical request (req) and the vendor's answer (resp: status, headers, body).
type Mapping struct {
	Method   string `json:"method,omitempty"` // "" means POST; else GET, POST or PUT
	Path     string `json:"path"`             // appended to base_url
	Request  string `json:"request"`          // builds the vendor body from req
	Response string `json:"response"`         // builds the canonical answer from req and resp
	Usage    string `json:"usage,omitempty"`  // builds the usage; "" means none
	Error    string `json:"error,omitempty"`  // names the error kind of a non-2xx answer; "" means the standard table
	Refuse   string `json:"refuse,omitempty"` // a refusal message from a 2xx answer; "" (or none) means the answer stands; needs Usage
}

// Sample is one recorded vendor answer a mapping is checked on at write time.
type Sample struct {
	Type     OperationType     `json:"type"`
	Request  json.RawMessage   `json:"request"`          // the canonical request
	Status   int               `json:"status,omitempty"` // 0 means 200
	Headers  map[string]string `json:"headers,omitempty"`
	Response json.RawMessage   `json:"response"` // the vendor's body
}

// MappableTypes are the types a mapping may serve: JSON in, JSON out.
var MappableTypes = []OperationType{TypeChat, TypeEmbedding, TypeRerank, TypeTranscription, TypeOCR, TypeImage, TypeEvaluation}

const (
	MaxSamples         = 32
	MaxSampleBytes     = 64 << 10 // each of a sample's request and response
	MaxExpressionBytes = 16 << 10
)

// The other limits of a mapping's shape.
const (
	maxMappingPath   = 512
	maxSampleHeaders = 32
)

// validateMapping checks the shape of a mapped vendor's mapping and samples. It runs for adapter mapped only;
// the mapped adapter's AdapterInfo.Check compiles the expressions and runs the samples after it.
func validateMapping(s *VendorSpec, p *problems) {
	if len(s.Mapping) == 0 {
		p.add("mapping", "the mapped adapter needs at least one type")
	}
	for _, t := range sortedKeys(s.Mapping) {
		if !slices.Contains(MappableTypes, t) {
			p.add("mapping", "%s cannot be mapped; the types that can are chat, embedding, rerank, transcription, ocr, image and evaluation", t)
			continue
		}
		m := s.Mapping[t]
		field := "mapping." + string(t)
		switch m.Method {
		case "", "GET", "POST", "PUT":
		default:
			p.add(field+".method", "must be GET, POST or PUT, got %q", m.Method)
		}
		if !strings.HasPrefix(m.Path, "/") || strings.ContainsAny(m.Path, "?#") || len(m.Path) > maxMappingPath {
			p.add(field+".path", "must start with / and hold no ? or #, at most 512 bytes")
		} else if strings.HasPrefix(m.Path, "//") || !plainText(m.Path) {
			// "//host/x" resolved against base_url names another host, which would get the vendor key.
			p.add(field+".path", "must not start with // or hold control characters")
		}
		for _, e := range []struct {
			name, expr string
			required   bool
		}{
			{"request", m.Request, true}, {"response", m.Response, true}, {"usage", m.Usage, false}, {"error", m.Error, false},
			{"refuse", m.Refuse, false},
		} {
			switch {
			case e.expr == "" && e.required:
				p.add(field+"."+e.name, "is required")
			case len(e.expr) > MaxExpressionBytes:
				p.add(field+"."+e.name, "must be at most 16 KiB")
			}
		}
		// A refused 2xx answer runs no response, so without a usage expression the attempt would have no usage
		// and cost nothing, though the vendor billed it.
		if m.Refuse != "" && m.Usage == "" {
			p.add(field+".refuse", "needs a usage expression")
		}
	}

	if len(s.Samples) > MaxSamples {
		p.add("samples", "at most 32 samples")
	}
	sampled := map[OperationType]bool{}
	for i, smp := range s.Samples {
		field := fmt.Sprintf("samples[%d]", i)
		if _, ok := s.Mapping[smp.Type]; ok {
			sampled[smp.Type] = true
		} else {
			p.add(field+".type", "%s has no mapping", smp.Type)
		}
		sampleJSON(p, field+".request", smp.Request)
		sampleJSON(p, field+".response", smp.Response)
		if smp.Status != 0 && (smp.Status < 100 || smp.Status > 599) {
			p.add(field+".status", "must be from 100 to 599")
		}
		if len(smp.Headers) > maxSampleHeaders {
			p.add(field+".headers", "at most 32 headers")
		}
		for _, name := range sortedKeys(smp.Headers) {
			if !validHeaderName(name) {
				p.add(field+".headers", "%q is not an HTTP header name", name)
			}
		}
	}
	for _, t := range sortedKeys(s.Mapping) {
		if slices.Contains(MappableTypes, t) && !sampled[t] {
			p.add("samples", "mapping %s needs at least one sample", t)
		}
	}
}

// sampleJSON checks one of a sample's JSON bodies: present, not null, at most MaxSampleBytes.
func sampleJSON(p *problems, field string, raw json.RawMessage) {
	trimmed := bytes.TrimSpace(raw)
	switch {
	case len(trimmed) == 0 || string(trimmed) == "null":
		p.add(field, "is required")
	case len(raw) > MaxSampleBytes:
		p.add(field, "must be at most 64 KiB")
	}
}
