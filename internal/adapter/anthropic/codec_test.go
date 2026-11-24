// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package anthropic_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/adapter/anthropic"
	"github.com/Ken-Technology/bobr/internal/core"
)

// anthEncode encodes req for a target with vendor model "m" and returns the body as a map.
func anthEncode(t *testing.T, req *core.Request) map[string]any {
	t.Helper()
	return anthEncodeFor(t, req, core.Target{VendorModel: "m"})
}

func anthEncodeFor(t *testing.T, req *core.Request, target core.Target) map[string]any {
	t.Helper()
	b, err := anthropic.EncodeRequest(req, target)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal(b, &body); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	return body
}

// anthRefused asserts that EncodeRequest refuses req with a bad_request whose message contains want.
func anthRefused(t *testing.T, req *core.Request, want string) {
	t.Helper()
	b, err := anthropic.EncodeRequest(req, core.Target{VendorModel: "m"})
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != core.ErrBadRequest || ve.HTTPStatus != 0 || !strings.Contains(ve.Message, want) || b != nil {
		t.Fatalf("err = %v, body %s; want bad_request %q", err, b, want)
	}
}

func anthUser(parts ...core.ContentPart) core.Message {
	return core.Message{Role: core.RoleUser, Content: parts}
}

func anthText(s string) core.ContentPart { return core.ContentPart{Type: core.PartText, Text: s} }

func TestEncodeDefaults(t *testing.T) {
	body := anthEncode(t, anthHello())
	anthField(t, body, "max_tokens", `4096`)
	anthField(t, body, "model", `"m"`)
	for _, k := range []string{"thinking", "output_config", "system", "temperature", "top_p", "stop_sequences", "stream", "service_tier"} {
		if _, ok := body[k]; ok {
			t.Errorf("body has %q", k)
		}
	}
}

func TestEncodeThinking(t *testing.T) {
	for level, want := range map[core.ThinkingLevel][2]string{
		core.ThinkingNone:    {`{"type":"disabled"}`, `null`},
		core.ThinkingMinimal: {`{"type":"adaptive"}`, `{"effort":"low"}`},
		core.ThinkingLow:     {`{"type":"adaptive"}`, `{"effort":"low"}`},
		core.ThinkingMedium:  {`{"type":"adaptive"}`, `{"effort":"medium"}`},
		core.ThinkingHigh:    {`{"type":"adaptive"}`, `{"effort":"high"}`},
		core.ThinkingMax:     {`{"type":"adaptive"}`, `{"effort":"max"}`},
	} {
		req := anthHello()
		req.Thinking = level
		body := anthEncode(t, req)
		anthField(t, body, "thinking", want[0])
		anthField(t, body, "output_config", want[1])
	}
}

func TestEncodeImages(t *testing.T) {
	req := &core.Request{Messages: []core.Message{anthUser(
		core.ContentPart{Type: core.PartImage, ImageURL: "data:image/png;base64,AAAA", Raw: json.RawMessage(`{"type":"image_url"}`)},
		core.ContentPart{Type: core.PartImage, ImageURL: "https://example.com/a.png"},
		anthText("What is in these?"),
	)}, Format: "openai"}
	anthField(t, anthEncode(t, req), "messages", `[{"role":"user","content":[
		{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AAAA"}},
		{"type":"image","source":{"type":"url","url":"https://example.com/a.png"}},
		{"type":"text","text":"What is in these?"}]}]`)
}

func TestEncodeThinkingParts(t *testing.T) {
	req := &core.Request{Messages: []core.Message{
		anthUser(anthText("Q")),
		{Role: core.RoleAssistant, Content: []core.ContentPart{
			{Type: core.PartThinking, Text: "", Signature: "sig-1"},
			{Type: core.PartThinking, Text: "from another vendor"},
			anthText("A"),
		}},
		anthUser(anthText("Q2"), anthText("")),
	}}
	anthField(t, anthEncode(t, req), "messages", `[
		{"role":"user","content":[{"type":"text","text":"Q"}]},
		{"role":"assistant","content":[{"type":"thinking","thinking":"","signature":"sig-1"},{"type":"text","text":"A"}]},
		{"role":"user","content":[{"type":"text","text":"Q2"}]}]`)
}

