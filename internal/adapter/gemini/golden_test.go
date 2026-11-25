// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package gemini

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The golden files in testdata are recorded from Google's public Gemini API reference
// (https://ai.google.dev/api/generate-content and the Vertex AI generateContent reference):
// request_<name>.json is a canonical request and the vendor body it must become, answer_<name>.json a vendor
// answer and the canonical response, error_<name>.json a vendor error and its kind.

// okAnswer is the answer the recording server gives to a request golden.
const okAnswer = `{"candidates":[{"content":{"role":"model","parts":[{"text":"ok"}]},"finishReason":"STOP","index":0}],` +
	`"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":1,"totalTokenCount":2},"modelVersion":"m","responseId":"r"}`

// sent is one request the recording server got.
type sent struct {
	Method, Path, RawPath, Query string
	Header                       http.Header
	Body                         []byte
}

// recorder is an httptest server on 127.0.0.1 that records each request and answers status, headers and body.
type recorder struct {
	*httptest.Server
	mu   sync.Mutex
	reqs []sent
}

func newRecorder(t *testing.T, status int, headers map[string]string, body []byte) *recorder {
	t.Helper()
	r := &recorder{}
	r.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, hr *http.Request) {
		b, _ := io.ReadAll(hr.Body)
		r.mu.Lock()
		r.reqs = append(r.reqs, sent{Method: hr.Method, Path: hr.URL.Path, RawPath: hr.URL.EscapedPath(), Query: hr.URL.RawQuery,
			Header: hr.Header.Clone(), Body: b})
		r.mu.Unlock()
		for k, v := range headers {
			w.Header().Set(k, v)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write(body)
	}))
	t.Cleanup(r.Close)
	return r
}

func (r *recorder) got() []sent {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]sent(nil), r.reqs...)
}

// goldenTarget is the target part of a request golden.
type goldenTarget struct {
	VendorModel     string                     `json:"vendor_model"`
	Platform        string                     `json:"platform"`
	Region          string                     `json:"region"`
	Project         string                     `json:"project"`
	ThinkingBudgets map[core.ThinkingLevel]int `json:"thinking_budgets"`
}

// target is a header-mode target on server: base URL server + "/v1beta" on AI Studio, server itself on Vertex.
func (g goldenTarget) target(server string) core.Target {
	t := core.Target{Project: "demo", Model: "m", Vendor: "g1", Adapter: "gemini", APIKey: "k", VendorModel: g.VendorModel,
		BaseURL: server + "/v1beta", ThinkingBudgets: g.ThinkingBudgets,
		VendorSpec: core.VendorSpec{Adapter: "gemini", Platform: g.Platform, Region: g.Region, Project: g.Project}}
	if g.Platform == platformVertex {
		t.BaseURL = server
	}
	return t
}

// goldenFiles returns the testdata files of a kind, by name, and fails when one of want is missing.
func goldenFiles(t *testing.T, kind string, want ...string) map[string][]byte {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join("testdata", kind+"_*.json"))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]byte{}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		out[strings.TrimSuffix(strings.TrimPrefix(filepath.Base(p), kind+"_"), ".json")] = b
	}
	for _, name := range want {
		if out[name] == nil {
			t.Errorf("testdata/%s_%s.json is missing", kind, name)
		}
	}
	return out
}

// sameJSON reports whether two JSON texts hold the same value.
func sameJSON(t *testing.T, a, b []byte) bool {
	t.Helper()
	var x, y any
	if err := json.Unmarshal(a, &x); err != nil {
		t.Fatalf("not JSON: %v: %s", err, a)
	}
	if err := json.Unmarshal(b, &y); err != nil {
		t.Fatalf("not JSON: %v: %s", err, b)
	}
	return reflect.DeepEqual(x, y)
}

// rawBody is a golden "body": a JSON string is sent as its text (an HTML page), anything else as the JSON.
func rawBody(b json.RawMessage) []byte {
	var s string
	if json.Unmarshal(b, &s) == nil {
		return []byte(s)
	}
	return b
}

func chat(t *testing.T, tg core.Target, req *core.Request) (*core.Response, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return New(http.DefaultClient).Chat(ctx, tg, req)
}

func hi() *core.Request {
	return &core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "hi"}}}}}
}

func TestGeminiGoldenRequests(t *testing.T) {
	files := goldenFiles(t, "request", "text", "vertex_path", "merge_same_role", "tools_auto", "tool_named", "tool_none",
		"tool_required", "tool_round_trip", "json_object", "json_schema", "image_data_uri", "image_url_png",
		"document_pdf_url", "document_data_uri", "budget_medium", "budget_none", "level_high", "level_max", "level_none",
		"data_uri_any_case", "tool_call_id_reused")
	for name, b := range files {
		t.Run(name, func(t *testing.T) {
			var g struct {
				Request    core.Request    `json:"request"`
				Target     goldenTarget    `json:"target"`
				Path       string          `json:"path"`
				Body       json.RawMessage `json:"body"`
				SchemaMode string          `json:"schema_mode"`
			}
			if err := json.Unmarshal(b, &g); err != nil {
				t.Fatal(err)
			}
			srv := newRecorder(t, 200, nil, []byte(okAnswer))
			resp, err := chat(t, g.Target.target(srv.URL), &g.Request)
			if err != nil {
				t.Fatalf("Chat: %v", err)
			}
			reqs := srv.got()
			if len(reqs) != 1 {
				t.Fatalf("the vendor got %d requests, want 1", len(reqs))
			}
			if r := reqs[0]; r.Method != http.MethodPost || r.Path != g.Path || r.Query != "" {
				t.Errorf("request %s %s ?%s, want POST %s", r.Method, r.Path, r.Query, g.Path)
			}
			if !sameJSON(t, reqs[0].Body, g.Body) {
				t.Errorf("body:\n got  %s\n want %s", reqs[0].Body, g.Body)
			}
			if resp.SchemaMode != g.SchemaMode {
				t.Errorf("SchemaMode = %q, want %q", resp.SchemaMode, g.SchemaMode)
			}
		})
	}
}

