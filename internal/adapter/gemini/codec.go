// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package gemini

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"path"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The wire types of generateContent, as bobr sends them and as the vendor answers. Only the fields bobr reads
// or writes are here; decoding is lenient, so a field Google adds later is skipped.

// part is one Gemini part: text, inline data, a file, a function call or its response.
type part struct {
	Text             *string           `json:"text,omitempty"` // a pointer, so a lone signature can go on "text": ""
	Thought          bool              `json:"thought,omitempty"`
	InlineData       *blob             `json:"inlineData,omitempty"`
	FileData         *fileData         `json:"fileData,omitempty"`
	FunctionCall     *functionCall     `json:"functionCall,omitempty"`
	FunctionResponse *functionResponse `json:"functionResponse,omitempty"`
	ThoughtSignature string            `json:"thoughtSignature,omitempty"`
}

type blob struct {
	MimeType string `json:"mimeType"`
	Data     string `json:"data"` // base64
}

type fileData struct {
	MimeType string `json:"mimeType"`
	FileURI  string `json:"fileUri"`
}

type functionCall struct {
	ID   string          `json:"id,omitempty"` // read from an answer, never sent: Gemini matches answers by name and order
	Name string          `json:"name"`
	Args json.RawMessage `json:"args,omitempty"`
}

type functionResponse struct {
	Name     string          `json:"name"`
	Response json.RawMessage `json:"response"`
}

type content struct {
	Role  string `json:"role,omitempty"` // "user" | "model"; none on systemInstruction
	Parts []part `json:"parts"`
}

type functionDeclaration struct {
	Name                 string          `json:"name"`
	Description          string          `json:"description,omitempty"`
	ParametersJSONSchema json.RawMessage `json:"parametersJsonSchema,omitempty"`
}

type tool struct {
	FunctionDeclarations []functionDeclaration `json:"functionDeclarations"`
}

type functionCallingConfig struct {
	Mode                 string   `json:"mode"` // AUTO | NONE | ANY
	AllowedFunctionNames []string `json:"allowedFunctionNames,omitempty"`
}

type toolConfig struct {
	FunctionCallingConfig functionCallingConfig `json:"functionCallingConfig"`
}

type thinkingConfig struct {
	ThinkingBudget *int   `json:"thinkingBudget,omitempty"` // a pointer: 0 turns thinking off and must be sent
	ThinkingLevel  string `json:"thinkingLevel,omitempty"`
}

type generationConfig struct {
	MaxOutputTokens    int             `json:"maxOutputTokens,omitempty"`
	Temperature        *float64        `json:"temperature,omitempty"`
	TopP               *float64        `json:"topP,omitempty"`
	StopSequences      []string        `json:"stopSequences,omitempty"`
	ResponseMimeType   string          `json:"responseMimeType,omitempty"`
	ResponseJSONSchema json.RawMessage `json:"responseJsonSchema,omitempty"`
	ThinkingConfig     *thinkingConfig `json:"thinkingConfig,omitempty"`
}

type request struct {
	SystemInstruction *content          `json:"systemInstruction,omitempty"`
	Contents          []content         `json:"contents"`
	Tools             []tool            `json:"tools,omitempty"`
	ToolConfig        *toolConfig       `json:"toolConfig,omitempty"`
	GenerationConfig  *generationConfig `json:"generationConfig,omitempty"`
}

