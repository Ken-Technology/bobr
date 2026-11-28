// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package gemini

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/adapter/auth"
	"github.com/Ken-Technology/bobr/internal/core"
)

func TestGeminiKeyHeaders(t *testing.T) {
	for _, c := range []struct {
		name, platform, keyHeader string
		header, value             string // the header that carries the key, and its value
	}{
		{"ai studio", "", "", "x-goog-api-key", "k"},
		{"ai_studio named", "ai_studio", "", "x-goog-api-key", "k"},
		{"vertex", "vertex", "", "Authorization", "Bearer k"},
		{"key header on ai studio", "", "X-Key", "X-Key", "k"},
		{"key header on vertex", "vertex", "X-Key", "X-Key", "k"},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := newRecorder(t, 200, nil, []byte(okAnswer))
			tg := goldenTarget{VendorModel: "gemini-2.5-flash", Platform: c.platform, Region: "us-central1", Project: "p1"}.target(srv.URL)
			if c.platform != platformVertex {
				tg.VendorSpec.Region, tg.VendorSpec.Project = "", ""
			}
			tg.KeyHeader = c.keyHeader
			tg.Headers = map[string]string{"X-Team": "search"}
			tg.VendorSpec.Query = map[string]string{"zeta": "1", "alpha": "two words"}
			if _, err := chat(t, tg, hi()); err != nil {
				t.Fatal(err)
			}
			r := srv.got()[0]
			if got := r.Header.Get(c.header); got != c.value {
				t.Errorf("%s = %q, want %q", c.header, got, c.value)
			}
			for _, h := range []string{"x-goog-api-key", "Authorization", "X-Key"} {
				if !strings.EqualFold(h, c.header) && r.Header.Get(h) != "" {
					t.Errorf("%s is set too: %q", h, r.Header.Get(h))
				}
			}
			if r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Accept") != "application/json" || r.Header.Get("X-Team") != "search" {
				t.Errorf("headers: %v", r.Header)
			}
			if r.Query != "alpha=two+words&zeta=1" {
				t.Errorf("query = %q, want the vendor's query sorted by name and no key", r.Query)
			}
		})
	}
}

// The signers this package's tests register, once per test binary: -count=2 runs a test twice in one process.
var (
	signersOnce sync.Once
	signMu      sync.Mutex
	signSaw     http.Header
)

func registerTestSigners() {
	signersOnce.Do(func() {
		auth.Register("test_sign", func(_ context.Context, _ *http.Client, req *http.Request, _ core.Target) error {
			signMu.Lock()
			signSaw = req.Header.Clone()
			signMu.Unlock()
			req.Header.Set("Authorization", "Bearer signed")
			return nil
		})
		auth.Register("test_fail", func(context.Context, *http.Client, *http.Request, core.Target) error {
			return errors.New("the token exchange failed")
		})
		auth.Register("test_fail_vendor", func(context.Context, *http.Client, *http.Request, core.Target) error {
			return &core.VendorError{Kind: core.ErrAuth, HTTPStatus: 400, Message: "the token endpoint refused the service account"}
		})
		auth.Register("test_fail_wrapped", func(context.Context, *http.Client, *http.Request, core.Target) error {
			return fmt.Errorf("google_service_account: %w",
				&core.VendorError{Kind: core.ErrAuth, HTTPStatus: 400, Message: "the token endpoint refused the service account"})
		})
	})
}

