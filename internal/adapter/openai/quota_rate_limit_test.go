// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package openai

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// geminiQuota is how Google's Gemini API words its per-minute rate limit (RESOURCE_EXHAUSTED).
const geminiQuota = "You exceeded your current quota, please check your plan and billing details."

// TestGeminiRateLimitGoldenIsARateLimit: the gemini adapter's golden answer for Gemini's per-minute rate limit reads
// as rate_limit there, and an OpenAI-compatible gateway that passes the same 429 on reads as rate_limit here too,
// never billing, which would hold a healthy key for 10 minutes.
func TestGeminiRateLimitGoldenIsARateLimit(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "gemini", "testdata", "error_resource_exhausted.json"))
	if err != nil {
		t.Fatal(err)
	}
	var g struct {
		Status  int               `json:"status"`
		Headers map[string]string `json:"headers"`
		Body    json.RawMessage   `json:"body"`
		Kind    core.ErrorKind    `json:"kind"`
	}
	if err := json.Unmarshal(b, &g); err != nil {
		t.Fatal(err)
	}
	if g.Kind != core.ErrRateLimit {
		t.Fatalf("the gemini golden expects %q, want rate_limit", g.Kind)
	}
	h := http.Header{}
	for k, v := range g.Headers {
		h.Set(k, v)
	}
	ve := classify(g.Status, h, g.Body)
	if ve.Kind != g.Kind || ve.HTTPStatus != g.Status {
		t.Fatalf("the gemini golden through the openai adapter: %+v, want %s (HTTP %d) as the gemini adapter reads it", ve, g.Kind, g.Status)
	}
}

// TestQuotaMessageIsNotBilling: Gemini's rate limit, passed on by a gateway or a proxy in any shape, is a rate limit
// on a 429, and a stream's error event that carries it is a server_error, not billing. An explicit code always wins
// over the message: a rate limit's code keeps even OpenAI's no-credit wording a rate limit.
func TestQuotaMessageIsNotBilling(t *testing.T) {
	passedOn := `{"error":{"code":429,"message":"` + geminiQuota + `","status":"RESOURCE_EXHAUSTED"}}`
	for _, c := range []struct{ name, body string }{
		{"passed on as Gemini sent it", passedOn},
		{"with no code", `{"error":{"message":"` + geminiQuota + `","type":null,"param":null,"code":null}}`},
		{"tagged a rate limit by a proxy", `{"error":{"message":"` + geminiQuota + `","type":"requests","code":"rate_limit_exceeded"}}`},
		{"no-credit wording with a rate limit's code", `{"error":{"message":"You have no credits remaining.","type":"requests","code":"rate_limit_exceeded"}}`},
		{"no-credit wording with a numeric code", `{"error":{"code":429,"message":"You have no credits remaining.","status":"RESOURCE_EXHAUSTED"}}`},
	} {
		h := http.Header{}
		h.Set("Retry-After", "27")
		ve := classify(http.StatusTooManyRequests, h, []byte(c.body))
		if ve.Kind != core.ErrRateLimit || ve.HTTPStatus != http.StatusTooManyRequests || ve.RetryAfter != 27*time.Second {
			t.Errorf("%s: %+v, want rate_limit (HTTP 429) after 27s", c.name, ve)
		}
	}
	for _, event := range []string{
		`{"error":{"code":429,"message":"` + geminiQuota + `","status":"RESOURCE_EXHAUSTED"}}`,
		`{"error":{"message":"` + geminiQuota + `"}}`,
		`{"error":{"message":"` + geminiQuota + `","type":"requests","code":"rate_limit_exceeded"}}`,
		`{"error":{"message":"You have no credits remaining.","code":"rate_limit_exceeded"}}`,
		`{"error":{"message":"You have no credits remaining.","code":429}}`,
	} {
		_, err := DecodeChunk([]byte(event))
		var ve *core.VendorError
		if !errors.As(err, &ve) || ve.Kind != core.ErrServer || ve.HTTPStatus != 200 {
			t.Errorf("%s: %v, want server_error with HTTP status 200", event, err)
		}
	}
}