// badRequest is a request bobr refuses before it is sent. The message never holds the request's text.
func badRequest(format string, args ...any) *core.VendorError {
	return &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: " + fmt.Sprintf(format, args...)}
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

// encodeRequest writes req as a generateContent body for t, and returns the response's SchemaMode with it.
// Its error is a *core.VendorError of kind bad_request.
func encodeRequest(req *core.Request, t core.Target) ([]byte, string, error) {
	var w request
	var system []part
	if err := systemParts(&system, req.System); err != nil {
		return nil, "", err
	}
	add := func(role string, parts []part) {
		if len(parts) == 0 {
			return
		}
		// Gemini wants the answers to one turn's calls together, so a content of the same role as the last one
		// joins it.
		if n := len(w.Contents); n > 0 && w.Contents[n-1].Role == role {
			w.Contents[n-1].Parts = append(w.Contents[n-1].Parts, parts...)
			return
		}
		w.Contents = append(w.Contents, content{Role: role, Parts: parts})
	}
	names := map[string]string{} // tool call id to name; a later assistant message's call replaces an earlier one
	for _, m := range req.Messages {
		switch m.Role {
		case core.RoleSystem:
			if err := systemParts(&system, m.Content); err != nil {
				return nil, "", err
			}
		case core.RoleUser, core.RoleAssistant:
			parts, err := messageParts(m)
			if err != nil {
				return nil, "", err
			}
			role := "user"
			if m.Role == core.RoleAssistant {
				role = "model"
				for _, c := range m.ToolCalls {
					names[c.ID] = c.Name
				}
			}
			add(role, parts)
		case core.RoleTool:
			name, ok := names[m.ToolCallID]
			if !ok {
				return nil, "", badRequest("tool result %s answers no earlier tool call", cut(m.ToolCallID, 40))
			}
			p, err := toolResult(m, name)
			if err != nil {
				return nil, "", err
			}
			add("user", []part{p})
		default:
			return nil, "", badRequest("a message with role %q cannot be sent to a Gemini vendor", cut(string(m.Role), 40))
		}
	}
	if len(w.Contents) == 0 {
		return nil, "", badRequest("a Gemini request needs at least one message")
	}
	if len(system) > 0 {
		w.SystemInstruction = &content{Parts: system}
	}

	if err := encodeTools(req, &w); err != nil {
		return nil, "", err
	}
	gc := func() *generationConfig {
		if w.GenerationConfig == nil {
			w.GenerationConfig = &generationConfig{}
		}
		return w.GenerationConfig
	}
	if req.MaxTokens > 0 {
		gc().MaxOutputTokens = req.MaxTokens
	}
	if req.Temperature != nil && !t.NoTemperature {
		gc().Temperature = req.Temperature
	}
	if req.TopP != nil {
		gc().TopP = req.TopP
	}
	if len(req.Stop) > 0 {
		gc().StopSequences = req.Stop
	}
	mode := ""
	if rf := req.ResponseFormat; rf != nil && (rf.Type == "json_object" || rf.Type == "json_schema") {
		mode = rf.Type
		gc().ResponseMimeType = "application/json"
		if rf.Type == "json_schema" && present(rf.Schema) {
			gc().ResponseJSONSchema = rf.Schema
		}
	}
	if req.Thinking != core.ThinkingUnset {
		tc, err := thinking(req.Thinking, t.ThinkingBudgets)
		if err != nil {
			return nil, "", err
		}
		gc().ThinkingConfig = tc
	}

	body, err := json.Marshal(w)
	if err != nil {
		return nil, "", badRequest("the request could not be written as JSON")
	}
	return body, mode, nil
}

// systemParts appends the text of parts to the system instruction. It takes only text; empty text is left out.
func systemParts(system *[]part, parts []core.ContentPart) error {
	for _, p := range parts {
		if p.Type != core.PartText {
			return badRequest("the system prompt of a Gemini vendor takes only text, not %s", aPart(p.Type))
		}
		if p.Text != "" {
			*system = append(*system, part{Text: &p.Text})
		}
	}
	return nil
}

// messageParts is a user or assistant message's parts: its content, then a function call per tool call. A
// thinking part sends no text: its signature goes on the next part written for the message, or alone on an
// empty text part when nothing comes after it.
func messageParts(m core.Message) ([]part, error) {
	var out []part
	sig := ""
	put := func(p part) {
		if sig != "" {
			p.ThoughtSignature, sig = sig, ""
		}
		out = append(out, p)
	}
	flush := func() {
		if sig != "" {
			empty := ""
			put(part{Text: &empty})
		}
	}
	for _, p := range m.Content {
		switch p.Type {
		case core.PartText:
			if p.Text != "" {
				put(part{Text: &p.Text})
			}
		case core.PartThinking:
			if p.Signature != "" {
				flush() // two signatures in a row: the first one keeps its own part
				sig = p.Signature
			}
		case core.PartImage:
			mp, err := mediaPart(p.ImageURL, "image/jpeg", p.Type)
			if err != nil {
				return nil, err
			}
			put(mp)
		case core.PartDocument:
			mp, err := mediaPart(p.DocumentURL, "application/pdf", p.Type)
			if err != nil {
				return nil, err
			}
			put(mp)
		default:
			return nil, badRequest("%s cannot be sent to a Gemini vendor", aPart(p.Type))
		}
	}
	for _, c := range m.ToolCalls {
		args := c.Arguments
		if !present(args) {
			args = json.RawMessage("{}")
		} else if args = jsonObject(string(args)); args == nil {
			return nil, badRequest("tool call %s has arguments that are not a JSON object", cut(c.ID, 40))
		}
		put(part{FunctionCall: &functionCall{Name: c.Name, Args: args}})
	}
	flush()
	return out, nil
}

// mimeByExt is the media type of a URL by its path's extension.
var mimeByExt = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".webp": "image/webp", ".gif": "image/gif",
	".heic": "image/heic", ".pdf": "application/pdf",
}

