// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package anthropic

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/Ken-Technology/bobr/internal/adapter/base"
	"github.com/Ken-Technology/bobr/internal/core"
)

// DefaultMaxTokens is max_tokens when the request sets none: Anthropic requires the field.
const DefaultMaxTokens = 4096

// wireBlock is one content block, system block or tool definition, kept as a map so a block bobr does not
// model passes through unchanged and any step (tools, cache breakpoints) can add a key to any block.
type wireBlock map[string]any

type wireMessage struct {
	Role    string      `json:"role"` // "user" | "assistant"
	Content []wireBlock `json:"content"`
}

type wireCache struct {
	Type string `json:"type"`          // "ephemeral"
	TTL  string `json:"ttl,omitempty"` // "5m" | "1h"; "" is the vendor's default, 5 minutes
}

type wireThinking struct {
	Type string `json:"type"` // "adaptive" | "disabled"
}

type wireOutputConfig struct {
	Effort string          `json:"effort,omitempty"` // "low" | "medium" | "high" | "max"
	Format json.RawMessage `json:"format,omitempty"` // written by the tools task: {"type":"json_schema","schema":{...}}
}

type wireRequest struct {
	Model         string            `json:"model"`
	MaxTokens     int               `json:"max_tokens"`
	System        []wireBlock       `json:"system,omitempty"`
	Messages      []wireMessage     `json:"messages"`
	Tools         []wireBlock       `json:"tools,omitempty"`
	ToolChoice    wireBlock         `json:"tool_choice,omitempty"`
	Temperature   *float64          `json:"temperature,omitempty"`
	TopP          *float64          `json:"top_p,omitempty"`
	StopSequences []string          `json:"stop_sequences,omitempty"`
	Thinking      *wireThinking     `json:"thinking,omitempty"`
	OutputConfig  *wireOutputConfig `json:"output_config,omitempty"`
	ServiceTier   string            `json:"service_tier,omitempty"`
	Speed         string            `json:"speed,omitempty"`         // "fast": the route entry's fast mode
	CacheControl  *wireCache        `json:"cache_control,omitempty"` // top-level automatic caching; left to the prompt-caching task
	Stream        bool              `json:"stream,omitempty"`
}

// EncodeRequest writes req as an Anthropic Messages body for t, in the form Vertex takes when t's vendor has platform
// vertex (vertexBody). It never asks for a stream.
// Its error is always a *core.VendorError: kind bad_request, or kind privacy (NotSent) when a privacy claim's body
// field conflicts with one bobr wrote.
func EncodeRequest(req *core.Request, t core.Target) ([]byte, error) {
	return wireEncode(req, t, false)
}

