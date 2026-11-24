// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package anthropic

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The inbound side of the Anthropic format: POST /v1/messages bodies in, Anthropic Messages out.

var inErrCache = errors.New("cache_control must be ephemeral with ttl 5m or 1h")

// inDecoded is every top-level key DecodeRequest reads; any other goes to Extra as it came.
var inDecoded = map[string]bool{
	"model": true, "max_tokens": true, "system": true, "messages": true, "temperature": true, "top_p": true,
	"stop_sequences": true, "stream": true, "thinking": true, "output_config": true, "tools": true, "tool_choice": true,
}

// DecodeRequest reads an Anthropic Messages body into the canonical request and returns the model it names.
// Its error text is safe to return to the caller as a 400 message.
func DecodeRequest(body []byte) (req *core.Request, model string, err error) {
	var top map[string]json.RawMessage
	if json.Unmarshal(body, &top) != nil || top == nil {
		return nil, "", errors.New("the body must be a JSON object")
	}
	req = &core.Request{Format: "anthropic"}
	if err := inTools(top, req); err != nil {
		return nil, "", err
	}
	if err := inField(top, "model", &model); err != nil {
		return nil, "", err
	}
	if v := top["max_tokens"]; inPresent(v) {
		if json.Unmarshal(v, &req.MaxTokens) != nil || req.MaxTokens < 1 {
			return nil, "", errors.New("max_tokens must be an integer of at least 1")
		}
	}
	if req.System, err = inSystem(top["system"]); err != nil {
		return nil, "", err
	}
	if req.Messages, err = inMessages(top["messages"]); err != nil {
		return nil, "", err
	}
	for _, f := range []struct {
		key string
		dst any
	}{{"temperature", &req.Temperature}, {"top_p", &req.TopP}, {"stop_sequences", &req.Stop}, {"stream", &req.Stream}} {
		if err := inField(top, f.key, f.dst); err != nil {
			return nil, "", err
		}
	}
	effort, err := inEffort(top["output_config"])
	if err != nil {
		return nil, "", err
	}
	if req.ResponseFormat, err = inFormat(top["output_config"]); err != nil {
		return nil, "", err
	}
	var passThinking bool
	if req.Thinking, passThinking, err = inThinking(top["thinking"], effort); err != nil {
		return nil, "", err
	}
	for k, v := range top {
		if !inDecoded[k] || (k == "thinking" && passThinking) {
			if req.Extra == nil {
				req.Extra = map[string]json.RawMessage{}
			}
			req.Extra[k] = v
		}
	}
	return req, model, nil
}

// inPresent reports whether a key is there and not null.
func inPresent(v json.RawMessage) bool {
	return len(v) > 0 && !bytes.Equal(bytes.TrimSpace(v), []byte("null"))
}

// inField decodes top[key] into dst when it is present; its error names the key.
func inField(top map[string]json.RawMessage, key string, dst any) error {
	if v := top[key]; inPresent(v) && json.Unmarshal(v, dst) != nil {
		return fmt.Errorf("%s has the wrong type", key)
	}
	return nil
}

// inSystem reads system: a string is one text part (none when ""), an array of text blocks one part each.
func inSystem(raw json.RawMessage) ([]core.ContentPart, error) {
	if !inPresent(raw) {
		return nil, nil
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if s == "" {
			return nil, nil
		}
		return []core.ContentPart{{Type: core.PartText, Text: s}}, nil
	}
	var blocks []json.RawMessage
	if json.Unmarshal(raw, &blocks) != nil {
		return nil, errors.New("system must be a string or an array of text blocks")
	}
	var parts []core.ContentPart
	for i, b := range blocks {
		var head struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(b, &head) != nil || head.Type != "text" {
			return nil, errors.New("system takes only text blocks")
		}
		p, err := inBlock(b)
		if err != nil {
			return nil, fmt.Errorf("system[%d]: %w", i, err)
		}
		parts = append(parts, p)
	}
	return parts, nil
}