func TestGeminiSignsThroughAuthApply(t *testing.T) {
	registerTestSigners()
	srv := newRecorder(t, 200, nil, []byte(okAnswer))
	tg := goldenTarget{VendorModel: "gemini-2.5-flash", Platform: "vertex", Region: "us-central1", Project: "p1"}.target(srv.URL)
	tg.APIKey = `{"type":"service_account","project_id":"p1"}`
	tg.Headers = map[string]string{"X-Team": "search"}
	tg.VendorSpec.Auth = "test_sign"
	if _, err := chat(t, tg, hi()); err != nil {
		t.Fatal(err)
	}
	r := srv.got()[0]
	if r.Header.Get("Authorization") != "Bearer signed" || r.Header.Get("x-goog-api-key") != "" {
		t.Errorf("the vendor got Authorization %q, x-goog-api-key %q", r.Header.Get("Authorization"), r.Header.Get("x-goog-api-key"))
	}
	if r.Path != "/v1/projects/p1/locations/us-central1/publishers/google/models/gemini-2.5-flash:generateContent" {
		t.Errorf("path = %s", r.Path)
	}
	signMu.Lock()
	saw := signSaw
	signMu.Unlock()
	if saw.Get("Content-Type") != "application/json" || saw.Get("Accept") != "application/json" || saw.Get("X-Team") != "search" {
		t.Errorf("the signer ran before every header was set: %v", saw)
	}
	if saw.Get("Authorization") != "" || saw.Get("x-goog-api-key") != "" {
		t.Errorf("the adapter set a key in a signed mode: %v", saw)
	}

	// A signer that fails: no request is sent. A plain error is server_error; a VendorError comes back as is.
	for _, c := range []struct {
		mode string
		kind core.ErrorKind
		msg  string
	}{
		{"test_fail", core.ErrServer, "bobr: the token exchange failed"},
		{"test_fail_vendor", core.ErrAuth, "the token endpoint refused the service account"},
		{"test_fail_wrapped", core.ErrAuth, "the token endpoint refused the service account"},
	} {
		tg.VendorSpec.Auth = c.mode
		resp, err := chat(t, tg, hi())
		ve, ok := err.(*core.VendorError)
		if resp != nil || !ok || ve.Kind != c.kind || ve.Message != c.msg {
			t.Errorf("%s: Chat = %v, %v; want %s %q", c.mode, resp, err, c.kind, c.msg)
		}
	}
	if n := len(srv.got()); n != 1 {
		t.Errorf("the vendor got %d requests, want only the signed one", n)
	}
}

func TestGeminiVertexProject(t *testing.T) {
	sa := `{"type": "service_account", "project_id": "from-key", "client_email": "x@from-key.iam.gserviceaccount.com"}`
	for _, c := range []struct {
		name string
		t    core.Target
		want string
	}{
		{"the spec's project wins", core.Target{APIKey: sa, VendorSpec: core.VendorSpec{Project: "p1", Auth: core.AuthGoogleServiceAccount}}, "p1"},
		{"the spec's project in header mode", core.Target{APIKey: "token", VendorSpec: core.VendorSpec{Project: "p1"}}, "p1"},
		{"the key's project_id", core.Target{APIKey: sa, VendorSpec: core.VendorSpec{Auth: core.AuthGoogleServiceAccount}}, "from-key"},
	} {
		if got, err := vertexProject(c.t); err != nil || got != c.want {
			t.Errorf("%s: vertexProject = %q, %v; want %q", c.name, got, err, c.want)
		}
	}
	for _, c := range []core.Target{
		{Vendor: "vx", APIKey: sa}, // header mode never reads the key as JSON
		{Vendor: "vx", APIKey: sa, VendorSpec: core.VendorSpec{Auth: core.AuthHeader}},
		{Vendor: "vx", APIKey: "not json", VendorSpec: core.VendorSpec{Auth: core.AuthGoogleServiceAccount}},
		{Vendor: "vx", APIKey: `{"project_id": ""}`, VendorSpec: core.VendorSpec{Auth: core.AuthGoogleServiceAccount}},
	} {
		_, err := vertexProject(c)
		ve, ok := err.(*core.VendorError)
		if !ok || ve.Kind != core.ErrServer || ve.Message != "bobr: vendor vx on the vertex platform has no project" {
			t.Errorf("vertexProject(%+v) = %v, want server_error with no project", c.VendorSpec, err)
		}
	}
	// The secret's project_id goes in the path only when it is a Google name, as the spec's project must be.
	for _, id := range []string{"../../other", "My_Proj", "p1?alt=sse", strings.Repeat("p", 64)} {
		key, _ := json.Marshal(map[string]string{"type": "service_account", "project_id": id})
		_, err := vertexProject(core.Target{Vendor: "vx", APIKey: string(key), VendorSpec: core.VendorSpec{Auth: core.AuthGoogleServiceAccount}})
		ve, ok := err.(*core.VendorError)
		if !ok || ve.Kind != core.ErrServer || ve.Message != "bobr: the project_id in the secret of vendor vx must be lowercase letters, digits and dashes" {
			t.Errorf("vertexProject with project_id %q = %v, want server_error", id, err)
		}
	}

	srv := newRecorder(t, 200, nil, []byte(okAnswer))
	tg := goldenTarget{VendorModel: "gemini-2.5-flash", Platform: "vertex", Region: "us-central1"}.target(srv.URL)
	resp, err := chat(t, tg, hi())
	if ve, ok := err.(*core.VendorError); resp != nil || !ok || ve.Kind != core.ErrServer || !strings.Contains(ve.Message, "has no project") {
		t.Errorf("Chat on vertex with no project = %v, %v; want server_error", resp, err)
	}
	if n := len(srv.got()); n != 0 {
		t.Errorf("the vendor got %d requests, want none", n)
	}
}