func TestGeminiGoldenAnswers(t *testing.T) {
	files := goldenFiles(t, "answer", "text", "cached_and_tool_use", "modalities", "function_call", "function_call_id",
		"thought_summary", "max_tokens", "safety", "prompt_blocked", "no_candidates", "malformed_function_call",
		"function_call_then_text", "modalities_capped")
	for name, b := range files {
		t.Run(name, func(t *testing.T) {
			var g struct {
				Status    int             `json:"status"`
				Body      json.RawMessage `json:"body"`
				Answer    json.RawMessage `json:"answer"`
				ErrorKind core.ErrorKind  `json:"error_kind"`
			}
			if err := json.Unmarshal(b, &g); err != nil {
				t.Fatal(err)
			}
			srv := newRecorder(t, g.Status, nil, rawBody(g.Body))
			resp, err := chat(t, goldenTarget{VendorModel: "gemini-2.5-flash"}.target(srv.URL), hi())

			var ve *core.VendorError
			switch {
			case g.ErrorKind == "" && err != nil:
				t.Fatalf("Chat: %v, want no error", err)
			case g.ErrorKind != "" && (!errors.As(err, &ve) || ve.Kind != g.ErrorKind):
				t.Fatalf("Chat error = %v, want kind %s", err, g.ErrorKind)
			}
			if bytes.Equal(bytes.TrimSpace(g.Answer), []byte("null")) {
				if resp != nil {
					t.Fatalf("Chat returned a response, want none: %+v", resp)
				}
				return
			}
			if resp == nil {
				t.Fatal("Chat returned no response")
			}
			// Raw is the usageMetadata as sent.
			var body struct {
				UsageMetadata json.RawMessage `json:"usageMetadata"`
			}
			_ = json.Unmarshal(g.Body, &body)
			if len(body.UsageMetadata) > 0 && (len(resp.Usage.Raw) == 0 || !sameJSON(t, resp.Usage.Raw, body.UsageMetadata)) {
				t.Errorf("Usage.Raw = %s, want %s", resp.Usage.Raw, body.UsageMetadata)
			}
			got := *resp
			got.Usage.Raw = nil
			var want core.Response
			if err := json.Unmarshal(g.Answer, &want); err != nil {
				t.Fatal(err)
			}
			gotJSON, _ := json.Marshal(got)
			wantJSON, _ := json.Marshal(want)
			if !sameJSON(t, gotJSON, wantJSON) {
				t.Errorf("answer:\n got  %s\n want %s", gotJSON, wantJSON)
			}
		})
	}
}

func TestGeminiGoldenErrors(t *testing.T) {
	files := goldenFiles(t, "error", "invalid_argument", "context_length", "location", "unauthenticated", "permission_denied",
		"not_found", "resource_exhausted", "vertex_array", "internal", "unavailable", "deadline", "html")
	for name, b := range files {
		t.Run(name, func(t *testing.T) {
			var g struct {
				Status       int               `json:"status"`
				Headers      map[string]string `json:"headers"`
				Body         json.RawMessage   `json:"body"`
				Kind         core.ErrorKind    `json:"kind"`
				RetryAfterMS int64             `json:"retry_after_ms"`
				Message      string            `json:"message"`
			}
			if err := json.Unmarshal(b, &g); err != nil {
				t.Fatal(err)
			}
			srv := newRecorder(t, g.Status, g.Headers, rawBody(g.Body))
			resp, err := chat(t, goldenTarget{VendorModel: "gemini-2.5-flash"}.target(srv.URL), hi())
			if resp != nil {
				t.Errorf("Chat returned a response beside the error: %+v", resp)
			}
			ve, ok := err.(*core.VendorError)
			if !ok {
				t.Fatalf("Chat error = %T %v, want a *core.VendorError", err, err)
			}
			if ve.Kind != g.Kind || ve.HTTPStatus != g.Status {
				t.Errorf("error = %s (HTTP %d), want %s (HTTP %d)", ve.Kind, ve.HTTPStatus, g.Kind, g.Status)
			}
			if got := ve.RetryAfter.Milliseconds(); got != g.RetryAfterMS {
				t.Errorf("RetryAfter = %d ms, want %d", got, g.RetryAfterMS)
			}
			if g.Message != "" && ve.Message != g.Message {
				t.Errorf("Message = %q, want %q", ve.Message, g.Message)
			}
		})
	}
}