// inMessages reads messages: a non-empty array of user and assistant turns.
func inMessages(raw json.RawMessage) ([]core.Message, error) {
	if !inPresent(raw) {
		return nil, errors.New("messages is required")
	}
	var msgs []struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(raw, &msgs) != nil {
		return nil, errors.New("messages must be an array of objects with a role and content")
	}
	if len(msgs) == 0 {
		return nil, errors.New("messages must not be empty")
	}
	out := make([]core.Message, 0, len(msgs))
	for i, m := range msgs {
		if m.Role != string(core.RoleUser) && m.Role != string(core.RoleAssistant) {
			return nil, fmt.Errorf("messages[%d].role must be user or assistant", i)
		}
		msg := core.Message{Role: core.Role(m.Role)}
		var s string
		var blocks []json.RawMessage
		switch {
		case !inPresent(m.Content):
			return nil, fmt.Errorf("messages[%d].content is required", i)
		case json.Unmarshal(m.Content, &s) == nil:
			msg.Content = []core.ContentPart{{Type: core.PartText, Text: s}}
		case json.Unmarshal(m.Content, &blocks) == nil:
			// A user message's tool results become one tool message each, before the message's other blocks.
			var results []core.Message
			for j, b := range blocks {
				var err error
				switch inBlockType(b) {
				case "tool_use":
					if m.Role != string(core.RoleAssistant) {
						return nil, fmt.Errorf("messages[%d].content[%d]: a tool_use block belongs in an assistant message", i, j)
					}
					var call core.ToolCall
					if call, err = inToolUse(b); err == nil {
						msg.ToolCalls = append(msg.ToolCalls, call)
					}
				case "tool_result":
					if m.Role != string(core.RoleUser) {
						return nil, fmt.Errorf("messages[%d].content[%d]: a tool_result block belongs in a user message", i, j)
					}
					var result core.Message
					if result, err = inToolResult(b); err == nil {
						results = append(results, result)
					}
				default:
					var p core.ContentPart
					if p, err = inBlock(b); err == nil {
						msg.Content = append(msg.Content, p)
					}
				}
				if err != nil {
					return nil, fmt.Errorf("messages[%d].content[%d]: %w", i, j, err)
				}
			}
			out = append(out, results...)
			if len(results) > 0 && len(msg.Content) == 0 {
				continue
			}
		default:
			return nil, fmt.Errorf("messages[%d].content must be a string or an array of content blocks", i)
		}
		out = append(out, msg)
	}
	return out, nil
}

// inBlock reads one content block of a message into a part. A part that has Text or ImageURL never has
// Raw: an adapter writes Raw in place of the part, and a vendor of another format rebuilds it from its fields.
func inBlock(raw json.RawMessage) (core.ContentPart, error) {
	var head struct {
		Type         string          `json:"type"`
		CacheControl json.RawMessage `json:"cache_control"`
	}
	if json.Unmarshal(raw, &head) != nil || head.Type == "" {
		return core.ContentPart{}, errors.New("each content block must be an object with a type")
	}
	if !inPlainKey(head.Type) { // the type becomes the part's type, which an encoder may name in its error
		return core.ContentPart{}, errors.New("a content block's type must be at most 64 characters of a-z, 0-9 and _")
	}
	cache, err := inCache(head.CacheControl)
	if err != nil {
		return core.ContentPart{}, err
	}
	switch head.Type {
	case "text":
		var b struct {
			Text *string `json:"text"`
		}
		if json.Unmarshal(raw, &b) != nil || b.Text == nil {
			return core.ContentPart{}, errors.New("a text block needs text")
		}
		return core.ContentPart{Type: core.PartText, Text: *b.Text, Cache: cache}, nil
	case "image":
		var b struct {
			Source struct {
				Type      string `json:"type"`
				MediaType string `json:"media_type"`
				Data      string `json:"data"`
				URL       string `json:"url"`
			} `json:"source"`
		}
		_ = json.Unmarshal(raw, &b) // a source this does not read passes through in Raw
		switch src := b.Source; {
		case src.Type == "base64" && src.MediaType != "" && src.Data != "":
			return core.ContentPart{Type: core.PartImage, ImageURL: "data:" + src.MediaType + ";base64," + src.Data, Cache: cache}, nil
		case src.Type == "url" && src.URL != "":
			return core.ContentPart{Type: core.PartImage, ImageURL: src.URL, Cache: cache}, nil
		case src.Type == "base64":
			return core.ContentPart{}, errors.New("a base64 image source needs media_type and data")
		case src.Type == "url":
			return core.ContentPart{}, errors.New("a url image source needs a url")
		}
		return core.ContentPart{Type: core.PartImage, Raw: raw, Cache: cache}, nil
	case "thinking":
		var b struct {
			Thinking  string `json:"thinking"`
			Signature string `json:"signature"`
		}
		if json.Unmarshal(raw, &b) != nil {
			return core.ContentPart{}, errors.New("a thinking block's thinking and signature must be strings")
		}
		return core.ContentPart{Type: core.PartThinking, Text: b.Thinking, Signature: b.Signature}, nil
	case "redacted_thinking":
		return core.ContentPart{Type: core.PartThinking, Raw: raw}, nil
	case "tool_use", "tool_result":
		return core.ContentPart{}, fmt.Errorf("a %s block cannot be here", head.Type)
	}
	return core.ContentPart{Type: core.PartType(head.Type), Raw: raw, Cache: cache}, nil
}

