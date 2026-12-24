// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import "encoding/json"

// Every inbound format is decoded into Request, and every vendor adapter encodes from it.

// Role is the author of a message.
type Role string

const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

// PartType is the kind of a content part.
type PartType string

const (
	PartText       PartType = "text"
	PartImage      PartType = "image"
	PartToolResult PartType = "tool_result"
	PartThinking   PartType = "thinking"
	PartDocument   PartType = "document" // a PDF or other document: DocumentURL, Filename
)

// CacheHint marks a prompt-cache breakpoint.
type CacheHint struct {
	TTLSeconds int `json:"ttl_seconds,omitempty"` // 0 means the vendor's default
}

// ContentPart is one piece of a message: text, an image, a document, a tool result or thinking.
type ContentPart struct {
	Type        PartType        `json:"type"`
	Text        string          `json:"text,omitempty"`
	ImageURL    string          `json:"image_url,omitempty"`    // a URL or a data: URI
	DocumentURL string          `json:"document_url,omitempty"` // a URL or a data: URI
	Filename    string          `json:"filename,omitempty"`
	ToolCallID  string          `json:"tool_call_id,omitempty"`
	Signature   string          `json:"signature,omitempty"` // vendor thinking signature, passed back unchanged
	Cache       *CacheHint      `json:"cache,omitempty"`     // a prompt-cache breakpoint after this part
	Raw         json.RawMessage `json:"raw,omitempty"`       // the part as it came in, for a part type or keys bobr does not model; same-format pass-through only
}

// ToolCall is one tool call a model made.
type ToolCall struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

// ToolCallDelta is one fragment of a streamed tool call. Index says which call
// of the response it belongs to; ID and Name come on the first fragment of a
// call only. Arguments is a plain string because a fragment of JSON is not
// valid JSON: the fragments of one Index, joined in order, are the arguments.
type ToolCallDelta struct {
	Index     int    `json:"index"`
	ID        string `json:"id,omitempty"`
	Name      string `json:"name,omitempty"`
	Arguments string `json:"arguments,omitempty"`
}

// Message is one turn of a conversation.
type Message struct {
	Role       Role          `json:"role"`
	Content    []ContentPart `json:"content,omitempty"`
	ToolCalls  []ToolCall    `json:"tool_calls,omitempty"`
	ToolCallID string        `json:"tool_call_id,omitempty"`
	IsError    bool          `json:"is_error,omitempty"` // a tool message whose result reports a failure
}

// Tool is a tool the model may call.
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Schema      json.RawMessage `json:"schema,omitempty"` // JSON Schema of the arguments
	Strict      bool            `json:"strict,omitempty"` // the vendor must keep the arguments to Schema
	Cache       *CacheHint      `json:"cache,omitempty"`
}

// ToolChoice says whether and which tool the model must call.
type ToolChoice struct {
	Mode            string `json:"mode"`                       // "auto" | "none" | "required" | "tool"
	Name            string `json:"name,omitempty"`             // when Mode is "tool"
	DisableParallel bool   `json:"disable_parallel,omitempty"` // at most one tool call per answer
}

// ResponseFormat asks for plain text, any JSON object, or JSON that matches a schema.
type ResponseFormat struct {
	Type   string          `json:"type"` // "text" | "json_object" | "json_schema"
	Name   string          `json:"name,omitempty"`
	Schema json.RawMessage `json:"schema,omitempty"`
	Strict bool            `json:"strict,omitempty"`
}

// Request is the canonical chat request.
type Request struct {
	System         []ContentPart   `json:"system,omitempty"`
	Messages       []Message       `json:"messages"`
	Tools          []Tool          `json:"tools,omitempty"`
	ToolChoice     *ToolChoice     `json:"tool_choice,omitempty"`
	ResponseFormat *ResponseFormat `json:"response_format,omitempty"`
	MaxTokens      int             `json:"max_tokens,omitempty"`
	Temperature    *float64        `json:"temperature,omitempty"`
	TopP           *float64        `json:"top_p,omitempty"`
	Stop           []string        `json:"stop,omitempty"`
	Thinking       ThinkingLevel   `json:"thinking,omitempty"`
	Stream         bool            `json:"stream,omitempty"`
	PromptCacheKey string          `json:"prompt_cache_key,omitempty"`
	SessionID      string          `json:"session_id,omitempty"`
	Format         string          `json:"format,omitempty"` // inbound format: "openai" | "anthropic" | "native"
	// Variables fill the bound prompt: the native route's body variables, or the request's own.
	Variables map[string]string `json:"variables,omitempty"`
	// Extra holds inbound fields bobr does not model. Only an adapter whose
	// format equals Format passes them through; every other adapter drops
	// them, and a part's Raw the same way.
	Extra map[string]json.RawMessage `json:"extra,omitempty"`
}

