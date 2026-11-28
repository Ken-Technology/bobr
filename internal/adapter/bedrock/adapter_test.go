// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package bedrock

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
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// The golden files are recorded from AWS's public Converse API reference (the Converse operation, its
// ContentBlock, ToolConfiguration, InferenceConfiguration and TokenUsage shapes, and its error list).
// request_*.json: a canonical request and target, and the vendor body it must give. answer_*.json: a vendor
// answer and the canonical answer it must give. error_*.json: a vendor error answer and the kind it must give.
// A "body" that is a JSON string is sent as its text, so a test can send HTML.

// testModel is the vendor model of every golden case.
const testModel = "anthropic.claude-x-v1:0"

// golden reads every testdata file whose name starts with prefix, by name.
func golden(t *testing.T, prefix string) map[string][]byte {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join("testdata", prefix+"*.json"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no testdata/%s*.json: %v", prefix, err)
	}
	out := map[string][]byte{}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		out[strings.TrimSuffix(filepath.Base(p), ".json")] = b
	}
	return out
}

// decodeStrict decodes raw into v and fails on an unknown field, so a typo in a golden file is caught.
func decodeStrict(t *testing.T, raw []byte, v any) {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
}

// sameJSON reports whether a and b hold the same JSON value.
func sameJSON(t *testing.T, a, b []byte) bool {
	t.Helper()
	var x, y any
	if err := json.Unmarshal(a, &x); err != nil {
		t.Fatalf("not JSON: %s: %v", a, err)
	}
	if err := json.Unmarshal(b, &y); err != nil {
		t.Fatalf("not JSON: %s: %v", b, err)
	}
	return reflect.DeepEqual(x, y)
}

// bodyBytes is a golden body to send: the text of a JSON string, else the JSON compacted, as Bedrock sends it.
func bodyBytes(t *testing.T, raw json.RawMessage) []byte {
	t.Helper()
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return []byte(s)
	}
	var out bytes.Buffer
	if err := json.Compact(&out, raw); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// seen is what a test server got.
type seen struct {
	mu     sync.Mutex
	method string
	uri    string // r.RequestURI: the path as it was on the wire
	header http.Header
	body   []byte
	count  int
}

