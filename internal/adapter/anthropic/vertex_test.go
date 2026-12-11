// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package anthropic_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Ken-Technology/bobr/internal/adapter/anthropic"
	"github.com/Ken-Technology/bobr/internal/core"
)

// The goldens in testdata/vertex follow Anthropic's "Claude on Vertex AI" docs and Google's error shape: a
// request body is the first-party body with no model and anthropic_version vertex-2023-10-16.

const vertexRawPath = "/v1/projects/p1/locations/us-east5/publishers/anthropic/models/claude-x@20250101:rawPredict"

// vertexSeen is one request a test server got.
type vertexSeen struct {
	Method, Path, RawPath, Query string
	Header                       http.Header
	Body                         []byte
}

// vertexEndpoint is an httptest server on 127.0.0.1 that logs every request.
type vertexEndpoint struct {
	URL string
	mu  sync.Mutex
	got []vertexSeen
}

func (e *vertexEndpoint) requests() []vertexSeen {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.got)
}

// vertexStart starts a server that answers every request with answer.
func vertexStart(t *testing.T, answer func(w http.ResponseWriter, r *http.Request, body []byte)) *vertexEndpoint {
	t.Helper()
	e := &vertexEndpoint{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		e.mu.Lock()
		e.got = append(e.got, vertexSeen{Method: r.Method, Path: r.URL.Path, RawPath: r.URL.EscapedPath(), Query: r.URL.RawQuery,
			Header: r.Header.Clone(), Body: body})
		e.mu.Unlock()
		answer(w, r, body)
	}))
	t.Cleanup(srv.Close)
	e.URL = srv.URL
	return e
}