// mediaPart is an image or a document: a base64 data URI goes inline, an http or https URL as fileData, which
// Gemini fetches itself (bobr never does). Any other URL is refused: Vertex reads gs:// objects with the
// operator's credentials, so a caller must never name one. fallback is the media type of a URL whose extension
// says none.
func mediaPart(uri, fallback string, kind core.PartType) (part, error) {
	if uri == "" {
		return part{}, badRequest("a %s part with no URL cannot be sent to a Gemini vendor", kind)
	}
	if hasPrefixFold(uri, "data:") {
		meta, data, ok := strings.Cut(uri[len("data:"):], ",")
		b64 := hasSuffixFold(meta, ";base64")
		if b64 {
			meta = meta[:len(meta)-len(";base64")]
		}
		media, _, _ := strings.Cut(meta, ";")
		if !ok || !b64 || media == "" {
			return part{}, badRequest("a %s data URI must be base64 with a media type", kind)
		}
		return part{InlineData: &blob{MimeType: media, Data: data}}, nil
	}
	u, err := url.Parse(uri)
	if err != nil || u.Host == "" || (!strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https")) {
		return part{}, badRequest("a %s URL must be http or https, or a base64 data URI", kind)
	}
	media := fallback
	if m, ok := mimeByExt[strings.ToLower(path.Ext(u.Path))]; ok {
		media = m
	}
	return part{FileData: &fileData{MimeType: media, FileURI: uri}}, nil
}

// hasPrefixFold and hasSuffixFold are strings.HasPrefix and HasSuffix in any case, as a URI scheme and a data
// URI's ";base64" are.
func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}

func hasSuffixFold(s, suffix string) bool {
	return len(s) >= len(suffix) && strings.EqualFold(s[len(s)-len(suffix):], suffix)
}

// toolResult is a tool message as a functionResponse part: the text when it is a JSON object, else
// {"result": <text>}; with IsError, {"error": <the object or the text>}.
func toolResult(m core.Message, name string) (part, error) {
	var text strings.Builder
	for _, p := range m.Content {
		if p.Type != core.PartText {
			return part{}, badRequest("%s cannot be sent to a Gemini vendor", aPart(p.Type))
		}
		text.WriteString(p.Text)
	}
	r := jsonObject(text.String())
	if r == nil || m.IsError {
		value := r
		if value == nil {
			value, _ = json.Marshal(text.String()) // a string always marshals
		}
		key := "result"
		if m.IsError {
			key = "error"
		}
		r, _ = json.Marshal(map[string]json.RawMessage{key: value}) // value is valid JSON
	}
	return part{FunctionResponse: &functionResponse{Name: name, Response: r}}, nil
}

// jsonObject is s as JSON when it is a JSON object, else nil.
func jsonObject(s string) json.RawMessage {
	t := bytes.TrimSpace([]byte(s))
	if len(t) == 0 || t[0] != '{' || !json.Valid(t) {
		return nil
	}
	return t
}

// encodeTools writes req.Tools as one functionDeclarations list, and req.ToolChoice as toolConfig. Gemini has no
// field for DisableParallel or Strict: they are not sent.
func encodeTools(req *core.Request, w *request) error {
	if len(req.Tools) > 0 {
		decls := make([]functionDeclaration, 0, len(req.Tools))
		for _, t := range req.Tools {
			d := functionDeclaration{Name: t.Name, Description: t.Description}
			if present(t.Schema) {
				d.ParametersJSONSchema = t.Schema
			}
			decls = append(decls, d)
		}
		w.Tools = []tool{{FunctionDeclarations: decls}}
	}
	tc := req.ToolChoice
	if tc == nil {
		return nil
	}
	var fc functionCallingConfig
	switch tc.Mode {
	case "auto", "":
		fc.Mode = "AUTO"
	case "none":
		fc.Mode = "NONE"
	case "required":
		fc.Mode = "ANY"
	case "tool":
		fc.Mode, fc.AllowedFunctionNames = "ANY", []string{tc.Name}
	default:
		return badRequest("tool_choice mode must be auto, none, required or tool")
	}
	w.ToolConfig = &toolConfig{FunctionCallingConfig: fc}
	return nil
}

