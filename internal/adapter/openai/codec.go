// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package openai speaks OpenAI's chat completions format: the codec that
// converts it to and from bobr's canonical request and response, and the
// adapter that calls an OpenAI-compatible vendor with it.
package openai

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/adapter/base"
	"github.com/Ken-Technology/bobr/internal/core"
)

var (
	errLogprobs = errors.New("logprobs arrive in a later release")
	errAudio    = errors.New("audio output arrives in a later release")
)

// DecodeRequest reads an OpenAI chat completions body into the canonical request and returns the model it names.
// Its error text is safe to return to the caller as a 400 message.
func DecodeRequest(body []byte) (req *core.Request, model string, err error) {
	var top map[string]json.RawMessage
	if json.Unmarshal(body, &top) != nil || top == nil {
		return nil, "", errors.New("the body must be a JSON object")
	}
	req = &core.Request{Format: "openai"}
	if err := decodeTools(top, req); err != nil {
		return nil, "", err
	}
	if err := field(top, "model", &model); err != nil {
		return nil, "", err
	}
	if err := decodeMessages(top["messages"], req); err != nil {
		return nil, "", err
	}
	for _, k := range []string{"max_tokens", "max_completion_tokens"} { // the second wins
		if err := field(top, k, &req.MaxTokens); err != nil {
			return nil, "", err
		}
	}
	if err := field(top, "temperature", &req.Temperature); err != nil {
		return nil, "", err
	}
	if err := field(top, "top_p", &req.TopP); err != nil {
		return nil, "", err
	}
	if err := field(top, "stream", &req.Stream); err != nil {
		return nil, "", err
	}
	if err := field(top, "prompt_cache_key", &req.PromptCacheKey); err != nil {
		return nil, "", err
	}
	if s := top["stop"]; present(s) {
		var one string
		if json.Unmarshal(s, &one) == nil {
			req.Stop = []string{one}
		} else if json.Unmarshal(s, &req.Stop) != nil {
			return nil, "", errors.New("stop must be a string or an array of strings")
		}
	}
	var effort string
	if err := field(top, "reasoning_effort", &effort); err != nil {
		return nil, "", err
	}
	switch effort {
	case "", "none", "minimal", "low", "medium", "high":
		req.Thinking = core.ThinkingLevel(effort)
	case "xhigh":
		req.Thinking = core.ThinkingMax
	default:
		return nil, "", errors.New("reasoning_effort must be none, minimal, low, medium, high or xhigh")
	}
	n := 1
	if err := field(top, "n", &n); err != nil {
		return nil, "", err
	}
	if n != 1 {
		return nil, "", errors.New("n above 1 is not supported")
	}
	// An answer field bobr would drop is refused, never computed, billed and lost.
	var logprobs bool
	if err := field(top, "logprobs", &logprobs); err != nil {
		return nil, "", err
	}
	if logprobs || present(top["top_logprobs"]) {
		return nil, "", errLogprobs
	}
	var modalities []string
	if err := field(top, "modalities", &modalities); err != nil {
		return nil, "", err
	}
	if present(top["audio"]) || slices.Contains(modalities, "audio") {
		return nil, "", errAudio
	}
	if err := decodeResponseFormat(top["response_format"], req); err != nil {
		return nil, "", err
	}
	for k, v := range top {
		if !decoded[k] {
			if req.Extra == nil {
				req.Extra = map[string]json.RawMessage{}
			}
			req.Extra[k] = v
		}
	}
	return req, model, nil
}

// decoded is every top-level key DecodeRequest reads; any other goes to Extra. modalities is read and
// passed on. service_tier is read and dropped: only the route sets the tier a call is billed at.
var decoded = map[string]bool{
	"model": true, "messages": true, "max_tokens": true, "max_completion_tokens": true, "temperature": true,
	"top_p": true, "stop": true, "stream": true, "reasoning_effort": true, "prompt_cache_key": true, "n": true,
	"response_format": true, "tools": true, "tool_choice": true, "parallel_tool_calls": true, "functions": true, "function_call": true,
	"logprobs": true, "top_logprobs": true, "audio": true, "service_tier": true,
}

// present reports whether a key is there and not null.
func present(v json.RawMessage) bool {
	return len(v) > 0 && !bytes.Equal(bytes.TrimSpace(v), []byte("null"))
}