func TestGeminiRequestRefusals(t *testing.T) {
	text := func(s string) []core.ContentPart { return []core.ContentPart{{Type: core.PartText, Text: s}} }
	user := core.Message{Role: core.RoleUser, Content: text("hi")}
	long := strings.Repeat("é", 100)
	for _, c := range []struct {
		name    string
		req     core.Request
		budgets map[core.ThinkingLevel]int
		msg     string
	}{
		{"no messages", core.Request{}, nil, "bobr: a Gemini request needs at least one message"},
		{"only a system message", core.Request{System: text("be brief"), Messages: []core.Message{{Role: core.RoleSystem, Content: text("x")}}}, nil,
			"bobr: a Gemini request needs at least one message"},
		{"a tool result that answers no call", core.Request{Messages: []core.Message{user,
			{Role: core.RoleTool, ToolCallID: "call_x", Content: text("42")}}}, nil, "bobr: tool result call_x answers no earlier tool call"},
		{"a tool result whose call came after it", core.Request{Messages: []core.Message{user,
			{Role: core.RoleTool, ToolCallID: "call_1", Content: text("42")},
			{Role: core.RoleAssistant, ToolCalls: []core.ToolCall{{ID: "call_1", Name: "f", Arguments: json.RawMessage(`{}`)}}}}}, nil,
			"bobr: tool result call_1 answers no earlier tool call"},
		{"a long tool result id is cut", core.Request{Messages: []core.Message{user,
			{Role: core.RoleTool, ToolCallID: long, Content: text("42")}}}, nil,
			"bobr: tool result " + strings.Repeat("é", 40) + " answers no earlier tool call"},
		{"tool arguments that are not an object", core.Request{Messages: []core.Message{user,
			{Role: core.RoleAssistant, ToolCalls: []core.ToolCall{{ID: "call_1", Name: "f", Arguments: json.RawMessage(`[1]`)}}}}}, nil,
			"bobr: tool call call_1 has arguments that are not a JSON object"},
		{"tool arguments of blanks", core.Request{Messages: []core.Message{user,
			{Role: core.RoleAssistant, ToolCalls: []core.ToolCall{{ID: "call_1", Name: "f", Arguments: json.RawMessage(`  `)}}}}}, nil,
			"bobr: tool call call_1 has arguments that are not a JSON object"},
		{"a level with no budget", core.Request{Messages: []core.Message{user}, Thinking: core.ThinkingHigh},
			map[core.ThinkingLevel]int{core.ThinkingLow: 1024}, "bobr: the model declares no thinking budget for level high"},
		{"an image in the system prompt", core.Request{System: []core.ContentPart{{Type: core.PartImage, ImageURL: "https://example.com/a.png"}},
			Messages: []core.Message{user}}, nil, "bobr: the system prompt of a Gemini vendor takes only text, not a image part"},
		{"an audio part", core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: "input_audio"}}}}}, nil,
			"bobr: a input_audio part cannot be sent to a Gemini vendor"},
		{"an image in a tool result", core.Request{Messages: []core.Message{user,
			{Role: core.RoleAssistant, ToolCalls: []core.ToolCall{{ID: "c", Name: "f"}}},
			{Role: core.RoleTool, ToolCallID: "c", Content: []core.ContentPart{{Type: core.PartImage, ImageURL: "https://example.com/a.png"}}}}}, nil,
			"bobr: a image part cannot be sent to a Gemini vendor"},
		// A native call's caller chooses the type: one that is not plain, or longer than 64 bytes, is not named back.
		{"a part type with a newline", core.Request{Messages: []core.Message{{Role: core.RoleUser,
			Content: []core.ContentPart{{Type: "x\ny"}}}}}, nil, "bobr: a part of that type cannot be sent to a Gemini vendor"},
		{"a part type of 200 bytes", core.Request{Messages: []core.Message{{Role: core.RoleUser,
			Content: []core.ContentPart{{Type: core.PartType(strings.Repeat("a", 200))}}}}}, nil,
			"bobr: a part of that type cannot be sent to a Gemini vendor"},
		{"a part type of 50 bytes", core.Request{Messages: []core.Message{{Role: core.RoleUser,
			Content: []core.ContentPart{{Type: core.PartType(strings.Repeat("a", 50))}}}}}, nil,
			"bobr: a " + strings.Repeat("a", 40) + " part cannot be sent to a Gemini vendor"},
		{"a system part type with a newline", core.Request{System: []core.ContentPart{{Type: core.PartType("x\n" + strings.Repeat("a", 200))}},
			Messages: []core.Message{user}}, nil, "bobr: the system prompt of a Gemini vendor takes only text, not a part of that type"},
		{"a tool result part type with a newline", core.Request{Messages: []core.Message{user,
			{Role: core.RoleAssistant, ToolCalls: []core.ToolCall{{ID: "c", Name: "f"}}},
			{Role: core.RoleTool, ToolCallID: "c", Content: []core.ContentPart{{Type: core.PartType("x\n" + strings.Repeat("a", 200))}}}}}, nil,
			"bobr: a part of that type cannot be sent to a Gemini vendor"},
		{"a data URI that is not base64", core.Request{Messages: []core.Message{{Role: core.RoleUser,
			Content: []core.ContentPart{{Type: core.PartImage, ImageURL: "data:image/png,abc"}}}}}, nil,
			"bobr: a image data URI must be base64 with a media type"},
		{"an image with no URL", core.Request{Messages: []core.Message{{Role: core.RoleUser,
			Content: []core.ContentPart{{Type: core.PartImage}}}}}, nil, "bobr: a image part with no URL cannot be sent to a Gemini vendor"},
		// Vertex reads gs:// with the operator's credentials: only http(s) URLs and data URIs go to the vendor.
		{"a gs:// document", core.Request{Messages: []core.Message{{Role: core.RoleUser,
			Content: []core.ContentPart{{Type: core.PartDocument, DocumentURL: "gs://b/a.pdf"}}}}}, nil,
			"bobr: a document URL must be http or https, or a base64 data URI"},
		{"a file:// image", core.Request{Messages: []core.Message{{Role: core.RoleUser,
			Content: []core.ContentPart{{Type: core.PartImage, ImageURL: "file:///etc/passwd"}}}}}, nil,
			"bobr: a image URL must be http or https, or a base64 data URI"},
		{"an https URL with no host", core.Request{Messages: []core.Message{{Role: core.RoleUser,
			Content: []core.ContentPart{{Type: core.PartImage, ImageURL: "https:///a.png"}}}}}, nil,
			"bobr: a image URL must be http or https, or a base64 data URI"},
		{"a URL with no scheme", core.Request{Messages: []core.Message{{Role: core.RoleUser,
			Content: []core.ContentPart{{Type: core.PartImage, ImageURL: "//example.com/a.png"}}}}}, nil,
			"bobr: a image URL must be http or https, or a base64 data URI"},
		{"an unknown tool choice", core.Request{Messages: []core.Message{user}, ToolChoice: &core.ToolChoice{Mode: "some"}}, nil,
			"bobr: tool_choice mode must be auto, none, required or tool"},
		{"an unknown role", core.Request{Messages: []core.Message{{Role: "developer", Content: text("x")}}}, nil,
			`bobr: a message with role "developer" cannot be sent to a Gemini vendor`},
		{"an unknown thinking level", core.Request{Messages: []core.Message{user}, Thinking: "extreme"}, nil,
			`bobr: the thinking level "extreme" is not known`},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := newRecorder(t, 200, nil, []byte(okAnswer))
			tg := goldenTarget{VendorModel: "gemini-2.5-flash", ThinkingBudgets: c.budgets}.target(srv.URL)
			resp, err := chat(t, tg, &c.req)
			ve, ok := err.(*core.VendorError)
			if resp != nil || !ok || ve.Kind != core.ErrBadRequest || ve.Message != c.msg {
				t.Errorf("Chat = %v, %v; want bad_request %q", resp, err, c.msg)
			}
			if ok && !utf8.ValidString(ve.Message) {
				t.Errorf("the message is not valid UTF-8: %q", ve.Message)
			}
			if n := len(srv.got()); n != 0 {
				t.Errorf("the vendor got %d requests, want none", n)
			}
		})
	}
}