// inCache reads a block's cache_control into a hint; nil when absent.
func inCache(raw json.RawMessage) (*core.CacheHint, error) {
	if !inPresent(raw) {
		return nil, nil
	}
	var c struct {
		Type string  `json:"type"`
		TTL  *string `json:"ttl"`
	}
	if json.Unmarshal(raw, &c) != nil || c.Type != "ephemeral" {
		return nil, inErrCache
	}
	switch {
	case c.TTL == nil:
		return &core.CacheHint{}, nil
	case *c.TTL == "5m":
		return &core.CacheHint{TTLSeconds: 300}, nil
	case *c.TTL == "1h":
		return &core.CacheHint{TTLSeconds: 3600}, nil
	}
	return nil, inErrCache
}

// inEffort reads output_config: its effort as a level ("" when none is given). inFormat reads its format;
// any other key is refused.
func inEffort(raw json.RawMessage) (core.ThinkingLevel, error) {
	if !inPresent(raw) {
		return core.ThinkingUnset, nil
	}
	var cfg map[string]json.RawMessage
	if json.Unmarshal(raw, &cfg) != nil || cfg == nil {
		return "", errors.New("output_config must be an object")
	}
	level := core.ThinkingUnset
	for _, k := range slices.Sorted(maps.Keys(cfg)) {
		switch v := cfg[k]; k {
		case "effort":
			var e string
			if !inPresent(v) {
				continue
			}
			_ = json.Unmarshal(v, &e)
			switch e {
			case "low", "medium", "high":
				level = core.ThinkingLevel(e)
			case "xhigh", "max":
				level = core.ThinkingMax
			default:
				return "", errors.New("output_config.effort must be low, medium, high, xhigh or max")
			}
		case "format":
		default:
			if !inPlainKey(k) {
				return "", errors.New("output_config has a key that is not supported yet")
			}
			return "", fmt.Errorf("output_config.%s is not supported yet", k)
		}
	}
	return level, nil
}

