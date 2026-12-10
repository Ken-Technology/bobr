// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package bedrock

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The Converse body and answer. An error names a part by its type, a tool call by its id and a tool by its
// name, never the text, the arguments or a schema.

// jsonTool is the name of bobr's forced output tool, as the anthropic adapter sends it. A caller's tool may not
// use it.
const jsonTool = "bobr_json"

// emptySchema is the input schema of a tool that has none: it takes no arguments.
var emptySchema = json.RawMessage(`{"type":"object","properties":{}}`)

// wireRequest is the body of POST /model/{id}/converse, with only the fields that are set.
type wireRequest struct {
	Messages        []wireMessage   `json:"messages"`
	System          []wireBlock     `json:"system,omitempty"`
	InferenceConfig *wireInference  `json:"inferenceConfig,omitempty"`
	ToolConfig      *wireToolConfig `json:"toolConfig,omitempty"`
	Additional      map[string]any  `json:"additionalModelRequestFields,omitempty"`
}

type wireMessage struct {
	Role    string      `json:"role"` // "user" | "assistant"
	Content []wireBlock `json:"content"`
}

// wireBlock is one content block; exactly one field is set.
type wireBlock struct {
	Text             *string         `json:"text,omitempty"`
	Image            *wireImage      `json:"image,omitempty"`
	ReasoningContent *wireReasoning  `json:"reasoningContent,omitempty"`
	ToolUse          *wireToolUse    `json:"toolUse,omitempty"`
	ToolResult       *wireToolResult `json:"toolResult,omitempty"`
}

type wireImage struct {
	Format string `json:"format"` // "png" | "jpeg" | "gif" | "webp"
	Source struct {
		Bytes string `json:"bytes"` // base64
	} `json:"source"`
}

// wireReasoning is a reasoning block. An answer's redactedContent is not read: it is left out.
type wireReasoning struct {
	ReasoningText *wireReasoningText `json:"reasoningText,omitempty"`
}

type wireReasoningText struct {
	Text      string `json:"text"`
	Signature string `json:"signature,omitempty"`
}