func TestGeminiCheckSpec(t *testing.T) {
	for _, s := range []core.VendorSpec{
		{},
		{Platform: "ai_studio"},
		{Platform: "vertex", Region: "us-central1"},
		{Platform: "vertex", Region: "global", Auth: core.AuthGoogleServiceAccount},
		{Platform: "vertex", Region: "europe-west4", Project: "my-proj-123"},
		// Authorization carries no key on AI Studio, nor on Vertex with a key_header.
		{Headers: map[string]string{"Authorization": "x"}},
		{Platform: "vertex", Region: "us-central1", KeyHeader: "X-Key", Headers: map[string]string{"Authorization": "x"}},
		{Query: map[string]string{"alt": "json", "keys": "x"}},
	} {
		if err := checkSpec(s); err != nil {
			t.Errorf("checkSpec(%+v) = %v, want nil", s, err)
		}
	}
	for _, c := range []struct {
		spec core.VendorSpec
		msg  string
	}{
		{core.VendorSpec{Platform: "azure"}, `platform must be ai_studio or vertex, got "azure"`},
		{core.VendorSpec{Platform: "vertex"}, "region is required on the vertex platform"},
		{core.VendorSpec{Auth: core.AuthGoogleServiceAccount}, "auth google_service_account needs platform vertex"},
		{core.VendorSpec{Platform: "ai_studio", Auth: core.AuthGoogleServiceAccount}, "auth google_service_account needs platform vertex"},
		{core.VendorSpec{Platform: "vertex", Region: "us.central1"}, "region must be lowercase letters, digits and dashes"},
		{core.VendorSpec{Platform: "vertex", Region: "US-CENTRAL1"}, "region must be lowercase letters, digits and dashes"},
		{core.VendorSpec{Platform: "vertex", Region: strings.Repeat("a", 64)}, "region must be lowercase letters, digits and dashes"},
		{core.VendorSpec{Platform: "vertex", Region: "us-central1", Project: "my_proj"}, "project must be lowercase letters, digits and dashes"},
		{core.VendorSpec{Platform: "vertex", Region: "us-central1", Project: strings.Repeat("p", 64)}, "project must be lowercase letters, digits and dashes"},
		{core.VendorSpec{Platform: "vertex", Project: "my_proj"},
			"region is required on the vertex platform; project must be lowercase letters, digits and dashes"},
		{core.VendorSpec{Platform: "vertex", Region: "us-central1", Headers: map[string]string{"authorization": "Bearer t"}},
			"headers must not set authorization, which carries the vendor key on the vertex platform; store the key as a secret and name it in key_ref"},
		{core.VendorSpec{Platform: "vertex", Region: "us-central1", Auth: core.AuthHeader, Headers: map[string]string{"Authorization": "Bearer t"}},
			"headers must not set Authorization, which carries the vendor key on the vertex platform; store the key as a secret and name it in key_ref"},
		{core.VendorSpec{Query: map[string]string{"key": "k"}},
			"query must not set key, which carries a Google key or token; store the key as a secret and name it in key_ref"},
		{core.VendorSpec{Platform: "vertex", Region: "us-central1", Query: map[string]string{"access_token": "t", "KEY": "k"}},
			"query must not set KEY, which carries a Google key or token; store the key as a secret and name it in key_ref; " +
				"query must not set access_token, which carries a Google key or token; store the key as a secret and name it in key_ref"},
	} {
		if err := checkSpec(c.spec); err == nil || err.Error() != c.msg {
			t.Errorf("checkSpec(%+v) = %v, want %q", c.spec, err, c.msg)
		}
	}
	if err := checkSpec(core.VendorSpec{Platform: "vertex", Region: strings.Repeat("a", 63)}); err != nil {
		t.Errorf("a 63-character region: %v", err)
	}
}