// field decodes top[key] into dst when it is present; its error names the key.
func field(top map[string]json.RawMessage, key string, dst any) error {
	if !present(top[key]) {
		return nil
	}
	if err := json.Unmarshal(top[key], dst); err != nil {
		return fmt.Errorf("%s has the wrong type", key)
	}
	return nil
}

func decodeMessages(raw json.RawMessage, req *core.Request) error {
	var msgs []map[string]json.RawMessage
	if !present(raw) {
		return errors.New("messages is required")
	}
	if json.Unmarshal(raw, &msgs) != nil {
		return errors.New("messages must be an array of objects")
	}
	if len(msgs) == 0 {
		return errors.New("messages must not be empty")
	}
	leading := true
	for i, m := range msgs {
		var role string
		if json.Unmarshal(m["role"], &role) != nil {
			return fmt.Errorf("message %d needs a role", i)
		}
		calls, err := decodeToolCalls(m["tool_calls"])
		if err != nil {
			return err
		}
		if len(calls) > 0 && role != "assistant" {
			return fmt.Errorf("message %d: only an assistant message has tool_calls", i)
		}
		parts, err := decodeContent(m["content"])
		if err != nil {
			return fmt.Errorf("message %d: %w", i, err)
		}
		switch role {
		case "system", "developer":
			if leading {
				req.System = append(req.System, parts...)
				continue
			}
			req.Messages = append(req.Messages, core.Message{Role: core.RoleSystem, Content: parts})
		case "user", "assistant":
			leading = false
			req.Messages = append(req.Messages, core.Message{Role: core.Role(role), Content: parts, ToolCalls: calls})
		case "tool":
			leading = false
			msg, err := decodeToolMessage(m, parts)
			if err != nil {
				return fmt.Errorf("message %d: %w", i, err)
			}
			req.Messages = append(req.Messages, msg)
		case "function":
			return errFunctions
		default:
			return fmt.Errorf("message %d has a role that is not system, developer, user, assistant or tool", i)
		}
	}
	return nil
}

func decodeContent(raw json.RawMessage) ([]core.ContentPart, error) {
	if !present(raw) {
		return nil, nil
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return []core.ContentPart{{Type: core.PartText, Text: s}}, nil
	}
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		return nil, errors.New("content must be a string, an array of parts or null")
	}
	parts := make([]core.ContentPart, 0, len(items))
	for _, item := range items {
		var p struct {
			Type     string  `json:"type"`
			Text     *string `json:"text"`
			ImageURL struct {
				URL string `json:"url"`
			} `json:"image_url"`
		}
		var keys map[string]json.RawMessage
		if json.Unmarshal(item, &p) != nil || p.Type == "" || json.Unmarshal(item, &keys) != nil {
			return nil, errors.New("each content part must be an object with a type")
		}
		if !plainKey(p.Type) { // the type becomes the part's type, which an encoder may name in its error
			return nil, errors.New("a content part's type must be at most 64 characters of a-z, 0-9 and _")
		}
		switch p.Type {
		case "text":
			if p.Text == nil {
				return nil, errors.New("a text part needs text")
			}
			part := core.ContentPart{Type: core.PartText, Text: *p.Text}
			if len(keys) > 2 { // a key besides type and text, such as cache_control, goes to the vendor as it came
				part.Raw = item
			}
			parts = append(parts, part)
		case "image_url":
			parts = append(parts, core.ContentPart{Type: core.PartImage, ImageURL: p.ImageURL.URL, Raw: item})
		default:
			parts = append(parts, core.ContentPart{Type: core.PartType(p.Type), Raw: item})
		}
	}
	return parts, nil
}