// wireEncode builds the body; stream sets "stream": true. EncodeRequest is wireEncode(req, t, false).
// Extra and a part's Raw are written only when req.Format is "anthropic": what another inbound format
// left there is not Anthropic's.
func wireEncode(req *core.Request, t core.Target, stream bool) ([]byte, error) {
	// A fast entry goes only to Anthropic's own API, which the store checks when the entry is written; were it on
	// another platform, the call is not sent, rather than answered at the standard speed and billed fast.
	if t.Route.Speed != "" && t.VendorSpec.Platform != "" {
		return nil, &core.VendorError{Kind: core.ErrUnavailable, NotSent: true,
			Message: "bobr: vendor " + t.Vendor + " on platform " + t.VendorSpec.Platform + " has no fast mode: the call was not sent"}
	}
	w := &wireRequest{Model: t.VendorModel, MaxTokens: DefaultMaxTokens, Messages: []wireMessage{},
		Temperature: req.Temperature, TopP: req.TopP, ServiceTier: t.ServiceTier, Speed: t.Route.Speed, Stream: stream}
	if t.NoTemperature {
		w.Temperature = nil // the model takes none at this entry
	}
	if req.MaxTokens > 0 {
		w.MaxTokens = req.MaxTokens
	}
	if len(req.Stop) > 0 {
		w.StopSequences = req.Stop
	}
	if err := wireSystem(w, req.System, req.Format); err != nil {
		return nil, err
	}
	for _, m := range req.Messages {
		if m.Role == core.RoleSystem { // Anthropic has no system role inside messages
			if err := wireSystem(w, m.Content, req.Format); err != nil {
				return nil, err
			}
			continue
		}
		role := string(m.Role)
		var blocks []wireBlock
		switch m.Role {
		case core.RoleUser, core.RoleAssistant:
			for _, p := range m.Content {
				b, err := wirePartBlock(p, req.Format)
				if err != nil {
					return nil, err
				}
				if b != nil {
					blocks = append(blocks, b)
				}
			}
		case core.RoleTool:
			role = "user"
		default:
			return nil, badRequest(fmt.Sprintf("a message with role %q cannot be sent to an Anthropic-format vendor", wireCut(string(m.Role), 40)))
		}
		more, err := toolBlocks(m)
		if err != nil {
			return nil, err
		}
		if blocks = append(blocks, more...); len(blocks) > 0 {
			w.Messages = append(w.Messages, wireMessage{Role: role, Content: blocks})
		}
	}

	switch req.Thinking {
	case core.ThinkingUnset:
	case core.ThinkingNone:
		w.Thinking = &wireThinking{Type: "disabled"}
	case core.ThinkingMinimal, core.ThinkingLow:
		w.Thinking, w.OutputConfig = &wireThinking{Type: "adaptive"}, &wireOutputConfig{Effort: "low"}
	case core.ThinkingMedium, core.ThinkingHigh, core.ThinkingMax:
		w.Thinking, w.OutputConfig = &wireThinking{Type: "adaptive"}, &wireOutputConfig{Effort: string(req.Thinking)}
	default:
		return nil, badRequest(fmt.Sprintf("the thinking level %q is not known", wireCut(string(req.Thinking), 40)))
	}
	if err := encodeTools(req, t, w); err != nil {
		return nil, err
	}
	if len(w.Messages) == 0 {
		return nil, badRequest("the request has no message for an Anthropic-format vendor")
	}
	finishCache(req, w)

	body, err := json.Marshal(w)
	if err != nil {
		return nil, badRequest("the request could not be written as JSON")
	}
	// A vertex vendor gets the body Vertex takes (vertexBody) from here on, so the claim merge below checks the
	// body that is sent and nothing after it drops or replaces a claim field.
	if t.VendorSpec.Platform == "vertex" {
		if body, err = vertexBody(body); err != nil {
			return nil, err
		}
	}
	// tenancy: a privacy claim's request fields go before the caller's Extra, which then cannot undo them. A field
	// bobr wrote, stream, service_tier, speed and Vertex's anthropic_version included, must hold the claim's value:
	// another fails closed with kind privacy and NotSent, so nothing is sent and the route tries its next vendor.
	if body, err = base.WithClaimBody(body, t.ExtraBody); err != nil {
		return nil, &core.VendorError{Kind: core.ErrPrivacy, NotSent: true,
			Message: "bobr: the request " + err.Error() + ": the call was not sent"}
	}
	if req.Format != "anthropic" || len(req.Extra) == 0 {
		return body, nil
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(body, &top); err != nil {
		return nil, badRequest("the request could not be written as JSON")
	}
	for k, v := range req.Extra {
		// stream is the adapter's to set, only the route sets the service tier, the speed, the model and the
		// providers a call is billed at (an AI-SDK gateway's Messages API reads them in providerOptions: of a
		// caller's, only what base.CallerProviderOptions keeps is sent), and the route names the model, which Vertex
		// takes in its URL.
		if _, written := top[k]; written || k == "model" || k == "stream" || k == "service_tier" || k == "speed" || !json.Valid(v) {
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
	if body, err = json.Marshal(top); err != nil {
		return nil, badRequest("the request could not be written as JSON")
	}
	return body, nil
}

// wireSystem appends the blocks of parts to w.System. Anthropic's system prompt takes only text blocks.
func wireSystem(w *wireRequest, parts []core.ContentPart, format string) error {
	for _, p := range parts {
		b, err := wirePartBlock(p, format)
		if err != nil {
			return err
		}
		if b == nil {
			continue
		}
		if b["type"] != "text" {
			return badRequest("the system prompt of an Anthropic-format vendor takes only text")
		}
		w.System = append(w.System, b)
	}
	return nil
}

// wirePartBlock turns one content part into a block, or nil for a part that is left out (empty text,
// thinking with no signature). format is req.Format. It sets cache_control from cacheControl(p.Cache).
func wirePartBlock(p core.ContentPart, format string) (wireBlock, error) {
	var b wireBlock
	switch {
	case len(p.Raw) > 0 && format == "anthropic":
		// UseNumber keeps every number exactly as the caller wrote it.
		d := json.NewDecoder(bytes.NewReader(p.Raw))
		d.UseNumber()
		if err := d.Decode(&b); err != nil || b == nil {
			return nil, badRequest("a content block is not a JSON object")
		}
	case p.Type == core.PartText:
		if p.Text == "" {
			return nil, nil // Anthropic refuses an empty text block
		}
		b = wireBlock{"type": "text", "text": p.Text}
	case p.Type == core.PartImage && p.ImageURL != "":
		if media, data, ok := wireDataURI(p.ImageURL); ok {
			b = wireBlock{"type": "image", "source": map[string]any{"type": "base64", "media_type": media, "data": data}}
		} else {
			b = wireBlock{"type": "image", "source": map[string]any{"type": "url", "url": p.ImageURL}}
		}
	case p.Type == core.PartDocument:
		src, err := wireDocumentSource(p.DocumentURL)
		if err != nil {
			return nil, err
		}
		b = wireBlock{"type": "document", "source": src}
		if p.Filename != "" {
			b["title"] = p.Filename
		}
	case p.Type == core.PartThinking:
		if p.Signature == "" {
			return nil, nil // thinking from another vendor cannot be passed back to Anthropic
		}
		b = wireBlock{"type": "thinking", "thinking": p.Text, "signature": p.Signature}
	case !inPlainKey(string(p.Type)): // a native call's caller chooses the type, which may hold control characters
		return nil, badRequest("a part of that type cannot be sent to an Anthropic-format vendor")
	default:
		return nil, badRequest(fmt.Sprintf("a %s part cannot be sent to an Anthropic-format vendor", wireCut(string(p.Type), 40)))
	}
	if c := cacheControl(p.Cache); c != nil {
		b["cache_control"] = c
	}
	return b, nil
}

// wireDocumentSource is the source of a document block: a base64 PDF data URI goes as base64, its scheme and media
// type in any case, an https URL as url, which Anthropic fetches itself (bobr never does). Anything else is
// refused before the call.
func wireDocumentSource(uri string) (map[string]any, error) {
	if media, data, ok := base.SplitDataURI(uri); ok {
		if media != "application/pdf" || data == "" {
			return nil, badRequest("a document data URI for an Anthropic-format vendor must be a base64 PDF (application/pdf)")
		}
		return map[string]any{"type": "base64", "media_type": "application/pdf", "data": data}, nil
	}
	if u, err := url.Parse(uri); err == nil && strings.EqualFold(u.Scheme, "https") && u.Host != "" {
		return map[string]any{"type": "url", "url": uri}, nil
	}
	return nil, badRequest("a document for an Anthropic-format vendor must be an https URL or a base64 PDF data URI")
}

// wireDataURI splits "data:<media type>;base64,<data>".
func wireDataURI(uri string) (media, data string, ok bool) {
	rest, ok := strings.CutPrefix(uri, "data:")
	if !ok {
		return "", "", false
	}
	meta, data, ok := strings.Cut(rest, ",")
	if !ok {
		return "", "", false
	}
	media, ok = strings.CutSuffix(meta, ";base64")
	return media, data, ok && media != ""
}

// wireAnswer is an Anthropic Message, as the vendor sends it.
type wireAnswer struct {
	ID         string            `json:"id"`
	Model      string            `json:"model"`
	Content    []json.RawMessage `json:"content"`
	StopReason string            `json:"stop_reason"`
	Usage      json.RawMessage   `json:"usage"`
}

// wireModeled is every top-level key of a Message that DecodeResponse reads into a field; any other key that
// is not null goes to Response.Extra, for the inbound route of the same format.
var wireModeled = map[string]bool{"id": true, "type": true, "role": true, "model": true, "content": true, "usage": true}

// wireType is the type of a content block or an event.
type wireType struct {
	Type string `json:"type"`
}

// wireHeadTypes are the block types whose other fields DecodeResponse reads into a wireBlockHead.
var wireHeadTypes = map[string]bool{"text": true, "thinking": true, "tool_use": true}

// wireBlockHead is the part of a content block DecodeResponse reads.
type wireBlockHead struct {
	wireType
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	Signature string          `json:"signature"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
}

// DecodeResponse reads an Anthropic Message, with Format "anthropic". Its error is always a
// *core.VendorError. For empty_output and refused it returns the decoded response too, so the usage is kept, and so
// it does for an answer that broke its schema (core.FailedFinish), with none of its content.
func DecodeResponse(body []byte) (*core.Response, error) {
	bad := func(kind core.ErrorKind, msg string) error {
		return &core.VendorError{Kind: kind, HTTPStatus: 200, Message: msg}
	}
	var m wireAnswer
	var top map[string]json.RawMessage
	if json.Unmarshal(body, &m) != nil || json.Unmarshal(body, &top) != nil || m.Content == nil {
		return nil, bad(core.ErrBadOutput, "the vendor's answer is not an Anthropic message")
	}
	out := &core.Response{ID: m.ID, VendorModel: m.Model, Format: "anthropic"}
	var u wireUsage
	if wirePresent(m.Usage) && json.Unmarshal(m.Usage, &u) == nil {
		out.Usage = u.wireCore(m.Usage)
	}
	for k, v := range top {
		if !wireModeled[k] && wirePresent(v) {
			if out.Extra == nil {
				out.Extra = map[string]json.RawMessage{}
			}
			out.Extra[k] = v
		}
	}
	out.FinishReason = wireFinish(m.StopReason)
	if ve := core.FailedFinish(out.FinishReason); ve != nil {
		return out, ve
	}
	textTools, tools, text := 0, 0, false
	for _, raw := range m.Content {
		// Only the blocks bobr models are read past their type: another block may hold any shape.
		var h wireBlockHead
		if json.Unmarshal(raw, &h.wireType) != nil ||
			wireHeadTypes[h.Type] && json.Unmarshal(raw, &h) != nil {
			return out, bad(core.ErrBadOutput, "the vendor's answer has a content block bobr cannot read")
		}
		switch h.Type {
		case "text":
			part := core.ContentPart{Type: core.PartText, Text: h.Text}
			if wireHasMore(raw, "type", "text") { // citations: kept for the inbound route of the same format
				part.Raw = raw
			}
			out.Content = append(out.Content, part)
			text = text || h.Text != ""
		case "thinking":
			out.Content = append(out.Content, core.ContentPart{Type: core.PartThinking, Text: h.Thinking, Signature: h.Signature})
		case "redacted_thinking":
			out.Content = append(out.Content, core.ContentPart{Type: core.PartThinking, Raw: raw})
		case "tool_use":
			args := h.Input
			if !wirePresent(args) {
				args = json.RawMessage("{}")
			}
			if toolAsText(h.Name) {
				textTools++
				out.Content = append(out.Content, core.ContentPart{Type: core.PartText, Text: string(args)})
				text = true
				continue
			}
			tools++
			out.ToolCalls = append(out.ToolCalls, core.ToolCall{ID: h.ID, Name: h.Name, Arguments: args})
		default: // server tool use and results, a fallback block, and any block added later
			out.Content = append(out.Content, core.ContentPart{Type: core.PartType(h.Type), Raw: raw})
		}
	}
	if textTools > 0 && tools == 0 && out.FinishReason == "tool_calls" {
		out.FinishReason = "stop" // the forced output tool is the answer's text, not a call to make
	}
	if !text && tools == 0 {
		if m.StopReason == "refusal" {
			return out, bad(core.ErrRefused, "the vendor refused to answer")
		}
		return out, bad(core.ErrEmptyOutput, "the vendor's answer has no text")
	}
	return out, nil
}

// wireFinish maps an Anthropic stop_reason to a canonical finish reason, or to core.FinishSchemaFailed, which fails
// the attempt (core.FailedFinish).
func wireFinish(stopReason string) string {
	switch stopReason {
	case "max_tokens", "model_context_window_exceeded":
		return "length"
	case "tool_use":
		return "tool_calls"
	case "refusal":
		return "content_filter"
	case core.FinishSchemaFailed:
		return core.FinishSchemaFailed
	}
	return "stop" // end_turn, stop_sequence, pause_turn, null and any value added later
}

// wireUsage is Anthropic's usage object. A nil field was not in the object: a streamed message_delta
// carries only the fields that changed, and each one it carries replaces the one kept so far.
type wireUsage struct {
	InputTokens              *int64 `json:"input_tokens"`
	CacheReadInputTokens     *int64 `json:"cache_read_input_tokens"`
	CacheCreationInputTokens *int64 `json:"cache_creation_input_tokens"`
	CacheCreation            *struct {
		Ephemeral5m *int64 `json:"ephemeral_5m_input_tokens"`
		Ephemeral1h *int64 `json:"ephemeral_1h_input_tokens"`
	} `json:"cache_creation"`
	OutputTokens        *int64 `json:"output_tokens"`
	OutputTokensDetails *struct {
		ThinkingTokens *int64 `json:"thinking_tokens"`
	} `json:"output_tokens_details"`
	Speed *string `json:"speed"` // the speed the answer was served at: "fast" in fast mode, else "standard"
}

// wireMerge replaces each field of u that o carries.
func (u *wireUsage) wireMerge(o wireUsage) {
	if o.InputTokens != nil {
		u.InputTokens = o.InputTokens
	}
	if o.CacheReadInputTokens != nil {
		u.CacheReadInputTokens = o.CacheReadInputTokens
	}
	if o.CacheCreationInputTokens != nil {
		u.CacheCreationInputTokens = o.CacheCreationInputTokens
	}
	if o.CacheCreation != nil {
		u.CacheCreation = o.CacheCreation
	}
	if o.OutputTokens != nil {
		u.OutputTokens = o.OutputTokens
	}
	if o.OutputTokensDetails != nil {
		u.OutputTokensDetails = o.OutputTokensDetails
	}
	if o.Speed != nil {
		u.Speed = o.Speed
	}
}

// wireCore is the canonical usage. Anthropic's input_tokens already leaves out the cache reads and writes, and
// its output_tokens already counts the thinking. raw is the usage object as sent.
func (u wireUsage) wireCore(raw json.RawMessage) core.Usage {
	n := func(p *int64) int64 {
		if p == nil {
			return 0
		}
		return max(0, *p)
	}
	out := core.Usage{InputTokens: n(u.InputTokens), CacheReadTokens: n(u.CacheReadInputTokens)}
	if u.CacheCreation != nil {
		out.CacheWriteTokens, out.CacheWriteLongTokens = n(u.CacheCreation.Ephemeral5m), n(u.CacheCreation.Ephemeral1h)
	} else {
		out.CacheWriteTokens = n(u.CacheCreationInputTokens)
	}
	if u.OutputTokensDetails != nil {
		out.ReasoningTokens = n(u.OutputTokensDetails.ThinkingTokens)
	}
	out.OutputTokens = max(0, n(u.OutputTokens)-out.ReasoningTokens)
	if u.Speed != nil && *u.Speed == core.SpeedFast { // a fast entry bills its fast price only for an answer served fast
		base.MarkServedFast(&out)
	}
	// Postgres cannot store \u0000 in jsonb, and a row must never fail on what a vendor sent.
	if wirePresent(raw) && len(raw) <= wireMaxUsageRaw && !bytes.Contains(raw, []byte(`\u0000`)) {
		out.Raw = raw
	}
	return out
}

// wireMaxUsageRaw is the largest vendor usage object kept in Usage.Raw.
const wireMaxUsageRaw = 4 << 10

// wirePresent reports whether a value is there and not null.
func wirePresent(v json.RawMessage) bool {
	return len(v) > 0 && !bytes.Equal(bytes.TrimSpace(v), []byte("null"))
}

// wireHasMore reports whether the JSON object raw has a key that is not null, besides the keys named.
func wireHasMore(raw json.RawMessage, keys ...string) bool {
	var m map[string]json.RawMessage
	_ = json.Unmarshal(raw, &m)
	for k, v := range m {
		known := false
		for _, name := range keys {
			known = known || k == name
		}
		if !known && wirePresent(v) {
			return true
		}
	}
	return false
}