func TestGeminiRegistered(t *testing.T) {
	if !core.KnownAdapter("gemini") {
		t.Fatal("gemini is not a registered adapter")
	}
	info, _ := core.LookupAdapter("gemini")
	if info.KeyHeader != "x-goog-api-key" || !slices.Contains(info.Auth, core.AuthGoogleServiceAccount) || !slices.Contains(info.Auth, core.AuthHeader) || info.Check == nil {
		t.Errorf("info = %+v", info)
	}
	if got := core.ServedTypes(core.VendorSpec{Adapter: "gemini"}); !slices.Equal(got, []core.OperationType{core.TypeChat, core.TypeEmbedding}) {
		t.Errorf("served types = %v, want [chat embedding]", got)
	}
	// Embed answers unavailable on vertex, so a Vertex vendor does not serve embedding.
	for _, c := range []struct {
		platform string
		want     []core.OperationType
	}{
		{platformAIStudio, []core.OperationType{core.TypeChat, core.TypeEmbedding}},
		{platformVertex, []core.OperationType{core.TypeChat}},
	} {
		if got := core.ServedTypes(core.VendorSpec{Adapter: "gemini", Platform: c.platform}); !slices.Equal(got, c.want) {
			t.Errorf("served types on %s = %v, want %v", c.platform, got, c.want)
		}
	}
	if info, _ := core.LookupAdapter("gemini"); !slices.Equal(info.Types, []core.OperationType{core.TypeChat, core.TypeEmbedding}) {
		t.Errorf("the adapter's types changed to %v after a vertex lookup", info.Types)
	}
	a := New(nil)
	if a.Name() != "gemini" {
		t.Errorf("Name = %q", a.Name())
	}
	if _, err := a.Embed(context.Background(), core.Target{}, &core.EmbedRequest{Input: []string{"x"}}); errors.Is(err, core.ErrUnsupported) {
		t.Errorf("Embed = %v, want the adapter's own answer", err)
	}
	if _, err := a.ChatStream(context.Background(), core.Target{}, hi()); errors.Is(err, core.ErrUnsupported) {
		t.Errorf("ChatStream = %v, want the adapter's own answer", err)
	}
}