// inPlainKey reports whether a key the caller sent is short and plain enough to name back in an error:
// at most 64 bytes of lowercase letters, digits and underscores.
func inPlainKey(k string) bool {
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

// inThinking reads thinking into a level, with effort (from output_config) the level of adaptive thinking
// and of thinking that is absent. pass is true for a thinking type bobr does not model, which goes to Extra.
func inThinking(raw json.RawMessage, effort core.ThinkingLevel) (level core.ThinkingLevel, pass bool, err error) {
	if !inPresent(raw) {
		return effort, false, nil
	}
	var t struct {
		Type   string          `json:"type"`
		Budget json.RawMessage `json:"budget_tokens"`
	}
	if json.Unmarshal(raw, &t) != nil || t.Type == "" {
		return "", false, errors.New("thinking must be an object with a type")
	}
	switch t.Type {
	case "disabled":
		return core.ThinkingNone, false, nil
	case "adaptive":
		return effort, false, nil
	case "enabled":
		var budget int
		if json.Unmarshal(t.Budget, &budget) != nil || budget < 1 {
			return "", false, errors.New("thinking.budget_tokens must be an integer of at least 1")
		}
		switch {
		case budget <= 4096:
			return core.ThinkingLow, false, nil
		case budget <= 16384:
			return core.ThinkingMedium, false, nil
		case budget <= 32768:
			return core.ThinkingHigh, false, nil
		}
		return core.ThinkingMax, false, nil
	}
	return effort, true, nil
}

// inMessage is an Anthropic Message, as EncodeResponse writes it and as message_start carries it.
type inMessage struct {
	ID           string  `json:"id"`
	Type         string  `json:"type"`
	Role         string  `json:"role"`
	Model        string  `json:"model"`
	Content      []any   `json:"content"`
	StopReason   *string `json:"stop_reason"`
	StopSequence *string `json:"stop_sequence"`
	Usage        any     `json:"usage"`
}

type inTextBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type inThinkingBlock struct {
	Type      string `json:"type"`
	Thinking  string `json:"thinking"`
	Signature string `json:"signature"`
}

// inUsage is Anthropic's usage object: input_tokens counts no cache reads or writes, and output_tokens counts thinking.
type inUsage struct {
	InputTokens              int64 `json:"input_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
	CacheCreation            struct {
		Ephemeral5m int64 `json:"ephemeral_5m_input_tokens"`
		Ephemeral1h int64 `json:"ephemeral_1h_input_tokens"`
	} `json:"cache_creation"`
}

func inUsageOf(u core.Usage) *inUsage {
	out := &inUsage{
		InputTokens:              u.InputTokens,
		CacheCreationInputTokens: u.CacheWriteTokens + u.CacheWriteLongTokens,
		CacheReadInputTokens:     u.CacheReadTokens,
		OutputTokens:             u.OutputTokens + u.ReasoningTokens,
	}
	out.CacheCreation.Ephemeral5m, out.CacheCreation.Ephemeral1h = u.CacheWriteTokens, u.CacheWriteLongTokens
	return out
}

// EncodeResponse writes resp as an Anthropic Message that names model. It writes text parts, a part's Raw
// (unless the answer came in another vendor format, whose Raw is not Anthropic's), and thinking that has a
// signature, then one tool_use block per tool call; it leaves out anything else, and every key of resp.Extra.
func EncodeResponse(resp *core.Response, model string) ([]byte, error) {
	sameFormat := resp.Format == "" || resp.Format == "anthropic"
	content := make([]any, 0, len(resp.Content))
	for _, p := range resp.Content {
		switch {
		case p.Type == core.PartText && p.Text != "":
			content = append(content, inTextBlock{Type: "text", Text: p.Text})
		case len(p.Raw) > 0 && sameFormat:
			content = append(content, p.Raw)
		case p.Type == core.PartThinking && p.Signature != "":
			content = append(content, inThinkingBlock{Type: "thinking", Thinking: p.Text, Signature: p.Signature})
		}
	}
	for _, c := range resp.ToolCalls {
		input := c.Arguments
		if !inPresent(input) {
			input = json.RawMessage("{}")
		}
		content = append(content, inToolUseBlock{Type: "tool_use", ID: c.ID, Name: c.Name, Input: input})
	}
	stop := inStopReason(resp.FinishReason, len(resp.ToolCalls) > 0)
	return json.Marshal(inMessage{ID: inMessageID(resp.ID), Type: "message", Role: "assistant", Model: model, Content: content,
		StopReason: &stop, Usage: inUsageOf(resp.Usage)})
}

// inMessageID is the id an answer in Anthropic's format carries: an id that starts with msg_ is kept, and any
// other becomes msg_ and the id without its chatcmpl- prefix, so an answer from an OpenAI-format vendor or the
// response cache (chatcmpl-<call id>, which gives msg_<call id>) still looks like Anthropic's. "" stays "".
func inMessageID(id string) string {
	if id == "" || strings.HasPrefix(id, "msg_") {
		return id
	}
	return "msg_" + strings.TrimPrefix(id, "chatcmpl-")
}

// inStopReason maps a canonical finish reason to Anthropic's stop_reason. calls says the answer has tool calls:
// then a plain stop is tool_use, since Anthropic sends tool_use blocks only with tool_use, while an OpenAI-format
// vendor may say stop (OpenAI does when tool_choice names one function).
func inStopReason(finish string, calls bool) string {
	switch finish {
	case "", "stop":
		if calls {
			return "tool_use"
		}
	case "length":
		return "max_tokens"
	case "tool_calls":
		return "tool_use"
	case "content_filter":
		return "refusal"
	}
	return "end_turn"
}

// inErrorType names an error in Anthropic's error.type. A vendor's auth or billing failure is api_error:
// the caller's own key was fine.
func inErrorType(err error) string {
	var ve *core.VendorError
	switch {
	case errors.As(err, &ve):
		switch ve.Kind {
		case core.ErrRateLimit:
			return "rate_limit_error"
		case core.ErrTimeout:
			return "timeout_error"
		case core.ErrBadRequest, core.ErrRefused, core.ErrContextLength:
			return "invalid_request_error"
		case core.ErrUnavailable:
			return "not_found_error"
		}
	case errors.Is(err, core.ErrInvalid):
		return "invalid_request_error"
	case errors.Is(err, core.ErrNotFound):
		return "not_found_error"
	}
	return "api_error"
}

// inTools reads tools and tool_choice onto req. A tool with no type, or type custom, is a function the caller
// runs; a server tool (any other type) is refused.
func inTools(top map[string]json.RawMessage, req *core.Request) error {
	if raw := top["tools"]; inPresent(raw) {
		var tools []struct {
			Type         string          `json:"type"`
			Name         string          `json:"name"`
			Description  string          `json:"description"`
			InputSchema  json.RawMessage `json:"input_schema"`
			Strict       *bool           `json:"strict"`
			CacheControl json.RawMessage `json:"cache_control"`
		}
		if json.Unmarshal(raw, &tools) != nil {
			return errors.New("tools must be an array of tool objects")
		}
		for _, t := range tools {
			switch {
			case t.Type != "" && t.Type != "custom" && inPlainKey(t.Type):
				return fmt.Errorf("%s tools are not supported yet", t.Type)
			case t.Type != "" && t.Type != "custom":
				return errors.New("tools of that type are not supported yet")
			case t.Name == "":
				return errors.New("each tool needs a name")
			}
			cache, err := inCache(t.CacheControl)
			if err != nil {
				return err
			}
			tool := core.Tool{Name: t.Name, Description: t.Description, Strict: t.Strict != nil && *t.Strict, Cache: cache}
			if inPresent(t.InputSchema) {
				tool.Schema = t.InputSchema
			}
			req.Tools = append(req.Tools, tool)
		}
	}
	if raw := top["tool_choice"]; inPresent(raw) {
		var c struct {
			Type            string `json:"type"`
			Name            string `json:"name"`
			DisableParallel *bool  `json:"disable_parallel_tool_use"`
		}
		if json.Unmarshal(raw, &c) != nil {
			return errors.New("tool_choice must be an object with a type")
		}
		choice := &core.ToolChoice{DisableParallel: c.DisableParallel != nil && *c.DisableParallel}
		switch c.Type {
		case "auto", "none":
			choice.Mode = c.Type
		case "any":
			choice.Mode = "required"
		case "tool":
			if c.Name == "" {
				return errors.New("tool_choice of type tool needs a name")
			}
			choice.Mode, choice.Name = "tool", c.Name
		default:
			return errors.New("tool_choice type must be auto, any, tool or none")
		}
		req.ToolChoice = choice
	}
	return nil
}

// inFormat reads output_config.format: a JSON schema the answer must match, which Anthropic always keeps
// to strictly. nil when there is none.
func inFormat(raw json.RawMessage) (*core.ResponseFormat, error) {
	var cfg struct {
		Format json.RawMessage `json:"format"`
	}
	if !inPresent(raw) || json.Unmarshal(raw, &cfg) != nil || !inPresent(cfg.Format) {
		return nil, nil // inEffort refuses an output_config that is not an object
	}
	var f struct {
		Type   string          `json:"type"`
		Schema json.RawMessage `json:"schema"`
	}
	if json.Unmarshal(cfg.Format, &f) != nil || f.Type != "json_schema" {
		return nil, errors.New("output_config.format must have type json_schema")
	}
	if !inPresent(f.Schema) {
		return nil, errors.New("output_config.format needs a schema")
	}
	return &core.ResponseFormat{Type: "json_schema", Schema: f.Schema, Strict: true}, nil
}

// inBlockType is the type of a content block, or "" when it has none.
func inBlockType(raw json.RawMessage) string {
	var head struct {
		Type string `json:"type"`
	}
	_ = json.Unmarshal(raw, &head)
	return head.Type
}

// inToolUse reads an assistant's tool_use block into a tool call; an absent input is {}.
func inToolUse(raw json.RawMessage) (core.ToolCall, error) {
	var b struct {
		ID    string          `json:"id"`
		Name  string          `json:"name"`
		Input json.RawMessage `json:"input"`
	}
	if json.Unmarshal(raw, &b) != nil || b.ID == "" || b.Name == "" {
		return core.ToolCall{}, errors.New("a tool_use block needs an id and a name")
	}
	if !inPresent(b.Input) {
		b.Input = json.RawMessage("{}")
	}
	return core.ToolCall{ID: b.ID, Name: b.Name, Arguments: b.Input}, nil
}

// inToolResult reads a user's tool_result block into a tool message. Its content is a string (one text part)
// or an array of blocks; the block's cache_control goes on its last part.
func inToolResult(raw json.RawMessage) (core.Message, error) {
	var b struct {
		ToolUseID    string          `json:"tool_use_id"`
		Content      json.RawMessage `json:"content"`
		IsError      *bool           `json:"is_error"`
		CacheControl json.RawMessage `json:"cache_control"`
	}
	if json.Unmarshal(raw, &b) != nil || b.ToolUseID == "" {
		return core.Message{}, errors.New("a tool_result block needs a tool_use_id")
	}
	msg := core.Message{Role: core.RoleTool, ToolCallID: b.ToolUseID, IsError: b.IsError != nil && *b.IsError}
	var s string
	var blocks []json.RawMessage
	switch {
	case !inPresent(b.Content):
	case json.Unmarshal(b.Content, &s) == nil:
		msg.Content = []core.ContentPart{{Type: core.PartText, Text: s}}
	case json.Unmarshal(b.Content, &blocks) == nil:
		for _, block := range blocks {
			p, err := inBlock(block)
			if err != nil {
				return core.Message{}, fmt.Errorf("a tool_result block's content: %w", err)
			}
			msg.Content = append(msg.Content, p)
		}
	default:
		return core.Message{}, errors.New("a tool_result block's content must be a string or an array of blocks")
	}
	cache, err := inCache(b.CacheControl)
	if err != nil {
		return core.Message{}, err
	}
	if cache != nil {
		if len(msg.Content) == 0 {
			msg.Content = []core.ContentPart{{Type: core.PartText}} // a result with no content keeps its breakpoint
		}
		msg.Content[len(msg.Content)-1].Cache = cache
	}
	return msg, nil
}

// inToolUseBlock is a tool_use block of an answer.
type inToolUseBlock struct {
	Type  string          `json:"type"`
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}