// serve starts a test server that records each request and answers with status, headers and body.
func serve(t *testing.T, status int, headers map[string]string, body []byte) (*httptest.Server, *seen) {
	t.Helper()
	s := &seen{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.method, s.uri, s.header, s.body = r.Method, r.RequestURI, r.Header.Clone(), b
		s.count++
		s.mu.Unlock()
		for k, v := range headers {
			w.Header().Set(k, v)
		}
		w.WriteHeader(status)
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv, s
}

// okBody is a short Converse answer.
var okBody = []byte(`{"output":{"message":{"role":"assistant","content":[{"text":"hi"}]}},"stopReason":"end_turn","usage":{"inputTokens":1,"outputTokens":1,"totalTokens":2}}`)

func TestBedrockGoldenRequests(t *testing.T) {
	for name, raw := range golden(t, "request_") {
		t.Run(name, func(t *testing.T) {
			var g struct {
				Request core.Request `json:"request"`
				Target  struct {
					VendorModel     string                     `json:"vendor_model"`
					ThinkingBudgets map[core.ThinkingLevel]int `json:"thinking_budgets"`
					ServiceTier     string                     `json:"service_tier"`
				} `json:"target"`
				Body       json.RawMessage `json:"body"`
				SchemaMode string          `json:"schema_mode"`
			}
			decodeStrict(t, raw, &g)
			srv, s := serve(t, 200, map[string]string{"Content-Type": "application/json"}, okBody)
			target := core.Target{Adapter: "bedrock", BaseURL: srv.URL + "/", VendorModel: g.Target.VendorModel,
				ThinkingBudgets: g.Target.ThinkingBudgets, ServiceTier: g.Target.ServiceTier, MaxTokensField: "max_completion_tokens", APIKey: "k"}
			out, err := New(srv.Client()).Chat(context.Background(), target, &g.Request)
			if err != nil {
				t.Fatal(err)
			}
			if s.method != "POST" || s.uri != "/model/anthropic.claude-x-v1%3A0/converse" {
				t.Errorf("the server got %s %s", s.method, s.uri)
			}
			if !sameJSON(t, s.body, g.Body) {
				t.Errorf("body\n got %s\nwant %s", s.body, bodyBytes(t, g.Body))
			}
			if out.SchemaMode != g.SchemaMode {
				t.Errorf("SchemaMode = %q, want %q", out.SchemaMode, g.SchemaMode)
			}
		})
	}
}

func TestBedrockGoldenAnswers(t *testing.T) {
	for name, raw := range golden(t, "answer_") {
		t.Run(name, func(t *testing.T) {
			var g struct {
				Status     int               `json:"status"`
				Headers    map[string]string `json:"headers"`
				Body       json.RawMessage   `json:"body"`
				Answer     *core.Response    `json:"answer"`
				SchemaMode string            `json:"schema_mode"`
				ErrorKind  core.ErrorKind    `json:"error_kind"`
			}
			decodeStrict(t, raw, &g)
			srv, _ := serve(t, g.Status, g.Headers, bodyBytes(t, g.Body))
			req := &core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "hi"}}}}}
			if g.SchemaMode == "tool" {
				req.ResponseFormat = &core.ResponseFormat{Type: "json_object"}
			}
			out, err := New(srv.Client()).Chat(context.Background(), core.Target{BaseURL: srv.URL, VendorModel: testModel}, req)
			var ve *core.VendorError
			switch {
			case g.ErrorKind == "" && err != nil:
				t.Fatalf("Chat: %v", err)
			case g.ErrorKind != "" && (!errors.As(err, &ve) || ve.Kind != g.ErrorKind || ve.HTTPStatus != g.Status):
				t.Fatalf("Chat error = %v, want %s", err, g.ErrorKind)
			}
			if g.Answer == nil {
				if out != nil {
					t.Fatalf("Chat answered %+v, want no response", out)
				}
				return
			}
			if out == nil {
				t.Fatal("Chat answered no response")
			}
			if g.Answer.ID == "gen-" {
				if !strings.HasPrefix(out.ID, "gen-") || len(out.ID) < 10 {
					t.Errorf("ID = %q, want gen-<id>", out.ID)
				}
				out.ID = "gen-"
			}
			if out.SchemaMode != g.SchemaMode {
				t.Errorf("SchemaMode = %q, want %q", out.SchemaMode, g.SchemaMode)
			}
			got, _ := json.Marshal(out)
			want, _ := json.Marshal(g.Answer)
			if !sameJSON(t, got, want) {
				t.Errorf("answer\n got %s\nwant %s", got, want)
			}
		})
	}
}

func TestBedrockGoldenErrors(t *testing.T) {
	for name, raw := range golden(t, "error_") {
		t.Run(name, func(t *testing.T) {
			var g struct {
				Status     int               `json:"status"`
				Headers    map[string]string `json:"headers"`
				Body       json.RawMessage   `json:"body"`
				Kind       core.ErrorKind    `json:"kind"`
				RetryAfter *float64          `json:"retry_after_seconds"`
			}
			decodeStrict(t, raw, &g)
			srv, _ := serve(t, g.Status, g.Headers, bodyBytes(t, g.Body))
			req := &core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "hi"}}}}}
			out, err := New(srv.Client()).Chat(context.Background(), core.Target{BaseURL: srv.URL, VendorModel: testModel}, req)
			var ve *core.VendorError
			if out != nil || !errors.As(err, &ve) || ve.Kind != g.Kind || ve.HTTPStatus != g.Status {
				t.Fatalf("Chat = %+v, %v; want %s with status %d", out, err, g.Kind, g.Status)
			}
			if ve.Message == "" || len([]rune(ve.Message)) > 300 {
				t.Errorf("Message = %q", ve.Message)
			}
			if g.RetryAfter != nil && ve.RetryAfter != time.Duration(*g.RetryAfter*float64(time.Second)) {
				t.Errorf("RetryAfter = %v, want %vs", ve.RetryAfter, *g.RetryAfter)
			}
		})
	}
}

// The message of an error is the body's message, else Message, else the status text, cut to 300 runes.
func TestBedrockErrorMessage(t *testing.T) {
	for _, tc := range []struct {
		body string
		want string
	}{
		{`{"message":"lower"}`, "lower"},
		{`{"Message":"upper"}`, "upper"},
		{`<html></html>`, "Bad Request"},
		{`{"message":"` + strings.Repeat("é", 400) + `"}`, strings.Repeat("é", 300)},
	} {
		ve := classify(400, http.Header{}, []byte(tc.body))
		if ve.Message != tc.want {
			t.Errorf("%s: Message = %q, want %q", cut(tc.body, 30), ve.Message, tc.want)
		}
	}
}