// An answer with no responseId and no modelVersion gets a generated id and the target's model; a field of the
// wrong type is skipped, not fatal.
func TestGeminiAnswerDefaults(t *testing.T) {
	srv := newRecorder(t, 200, nil, []byte(`{"candidates":[{"content":{"parts":[{"text":"hi"}]},"index":"zero","citationMetadata":{}}],`+
		`"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":"two"}}`))
	resp, err := chat(t, goldenTarget{VendorModel: "models/gemini-2.5-flash"}.target(srv.URL), hi())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(resp.ID, "gen-") || len(resp.ID) != len("gen-")+36 {
		t.Errorf("ID = %q, want gen-<uuid>", resp.ID)
	}
	if resp.VendorModel != "models/gemini-2.5-flash" || resp.FinishReason != "stop" || resp.Format != "gemini" {
		t.Errorf("response = %+v", resp)
	}
	if resp.Usage.InputTokens != 3 || resp.Usage.OutputTokens != 0 {
		t.Errorf("usage = %+v", resp.Usage)
	}
}

func TestGeminiAnswerLimits(t *testing.T) {
	old := maxAnswer
	maxAnswer = 64
	t.Cleanup(func() { maxAnswer = old })
	srv := newRecorder(t, 200, nil, []byte(okAnswer))
	resp, err := chat(t, goldenTarget{VendorModel: "m"}.target(srv.URL), hi())
	if ve, ok := err.(*core.VendorError); resp != nil || !ok || ve.Kind != core.ErrBadOutput {
		t.Errorf("an answer over maxAnswer: %v, %v; want bad_output", resp, err)
	}

	srv.Close() // a vendor that cannot be reached
	resp, err = chat(t, goldenTarget{VendorModel: "m"}.target(srv.URL), hi())
	if ve, ok := err.(*core.VendorError); resp != nil || !ok || ve.Kind != core.ErrServer || ve.Message != "connection failed" {
		t.Errorf("no answer: %v, %v; want server_error connection failed", resp, err)
	}
}