// EncodeRequest writes req as an OpenAI chat completions body for t (t.VendorModel, t.ServiceTier, t.MaxTokensField).
// It never asks for a stream. Extra and a part's Raw are written only when req.Format is "openai": what another
// inbound format left there is not OpenAI's.
func EncodeRequest(req *core.Request, t core.Target) ([]byte, error) {
	same := req.Format == "openai"
	type message struct {
		Role    string `json:"role"`
		Content any    `json:"content"`
	}
	var msgs []any
	if len(req.System) > 0 {
		c, err := encodeContent(req.System, same)
		if err != nil {
			return nil, err
		}
		msgs = append(msgs, message{Role: "system", Content: c})
	}
	for _, m := range req.Messages {
		if len(m.ToolCalls) > 0 || m.Role == core.RoleTool {
			tm, err := encodeToolTurn(m, same)
			if err != nil {
				return nil, err
			}
			msgs = append(msgs, tm)
			continue
		}
		c, err := encodeContent(m.Content, same)
		if err != nil {
			return nil, err
		}
		msgs = append(msgs, message{Role: string(m.Role), Content: c})
	}

	// A map marshals with its keys sorted, so the body is the same for the same request.
	out := map[string]any{"model": t.VendorModel, "messages": msgs}
	if req.MaxTokens > 0 {
		key := t.MaxTokensField
		if key == "" {
			key = "max_tokens"
		}
		out[key] = req.MaxTokens
	}
	if req.Temperature != nil && !t.NoTemperature {
		out["temperature"] = *req.Temperature
	}
	if req.TopP != nil {
		out["top_p"] = *req.TopP
	}
	if len(req.Stop) > 0 {
		out["stop"] = req.Stop
	}
	// dialects: the thinking level in the host's form, and the ask for its cost. Both come before ExtraBody and
	// Extra, which never replace a field written here.
	writeThinking(out, req.Thinking, t.Dialect.Thinking)
	writeCostField(out, t.Dialect)
	if req.PromptCacheKey != "" {
		out["prompt_cache_key"] = req.PromptCacheKey
	}
	// cache: a hint above 5 minutes asks for the vendor's long lifetime, when its rules have one. A privacy
	// claim's own prompt_cache_retention, and a caller's in an OpenAI body, are kept: the ExtraBody merge and the
	// Extra loop below write them.
	if asksLongCache(req) && t.Route.CacheRules(t.Adapter).LongTTLSeconds > 0 {
		_, claim := t.ExtraBody["prompt_cache_retention"]
		if _, own := req.Extra["prompt_cache_retention"]; !claim && (!own || !same) {
			out["prompt_cache_retention"] = "24h"
		}
	}
	if t.ServiceTier != "" {
		out["service_tier"] = t.ServiceTier
	}
	// dialects: the route entry's fast mode, in the host's form. The store lets a fast entry only onto a host whose
	// dialect has one; were it not, the call is not sent, rather than answered at the standard speed and billed fast.
	speed := t.Route.Speed != ""
	if speed && t.Dialect.Speed != core.DialectProviderOptions {
		return nil, &core.VendorError{Kind: core.ErrUnavailable, NotSent: true,
			Message: "bobr: vendor " + t.Vendor + " has no fast mode in its dialect: the call was not sent"}
	}
	if speed {
		out["providerOptions"] = base.GatewaySpeed(t.Route.Speed)
	}
	if err := encodeTools(req, out); err != nil {
		return nil, err
	}
	body, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	// tenancy: a privacy claim's request fields. A field bobr wrote must hold the claim's value, else nothing is sent
	// (withChatClaim). They go before the caller's Extra, which then cannot undo them.
	if body, err = withChatClaim(body, t); err != nil {
		return nil, err
	}
	if !same || len(req.Extra) == 0 {
		return body, nil
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(body, &top); err != nil {
		return nil, err
	}
	for k, v := range req.Extra {
		// stream is the adapter's to set, and only the route sets the service tier, the speed, the model and the
		// providers a call is billed at: of a caller's providerOptions, only what base.CallerProviderOptions keeps
		// is sent.
		if _, written := top[k]; written || k == "stream" || k == "service_tier" || k == "speed" || thinkingField[k] {
			continue
		}
		if k == "providerOptions" {
			var ok bool
			if v, ok = base.CallerProviderOptions(v); !ok {
				continue
			}
		}
		top[k] = v
	}
	return json.Marshal(top)
}

// withChatClaim is withClaim for a chat body. A gateway takes its privacy switch in providerOptions.gateway, where
// a fast entry's speed goes too, so for a fast entry the claim's options merge with bobr's key by key
// (withClaimDeep); a different leaf still fails closed.
func withChatClaim(body []byte, t core.Target) ([]byte, error) {
	if t.Route.Speed != "" {
		return withClaimDeep(body, t)
	}
	return withClaim(body, t)
}

// thinkingField is every key a thinking form writes. A caller's own is never sent: writeThinking writes the
// registry's level in the vendor's form, and a model that declares no levels gets no thinking field at all.
var thinkingField = map[string]bool{
	"reasoning_effort": true, "reasoning": true, "thinking": true, "enable_thinking": true, "chat_template_kwargs": true,
}

// asksLongCache reports whether any cache hint of req, on a tool, a system part or a message part, asks for
// more than 300 seconds: the longest entry a vendor keeps at its default lifetime.
func asksLongCache(req *core.Request) bool {
	long := func(h *core.CacheHint) bool { return h != nil && h.TTLSeconds > 300 }
	for _, tool := range req.Tools {
		if long(tool.Cache) {
			return true
		}
	}
	for _, p := range req.System {
		if long(p.Cache) {
			return true
		}
	}
	for _, m := range req.Messages {
		for _, p := range m.Content {
			if long(p.Cache) {
				return true
			}
		}
	}
	return false
}

// encodeContent is a message's content: a string for one plain text part, null for none, else an array.
// A part's Raw is written only when raw is true.
func encodeContent(parts []core.ContentPart, raw bool) (any, error) {
	parts = slices.DeleteFunc(slices.Clone(parts), func(p core.ContentPart) bool { return p.Type == core.PartThinking })
	if len(parts) == 0 {
		return nil, nil
	}
	if len(parts) == 1 && parts[0].Type == core.PartText && (!raw || len(parts[0].Raw) == 0) {
		return parts[0].Text, nil
	}
	out := make([]any, 0, len(parts))
	for _, p := range parts {
		switch {
		case raw && len(p.Raw) > 0:
			out = append(out, p.Raw)
		case p.Type == core.PartText:
			out = append(out, map[string]string{"type": "text", "text": p.Text})
		case p.Type == core.PartImage && p.ImageURL == "":
			return nil, errors.New("an image with no URL (a file source) cannot be sent to an OpenAI-format vendor")
		case p.Type == core.PartImage:
			out = append(out, map[string]any{"type": "image_url", "image_url": map[string]string{"url": p.ImageURL}})
		case p.Type == core.PartDocument:
			f, err := filePart(p)
			if err != nil {
				return nil, err
			}
			out = append(out, f)
		default:
			return nil, fmt.Errorf("%s cannot be sent to an OpenAI-format vendor", aPart(p.Type))
		}
	}
	return out, nil
}

// filePart is a document part as a file part: a base64 PDF data URI goes as file_data, rebuilt as
// data:application/pdf;base64,<data> whatever the case and parameters it came with, named by the part's Filename
// or document.pdf. A URL is refused before the call: an OpenAI-format vendor takes a file only inline.
func filePart(p core.ContentPart) (any, error) {
	media, data, ok := base.SplitDataURI(p.DocumentURL)
	switch {
	case p.DocumentURL == "" && len(p.Raw) > 0:
		// A native block of another format, such as an Anthropic document block on /v1/messages.
		return nil, errors.New("a document in another vendor's format cannot be sent to an OpenAI-format vendor")
	case p.DocumentURL == "":
		return nil, errors.New("a document part with no URL cannot be sent to an OpenAI-format vendor")
	case len(p.DocumentURL) < len("data:") || !strings.EqualFold(p.DocumentURL[:len("data:")], "data:"):
		return nil, errors.New("a document URL cannot be sent to an OpenAI-format vendor: send the PDF as a base64 data URI")
	case !ok || media != "application/pdf" || data == "":
		return nil, errors.New("a document data URI for an OpenAI-format vendor must be a base64 PDF (application/pdf)")
	}
	name := p.Filename
	if name == "" {
		name = "document.pdf"
	}
	return map[string]any{"type": "file",
		"file": map[string]string{"file_data": "data:application/pdf;base64," + data, "filename": name}}, nil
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

// completion is an OpenAI chat completion, as vendors send it and as bobr answers.
type completion struct {
	ID                string          `json:"id"`
	Object            string          `json:"object"`
	Created           int64           `json:"created"`
	Model             string          `json:"model"`
	Choices           []choice        `json:"choices"`
	Usage             json.RawMessage `json:"usage,omitempty"`
	ServiceTier       json.RawMessage `json:"service_tier,omitempty"`
	SystemFingerprint json.RawMessage `json:"system_fingerprint,omitempty"`
}

type choice struct {
	Index   int `json:"index"`
	Message struct {
		Role      string          `json:"role"`
		Content   json.RawMessage `json:"content"`
		Refusal   json.RawMessage `json:"refusal"`
		ToolCalls []toolCall      `json:"tool_calls,omitempty"`
		// dialects: a host's reasoning text, read into a thinking part; bobr's own answer never writes them.
		ReasoningContent json.RawMessage `json:"reasoning_content,omitempty"`
		Reasoning        json.RawMessage `json:"reasoning,omitempty"`
	} `json:"message"`
	FinishReason string          `json:"finish_reason"`
	Logprobs     json.RawMessage `json:"logprobs"`
}

type usage struct {
	PromptTokens        int64 `json:"prompt_tokens"`
	CompletionTokens    int64 `json:"completion_tokens"`
	TotalTokens         int64 `json:"total_tokens"`
	PromptTokensDetails struct {
		CachedTokens     int64 `json:"cached_tokens"`
		CacheWriteTokens int64 `json:"cache_write_tokens,omitempty"`
	} `json:"prompt_tokens_details"`
	CompletionTokensDetails struct {
		ReasoningTokens int64 `json:"reasoning_tokens"`
	} `json:"completion_tokens_details"`
}

// maxUsageRaw is the largest vendor usage object kept in Usage.Raw.
const maxUsageRaw = 4 << 10

// decodeUsage reads an OpenAI usage object: prompt_tokens less the cached and cache-written tokens is
// InputTokens, completion_tokens less reasoning_tokens is OutputTokens, none below 0. raw is kept in
// Usage.Raw when it is small. A missing, null or unreadable object is the zero Usage.
func decodeUsage(raw json.RawMessage) core.Usage {
	var u usage
	if !present(raw) || json.Unmarshal(raw, &u) != nil {
		return core.Usage{}
	}
	cached, written := max(0, u.PromptTokensDetails.CachedTokens), max(0, u.PromptTokensDetails.CacheWriteTokens)
	reasoning := max(0, u.CompletionTokensDetails.ReasoningTokens)
	out := core.Usage{
		InputTokens:      max(0, u.PromptTokens-cached-written),
		CacheReadTokens:  cached,
		CacheWriteTokens: written,
		ReasoningTokens:  reasoning,
		OutputTokens:     max(0, u.CompletionTokens-reasoning),
	}
	// Postgres cannot store \u0000 in jsonb, and a row must never fail on what a vendor sent.
	if len(raw) <= maxUsageRaw && !bytes.Contains(raw, []byte(`\u0000`)) {
		out.Raw = raw
	}
	return out
}

// encodeUsage is the usage object bobr answers with.
func encodeUsage(ru core.Usage) usage {
	u := usage{PromptTokens: ru.InputTokens + ru.CacheReadTokens + ru.CacheWriteTokens + ru.CacheWriteLongTokens,
		CompletionTokens: ru.OutputTokens + ru.ReasoningTokens}
	u.TotalTokens = u.PromptTokens + u.CompletionTokens
	u.PromptTokensDetails.CachedTokens = ru.CacheReadTokens
	u.PromptTokensDetails.CacheWriteTokens = ru.CacheWriteTokens + ru.CacheWriteLongTokens
	u.CompletionTokensDetails.ReasoningTokens = ru.ReasoningTokens
	return u
}

// DecodeResponse reads an OpenAI chat completion, with Format "openai". Its error is always a
// *core.VendorError. An answer with no choices, one the vendor ended as failed (core.FailedFinish), both
// bad_output, or one with no text and no tool call (refused or empty_output), is an error that comes with the
// response all the same, because the vendor billed it: the response carries the usage.
func DecodeResponse(body []byte) (*core.Response, error) {
	bad := func(kind core.ErrorKind, msg string) error {
		return &core.VendorError{Kind: kind, HTTPStatus: 200, Message: msg}
	}
	var c completion
	if err := json.Unmarshal(body, &c); err != nil {
		return nil, bad(core.ErrBadOutput, "the vendor's answer is not a JSON chat completion")
	}
	out := &core.Response{ID: c.ID, VendorModel: c.Model, Format: "openai", Usage: decodeUsage(c.Usage)}
	if len(c.Choices) == 0 {
		return out, bad(core.ErrBadOutput, "the vendor's answer has no choices")
	}
	ch := c.Choices[0]
	out.FinishReason = ch.FinishReason
	if ve := core.FailedFinish(out.FinishReason); ve != nil {
		return out, ve
	}
	var text string
	if json.Unmarshal(ch.Message.Content, &text) != nil {
		var parts []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		_ = json.Unmarshal(ch.Message.Content, &parts)
		var b strings.Builder
		for _, p := range parts {
			if p.Type == "text" {
				b.WriteString(p.Text)
			}
		}
		text = b.String()
	}
	// A host's reasoning comes first, as a thinking part, whatever the vendor's dialect.
	if r := reasoningText(ch.Message.ReasoningContent, ch.Message.Reasoning); r != "" {
		out.Content = append(out.Content, core.ContentPart{Type: core.PartThinking, Text: r})
	}
	if text != "" {
		out.Content = append(out.Content, core.ContentPart{Type: core.PartText, Text: text})
	}
	for _, tc := range ch.Message.ToolCalls {
		args, ok := toolArguments(tc.Function.Arguments)
		if !ok {
			return out, bad(core.ErrBadOutput, "the vendor's answer has a tool call whose arguments are not JSON")
		}
		out.ToolCalls = append(out.ToolCalls, core.ToolCall{ID: tc.ID, Name: tc.Function.Name, Arguments: args})
	}
	for k, v := range map[string]json.RawMessage{"refusal": ch.Message.Refusal, "system_fingerprint": c.SystemFingerprint, "service_tier": c.ServiceTier} {
		if present(v) {
			if out.Extra == nil {
				out.Extra = map[string]json.RawMessage{}
			}
			out.Extra[k] = v
		}
	}
	if text == "" && len(out.ToolCalls) == 0 { // reasoning alone is not an answer
		var refusal string
		_ = json.Unmarshal(ch.Message.Refusal, &refusal)
		if ch.FinishReason == "content_filter" || refusal != "" {
			return out, bad(core.ErrRefused, "the vendor refused to answer")
		}
		return out, bad(core.ErrEmptyOutput, "the vendor's answer has no text")
	}
	return out, nil
}

// EncodeResponse writes resp as an OpenAI chat completion that names model and was created at the given Unix time.
// refusal, system_fingerprint and service_tier are written when the vendor sent them (resp.Extra) and the
// answer came in OpenAI's format (resp.Format "openai"); refusal is null otherwise. Another format's
// Extra is never written: its fields mean something else.
func EncodeResponse(resp *core.Response, model string, created int64) ([]byte, error) {
	var text strings.Builder
	for _, p := range resp.Content {
		if p.Type == core.PartText {
			text.WriteString(p.Text)
		}
	}
	content, err := json.Marshal(text.String())
	if err != nil {
		return nil, err
	}
	if text.Len() == 0 && len(resp.ToolCalls) > 0 {
		content = json.RawMessage("null")
	}
	ch := choice{FinishReason: resp.FinishReason}
	if ch.Message.ToolCalls, err = encodeToolCalls(resp.ToolCalls); err != nil {
		return nil, err
	}
	if ch.FinishReason == "" {
		ch.FinishReason = "stop"
	}
	ch.Message.Role, ch.Message.Content, ch.Message.Refusal = "assistant", content, json.RawMessage("null")
	var extra map[string]json.RawMessage // nil unless the answer came in this format
	if resp.Format == "openai" {
		extra = resp.Extra
	}
	if present(extra["refusal"]) {
		ch.Message.Refusal = extra["refusal"]
	}
	out := completion{ID: resp.ID, Object: "chat.completion", Created: created, Model: model, Choices: []choice{ch},
		ServiceTier: extra["service_tier"], SystemFingerprint: extra["system_fingerprint"]}
	if out.Usage, err = json.Marshal(encodeUsage(resp.Usage)); err != nil {
		return nil, err
	}
	return json.Marshal(out)
}
