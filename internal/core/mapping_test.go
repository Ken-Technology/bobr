// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// The mapped adapter registers from its own package (task 07); core's tests register a stand-in with its name.
func init() {
	if KnownAdapter(AdapterMapped) {
		return
	}
	RegisterAdapter(AdapterInfo{Name: AdapterMapped, Served: func(spec VendorSpec) []OperationType {
		return sortedKeys(spec.Mapping)
	}})
}

// mappedSpec is a valid mapped vendor with a chat mapping and one sample for it.
func mappedSpec() VendorSpec {
	return VendorSpec{
		Adapter: AdapterMapped,
		BaseURL: "https://api.example.com",
		Mapping: map[OperationType]Mapping{TypeChat: {
			Path:     "/v1/generate",
			Request:  "{'prompt': req.messages[0].content[0].text}",
			Response: "{'content': [{'type': 'text', 'text': resp.body.output}]}",
		}},
		Samples: []Sample{{
			Type:     TypeChat,
			Request:  json.RawMessage(`{"messages":[{"role":"user","content":[{"type":"text","text":"hi"}]}]}`),
			Response: json.RawMessage(`{"output":"hello"}`),
		}},
	}
}

// mappedError validates s through DecodeSpec, as a write does, and returns the error text; "" when it is valid.
func mappedError(t *testing.T, s VendorSpec) string {
	t.Helper()
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return vendorError(t, string(data))
}