func TestBedrockEscapeModelID(t *testing.T) {
	for in, want := range map[string]string{
		"anthropic.claude-x-v1:0": "anthropic.claude-x-v1%3A0",
		"arn:aws:bedrock:us-east-1:123456789012:inference-profile/us.anthropic.claude-x": "arn%3Aaws%3Abedrock%3Aus-east-1%3A123456789012%3Ainference-profile%2Fus.anthropic.claude-x",
		"a-b_c.d~e":     "a-b_c.d~e",
		"a b%c?d#é":     "a%20b%25c%3Fd%23%C3%A9",
		"ABCxyz0123456": "ABCxyz0123456",
	} {
		if got := escapeModelID(in); got != want {
			t.Errorf("escapeModelID(%q) = %q, want %q", in, got, want)
		}
	}

	// An ARN goes on the wire with its "/" escaped, in one path segment.
	srv, s := serve(t, 200, nil, okBody)
	arn := "arn:aws:bedrock:us-east-1:123456789012:inference-profile/us.anthropic.claude-x"
	req := &core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "hi"}}}}}
	if _, err := New(srv.Client()).Chat(context.Background(), core.Target{BaseURL: srv.URL, VendorModel: arn}, req); err != nil {
		t.Fatal(err)
	}
	if want := "/model/" + escapeModelID(arn) + "/converse"; s.uri != want {
		t.Errorf("the server got %s, want %s", s.uri, want)
	}
}

func TestBedrockHeaderMode(t *testing.T) {
	req := &core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "hi"}}}}}
	for _, tc := range []struct {
		name         string
		target       core.Target
		header, want string
	}{
		{"no auth", core.Target{APIKey: "k"}, "Authorization", "Bearer k"},
		{"header auth", core.Target{APIKey: "k", VendorSpec: core.VendorSpec{Auth: "header"}}, "Authorization", "Bearer k"},
		{"key_header", core.Target{APIKey: "k", KeyHeader: "X-Key"}, "X-Key", "k"},
	} {
		srv, s := serve(t, 200, nil, okBody)
		tc.target.BaseURL, tc.target.VendorModel = srv.URL, testModel
		tc.target.Headers = map[string]string{"X-Team": "a", "Accept": "application/json"}
		tc.target.VendorSpec.Query = map[string]string{"b": "2", "a": "1 x"}
		if _, err := New(srv.Client()).Chat(context.Background(), tc.target, req); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got := s.header.Get(tc.header); got != tc.want {
			t.Errorf("%s: %s = %q, want %q", tc.name, tc.header, got, tc.want)
		}
		if tc.header != "Authorization" && s.header.Get("Authorization") != "" {
			t.Errorf("%s: Authorization is set too", tc.name)
		}
		if s.header.Get("X-Team") != "a" || s.header.Get("Content-Type") != "application/json" || s.header.Get("Accept") != "application/json" {
			t.Errorf("%s: headers %v", tc.name, s.header)
		}
		if want := "/model/anthropic.claude-x-v1%3A0/converse?a=1+x&b=2"; s.uri != want {
			t.Errorf("%s: the server got %s, want %s", tc.name, s.uri, want)
		}
	}
	// No key sends no key header.
	srv, s := serve(t, 200, nil, okBody)
	if _, err := New(srv.Client()).Chat(context.Background(), core.Target{BaseURL: srv.URL, VendorModel: testModel}, req); err != nil {
		t.Fatal(err)
	}
	if s.header.Get("Authorization") != "" {
		t.Errorf("Authorization = %q with no key", s.header.Get("Authorization"))
	}
}

// sigV4Target is an aws_sigv4 target in us-east-1 on the fake vendor, with the AWS example key.
func sigV4Target(fv *fakevendor.Vendor, secret string) core.Target {
	return core.Target{Vendor: "fake-br", Adapter: "bedrock", BaseURL: fv.URL, VendorModel: testModel,
		APIKey:     `{"access_key_id":"AKIDEXAMPLE","secret_access_key":"` + secret + `"}`,
		Headers:    map[string]string{"X-Team": "a"},
		VendorSpec: core.VendorSpec{Adapter: "bedrock", Auth: core.AuthSigV4, Region: "us-east-1", Query: map[string]string{"z": "a b"}}}
}

