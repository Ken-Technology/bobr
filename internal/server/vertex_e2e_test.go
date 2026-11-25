// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server_test

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// vertexE2EKey is a pretty-printed service-account key with a fresh RSA key, as Google hands it out.
func vertexE2EKey(t *testing.T, tokenURI string) string {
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
		"client_email": "vertex-e2e@demo-proj.iam.gserviceaccount.com", "client_id": "1234567890", "token_uri": tokenURI,
	}, "", "  ")
	return string(b) + "\n"
}

// Claude on Vertex through a whole server: the key is checked and stored compact, one token exchange serves
// two calls, a key whose token_uri is elsewhere is refused, and the export holds no key.
func TestVertexAnthropicEndToEnd(t *testing.T) {
	srv := servertest.Start(t)
	fv := fakevendor.Start(t) // POST /token is the google token format; it answers ya29.fake with no key set
	const rawPath = "/v1/projects/demo-proj/locations/us-east5/publishers/anthropic/models/claude-x@20250101:rawPredict"
	const answer = `{"id":"msg_vrtx_01","type":"message","role":"assistant","model":"claude-x","content":[{"type":"text","text":"hello"}],` +
		`"stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":12,"output_tokens":5}}`

	for _, w := range [][3]string{
		{"PUT", "/admin/v1/objects/vendor/fake-va", `{"spec":{"adapter":"anthropic","platform":"vertex","region":"us-east5","auth":"google_service_account","base_url":"` + fv.URL + `","key_ref":"fake-va"}}`},
		{"PUT", "/admin/v1/objects/model/claude-v", `{"spec":{"types":["chat"],"price":{"input":3,"output":15},"route":[{"vendors":[{"vendor":"fake-va","vendor_model":"claude-x@20250101"}]}]}}`},
		{"PUT", "/admin/v1/objects/group/support", `{"spec":{}}`},
		{"PUT", "/admin/v1/objects/operation/support.vertex", `{"spec":{"group":"support","type":"chat","settings":{"model":"claude-v"}}}`},
	} {
		if resp, body := srv.Do(t, w[0], w[1], w[2], core.HeaderReason, "test"); resp.StatusCode != 200 && resp.StatusCode != 204 {
			t.Fatalf("%s %s: %d %s", w[0], w[1], resp.StatusCode, body)
		}
	}
	putKey := func(key string) (*http.Response, []byte) {
		body, _ := json.Marshal(map[string]string{"value": key})
		return srv.Do(t, "PUT", "/admin/v1/secrets/fake-va", string(body), core.HeaderReason, "test")
	}
	if resp, body := putKey(vertexE2EKey(t, fv.URL+"/token")); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("put the pretty-printed key: %d %s", resp.StatusCode, body)
	}

	call := func(n int) {
		t.Helper()
		fv.Script(fakevendor.Reply{Path: rawPath, Body: answer})
		resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"model":"claude-v","messages":[{"role":"user","content":"Say hi"}]}`,
			core.HeaderOperation, "support.vertex")
		var out struct {
			Choices []struct {
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
			} `json:"choices"`
			Usage struct {
				PromptTokens     int `json:"prompt_tokens"`
				CompletionTokens int `json:"completion_tokens"`
			} `json:"usage"`
		}
		if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &out) != nil || len(out.Choices) != 1 ||
			out.Choices[0].Message.Content != "hello" || out.Usage.PromptTokens != 12 || out.Usage.CompletionTokens != 5 {
			t.Fatalf("call %d: %d %s", n, resp.StatusCode, body)
		}
	}
	call(1)
	call(2)

	var tokens, vertex int
	for _, r := range fv.Requests() {
		switch r.Path {
		case "/token":
			tokens++
			form, _ := url.ParseQuery(string(r.Body))
			if form.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" || form.Get("assertion") == "" {
				t.Errorf("token request form %v", form)
			}
		case rawPath:
			vertex++
			var body map[string]any
			if r.Header.Get("Authorization") != "Bearer ya29.fake" || r.Header.Get("x-api-key") != "" || r.Header.Get("anthropic-version") != "" ||
				json.Unmarshal(r.Body, &body) != nil || body["anthropic_version"] != "vertex-2023-10-16" || body["model"] != nil {
				t.Errorf("vertex request: headers %v, body %s", r.Header, r.Body)
			}
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.Path)
		}
	}
	if tokens != 1 || vertex != 2 {
		t.Fatalf("%d token requests and %d vertex requests, want 1 and 2", tokens, vertex)
	}

	// A key whose token_uri is on another port is refused, naming token_uri, and the stored key stays.
	other := fakevendor.Start(t)
	resp, body := putKey(vertexE2EKey(t, other.URL+"/token"))
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "token_uri") || strings.Contains(string(body), "PRIVATE KEY") {
		t.Fatalf("put a key with token_uri elsewhere: %d %s", resp.StatusCode, body)
	}
	call(3)
	if n := len(other.Requests()); n != 0 {
		t.Errorf("the refused key's token_uri got %d requests", n)
	}

	// The export holds no key.
	stdout := srv.MustCLI(t, "export")
	if !strings.Contains(stdout, "fake-va") || strings.Contains(stdout, "PRIVATE KEY") || strings.Contains(stdout, "private_key") {
		t.Errorf("export:\n%s", stdout)
	}
}