// thinking is the thinkingConfig of a level. A model with budgets gets the level's budget (none with no entry
// is 0); a model with none gets thinkingLevel, and none turns thinking off with a budget of 0.
func thinking(level core.ThinkingLevel, budgets map[core.ThinkingLevel]int) (*thinkingConfig, error) {
	if len(budgets) > 0 {
		b, ok := budgets[level]
		if !ok && level != core.ThinkingNone {
			return nil, badRequest("the model declares no thinking budget for level %s", cut(string(level), 40))
		}
		return &thinkingConfig{ThinkingBudget: &b}, nil
	}
	switch level {
	case core.ThinkingNone:
		zero := 0
		return &thinkingConfig{ThinkingBudget: &zero}, nil
	case core.ThinkingMax:
		return &thinkingConfig{ThinkingLevel: "high"}, nil
	case core.ThinkingMinimal, core.ThinkingLow, core.ThinkingMedium, core.ThinkingHigh:
		return &thinkingConfig{ThinkingLevel: string(level)}, nil
	}
	return nil, badRequest("the thinking level %q is not known", cut(string(level), 40))
}

// answer is a generateContent answer.
type answer struct {
	Candidates []struct {
		Content struct {
			Parts []part `json:"parts"`
		} `json:"content"`
		FinishReason string `json:"finishReason"`
	} `json:"candidates"`
	PromptFeedback struct {
		BlockReason string `json:"blockReason"`
	} `json:"promptFeedback"`
	UsageMetadata json.RawMessage `json:"usageMetadata"`
	ModelVersion  string          `json:"modelVersion"`
	ResponseID    string          `json:"responseId"`
}

// refusedReasons are the finish reasons of an answer a filter stopped.
var refusedReasons = map[string]bool{
	"SAFETY": true, "RECITATION": true, "BLOCKLIST": true, "PROHIBITED_CONTENT": true, "SPII": true, "IMAGE_SAFETY": true,
}