func TestEncodeExtra(t *testing.T) {
	req := anthHello()
	req.Extra = map[string]json.RawMessage{"top_k": json.RawMessage(`5`), "metadata": json.RawMessage(`{"user_id":"u-1"}`),
		"model": json.RawMessage(`"caller-model"`), "stream": json.RawMessage(`true`)}
	req.Format = "anthropic"
	body := anthEncode(t, req)
	anthField(t, body, "top_k", `5`)
	anthField(t, body, "metadata", `{"user_id":"u-1"}`)
	anthField(t, body, "model", `"m"`) // a key the body has is never replaced
	if _, ok := body["stream"]; ok {
		t.Errorf("Extra asked for a stream: %v", body)
	}

	req.Format = "openai"
	body = anthEncode(t, req)
	for _, k := range []string{"top_k", "metadata"} {
		if _, ok := body[k]; ok {
			t.Errorf("format openai: body has %q", k)
		}
	}
}

func TestEncodeRawPart(t *testing.T) {
	doc := core.ContentPart{Type: "document", Raw: json.RawMessage(`{"type":"document","source":{"type":"file","file_id":"file_011"},"title":"T","n":12345678901234567890}`)}
	req := &core.Request{Messages: []core.Message{anthUser(doc, anthText("Summarize it."))}, Format: "anthropic"}
	b, err := anthropic.EncodeRequest(req, core.Target{VendorModel: "m"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"n":12345678901234567890`) {
		t.Fatalf("a number of the raw block changed: %s", b)
	}
	var body map[string]any
	_ = json.Unmarshal(b, &body)
	anthField(t, body, "messages", `[{"role":"user","content":[
		{"type":"document","source":{"type":"file","file_id":"file_011"},"title":"T","n":12345678901234567890},
		{"type":"text","text":"Summarize it."}]}]`)

	req.Format = "openai"
	anthRefused(t, req, "a document part cannot be sent to an Anthropic-format vendor")
}

func TestEncodeSystem(t *testing.T) {
	req := &core.Request{
		System: []core.ContentPart{anthText("Be brief.")},
		Messages: []core.Message{
			anthUser(anthText("Q")),
			{Role: core.RoleSystem, Content: []core.ContentPart{anthText("Answer in French.")}},
		},
	}
	body := anthEncode(t, req)
	anthField(t, body, "system", `[{"type":"text","text":"Be brief."},{"type":"text","text":"Answer in French."}]`)
	anthField(t, body, "messages", `[{"role":"user","content":[{"type":"text","text":"Q"}]}]`)

	req.System = []core.ContentPart{{Type: core.PartImage, ImageURL: "https://example.com/a.png"}}
	anthRefused(t, req, "the system prompt of an Anthropic-format vendor takes only text")

	anthRefused(t, &core.Request{Messages: []core.Message{anthUser(anthText(""))}}, "the request has no message for an Anthropic-format vendor")
	anthRefused(t, &core.Request{}, "the request has no message for an Anthropic-format vendor")
}

func TestEncodeToolsRefused(t *testing.T) {
	withTools := anthHello()
	withTools.Tools = []core.Tool{{Name: "get_weather"}}
	anthRefused(t, withTools, "tools arrive in a later release")

	withChoice := anthHello()
	withChoice.ToolChoice = &core.ToolChoice{Mode: "auto"}
	anthRefused(t, withChoice, "tools arrive in a later release")

	withSchema := anthHello()
	withSchema.ResponseFormat = &core.ResponseFormat{Type: "json_schema", Schema: json.RawMessage(`{"type":"object"}`)}
	anthRefused(t, withSchema, "JSON output arrives in a later release")

	plain := anthHello()
	plain.ResponseFormat = &core.ResponseFormat{Type: "text"}
	anthEncode(t, plain)

	toolMsg := anthHello()
	toolMsg.Messages = append(toolMsg.Messages, core.Message{Role: core.RoleTool, ToolCallID: "c1", Content: []core.ContentPart{anthText("18 C")}})
	anthRefused(t, toolMsg, "tools arrive in a later release")

	calls := anthHello()
	calls.Messages = append(calls.Messages, core.Message{Role: core.RoleAssistant,
		ToolCalls: []core.ToolCall{{ID: "c1", Name: "get_weather", Arguments: json.RawMessage(`{}`)}}})
	anthRefused(t, calls, "tools arrive in a later release")
}

func TestEncodeTargetAndHiddenFields(t *testing.T) {
	topP := 0.9
	req := anthHello()
	req.TopP, req.PromptCacheKey, req.SessionID, req.Stream = &topP, "cache-key-1", "session-1", true
	b, err := anthropic.EncodeRequest(req, core.Target{VendorModel: "m", ServiceTier: "standard_only", MaxTokensField: "max_completion_tokens"})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"cache-key-1", "session-1", "max_completion_tokens", `"stream"`} {
		if strings.Contains(string(b), s) {
			t.Errorf("body holds %s: %s", s, b)
		}
	}
	var body map[string]any
	_ = json.Unmarshal(b, &body)
	anthField(t, body, "service_tier", `"standard_only"`)
	anthField(t, body, "top_p", `0.9`)
	anthField(t, body, "max_tokens", `4096`)
}

// anthWant is a golden answer: the response DecodeResponse must give, or the kind of its error.
type anthWant struct {
	ErrorKind core.ErrorKind `json:"error_kind"`
	core.Response
}

// anthNormal is v marshalled and decoded again, so two values compare by their JSON.
func anthNormal(t *testing.T, v any) any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestDecodeGolden(t *testing.T) {
	files, err := filepath.Glob("testdata/decode/*.want.json")
	if err != nil || len(files) < 8 {
		t.Fatalf("golden files: %v %v", files, err)
	}
	for _, wantFile := range files {
		name := strings.TrimSuffix(filepath.Base(wantFile), ".want.json")
		t.Run(name, func(t *testing.T) {
			in, err := os.ReadFile(filepath.Join("testdata/decode", name+".json"))
			if err != nil {
				t.Fatal(err)
			}
			wantJSON, err := os.ReadFile(wantFile)
			if err != nil {
				t.Fatal(err)
			}
			var want anthWant
			if err := json.Unmarshal(wantJSON, &want); err != nil {
				t.Fatal(err)
			}
			got, err := anthropic.DecodeResponse(in)
			if want.ErrorKind != "" {
				var ve *core.VendorError
				if !errors.As(err, &ve) || ve.Kind != want.ErrorKind || ve.HTTPStatus != 200 {
					t.Fatalf("err = %v, want %s", err, want.ErrorKind)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if want.ID == "" { // the file names only the error
				return
			}
			if got == nil {
				t.Fatal("no response")
			}
			if !json.Valid(got.Usage.Raw) {
				t.Fatalf("usage raw = %s", got.Usage.Raw)
			}
			got.Usage.Raw = nil
			if g, w := anthNormal(t, got), anthNormal(t, &want.Response); !reflect.DeepEqual(g, w) {
				gb, _ := json.Marshal(got)
				t.Fatalf("got  %s\nwant %s", gb, wantJSON)
			}
		})
	}
}

func TestDecodeEdges(t *testing.T) {
	for name, c := range map[string]struct {
		body string
		kind core.ErrorKind
	}{
		"no content":          {`{"id":"m","type":"message","model":"x","stop_reason":"end_turn"}`, core.ErrBadOutput},
		"null content":        {`{"id":"m","content":null}`, core.ErrBadOutput},
		"an array":            {`[]`, core.ErrBadOutput},
		"thinking only":       {`{"id":"m","content":[{"type":"thinking","thinking":"hm","signature":"s"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":2}}`, core.ErrEmptyOutput},
		"empty text":          {`{"id":"m","content":[{"type":"text","text":""}],"stop_reason":"max_tokens"}`, core.ErrEmptyOutput},
		"a block not object":  {`{"id":"m","content":["text"]}`, core.ErrBadOutput},
		"text of wrong type":  {`{"id":"m","content":[{"type":"text","text":5}]}`, core.ErrBadOutput},
		"server tool results": {`{"id":"m","content":[{"type":"web_search_tool_result","tool_use_id":"s1","content":[{"type":"web_search_result","url":"https://example.com"}]}],"stop_reason":"pause_turn"}`, core.ErrEmptyOutput},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := anthropic.DecodeResponse([]byte(c.body))
			var ve *core.VendorError
			if !errors.As(err, &ve) || ve.Kind != c.kind || ve.HTTPStatus != 200 {
				t.Fatalf("err = %v, want %s", err, c.kind)
			}
		})
	}

	// An unknown block passes through as a part with only Raw, beside the text; negative counts become 0.
	got, err := anthropic.DecodeResponse([]byte(`{"id":"m","model":"x","content":[
		{"type":"fallback","from":"a","to":"b"},
		{"type":"text","text":"Hi","citations":[{"type":"char_location","cited_text":"c"}]}],
		"stop_reason":null,"usage":{"input_tokens":-4,"output_tokens":2,"output_tokens_details":{"thinking_tokens":5}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Content) != 2 || got.Content[0].Type != "fallback" || !json.Valid(got.Content[0].Raw) ||
		got.Content[1].Text != "Hi" || !strings.Contains(string(got.Content[1].Raw), "citations") || got.FinishReason != "stop" {
		t.Fatalf("response = %+v", got)
	}
	if got.Usage.InputTokens != 0 || got.Usage.OutputTokens != 0 || got.Usage.ReasoningTokens != 5 {
		t.Fatalf("usage = %+v", got.Usage)
	}
}