func TestBedrockSigV4AgainstTheFake(t *testing.T) {
	fv := fakevendor.Start(t)
	fv.Key = "AKIDEXAMPLE:wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"
	req := &core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "hi"}}}}}
	out, err := New(http.DefaultClient).Chat(context.Background(), sigV4Target(fv, "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"), req)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Content) != 1 || out.Content[0].Text != "hello" || out.Usage.InputTokens != 12 || out.Usage.OutputTokens != 5 ||
		out.FinishReason != "stop" || !strings.HasPrefix(out.ID, "fake-") {
		t.Fatalf("answer %+v", out)
	}
	last := fv.Requests()[len(fv.Requests())-1]
	authz := last.Header.Get("Authorization")
	if !strings.HasPrefix(authz, "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/") || !strings.Contains(authz, "/us-east-1/bedrock/aws4_request") {
		t.Errorf("Authorization = %q", authz)
	}
	// The headers set before signing are signed, the key header of header mode is not sent.
	if !strings.Contains(authz, "SignedHeaders=accept;content-length;content-type;host;x-amz-content-sha256;x-amz-date;x-team,") {
		t.Errorf("Authorization = %q, want every header signed", authz)
	}
	if last.Path != "/model/anthropic.claude-x-v1:0/converse" || last.Query != "z=a%20b" {
		t.Errorf("the fake got %s?%s", last.Path, last.Query)
	}

	_, err = New(http.DefaultClient).Chat(context.Background(), sigV4Target(fv, "another-secret"), req)
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != core.ErrAuth || ve.HTTPStatus != 403 {
		t.Fatalf("another secret: %v, want auth 403", err)
	}

	// A secret that is not an AWS key, or a vendor with no region, fails before anything is sent.
	n := len(fv.Requests())
	notKey := sigV4Target(fv, "x")
	notKey.APIKey = "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"
	noRegion := sigV4Target(fv, "x")
	noRegion.VendorSpec.Region = ""
	for _, target := range []core.Target{notKey, noRegion} {
		_, err := New(http.DefaultClient).Chat(context.Background(), target, req)
		if !errors.As(err, &ve) || ve.Kind != core.ErrServer || !strings.HasPrefix(ve.Message, "bobr: ") || strings.Contains(ve.Message, "EXAMPLEKEY") {
			t.Errorf("Chat = %v, want server_error", err)
		}
	}
	// An auth mode that is not built is server_error too.
	unknown := sigV4Target(fv, "x")
	unknown.VendorSpec.Auth = "kerberos"
	if _, err := New(http.DefaultClient).Chat(context.Background(), unknown, req); !errors.As(err, &ve) || ve.Kind != core.ErrServer ||
		ve.Message != "bobr: auth mode kerberos is not built" {
		t.Errorf("Chat = %v, want server_error", err)
	}
	if len(fv.Requests()) != n {
		t.Errorf("the fake got %d requests, want none", len(fv.Requests())-n)
	}
}