type wireToolUse struct {
	ToolUseID string          `json:"toolUseId"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
}

type wireToolResult struct {
	ToolUseID string            `json:"toolUseId"`
	Content   []wireResultBlock `json:"content"`
	Status    string            `json:"status,omitempty"` // "error" only
}

// wireResultBlock is one block of a tool result: JSON or text.
type wireResultBlock struct {
	JSON json.RawMessage `json:"json,omitempty"`
	Text *string         `json:"text,omitempty"`
}

type wireInference struct {
	MaxTokens     int      `json:"maxTokens,omitempty"`
	Temperature   *float64 `json:"temperature,omitempty"`
	TopP          *float64 `json:"topP,omitempty"`
	StopSequences []string `json:"stopSequences,omitempty"`
}

type wireToolConfig struct {
	Tools      []wireTool      `json:"tools"`
	ToolChoice *wireToolChoice `json:"toolChoice,omitempty"`
}

type wireTool struct {
	ToolSpec struct {
		Name        string `json:"name"`
		Description string `json:"description,omitempty"`
		InputSchema struct {
			JSON json.RawMessage `json:"json"`
		} `json:"inputSchema"`
	} `json:"toolSpec"`
}

// wireToolChoice is one of auto, any and tool.
type wireToolChoice struct {
	Auto *struct{}  `json:"auto,omitempty"`
	Any  *struct{}  `json:"any,omitempty"`
	Tool *wireNamed `json:"tool,omitempty"`
}

type wireNamed struct {
	Name string `json:"name"`
}

// badRequest is a request bobr refuses before it is sent. msg is safe to show the caller.
func badRequest(format string, args ...any) *core.VendorError {
	return &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: " + fmt.Sprintf(format, args...)}
}

// encodeRequest writes req as a Converse body for t, and returns how JSON output is sent, for
// Response.SchemaMode ("tool" or ""). Its error is a *core.VendorError of kind bad_request. MaxTokensField,
// cache hints, PromptCacheKey, ServiceTier and req.Extra have no Converse field and are not sent.
func encodeRequest(req *core.Request, t core.Target) ([]byte, string, error) {
	w := &wireRequest{Messages: []wireMessage{}}
	if err := encodeSystem(w, req.System); err != nil {
		return nil, "", err
	}
	history := false // a message holds a tool call or a tool result
	for _, m := range req.Messages {
		role := string(m.Role)
		var blocks []wireBlock
		switch m.Role {
		case core.RoleSystem:
			if err := encodeSystem(w, m.Content); err != nil {
				return nil, "", err
			}
			continue
		case core.RoleUser, core.RoleAssistant:
			for _, p := range m.Content {
				b, err := encodePart(p)
				if err != nil {
					return nil, "", err
				}
				if b != nil {
					blocks = append(blocks, *b)
				}
			}
			if m.Role == core.RoleAssistant {
				calls, err := encodeCalls(m.ToolCalls)
				if err != nil {
					return nil, "", err
				}
				blocks = append(blocks, calls...)
				history = history || len(calls) > 0
			}
		case core.RoleTool:
			role = "user"
			b, err := encodeResult(m)
			if err != nil {
				return nil, "", err
			}
			blocks, history = []wireBlock{b}, true
		default:
			return nil, "", badRequest("a message with role %q cannot be sent to a Bedrock vendor", cut(string(m.Role), 40))
		}
		if len(blocks) == 0 {
			continue
		}
		// Converse wants the turns to alternate: a turn of the same role as the one before joins it.
		if n := len(w.Messages); n > 0 && w.Messages[n-1].Role == role {
			w.Messages[n-1].Content = append(w.Messages[n-1].Content, blocks...)
		} else {
			w.Messages = append(w.Messages, wireMessage{Role: role, Content: blocks})
		}
	}
	if len(w.Messages) == 0 {
		return nil, "", badRequest("a Bedrock request needs at least one message")
	}

	inf := wireInference{Temperature: req.Temperature, TopP: req.TopP, StopSequences: req.Stop}
	if t.NoTemperature {
		inf.Temperature = nil // before the check below, so an otherwise empty config is still left out
	}
	if req.MaxTokens > 0 {
		inf.MaxTokens = req.MaxTokens
	}
	if inf.MaxTokens > 0 || inf.Temperature != nil || inf.TopP != nil || len(inf.StopSequences) > 0 {
		w.InferenceConfig = &inf
	}

	schemaMode, err := encodeTools(w, req, history)
	if err != nil {
		return nil, "", err
	}
	if w.Additional, err = encodeThinking(req.Thinking, t.ThinkingBudgets); err != nil {
		return nil, "", err
	}
	body, err := json.Marshal(w)
	if err != nil {
		return nil, "", badRequest("the request could not be written as JSON")
	}
	return body, schemaMode, nil
}

// encodeSystem appends parts to w.System. Converse's system prompt takes only text; empty text is left out.
func encodeSystem(w *wireRequest, parts []core.ContentPart) error {
	for _, p := range parts {
		if p.Type != core.PartText {
			return badRequest("the system prompt of a Bedrock vendor takes only text")
		}
		if p.Text != "" {
			w.System = append(w.System, wireBlock{Text: &p.Text})
		}
	}
	return nil
}

// encodePart turns one part of a user or assistant message into a block, or nil for a part that is left out:
// empty text, and thinking with no signature, which came from another vendor.
func encodePart(p core.ContentPart) (*wireBlock, error) {
	switch p.Type {
	case core.PartText:
		if p.Text == "" {
			return nil, nil
		}
		return &wireBlock{Text: &p.Text}, nil
	case core.PartImage:
		img, err := encodeImage(p.ImageURL)
		if err != nil {
			return nil, err
		}
		return &wireBlock{Image: img}, nil
	case core.PartThinking:
		if p.Signature == "" {
			return nil, nil
		}
		return &wireBlock{ReasoningContent: &wireReasoning{ReasoningText: &wireReasoningText{Text: p.Text, Signature: p.Signature}}}, nil
	}
	return nil, badRequest("%s cannot be sent to a Bedrock vendor", aPart(p.Type))
}

// aPart names a part of type t in an error: "a <type> part" (the type cut to 40 bytes) when the type is plain,
// else "a part of that type". A native call's caller chooses the type, which may hold control characters.
func aPart(t core.PartType) string {
	if !plainKey(string(t)) {
		return "a part of that type"
	}
	return "a " + cut(string(t), 40) + " part"
}

// plainKey reports whether a name the caller sent is short and plain enough to name back in an error:
// at most 64 bytes of lowercase letters, digits and underscores.
func plainKey(k string) bool {
	if k == "" || len(k) > 64 {
		return false
	}
	for _, r := range k {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' {
			return false
		}
	}
	return true
}

// imageFormats maps an image's MIME type to Converse's format.
var imageFormats = map[string]string{"image/png": "png", "image/jpeg": "jpeg", "image/jpg": "jpeg", "image/gif": "gif", "image/webp": "webp"}

// encodeImage turns a base64 data URI into an image block. Converse reads only bytes or S3, and bobr does not
// fetch a URL for it, so any other URL is refused.
func encodeImage(uri string) (*wireImage, error) {
	rest, ok := strings.CutPrefix(uri, "data:")
	if !ok {
		return nil, badRequest("bedrock takes images as data URIs, not URLs")
	}
	meta, data, ok := strings.Cut(rest, ",")
	media, base64, _ := strings.Cut(meta, ";")
	if !ok || base64 != "base64" {
		return nil, badRequest("bedrock takes images as base64 data URIs")
	}
	format, ok := imageFormats[strings.ToLower(media)]
	if !ok {
		return nil, badRequest("bedrock takes png, jpeg, gif or webp images")
	}
	img := &wireImage{Format: format}
	img.Source.Bytes = data
	return img, nil
}

// encodeCalls returns the toolUse blocks of an assistant message's calls. Arguments must be a JSON object;
// none is {}.
func encodeCalls(calls []core.ToolCall) ([]wireBlock, error) {
	blocks := make([]wireBlock, 0, len(calls))
	for _, c := range calls {
		input := c.Arguments
		switch {
		case !present(input):
			input = json.RawMessage("{}")
		case !isObject(input):
			return nil, badRequest("tool call %s has arguments that are not a JSON object", cut(c.ID, 64))
		}
		blocks = append(blocks, wireBlock{ToolUse: &wireToolUse{ToolUseID: c.ID, Name: c.Name, Input: input}})
	}
	return blocks, nil
}

// encodeResult is the toolResult block of a tool message: its text as JSON when it is a JSON object, else as
// text, with status error when the result reports a failure.
func encodeResult(m core.Message) (wireBlock, error) {
	var text strings.Builder
	for _, p := range m.Content {
		if p.Type != core.PartText {
			return wireBlock{}, badRequest("%s cannot be sent to a Bedrock vendor in a tool result", aPart(p.Type))
		}
		text.WriteString(p.Text)
	}
	r := &wireToolResult{ToolUseID: m.ToolCallID}
	if s := text.String(); isObject(json.RawMessage(s)) {
		r.Content = []wireResultBlock{{JSON: json.RawMessage(s)}}
	} else {
		r.Content = []wireResultBlock{{Text: &s}}
	}
	if m.IsError {
		r.Status = "error"
	}
	return wireBlock{ToolResult: r}, nil
}

// encodeTools writes the caller's tools and tool choice, or JSON output as the forced tool bobr_json, into
// w.ToolConfig, and returns the schema mode: "tool" for JSON output, else "". history tells whether a message
// holds a tool call or result: Converse refuses such a history with no toolConfig.
func encodeTools(w *wireRequest, req *core.Request, history bool) (string, error) {
	// The mode is checked first, so a bad one is refused with tools or without.
	if tc := req.ToolChoice; tc != nil && !slices.Contains([]string{"", "auto", "none", "required", "tool"}, tc.Mode) {
		return "", badRequest("tool_choice mode must be auto, none, required or tool")
	}
	var tools []wireTool
	for _, tool := range req.Tools {
		if tool.Name == jsonTool {
			return "", badRequest("the tool name %s is reserved", jsonTool)
		}
		var wt wireTool
		wt.ToolSpec.Name, wt.ToolSpec.Description, wt.ToolSpec.InputSchema.JSON = tool.Name, tool.Description, emptySchema
		if present(tool.Schema) {
			wt.ToolSpec.InputSchema.JSON = tool.Schema
		}
		tools = append(tools, wt)
	}

	switch rf := req.ResponseFormat; {
	case rf == nil, rf.Type == "", rf.Type == "text":
	case rf.Type == "json_schema", rf.Type == "json_object":
		if len(tools) > 0 {
			return "", badRequest("JSON output with tools needs a vendor that takes a JSON schema")
		}
		var wt wireTool
		wt.ToolSpec.Name, wt.ToolSpec.Description = jsonTool, "Write the answer as JSON."
		wt.ToolSpec.InputSchema.JSON = json.RawMessage(`{"type":"object"}`)
		if present(rf.Schema) {
			wt.ToolSpec.InputSchema.JSON = rf.Schema
		}
		w.ToolConfig = &wireToolConfig{Tools: []wireTool{wt}, ToolChoice: &wireToolChoice{Tool: &wireNamed{Name: jsonTool}}}
		return "tool", nil
	default:
		return "", badRequest("response_format type must be text, json_object or json_schema")
	}

	if len(tools) == 0 {
		return "", nil
	}
	cfg := &wireToolConfig{Tools: tools}
	// DisableParallel has no Converse field and is ignored.
	if tc := req.ToolChoice; tc != nil {
		switch tc.Mode {
		case "auto", "":
			cfg.ToolChoice = &wireToolChoice{Auto: &struct{}{}}
		case "required":
			cfg.ToolChoice = &wireToolChoice{Any: &struct{}{}}
		case "tool":
			cfg.ToolChoice = &wireToolChoice{Tool: &wireNamed{Name: tc.Name}}
		case "none":
			// Converse has no none: the tools go with no choice when the history needs them, else not at all.
			if !history {
				return "", nil
			}
		}
	}
	w.ToolConfig = cfg
	return "", nil
}

// encodeThinking is additionalModelRequestFields for a thinking level, or nil for none. With budgets (models
// that take a token budget, such as Claude) the level's budget is sent; without (models that take an effort,
// such as open-weight reasoning models) the effort. Unset sends nothing: the pipeline sets a level only for a
// model that declares levels.
func encodeThinking(level core.ThinkingLevel, budgets map[core.ThinkingLevel]int) (map[string]any, error) {
	if level == core.ThinkingUnset {
		return nil, nil
	}
	if len(budgets) > 0 {
		if level == core.ThinkingNone {
			return map[string]any{"thinking": map[string]any{"type": "disabled"}}, nil
		}
		budget, ok := budgets[level]
		if !ok {
			return nil, badRequest("the model declares no thinking budget for level %s", cut(string(level), 40))
		}
		return map[string]any{"thinking": map[string]any{"type": "enabled", "budget_tokens": budget}}, nil
	}
	var effort string
	switch level {
	case core.ThinkingNone:
		return nil, nil
	case core.ThinkingMinimal, core.ThinkingLow:
		effort = "low"
	case core.ThinkingMedium:
		effort = "medium"
	case core.ThinkingHigh, core.ThinkingMax:
		effort = "high"
	default:
		return nil, badRequest("the thinking level %q is not known", cut(string(level), 40))
	}
	return map[string]any{"reasoning_effort": effort}, nil
}

// wireAnswer is the part of a Converse answer the adapter reads. Other fields are ignored: Bedrock adds fields
// over time.
type wireAnswer struct {
	Output *struct {
		Message *struct {
			Role    string      `json:"role"`
			Content []wireBlock `json:"content"`
		} `json:"message"`
	} `json:"output"`
	StopReason string          `json:"stopReason"`
	Usage      json.RawMessage `json:"usage"`
}

// decodeAnswer reads a 2xx Converse answer, with Format "bedrock". Its error is always a *core.VendorError. A
// body that is not JSON or has no output.message is bad_output with no response; for refused and empty_output
// it returns the response too, so the usage is kept.
func decodeAnswer(status int, h http.Header, raw []byte, t core.Target) (*core.Response, error) {
	bad := func(kind core.ErrorKind, msg string) error {
		return &core.VendorError{Kind: kind, HTTPStatus: status, Message: msg}
	}
	var in wireAnswer
	if json.Unmarshal(raw, &in) != nil || in.Output == nil || in.Output.Message == nil {
		return nil, bad(core.ErrBadOutput, "the vendor's answer is not a Converse answer")
	}
	out := &core.Response{ID: h.Get("x-amzn-RequestId"), VendorModel: t.VendorModel, Format: "bedrock", Usage: usage(in.Usage)}
	if out.ID == "" {
		out.ID = "gen-" + core.NewID()
	}
	text, jsonText := false, false
	for _, b := range in.Output.Message.Content {
		switch {
		case b.Text != nil:
			out.Content = append(out.Content, core.ContentPart{Type: core.PartText, Text: *b.Text})
			text = text || *b.Text != ""
		case b.ReasoningContent != nil && b.ReasoningContent.ReasoningText != nil: // redactedContent is left out
			r := b.ReasoningContent.ReasoningText
			out.Content = append(out.Content, core.ContentPart{Type: core.PartThinking, Text: r.Text, Signature: r.Signature})
		case b.ToolUse != nil:
			args := b.ToolUse.Input
			if !present(args) {
				args = json.RawMessage("{}")
			}
			if b.ToolUse.Name == jsonTool { // the forced output tool: its input is the answer's text
				out.Content = append(out.Content, core.ContentPart{Type: core.PartText, Text: string(args)})
				text, jsonText = true, true
				continue
			}
			out.ToolCalls = append(out.ToolCalls, core.ToolCall{ID: b.ToolUse.ToolUseID, Name: b.ToolUse.Name, Arguments: args})
		}
	}
	calls := len(out.ToolCalls) > 0
	if out.FinishReason = finishReason(in.StopReason, calls, jsonText); out.FinishReason == "content_filter" {
		return out, bad(core.ErrRefused, "the vendor refused to answer: "+in.StopReason)
	}
	if !text && !calls {
		return out, bad(core.ErrEmptyOutput, "the vendor's answer has no text")
	}
	return out, nil
}

// finishReason is the finish reason of a Converse stop reason, by Chat's table, for an answer that makes tool
// calls (calls) or whose text is the forced output tool's input (jsonText). Chat and the stream both use it.
func finishReason(stop string, calls, jsonText bool) string {
	switch stop {
	case "max_tokens", "model_context_window_exceeded":
		return "length"
	case "guardrail_intervened", "content_filtered":
		return "content_filter"
	case "tool_use":
		if !calls && jsonText {
			return "stop" // the forced output tool is the answer's text, not a call to make
		}
		return "tool_calls"
	}
	if calls {
		return "tool_calls"
	}
	return "stop" // end_turn, stop_sequence and any value added later
}

// wireUsage is Converse's usage object. inputTokens leaves out the cache reads and writes, which Bedrock counts
// apart; outputTokens holds the reasoning, which Converse does not split out.
type wireUsage struct {
	InputTokens           int64 `json:"inputTokens"`
	OutputTokens          int64 `json:"outputTokens"`
	CacheReadInputTokens  int64 `json:"cacheReadInputTokens"`
	CacheWriteInputTokens int64 `json:"cacheWriteInputTokens"`
}

// maxUsageRaw is the largest vendor usage object kept in Usage.Raw.
const maxUsageRaw = 4 << 10

// usage is the canonical usage of an answer. Raw is the usage object as sent.
func usage(raw json.RawMessage) core.Usage {
	var u wireUsage
	if !isObject(raw) || json.Unmarshal(raw, &u) != nil {
		return core.Usage{}
	}
	out := core.Usage{InputTokens: max(0, u.InputTokens), OutputTokens: max(0, u.OutputTokens),
		CacheReadTokens: max(0, u.CacheReadInputTokens), CacheWriteTokens: max(0, u.CacheWriteInputTokens)}
	// Postgres cannot store \u0000 in jsonb, and a row must never fail on what a vendor sent.
	if len(raw) <= maxUsageRaw && !bytes.Contains(raw, []byte(`\u0000`)) {
		out.Raw = raw
	}
	return out
}

// present reports whether a value is there and not null.
func present(v json.RawMessage) bool {
	v = bytes.TrimSpace(v)
	return len(v) > 0 && !bytes.Equal(v, []byte("null"))
}

// isObject reports whether v is a valid JSON object.
func isObject(v json.RawMessage) bool {
	t := bytes.TrimSpace(v)
	return len(t) > 0 && t[0] == '{' && json.Valid(t)
}