// Usage is what one attempt consumed.
type Usage struct {
	InputTokens          int64           `json:"input_tokens"` // not counting cache reads and writes
	CacheReadTokens      int64           `json:"cache_read_tokens"`
	CacheWriteTokens     int64           `json:"cache_write_tokens"`      // short or default lifetime (Anthropic 5m, OpenAI default)
	CacheWriteLongTokens int64           `json:"cache_write_long_tokens"` // long lifetime (Anthropic 1h, OpenAI 12h); not counted in CacheWriteTokens
	ReasoningTokens      int64           `json:"reasoning_tokens"`        // not counted again in OutputTokens
	OutputTokens         int64           `json:"output_tokens"`
	Units                float64         `json:"units,omitempty"`
	UnitKind             string          `json:"unit_kind,omitempty"`       // what Units counts, as Price.UnitKind; "" for token usage
	VendorCostUSD        *float64        `json:"vendor_cost_usd,omitempty"` // when the vendor reports a cost
	Raw                  json.RawMessage `json:"raw,omitempty"`             // the vendor's own usage object, as sent

	// adapters: tokens by modality, counted units, and the facts unit rules match on.
	AudioInputTokens  int64             `json:"audio_input_tokens,omitempty"`  // part of InputTokens
	ImageInputTokens  int64             `json:"image_input_tokens,omitempty"`  // part of InputTokens
	AudioOutputTokens int64             `json:"audio_output_tokens,omitempty"` // part of OutputTokens
	ImageOutputTokens int64             `json:"image_output_tokens,omitempty"` // part of OutputTokens
	UnitsCounted      bool              `json:"units_counted,omitempty"`       // bobr counted this usage (units or tokens): the vendor reported none
	Facts             map[string]string `json:"facts,omitempty"`               // set by adapters only, never from request text; see ValidFacts
}

// FinishSchemaFailed is Anthropic's stop_reason for an answer that broke the call's schema (structured output or a
// strict tool): the vendor says to discard the answer and run none of its tool calls.
const FinishSchemaFailed = "schema_enforcement_failed"

// FailedFinish is the bad_output of an answer the vendor itself ended as failed, and nil for every other finish
// reason. The answer came with 200 and is billed, but its text may be cut short and its tool calls may be missing or
// incomplete, so nothing of it is served. The finish reasons are FinishSchemaFailed and "error", which OpenAI-format
// gateways answer for it and for any other answer that failed under way. The message is bobr's own words and the
// error has no HTTPStatus, so the attempt's row keeps the reason where a vendor's text may not be kept.
func FailedFinish(finish string) *VendorError {
	switch finish {
	case FinishSchemaFailed, "error":
		return &VendorError{Kind: ErrBadOutput, Message: "bobr: the vendor ended its answer as failed, with finish reason " + finish}
	}
	return nil
}

// Response is the canonical chat response.
type Response struct {
	ID           string        `json:"id"`
	VendorModel  string        `json:"vendor_model"`
	Content      []ContentPart `json:"content,omitempty"`
	ToolCalls    []ToolCall    `json:"tool_calls,omitempty"`
	FinishReason string        `json:"finish_reason"` // "stop" | "length" | "tool_calls" | "content_filter"
	Usage        Usage         `json:"usage"`
	// SchemaMode is how the adapter sent ResponseFormat: "json_schema" (the vendor's own JSON schema),
	// "json_object", or "tool" (a forced tool); "" when no JSON output was asked. Internal: the
	// pipeline copies it onto the row.
	SchemaMode string `json:"-"`
	// Format is the vendor format the answer came in: "openai" | "anthropic",
	// set by the adapter that decoded it.
	Format string `json:"format,omitempty"`
	// Extra holds answer fields bobr does not model, as the vendor sent them
	// (OpenAI: refusal, system_fingerprint, service_tier). Only an encoder of
	// the vendor's own format, the one Format names, writes them back to the caller.
	Extra map[string]json.RawMessage `json:"extra,omitempty"`
}

// Chunk is one piece of a streamed response.
type Chunk struct {
	ID           string          `json:"id,omitempty"`           // the response id, set on the first chunk at least
	VendorModel  string          `json:"vendor_model,omitempty"` // set on the first chunk at least
	Content      []ContentPart   `json:"content,omitempty"`
	ToolCalls    []ToolCallDelta `json:"tool_calls,omitempty"`
	FinishReason string          `json:"finish_reason,omitempty"`
	Usage        *Usage          `json:"usage,omitempty"` // set on the last chunk when the vendor reports it
}

// EmbedRequest asks for one vector per input text.
type EmbedRequest struct {
	Input      []string `json:"input"`
	Dimensions int      `json:"dimensions,omitempty"`
}

// EmbedResponse holds the vectors, in input order.
type EmbedResponse struct {
	Vectors [][]float32 `json:"vectors"`
	Usage   Usage       `json:"usage"`
}

// RerankRequest asks to order documents by relevance to a query.
type RerankRequest struct {
	Query     string   `json:"query"`
	Documents []string `json:"documents"`
	TopN      int      `json:"top_n,omitempty"`
}

// RerankResult is one document's score. Index points into RerankRequest.Documents.
type RerankResult struct {
	Index int     `json:"index"`
	Score float64 `json:"score"`
}

// RerankResponse holds the results, most relevant first.
type RerankResponse struct {
	Results []RerankResult `json:"results"`
	Usage   Usage          `json:"usage"`
}