func TestBedrockRefusals(t *testing.T) {
	srv, s := serve(t, 200, nil, okBody)
	user := func(parts ...core.ContentPart) []core.Message {
		return []core.Message{{Role: core.RoleUser, Content: parts}}
	}
	hi := core.ContentPart{Type: core.PartText, Text: "hi"}
	for _, tc := range []struct {
		name    string
		req     core.Request
		budgets map[core.ThinkingLevel]int
		msg     string
	}{
		{"image URL", core.Request{Messages: user(core.ContentPart{Type: core.PartImage, ImageURL: "https://example.com/a.png"})},
			nil, "bobr: bedrock takes images as data URIs, not URLs"},
		{"bmp", core.Request{Messages: user(core.ContentPart{Type: core.PartImage, ImageURL: "data:image/bmp;base64,Qk0="})},
			nil, "bobr: bedrock takes png, jpeg, gif or webp images"},
		{"data URI not base64", core.Request{Messages: user(core.ContentPart{Type: core.PartImage, ImageURL: "data:image/png,abc"})},
			nil, "bobr: bedrock takes images as base64 data URIs"},
		{"document", core.Request{Messages: user(core.ContentPart{Type: core.PartDocument, DocumentURL: "https://example.com/a.pdf"})},
			nil, "bobr: a document part cannot be sent to a Bedrock vendor"},
		{"image in system", core.Request{System: []core.ContentPart{{Type: core.PartImage, ImageURL: "data:image/png;base64,AA=="}}, Messages: user(hi)},
			nil, "bobr: the system prompt of a Bedrock vendor takes only text"},
		{"reserved tool", core.Request{Messages: user(hi), Tools: []core.Tool{{Name: "bobr_json"}}},
			nil, "bobr: the tool name bobr_json is reserved"},
		{"JSON with tools", core.Request{Messages: user(hi), Tools: []core.Tool{{Name: "f"}}, ResponseFormat: &core.ResponseFormat{Type: "json_object"}},
			nil, "bobr: JSON output with tools needs a vendor that takes a JSON schema"},
		{"response format", core.Request{Messages: user(hi), ResponseFormat: &core.ResponseFormat{Type: "xml"}},
			nil, "bobr: response_format type must be text, json_object or json_schema"},
		{"tool choice", core.Request{Messages: user(hi), Tools: []core.Tool{{Name: "f"}}, ToolChoice: &core.ToolChoice{Mode: "some"}},
			nil, "bobr: tool_choice mode must be auto, none, required or tool"},
		{"tool choice without tools", core.Request{Messages: user(hi), ToolChoice: &core.ToolChoice{Mode: "some"}},
			nil, "bobr: tool_choice mode must be auto, none, required or tool"},
		{"tool choice with JSON output", core.Request{Messages: user(hi), ToolChoice: &core.ToolChoice{Mode: "some"},
			ResponseFormat: &core.ResponseFormat{Type: "json_object"}}, nil, "bobr: tool_choice mode must be auto, none, required or tool"},
		{"no budget", core.Request{Messages: user(hi), Thinking: core.ThinkingHigh},
			map[core.ThinkingLevel]int{core.ThinkingLow: 1024}, "bobr: the model declares no thinking budget for level high"},
		{"unknown level", core.Request{Messages: user(hi), Thinking: "extreme"}, nil, `bobr: the thinking level "extreme" is not known`},
		{"no message", core.Request{System: []core.ContentPart{{Type: core.PartText, Text: "sys"}}}, nil, "bobr: a Bedrock request needs at least one message"},
		{"only system messages", core.Request{Messages: []core.Message{{Role: core.RoleSystem, Content: []core.ContentPart{hi}}}},
			nil, "bobr: a Bedrock request needs at least one message"},
		{"role", core.Request{Messages: []core.Message{{Role: "developer", Content: []core.ContentPart{hi}}}},
			nil, `bobr: a message with role "developer" cannot be sent to a Bedrock vendor`},
		{"arguments not an object", core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{hi}},
			{Role: core.RoleAssistant, ToolCalls: []core.ToolCall{{ID: "t1", Name: "f", Arguments: json.RawMessage(`[1]`)}}}}},
			nil, "bobr: tool call t1 has arguments that are not a JSON object"},
		{"image in tool result", core.Request{Messages: []core.Message{{Role: core.RoleTool, ToolCallID: "t1",
			Content: []core.ContentPart{{Type: core.PartImage, ImageURL: "data:image/png;base64,AA=="}}}}},
			nil, "bobr: a image part cannot be sent to a Bedrock vendor in a tool result"},
		// A native call's caller chooses the type: one that is not plain, or longer than 64 bytes, is not named back.
		{"part type with a newline", core.Request{Messages: user(core.ContentPart{Type: "x\ny"})},
			nil, "bobr: a part of that type cannot be sent to a Bedrock vendor"},
		{"part type of 200 bytes", core.Request{Messages: user(core.ContentPart{Type: core.PartType(strings.Repeat("a", 200))})},
			nil, "bobr: a part of that type cannot be sent to a Bedrock vendor"},
		{"part type of 50 bytes", core.Request{Messages: user(core.ContentPart{Type: core.PartType(strings.Repeat("a", 50))})},
			nil, "bobr: a " + strings.Repeat("a", 40) + " part cannot be sent to a Bedrock vendor"},
		{"tool result part type with a newline", core.Request{Messages: []core.Message{{Role: core.RoleTool, ToolCallID: "t1",
			Content: []core.ContentPart{{Type: core.PartType("x\n" + strings.Repeat("a", 200))}}}}},
			nil, "bobr: a part of that type cannot be sent to a Bedrock vendor in a tool result"},
	} {
		out, err := New(srv.Client()).Chat(context.Background(), core.Target{BaseURL: srv.URL, VendorModel: testModel, ThinkingBudgets: tc.budgets}, &tc.req)
		var ve *core.VendorError
		if out != nil || !errors.As(err, &ve) || ve.Kind != core.ErrBadRequest || ve.Message != tc.msg {
			t.Errorf("%s: %+v, %v; want bad_request %q", tc.name, out, err, tc.msg)
		}
	}
	if s.count != 0 {
		t.Errorf("the server got %d requests, want none", s.count)
	}
}