// vertexReply answers status with body as JSON, or as server-sent events when body starts with "event:".
func vertexReply(status int, body string) func(http.ResponseWriter, *http.Request, []byte) {
	return func(w http.ResponseWriter, _ *http.Request, _ []byte) {
		if strings.HasPrefix(body, "event:") {
			w.Header().Set("Content-Type", "text/event-stream")
		} else {
			w.Header().Set("Content-Type", "application/json")
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

// vertexGolden reads testdata/vertex/name.
func vertexGolden(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "vertex", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// vertexTarget is a vertex vendor in header mode with the access token "tok".
func vertexTarget(base string) core.Target {
	return core.Target{Project: "demo", Model: "claude-v", Vendor: "fake-va", Adapter: "anthropic", BaseURL: base + "/", APIKey: "tok",
		VendorModel: "claude-x@20250101",
		VendorSpec:  core.VendorSpec{Adapter: "anthropic", BaseURL: base, Platform: "vertex", Region: "us-east5", Project: "p1"}}
}

// vertexFirstParty is t on Anthropic's own API.
func vertexFirstParty(t core.Target) core.Target {
	t.VendorSpec = core.VendorSpec{Adapter: "anthropic", BaseURL: t.BaseURL}
	t.APIKey = "sk-first"
	return t
}

// vertexJSONEqual reports whether a and b hold the same JSON value.
func vertexJSONEqual(t *testing.T, a, b []byte) bool {
	t.Helper()
	var x, y any
	if err := json.Unmarshal(a, &x); err != nil {
		t.Fatalf("%v: %s", err, a)
	}
	if err := json.Unmarshal(b, &y); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	return reflect.DeepEqual(x, y)
}

// vertexFromFirstParty is the first-party body of req for t, made the Vertex way by hand.
func vertexFromFirstParty(t *testing.T, req *core.Request, target core.Target, stream bool) []byte {
	t.Helper()
	b, err := anthropic.EncodeRequest(req, vertexFirstParty(target))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	delete(m, "model")
	m["anthropic_version"] = "vertex-2023-10-16"
	if stream {
		m["stream"] = true
	}
	out, _ := json.Marshal(m)
	return out
}

// vertexRequests are the requests of the request goldens, by golden name.
func vertexRequests() map[string]*core.Request {
	temp := 0.2
	text := anthHello()
	text.System = []core.ContentPart{anthText("Be brief.")}
	text.MaxTokens, text.Temperature, text.Stop = 512, &temp, []string{"END"}

	tools := anthHello()
	tools.Tools = []core.Tool{toolsLookup()}
	tools.ToolChoice = &core.ToolChoice{Mode: "auto", DisableParallel: true}
	tools.Messages = append(tools.Messages,
		core.Message{Role: core.RoleAssistant, ToolCalls: []core.ToolCall{{ID: "call_1", Name: "lookup_order", Arguments: json.RawMessage(`{"order_id":"A-1"}`)}}},
		core.Message{Role: core.RoleTool, ToolCallID: "call_1", Content: []core.ContentPart{anthText("Shipped <today> & on time")}},
	)

	thinking := anthHello()
	thinking.Thinking = core.ThinkingHigh
	thinking.Messages = append(thinking.Messages,
		core.Message{Role: core.RoleAssistant, Content: []core.ContentPart{
			{Type: core.PartThinking, Text: "They want a greeting.", Signature: "sig-1"}, anthText("Hi!")}},
		core.Message{Role: core.RoleUser, Content: []core.ContentPart{anthText("Again, louder")}},
	)
	return map[string]*core.Request{"request_text.json": text, "request_tools.json": tools, "request_thinking.json": thinking}
}

// vertexChat runs Chat for req on a server answering the golden answer, and returns the response and the one
// request the server saw.
func vertexChat(t *testing.T, target func(base string) core.Target, req *core.Request) (*core.Response, vertexSeen) {
	t.Helper()
	ep := vertexStart(t, vertexReply(200, vertexGolden(t, "answer_text.json")))
	resp, err := anthropic.New(http.DefaultClient).Chat(context.Background(), target(ep.URL), req)
	if err != nil {
		t.Fatal(err)
	}
	got := ep.requests()
	if len(got) != 1 {
		t.Fatalf("%d requests", len(got))
	}
	return resp, got[0]
}

func TestVertexRawPredict(t *testing.T) {
	req := vertexRequests()["request_text.json"]
	resp, seen := vertexChat(t, vertexTarget, req)
	if seen.Method != "POST" || seen.Path != vertexRawPath || seen.RawPath != vertexRawPath || seen.Query != "" {
		t.Errorf("%s %s (raw %s) ?%s", seen.Method, seen.Path, seen.RawPath, seen.Query)
	}
	h := seen.Header
	if h.Get("Authorization") != "Bearer tok" || h.Get("x-api-key") != "" || h.Get("anthropic-version") != "" ||
		h.Get("Content-Type") != "application/json" || h.Get("Accept") != "application/json" {
		t.Errorf("headers %v", h)
	}
	if !vertexJSONEqual(t, seen.Body, []byte(vertexGolden(t, "request_text.json"))) {
		t.Errorf("body %s, want the golden request_text.json", seen.Body)
	}
	if !vertexJSONEqual(t, seen.Body, vertexFromFirstParty(t, req, vertexTarget("http://x"), false)) {
		t.Errorf("body %s is not the first-party body without model and with anthropic_version", seen.Body)
	}

	// The same answer decodes to the same response as on the first-party API.
	first, firstSeen := vertexChat(t, func(base string) core.Target { return vertexFirstParty(vertexTarget(base)) }, req)
	if firstSeen.Path != "/v1/messages" {
		t.Errorf("first party posted to %s", firstSeen.Path)
	}
	if !reflect.DeepEqual(resp, first) {
		t.Errorf("vertex response %+v\nfirst-party response %+v", resp, first)
	}
	if len(resp.Content) != 1 || resp.Content[0].Text != "Hello from Claude on Vertex." || resp.Usage.InputTokens != 12 || resp.Usage.OutputTokens != 5 {
		t.Errorf("response %+v", resp)
	}

	// The vendor's static query goes on the URL, sorted by name; a key_header carries the token bare; the
	// spec's headers come last.
	target := func(base string) core.Target {
		tg := vertexTarget(base)
		tg.VendorSpec.Query = map[string]string{"z": "1", "a": "x y"}
		tg.KeyHeader = "X-Goog-Token"
		tg.Headers = map[string]string{"X-Extra": "e", "Accept": "application/json; q=1"}
		return tg
	}
	_, seen = vertexChat(t, target, req)
	if seen.Query != "a=x+y&z=1" || seen.Header.Get("X-Goog-Token") != "tok" || seen.Header.Get("Authorization") != "" ||
		seen.Header.Get("X-Extra") != "e" || seen.Header.Get("Accept") != "application/json; q=1" {
		t.Errorf("query %q, headers %v", seen.Query, seen.Header)
	}
}

func TestVertexGoldenBodies(t *testing.T) {
	for name, req := range vertexRequests() {
		_, seen := vertexChat(t, vertexTarget, req)
		if !vertexJSONEqual(t, seen.Body, []byte(vertexGolden(t, name))) {
			t.Errorf("%s: body %s", name, seen.Body)
		}
		if !vertexJSONEqual(t, seen.Body, vertexFromFirstParty(t, req, vertexTarget("http://x"), false)) {
			t.Errorf("%s: body %s is not the first-party body made the Vertex way", name, seen.Body)
		}
		if bytes.Contains(seen.Body, []byte(`"model"`)) {
			t.Errorf("%s: body has a model: %s", name, seen.Body)
		}
	}
	// No value is decoded and written again: each field holds the bytes the encoder wrote, escapes included.
	req := vertexRequests()["request_tools.json"]
	_, seen := vertexChat(t, vertexTarget, req)
	firstBody, err := anthropic.EncodeRequest(req, vertexFirstParty(vertexTarget("http://x")))
	if err != nil {
		t.Fatal(err)
	}
	var first, got map[string]json.RawMessage
	if json.Unmarshal(firstBody, &first) != nil || json.Unmarshal(seen.Body, &got) != nil {
		t.Fatalf("bodies %s and %s", firstBody, seen.Body)
	}
	delete(first, "model")
	if string(got["anthropic_version"]) != `"vertex-2023-10-16"` || len(got) != len(first)+1 {
		t.Errorf("fields %s", seen.Body)
	}
	for k, v := range first {
		if !bytes.Equal(got[k], v) {
			t.Errorf("field %s: %s, want the encoder's %s", k, got[k], v)
		}
	}
}

// On Vertex a privacy claim's body fields are checked against the body Vertex gets: no model, since the URL names
// it, and anthropic_version vertex-2023-10-16. A claim's anthropic_version with another value is refused with kind
// privacy before anything is sent, on Chat and ChatStream; the same value goes once. A claim's model goes in the
// body as the claim says. No step after the check drops or replaces a claim field, and a caller's own model and
// anthropic_version still never go. A security rule.
func TestVertexClaimBody(t *testing.T) {
	ep := vertexStart(t, vertexReply(200, vertexGolden(t, "answer_text.json")))
	ad := anthropic.New(http.DefaultClient)
	ctx := context.Background()
	claim := func(kv ...string) core.Target {
		tg := vertexTarget(ep.URL)
		tg.ExtraBody = map[string]json.RawMessage{}
		for i := 0; i < len(kv); i += 2 {
			tg.ExtraBody[kv[i]] = json.RawMessage(kv[i+1])
		}
		return tg
	}
	want := "bobr: the request writes anthropic_version, which a privacy claim sets to another value: the call was not sent"
	tg := claim("zdr", `true`, "anthropic_version", `"bedrock-2023-05-31"`)
	_, err := ad.Chat(ctx, tg, anthHello())
	if ve, ok := errors.AsType[*core.VendorError](err); !ok || ve.Kind != core.ErrPrivacy || !ve.NotSent || ve.Message != want {
		t.Errorf("chat: %v, want a privacy refusal, not sent: %q", err, want)
	}
	_, err = ad.ChatStream(ctx, tg, anthHello())
	if ve, ok := errors.AsType[*core.VendorError](err); !ok || ve.Kind != core.ErrPrivacy || !ve.NotSent || ve.Message != want {
		t.Errorf("stream: %v, want a privacy refusal, not sent: %q", err, want)
	}
	if n := len(ep.requests()); n != 0 {
		t.Fatalf("%d requests sent, want none", n)
	}

	req := anthHello()
	req.Format = "anthropic"
	req.Extra = map[string]json.RawMessage{"model": json.RawMessage(`"caller-model"`), "anthropic_version": json.RawMessage(`"caller-version"`)}
	if _, err := ad.Chat(ctx, claim("zdr", `true`, "anthropic_version", `"vertex-2023-10-16"`), req); err != nil {
		t.Fatal(err)
	}
	if _, err := ad.Chat(ctx, claim("model", `"claude-x@20250101"`), req); err != nil {
		t.Fatal(err)
	}
	got := ep.requests()
	if len(got) != 2 {
		t.Fatalf("%d requests, want 2", len(got))
	}
	for i, want := range []map[string]any{
		{"zdr": true, "anthropic_version": "vertex-2023-10-16", "model": nil},
		{"model": "claude-x@20250101", "anthropic_version": "vertex-2023-10-16"},
	} {
		var body map[string]any
		if err := json.Unmarshal(got[i].Body, &body); err != nil {
			t.Fatal(err)
		}
		for k, v := range want {
			if body[k] != v {
				t.Errorf("request %d: %s = %v, want %v: %s", i, k, body[k], v, got[i].Body)
			}
		}
		if bytes.Count(got[i].Body, []byte(`"anthropic_version"`)) != 1 {
			t.Errorf("request %d: anthropic_version is not there once: %s", i, got[i].Body)
		}
	}
}

const vertexSSE = `event: message_start
data: {"type":"message_start","message":{"id":"msg_vrtx_01","type":"message","role":"assistant","model":"claude-x","content":[],"stop_reason":null,"usage":{"input_tokens":12,"output_tokens":1}}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}

event: ping
data: {"type":"ping"}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"one two"}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":" three"}}

event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":5}}

event: message_stop
data: {"type":"message_stop"}

`

// vertexStream reads a whole stream.
func vertexStream(t *testing.T, target core.Target) ([]*core.Chunk, vertexSeen) {
	t.Helper()
	ep := vertexStart(t, vertexReply(200, vertexSSE))
	if target.BaseURL == "" {
		target.BaseURL, target.VendorSpec.BaseURL = ep.URL, ep.URL
	}
	st, err := anthropic.New(http.DefaultClient).ChatStream(context.Background(), target, anthHello())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var chunks []*core.Chunk
	for {
		c, err := st.Next(context.Background())
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		chunks = append(chunks, c)
	}
	return chunks, ep.requests()[0]
}

func TestVertexStreamRawPredict(t *testing.T) {
	vt := vertexTarget("")
	vt.BaseURL, vt.VendorSpec.BaseURL = "", ""
	chunks, seen := vertexStream(t, vt)
	want := strings.TrimSuffix(vertexRawPath, ":rawPredict") + ":streamRawPredict"
	if seen.Path != want || seen.Header.Get("Accept") != "text/event-stream" || seen.Header.Get("Authorization") != "Bearer tok" {
		t.Errorf("%s, headers %v", seen.Path, seen.Header)
	}
	var body map[string]any
	if err := json.Unmarshal(seen.Body, &body); err != nil || body["stream"] != true || body["anthropic_version"] != "vertex-2023-10-16" || body["model"] != nil {
		t.Errorf("body %s", seen.Body)
	}
	if !vertexJSONEqual(t, seen.Body, vertexFromFirstParty(t, anthHello(), vertexTarget("http://x"), true)) {
		t.Errorf("body %s is not the first-party stream body made the Vertex way", seen.Body)
	}

	ft := vertexFirstParty(vertexTarget(""))
	ft.BaseURL = ""
	first, firstSeen := vertexStream(t, ft)
	if firstSeen.Path != "/v1/messages" {
		t.Errorf("first party streamed from %s", firstSeen.Path)
	}
	if !reflect.DeepEqual(chunks, first) {
		t.Errorf("vertex chunks differ from first-party chunks")
	}
	var text strings.Builder
	for _, c := range chunks {
		for _, p := range c.Content {
			text.WriteString(p.Text)
		}
	}
	last := chunks[len(chunks)-1]
	if text.String() != "one two three" || last.Usage == nil || last.Usage.InputTokens != 12 || last.Usage.OutputTokens != 5 || last.FinishReason != "stop" {
		t.Errorf("text %q, last chunk %+v", text.String(), last)
	}
}

func TestVertexErrors(t *testing.T) {
	for _, tc := range []struct {
		golden string
		status int
		kind   core.ErrorKind
	}{
		{"error_401_google.json", 401, core.ErrAuth},
		{"error_403_google.json", 403, core.ErrAuth},
		{"error_429.json", 429, core.ErrRateLimit},
		{"error_404_google.json", 404, core.ErrUnavailable},
		{"error_400_prompt_too_long.json", 400, core.ErrContextLength},
		{"error_529_overloaded.json", 529, core.ErrServer},
	} {
		ep := vertexStart(t, vertexReply(tc.status, vertexGolden(t, tc.golden)))
		for _, stream := range []bool{false, true} {
			var err error
			if stream {
				_, err = anthropic.New(http.DefaultClient).ChatStream(context.Background(), vertexTarget(ep.URL), anthHello())
			} else {
				_, err = anthropic.New(http.DefaultClient).Chat(context.Background(), vertexTarget(ep.URL), anthHello())
			}
			var ve *core.VendorError
			if !errors.As(err, &ve) || ve.Kind != tc.kind || ve.HTTPStatus != tc.status {
				t.Errorf("%s (stream %v): %v, want %s", tc.golden, stream, err, tc.kind)
			}
		}
	}
}

func TestVertexConfigErrors(t *testing.T) {
	ep := vertexStart(t, vertexReply(200, `{}`))
	for _, tc := range []struct {
		name   string
		change func(*core.Target)
		msg    string
	}{
		{"platform bedrock", func(t *core.Target) { t.VendorSpec.Platform = "bedrock" }, `bobr: the anthropic adapter does not serve platform "bedrock"`},
		{"platform long", func(t *core.Target) { t.VendorSpec.Platform = strings.Repeat("p", 60) }, `bobr: the anthropic adapter does not serve platform "` + strings.Repeat("p", 40) + `"`},
		{"no region", func(t *core.Target) { t.VendorSpec.Region = "" }, "bobr: vendor fake-va on the vertex platform has no region"},
		{"no project in header mode", func(t *core.Target) { t.VendorSpec.Project = "" }, "bobr: vendor fake-va on the vertex platform has no project"},
		{"no project_id in the service account", func(t *core.Target) {
			t.VendorSpec.Project, t.VendorSpec.Auth, t.APIKey = "", core.AuthGoogleServiceAccount, `{"type":"service_account"}`
		}, "bobr: vendor fake-va on the vertex platform has no project"},
		{"a secret that is not a service account", func(t *core.Target) {
			t.VendorSpec.Auth, t.APIKey = core.AuthGoogleServiceAccount, "sk-plain"
		}, "bobr: the vendor's secret is not a service-account key"},
		// auth.Apply's own error (not a *core.VendorError) is a server_error with "bobr: " and its text.
		{"an auth mode that is not built", func(t *core.Target) { t.VendorSpec.Auth = "nope" }, "bobr: auth mode nope is not built"},
	} {
		target := vertexTarget(ep.URL)
		tc.change(&target)
		for _, stream := range []bool{false, true} {
			var err error
			if stream {
				_, err = anthropic.New(http.DefaultClient).ChatStream(context.Background(), target, anthHello())
			} else {
				_, err = anthropic.New(http.DefaultClient).Chat(context.Background(), target, anthHello())
			}
			var ve *core.VendorError
			if !errors.As(err, &ve) || ve.Kind != core.ErrServer || ve.Message != tc.msg {
				t.Errorf("%s (stream %v): %v, want server_error %q", tc.name, stream, err, tc.msg)
			}
		}
	}
	if n := len(ep.requests()); n != 0 {
		t.Errorf("%d requests sent", n)
	}
}

// vertexServiceAccount is a pretty-printed service-account key with a fresh RSA key and project_id demo-proj.
func vertexServiceAccount(t *testing.T, tokenURI string) string {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.MarshalIndent(map[string]string{
		"type": "service_account", "project_id": "demo-proj", "private_key_id": "kid-1",
		"private_key":  string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		"client_email": "vertex-test@demo-proj.iam.gserviceaccount.com", "token_uri": tokenURI,
	}, "", "  ")
	return string(b)
}

// vertexTokenOK reports whether a token request is a JWT-bearer grant with an RS256 assertion (the signature
// is not checked).
func vertexTokenOK(body []byte) bool {
	form, err := url.ParseQuery(string(body))
	if err != nil || form.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" {
		return false
	}
	parts := strings.Split(form.Get("assertion"), ".")
	if len(parts) != 3 {
		return false
	}
	head, err := base64.RawURLEncoding.DecodeString(parts[0])
	var h struct {
		Alg string `json:"alg"`
	}
	return err == nil && json.Unmarshal(head, &h) == nil && h.Alg == "RS256"
}

func TestVertexServiceAccount(t *testing.T) {
	answer := vertexGolden(t, "answer_text.json")
	ep := vertexStart(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		if r.URL.Path == "/token" {
			if !vertexTokenOK(body) {
				vertexReply(400, `{"error":"invalid_grant"}`)(w, r, body)
				return
			}
			vertexReply(200, `{"access_token":"ya29.t","expires_in":3600,"token_type":"Bearer"}`)(w, r, body)
			return
		}
		vertexReply(200, answer)(w, r, body)
	})
	target := vertexTarget(ep.URL)
	target.Vendor = "fake-va-sa" // a cache slot of its own
	target.VendorSpec.Auth, target.VendorSpec.Project = core.AuthGoogleServiceAccount, ""
	target.APIKey = vertexServiceAccount(t, ep.URL+"/token")
	ad := anthropic.New(http.DefaultClient)
	for i := range 2 {
		resp, err := ad.Chat(context.Background(), target, anthHello())
		if err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
		if resp.Content[0].Text != "Hello from Claude on Vertex." {
			t.Errorf("call %d: %+v", i, resp)
		}
	}
	var tokens, calls int
	for _, r := range ep.requests() {
		switch r.Path {
		case "/token":
			tokens++
		case strings.Replace(vertexRawPath, "/p1/", "/demo-proj/", 1):
			calls++
			if r.Header.Get("Authorization") != "Bearer ya29.t" || r.Header.Get("x-api-key") != "" {
				t.Errorf("vertex request headers %v", r.Header)
			}
		default:
			t.Errorf("unexpected request %s", r.Path)
		}
	}
	if tokens != 1 || calls != 2 {
		t.Errorf("%d token requests and %d vertex requests, want 1 and 2", tokens, calls)
	}

	// The vendor's own project wins over the key's project_id.
	target.VendorSpec.Project = "p1"
	if _, err := ad.Chat(context.Background(), target, anthHello()); err != nil {
		t.Fatal(err)
	}
	if got := ep.requests(); got[len(got)-1].Path != vertexRawPath {
		t.Errorf("with a vendor project: %s", got[len(got)-1].Path)
	}

	// A failed exchange is the signer's error, and no Vertex request goes out.
	refused := vertexStart(t, vertexReply(401, `{"error":"unauthorized_client"}`))
	bad := vertexTarget(refused.URL)
	bad.Vendor = "fake-va-refused"
	bad.VendorSpec.Auth = core.AuthGoogleServiceAccount
	bad.APIKey = vertexServiceAccount(t, refused.URL+"/token")
	_, err := ad.Chat(context.Background(), bad, anthHello())
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != core.ErrAuth || ve.Message != "the token exchange was refused: unauthorized_client" {
		t.Errorf("refused exchange: %v", err)
	}
	if got := refused.requests(); len(got) != 1 || got[0].Path != "/token" {
		t.Errorf("refused exchange: requests %v", got)
	}
}

func TestVertexFirstPartyUnchanged(t *testing.T) {
	_, seen := vertexChat(t, func(base string) core.Target { return vertexFirstParty(vertexTarget(base)) }, anthHello())
	if seen.Path != "/v1/messages" || seen.Header.Get("x-api-key") != "sk-first" || seen.Header.Get("anthropic-version") != anthropic.Version ||
		seen.Header.Get("Authorization") != "" {
		t.Errorf("%s, headers %v", seen.Path, seen.Header)
	}
	var body map[string]any
	if err := json.Unmarshal(seen.Body, &body); err != nil || body["model"] != "claude-x@20250101" || body["anthropic_version"] != nil {
		t.Errorf("body %s", seen.Body)
	}
}

func TestVertexAuthRegistered(t *testing.T) {
	info, ok := core.LookupAdapter("anthropic")
	if !ok || !slices.Contains(info.Auth, core.AuthGoogleServiceAccount) || !slices.Contains(info.Auth, core.AuthHeader) {
		t.Fatalf("anthropic auth modes %v", info.Auth)
	}
	spec := core.VendorSpec{Adapter: "anthropic", BaseURL: "https://us-east5-aiplatform.googleapis.com", Platform: "vertex",
		Region: "us-east5", Auth: core.AuthGoogleServiceAccount, KeyRef: "fake-va"}
	raw, _ := json.Marshal(spec)
	if _, err := core.DecodeSpec(core.KindVendor, raw); err != nil {
		t.Errorf("a vertex vendor with a service account is refused: %v", err)
	}
}