func TestAdaptersMappingShape(t *testing.T) {
	if got := mappedError(t, mappedSpec()); got != "" {
		t.Fatalf("a valid mapped vendor: %s", got)
	}
	if got := ServedTypes(mappedSpec()); !slices.Equal(got, []OperationType{TypeChat}) {
		t.Errorf("ServedTypes(mapped) = %v, want the mapping's types", got)
	}

	big := json.RawMessage(`"` + strings.Repeat("a", MaxSampleBytes-2) + `"`) // exactly MaxSampleBytes
	header33 := map[string]string{}
	for i := range 33 {
		header33[fmt.Sprintf("x-h%d", i)] = "v"
	}
	for _, c := range []struct {
		name   string
		change func(s *VendorSpec)
		want   string // "" means valid
	}{
		{"no mapping", func(s *VendorSpec) { s.Mapping, s.Samples = nil, nil }, "mapping: the mapped adapter needs at least one type"},
		{"an unmappable type", func(s *VendorSpec) { s.Mapping[TypeSpeech] = s.Mapping[TypeChat] },
			"mapping: speech cannot be mapped; the types that can are chat, embedding, rerank, transcription, ocr, image and evaluation"},
		{"an unknown type", func(s *VendorSpec) { s.Mapping["telepathy"] = s.Mapping[TypeChat] }, "mapping: telepathy cannot be mapped"},
		{"every method", func(s *VendorSpec) {
			for i, method := range []string{"GET", "POST", "PUT"} {
				typ := []OperationType{TypeEmbedding, TypeRerank, TypeOCR}[i]
				m := s.Mapping[TypeChat]
				m.Method = method
				s.Mapping[typ] = m
				s.Samples = append(s.Samples, Sample{Type: typ, Request: json.RawMessage(`{}`), Response: json.RawMessage(`[]`), Status: 201})
			}
		}, ""},
		{"a bad method", func(s *VendorSpec) { setMapping(s, func(m *Mapping) { m.Method = "PATCH" }) }, `mapping.chat.method: must be GET, POST or PUT, got "PATCH"`},
		{"a path with no slash", func(s *VendorSpec) { setMapping(s, func(m *Mapping) { m.Path = "v1/x" }) },
			"mapping.chat.path: must start with / and hold no ? or #, at most 512 bytes"},
		{"no path", func(s *VendorSpec) { setMapping(s, func(m *Mapping) { m.Path = "" }) }, "mapping.chat.path: must start with /"},
		{"a path with a query", func(s *VendorSpec) { setMapping(s, func(m *Mapping) { m.Path = "/v1/x?a=1" }) }, "mapping.chat.path: must start with /"},
		{"a path with a fragment", func(s *VendorSpec) { setMapping(s, func(m *Mapping) { m.Path = "/v1/x#a" }) }, "mapping.chat.path: must start with /"},
		{"a path of 512 bytes", func(s *VendorSpec) { setMapping(s, func(m *Mapping) { m.Path = "/" + strings.Repeat("p", 511) }) }, ""},
		{"a path of 513 bytes", func(s *VendorSpec) { setMapping(s, func(m *Mapping) { m.Path = "/" + strings.Repeat("p", 512) }) }, "mapping.chat.path: must start with /"},
		{"a path that names another host", func(s *VendorSpec) { setMapping(s, func(m *Mapping) { m.Path = "//evil.example.com/x" }) },
			"mapping.chat.path: must not start with // or hold control characters"},
		{"a path with a control character", func(s *VendorSpec) { setMapping(s, func(m *Mapping) { m.Path = "/v1/x\r\nHost: y" }) },
			"mapping.chat.path: must not start with // or hold control characters"},
		{"a path with // inside", func(s *VendorSpec) { setMapping(s, func(m *Mapping) { m.Path = "/v1//x" }) }, ""},
		{"no request", func(s *VendorSpec) { setMapping(s, func(m *Mapping) { m.Request = "" }) }, "mapping.chat.request: is required"},
		{"no response", func(s *VendorSpec) { setMapping(s, func(m *Mapping) { m.Response = "" }) }, "mapping.chat.response: is required"},
		{"a long request", func(s *VendorSpec) {
			setMapping(s, func(m *Mapping) { m.Request = strings.Repeat("x", MaxExpressionBytes+1) })
		},
			"mapping.chat.request: must be at most 16 KiB"},
		{"a long response", func(s *VendorSpec) {
			setMapping(s, func(m *Mapping) { m.Response = strings.Repeat("x", MaxExpressionBytes+1) })
		},
			"mapping.chat.response: must be at most 16 KiB"},
		{"a long usage", func(s *VendorSpec) {
			setMapping(s, func(m *Mapping) { m.Usage = strings.Repeat("x", MaxExpressionBytes+1) })
		},
			"mapping.chat.usage: must be at most 16 KiB"},
		{"a long error", func(s *VendorSpec) {
			setMapping(s, func(m *Mapping) { m.Error = strings.Repeat("x", MaxExpressionBytes+1) })
		},
			"mapping.chat.error: must be at most 16 KiB"},
		// A refused 2xx answer runs no response, so the usage must come from a usage expression.
		{"a refuse with no usage", func(s *VendorSpec) { setMapping(s, func(m *Mapping) { m.Refuse = "''" }) },
			"mapping.chat.refuse: needs a usage expression"},
		{"a refuse with a usage", func(s *VendorSpec) {
			setMapping(s, func(m *Mapping) { m.Refuse, m.Usage = "''", "{'units': 1.0}" })
		}, ""},
		{"expressions of 16 KiB", func(s *VendorSpec) {
			setMapping(s, func(m *Mapping) {
				m.Request, m.Usage = strings.Repeat("x", MaxExpressionBytes), strings.Repeat("x", MaxExpressionBytes)
			})
		}, ""},
		{"32 samples", func(s *VendorSpec) {
			for range 31 {
				s.Samples = append(s.Samples, s.Samples[0])
			}
		}, ""},
		{"33 samples", func(s *VendorSpec) {
			for range 32 {
				s.Samples = append(s.Samples, s.Samples[0])
			}
		}, "samples: at most 32 samples"},
		{"a sample of a type with no mapping", func(s *VendorSpec) {
			s.Samples = append(s.Samples, Sample{Type: TypeEmbedding, Request: json.RawMessage(`{}`), Response: json.RawMessage(`{}`)})
		}, "samples[1].type: embedding has no mapping"},
		{"a sample with no request", func(s *VendorSpec) { s.Samples[0].Request = nil }, "samples[0].request: is required"},
		{"a sample with a null request", func(s *VendorSpec) { s.Samples[0].Request = json.RawMessage(`null`) }, "samples[0].request: is required"},
		{"a sample with no response", func(s *VendorSpec) { s.Samples[0].Response = nil }, "samples[0].response: is required"},
		{"a sample with a null response", func(s *VendorSpec) { s.Samples[0].Response = json.RawMessage(`null`) }, "samples[0].response: is required"},
		{"a sample request of 64 KiB", func(s *VendorSpec) { s.Samples[0].Request = big }, ""},
		{"a sample request over 64 KiB", func(s *VendorSpec) {
			s.Samples[0].Request = json.RawMessage(`"` + strings.Repeat("a", MaxSampleBytes) + `"`)
		},
			"samples[0].request: must be at most 64 KiB"},
		{"a sample response over 64 KiB", func(s *VendorSpec) {
			s.Samples[0].Response = json.RawMessage(`"` + strings.Repeat("a", MaxSampleBytes) + `"`)
		},
			"samples[0].response: must be at most 64 KiB"},
		{"status 404", func(s *VendorSpec) { s.Samples[0].Status = 404 }, ""},
		{"status 99", func(s *VendorSpec) { s.Samples[0].Status = 99 }, "samples[0].status: must be from 100 to 599"},
		{"status 600", func(s *VendorSpec) { s.Samples[0].Status = 600 }, "samples[0].status: must be from 100 to 599"},
		{"status -1", func(s *VendorSpec) { s.Samples[0].Status = -1 }, "samples[0].status: must be from 100 to 599"},
		{"headers", func(s *VendorSpec) {
			s.Samples[0].Headers = map[string]string{"Content-Type": "application/json", "x-request-id": "r1"}
		}, ""},
		{"33 headers", func(s *VendorSpec) { s.Samples[0].Headers = header33 }, "samples[0].headers: at most 32 headers"},
		{"a bad header name", func(s *VendorSpec) { s.Samples[0].Headers = map[string]string{"a b": "v"} },
			`samples[0].headers: "a b" is not an HTTP header name`},
		{"a mapped type with no sample", func(s *VendorSpec) { s.Mapping[TypeRerank] = s.Mapping[TypeChat] },
			"samples: mapping rerank needs at least one sample"},
	} {
		s := mappedSpec()
		c.change(&s)
		got := mappedError(t, s)
		switch {
		case c.want == "" && got != "":
			t.Errorf("%s: %s", c.name, got)
		case c.want != "" && !strings.Contains(got, c.want):
			t.Errorf("%s: error %q, want one holding %q", c.name, got, c.want)
		}
	}

	// A mapping or samples on another adapter is refused.
	s := mappedSpec()
	s.Adapter = "openai"
	if got := mappedError(t, s); !strings.Contains(got, "mapping: only the mapped adapter takes a mapping") ||
		!strings.Contains(got, "samples: only the mapped adapter takes samples") {
		t.Errorf("a mapping on openai: %q", got)
	}
}

// setMapping changes the chat mapping of s.
func setMapping(s *VendorSpec, change func(m *Mapping)) {
	m := s.Mapping[TypeChat]
	change(&m)
	s.Mapping[TypeChat] = m
}
