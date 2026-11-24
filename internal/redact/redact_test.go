// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package redact_test

import (
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/redact"
)

func TestText(t *testing.T) {
	bobrKey := "bobr_" + strings.Repeat("aB3", 13) + "x" // 40 characters after the prefix
	for _, tc := range []struct {
		name    string
		in      string
		secrets []string
		want    string
	}{
		{"bobr key", "use " + bobrKey + " here", nil, "use [redacted] here"},
		{"sk key", "key sk-proj-0123456789abcdefXYZ, then", nil, "key [redacted], then"},
		{"short sk word", "pip install sk-learn", nil, "pip install sk-learn"},
		{"bearer", "Authorization: Bearer abc.def", nil, "Authorization: Bearer [redacted]"},
		{"bearer alone", "sent bearer abc_def~1/2+3= to it", nil, "sent Bearer [redacted] to it"},
		{"basic", "Authorization: Basic dXNlcjpwYXNz", nil, "Authorization: Basic [redacted]"},
		{"authorization value", "authorization=k-123456789 next", nil, "authorization=[redacted] next"},
		{"x-api-key json", `{"x-api-key": "k-123456789"}`, nil, `{"x-api-key": "[redacted]"}`},
		{"x-api-key header", "X-Api-Key: k-123456789", nil, "X-Api-Key: [redacted]"},
		{"api_key", "api_key=zzz&a=1", nil, "api_key=[redacted]&a=1"},
		{"api-key", "API-KEY: zzz", nil, "API-KEY: [redacted]"},
		{"escaped json", `{\"api_key\": \"zzz\"}`, nil, `{\"api_key\": \"[redacted]\"}`},
		{"secret given", "the vendor said hunter22-secret twice: hunter22-secret", []string{"hunter22-secret"},
			"the vendor said [redacted] twice: [redacted]"},
		{"short secret ignored", "abc and abc", []string{"abc", ""}, "abc and abc"},
		{"secret inside bearer", "upstream said: Bearer sk-fake-a was refused", []string{"sk-fake-a"},
			"upstream said: Bearer [redacted] was refused"},
		{"nothing to mask", `{"messages":[{"role":"user","content":"Hello, the api key header is set"}]}`, nil,
			`{"messages":[{"role":"user","content":"Hello, the api key header is set"}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := redact.Text(tc.in, tc.secrets...); got != tc.want {
				t.Fatalf("Text(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