// decodeResponse reads a generateContent answer, with Format "gemini". Its error is a *core.VendorError. A
// refused, bad_output or empty_output answer comes back with the response, which carries the usage; a body
// that is not a JSON object comes back as bad_output alone.
func decodeResponse(body []byte, t core.Target) (*core.Response, error) {
	bad := func(kind core.ErrorKind, msg string) error {
		return &core.VendorError{Kind: kind, HTTPStatus: 200, Message: msg}
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || trimmed[0] != '{' || !json.Valid(trimmed) {
		return nil, bad(core.ErrBadOutput, "the vendor's answer is not a JSON generateContent answer")
	}
	var a answer
	_ = json.Unmarshal(trimmed, &a) // lenient: a field of the wrong type is left empty, the rest is read
	out := &core.Response{ID: a.ResponseID, VendorModel: a.ModelVersion, Format: "gemini", Usage: decodeUsage(a.UsageMetadata)}
	if out.ID == "" {
		out.ID = "gen-" + core.NewID()
	}
	if out.VendorModel == "" {
		out.VendorModel = t.VendorModel
	}
	if len(a.Candidates) == 0 {
		if r := a.PromptFeedback.BlockReason; r != "" {
			out.FinishReason = "content_filter"
			return out, bad(core.ErrRefused, "the vendor blocked the prompt: "+cut(r, 64))
		}
		out.FinishReason = "stop"
		return out, bad(core.ErrEmptyOutput, "the vendor's answer has no candidates")
	}
	c := a.Candidates[0]
	var tail []core.ContentPart // the signatures of function calls, which go after the content
	said := false               // the answer has text or an image
	for _, p := range c.Content.Parts {
		switch {
		case p.FunctionCall != nil:
			args := p.FunctionCall.Args
			if !present(args) {
				args = json.RawMessage("{}")
			}
			id := p.FunctionCall.ID
			if id == "" {
				id = fmt.Sprintf("call_%d", len(out.ToolCalls))
			}
			out.ToolCalls = append(out.ToolCalls, core.ToolCall{ID: id, Name: p.FunctionCall.Name, Arguments: args})
			if p.ThoughtSignature != "" {
				tail = append(tail, core.ContentPart{Type: core.PartThinking, Signature: p.ThoughtSignature})
			}
		case p.Thought:
			text := ""
			if p.Text != nil {
				text = *p.Text
			}
			out.Content = append(out.Content, core.ContentPart{Type: core.PartThinking, Text: text, Signature: p.ThoughtSignature})
		default:
			if p.ThoughtSignature != "" {
				out.Content = append(out.Content, core.ContentPart{Type: core.PartThinking, Signature: p.ThoughtSignature})
			}
			switch {
			case p.InlineData != nil:
				out.Content = append(out.Content, core.ContentPart{Type: core.PartImage,
					ImageURL: "data:" + p.InlineData.MimeType + ";base64," + p.InlineData.Data})
				said = true
			case p.Text != nil && *p.Text != "":
				out.Content = append(out.Content, core.ContentPart{Type: core.PartText, Text: *p.Text})
				said = true
			}
		}
	}
	out.Content = append(out.Content, tail...)

	reason := c.FinishReason
	switch {
	case reason == "" || reason == "STOP":
		out.FinishReason = "stop"
		if len(out.ToolCalls) > 0 {
			out.FinishReason = "tool_calls"
		}
	case reason == "MAX_TOKENS":
		out.FinishReason = "length"
	case refusedReasons[reason]:
		out.FinishReason = "content_filter"
		return out, bad(core.ErrRefused, "the vendor stopped the answer: "+reason)
	case reason == "MALFORMED_FUNCTION_CALL", reason == "UNEXPECTED_TOOL_CALL":
		out.FinishReason = "stop"
		return out, bad(core.ErrBadOutput, "the vendor's answer ended with "+reason+": its tool call cannot be used")
	default:
		out.FinishReason = "stop"
	}
	if !said && len(out.ToolCalls) == 0 {
		return out, bad(core.ErrEmptyOutput, "the vendor's answer has no text")
	}
	return out, nil
}

// usageMetadata is Gemini's usage object.
type usageMetadata struct {
	PromptTokenCount        int64      `json:"promptTokenCount"`
	CachedContentTokenCount int64      `json:"cachedContentTokenCount"`
	CandidatesTokenCount    int64      `json:"candidatesTokenCount"`
	ToolUsePromptTokenCount int64      `json:"toolUsePromptTokenCount"`
	ThoughtsTokenCount      int64      `json:"thoughtsTokenCount"`
	PromptTokensDetails     []modality `json:"promptTokensDetails"`
	CacheTokensDetails      []modality `json:"cacheTokensDetails"`
	CandidatesTokensDetails []modality `json:"candidatesTokensDetails"`
}

// modality is one entry of a token count's details: TEXT, IMAGE, AUDIO, VIDEO or DOCUMENT.
type modality struct {
	Modality   string `json:"modality"`
	TokenCount int64  `json:"tokenCount"`
}

// tokens is the tokens of one modality in a details list, never below 0.
func tokens(list []modality, m string) int64 {
	var n int64
	for _, e := range list {
		if e.Modality == m {
			n += max(0, e.TokenCount)
		}
	}
	return n
}

// maxUsageRaw is the largest vendor usage object kept in Usage.Raw.
const maxUsageRaw = 4 << 10

// decodeUsage reads usageMetadata. promptTokenCount counts the cached tokens, so they come off the input;
// candidatesTokenCount leaves the thoughts out. The audio and image parts of the input and the output are their
// modality's tokens, less the cached ones on the input side; every other modality counts as text. A missing
// object, or one that is not a JSON object, is the zero Usage; a field of the wrong type counts 0.
func decodeUsage(raw json.RawMessage) core.Usage {
	var u usageMetadata
	if raw = jsonObject(string(raw)); raw == nil {
		return core.Usage{}
	}
	_ = json.Unmarshal(raw, &u) // lenient, as the answer is
	cached := max(0, u.CachedContentTokenCount)
	out := core.Usage{
		InputTokens:     max(0, max(0, u.PromptTokenCount)+max(0, u.ToolUsePromptTokenCount)-cached),
		CacheReadTokens: cached,
		ReasoningTokens: max(0, u.ThoughtsTokenCount),
		OutputTokens:    max(0, u.CandidatesTokenCount),
	}
	out.AudioInputTokens = min(out.InputTokens, max(0, tokens(u.PromptTokensDetails, "AUDIO")-tokens(u.CacheTokensDetails, "AUDIO")))
	out.ImageInputTokens = min(out.InputTokens-out.AudioInputTokens,
		max(0, tokens(u.PromptTokensDetails, "IMAGE")-tokens(u.CacheTokensDetails, "IMAGE")))
	out.AudioOutputTokens = min(out.OutputTokens, tokens(u.CandidatesTokensDetails, "AUDIO"))
	out.ImageOutputTokens = min(out.OutputTokens-out.AudioOutputTokens, tokens(u.CandidatesTokensDetails, "IMAGE"))
	// Postgres cannot store \u0000 in jsonb, and a row must never fail on what a vendor sent.
	if len(raw) <= maxUsageRaw && !bytes.Contains(raw, []byte(`\u0000`)) {
		out.Raw = raw
	}
	return out
}

// present reports whether a value is there and not null.
func present(v json.RawMessage) bool {
	return len(v) > 0 && !bytes.Equal(bytes.TrimSpace(v), []byte("null"))
}