func TestBedrockCheckSpec(t *testing.T) {
	for _, s := range []core.VendorSpec{
		{},
		{Auth: "aws_sigv4", Region: "us-east-1"},
		{Region: "eu-west-3", Service: "bedrock"},
		{Auth: "aws_sigv4", Region: "us-gov-west-1", Service: "bedrock-runtime"},
	} {
		if err := checkSpec(s); err != nil {
			t.Errorf("checkSpec(%+v) = %v", s, err)
		}
	}
	for _, tc := range []struct {
		spec core.VendorSpec
		msg  string
	}{
		{core.VendorSpec{Auth: "aws_sigv4"}, "region: is required with auth aws_sigv4"},
		{core.VendorSpec{Region: "US-EAST-1"}, "region: must be lowercase letters, digits and dashes"},
		{core.VendorSpec{Region: "us_east_1"}, "region: must be lowercase letters, digits and dashes"},
		{core.VendorSpec{Region: strings.Repeat("a", 41)}, "region: must be lowercase letters, digits and dashes"},
		{core.VendorSpec{Region: "us-east-1", Service: "bedrock.runtime"}, "service: must be lowercase letters, digits and dashes"},
		{core.VendorSpec{Platform: "vertex"}, "platform: the bedrock adapter takes no platform"},
		{core.VendorSpec{Auth: "aws_sigv4", Platform: "ai_studio"}, "region: is required with auth aws_sigv4; platform: the bedrock adapter takes no platform"},
	} {
		if err := checkSpec(tc.spec); err == nil || err.Error() != tc.msg {
			t.Errorf("checkSpec(%+v) = %v, want %q", tc.spec, err, tc.msg)
		}
	}

	// The check runs on a vendor write, after the shared checks.
	spec := core.VendorSpec{Adapter: "bedrock", BaseURL: "https://bedrock-runtime.us-east-1.amazonaws.com", Region: "us_east_1"}
	if _, err := core.DecodeSpec(core.KindVendor, mustJSON(t, spec)); err == nil || !strings.Contains(err.Error(), "region: must be lowercase letters, digits and dashes") {
		t.Errorf("a vendor with region us_east_1: %v", err)
	}
}

func TestBedrockRegistered(t *testing.T) {
	info, ok := core.LookupAdapter("bedrock")
	if !ok || !core.KnownAdapter("bedrock") {
		t.Fatal("bedrock is not a registered adapter")
	}
	if !slices.Equal(info.Types, []core.OperationType{core.TypeChat}) || info.KeyHeader != "Authorization" ||
		!slices.Contains(info.Auth, "aws_sigv4") || !slices.Contains(info.Auth, "header") {
		t.Errorf("info %+v", info)
	}
	if got := core.ServedTypes(core.VendorSpec{Adapter: "bedrock"}); !slices.Equal(got, []core.OperationType{core.TypeChat}) {
		t.Errorf("served types %v", got)
	}
	a := New(nil)
	if a.Name() != "bedrock" {
		t.Errorf("Name = %q", a.Name())
	}
	// ChatStream is built (stream.go): it refuses an empty request as Chat does, before anything is sent.
	if _, err := a.ChatStream(context.Background(), core.Target{}, &core.Request{}); errors.Is(err, core.ErrUnsupported) || err == nil {
		t.Errorf("ChatStream = %v, want a refusal that is not ErrUnsupported", err)
	}
}

// A body over maxAnswer is bad_output; a request that got no answer is a transport error.
func TestBedrockLimits(t *testing.T) {
	old := maxAnswer
	maxAnswer = 64
	t.Cleanup(func() { maxAnswer = old })
	req := &core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "hi"}}}}}
	srv, _ := serve(t, 200, nil, okBody)
	_, err := New(srv.Client()).Chat(context.Background(), core.Target{BaseURL: srv.URL, VendorModel: testModel}, req)
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != core.ErrBadOutput {
		t.Errorf("a long answer: %v, want bad_output", err)
	}
	srv.Close()
	_, err = New(http.DefaultClient).Chat(context.Background(), core.Target{BaseURL: srv.URL, VendorModel: testModel}, req)
	if !errors.As(err, &ve) || ve.Kind != core.ErrServer || ve.Message != "connection failed" {
		t.Errorf("a closed server: %v, want server_error connection failed", err)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
