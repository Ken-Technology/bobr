// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/otel/semconv"
	tracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/trace/v1"
)

// maxContentBytes is the most bytes one text attribute carries (spec 3.3); a longer value is cut.
const maxContentBytes = 256 << 10

// captureWait is the longest full content waits for a call's capture: both reads, and the wait for a capture the
// writer is still storing. A var so a test can shorten it.
var captureWait = 5 * time.Second

// attrContentTruncated is true on an attempt span whose text the capture writer or maxContentBytes cut.
const attrContentTruncated = "bobr.content.truncated"

// applyContent puts the text attributes of the exporter's content mode on the attempt spans (spans[i+1]
// is end.Rows[i]'s), on the rows contentAllowed allows only. refBase is BOBR_PUBLIC_URL ("" for a path alone).
//   - ref, "" and any other mode: gen_ai.input.messages_ref and gen_ai.output.messages_ref, the capture route;
//   - none: nothing;
//   - full: the capture's text in the GenAI message shape (fullContent), and no reference.
func applyContent(ctx context.Context, mode string, end core.CallEnd, spans []*tracepb.Span, refBase string, captures CaptureReader) {
	if mode == core.ContentNone {
		return
	}
	ref := strings.TrimRight(refBase, "/") + "/admin/v1/calls/" + end.CallID + "/capture"
	for i, r := range end.Rows {
		if i+1 >= len(spans) || !contentAllowed(end, r) {
			continue
		}
		a := attrs(spans[i+1].Attributes)
		if mode == core.ContentFull {
			fullContent(ctx, &a, end, captures)
		} else {
			a.str(semconv.GenAIInputMessagesRef, ref)
			a.str(semconv.GenAIOutputMessagesRef, ref)
		}
		spans[i+1].Attributes = a
	}
}

// contentAllowed reports whether a row's span may carry text or a reference: the row is not an eval call (eval
// text never reaches a span), the row and the call are not sensitive, the call's capture is on (Resolved nil
// counts as on), and the row has a capture.
func contentAllowed(end core.CallEnd, r core.CallRow) bool {
	return r.Source != core.SourceEval && !r.Sensitive && r.HasCapture && (end.Resolved == nil || end.Resolved.CaptureOn())
}

// fullContent adds the call's captured text to a: gen_ai.system_instructions (when there is any),
// gen_ai.input.messages and gen_ai.output.messages, each the compact JSON of its array cut to maxContentBytes,
// and bobr.content.truncated when the writer cut the capture, a half does not decode, or a value was cut.
// No capture adds nothing.
func fullContent(ctx context.Context, a *attrs, end core.CallEnd, captures CaptureReader) {
	reqJSON, respJSON, truncated, ok := readCapture(ctx, captures, end.Project, end.CallID)
	if !ok {
		return
	}
	put := func(key string, v any) {
		// Invalid UTF-8 (a tool call's raw arguments keep it) is replaced before the cut, so the value sent is
		// the value measured.
		s := validUTF8(compactJSON(v))
		if len(s) > maxContentBytes {
			s, truncated = cutUTF8(s, maxContentBytes), true
		}
		a.str(key, s)
	}
	var req core.Request
	if json.Unmarshal(reqJSON, &req) == nil {
		system, input := requestMessages(req)
		if len(system) > 0 {
			put(semconv.GenAISystemInstructions, system)
		}
		if len(input) > 0 {
			put(semconv.GenAIInputMessages, input)
		}
	} else {
		truncated = true
	}
	var resp core.Response
	if json.Unmarshal(respJSON, &resp) == nil {
		if out := outputMessage(resp); len(out.Parts) > 0 || out.FinishReason != "" {
			put(semconv.GenAIOutputMessages, []message{out})
		}
	} else {
		truncated = true
	}
	a.flag(attrContentTruncated, truncated)
}

// readCapture reads the call's capture. When it is not stored yet, it waits for the writer and reads once more.
// The reads and the wait take at most captureWait together, so a store that hangs never holds the export worker.
// ok is false with no reader, still no capture, or any other error: a missing capture is normal, so nothing is
// logged.
func readCapture(ctx context.Context, captures CaptureReader, project, callID string) (request, response []byte, truncated, ok bool) {
	if captures == nil {
		return nil, nil, false, false
	}
	ctx, cancel := context.WithTimeout(ctx, captureWait)
	defer cancel()
	request, response, truncated, err := captures.Read(ctx, project, callID)
	if errors.Is(err, core.ErrNotFound) {
		_ = captures.Flush(ctx)
		request, response, truncated, err = captures.Read(ctx, project, callID)
	}
	return request, response, truncated, err == nil
}

// message and part are the GenAI conventions' message shape; a part sets only its own type's fields.
type message struct {
	Role         string `json:"role"`
	Parts        []part `json:"parts"`
	FinishReason string `json:"finish_reason,omitempty"`
}

type part struct {
	Type      string          `json:"type"`
	Content   string          `json:"content,omitempty"`   // text, reasoning
	ID        string          `json:"id,omitempty"`        // tool_call, tool_call_response
	Name      string          `json:"name,omitempty"`      // tool_call
	Arguments json.RawMessage `json:"arguments,omitempty"` // tool_call
	Response  string          `json:"response,omitempty"`  // tool_call_response
	Modality  string          `json:"modality,omitempty"`  // uri, blob
	MIMEType  string          `json:"mime_type,omitempty"` // blob
	URI       string          `json:"uri,omitempty"`       // uri
}

// requestMessages splits a captured request into the system instructions (Request.System, then the content of
// any system message) and every other message, in order.
func requestMessages(req core.Request) (system []part, input []message) {
	system = parts(req.System)
	for _, m := range req.Messages {
		switch m.Role {
		case core.RoleSystem:
			system = append(system, parts(m.Content)...)
		case core.RoleTool:
			input = append(input, message{Role: string(m.Role), Parts: toolResult(m)})
		default:
			input = append(input, message{Role: string(m.Role), Parts: append(parts(m.Content), toolCalls(m.ToolCalls)...)})
		}
	}
	return system, input
}

// outputMessage is the answer as one assistant message with its finish reason.
func outputMessage(resp core.Response) message {
	return message{Role: string(core.RoleAssistant), Parts: append(parts(resp.Content), toolCalls(resp.ToolCalls)...),
		FinishReason: resp.FinishReason}
}

// toolResult is a tool message's parts: a tool_call_response with its text, then any part that is not text.
func toolResult(m core.Message) []part {
	var text []string
	var rest []core.ContentPart
	for _, p := range m.Content {
		if p.Type == core.PartText {
			text = append(text, p.Text)
		} else {
			rest = append(rest, p)
		}
	}
	return append([]part{{Type: "tool_call_response", ID: m.ToolCallID, Response: strings.Join(text, "\n")}}, parts(rest)...)
}

func parts(in []core.ContentPart) []part {
	out := []part{}
	for _, p := range in {
		switch p.Type {
		case core.PartText:
			out = append(out, part{Type: "text", Content: p.Text})
		case core.PartThinking:
			out = append(out, part{Type: "reasoning", Content: p.Text})
		case core.PartToolResult:
			out = append(out, part{Type: "tool_call_response", ID: p.ToolCallID, Response: p.Text})
		case core.PartImage:
			out = append(out, media("image", p.ImageURL))
		case core.PartDocument:
			out = append(out, media("document", p.DocumentURL))
		default:
			out = append(out, part{Type: string(p.Type)})
		}
	}
	return out
}

func toolCalls(calls []core.ToolCall) []part {
	var out []part
	for _, c := range calls {
		out = append(out, part{Type: "tool_call", ID: c.ID, Name: c.Name, Arguments: c.Arguments})
	}
	return out
}

// maxMIMEType is the longest media type a blob part keeps: RFC 6838's 127-character type and subtype.
const maxMIMEType = 127 + 1 + 127

// media is an image or document part: a uri part with its URL, or for a data: URI a blob part with its media type
// and no data, so no media bytes reach a span. A data: URI with no comma, or a media type that is long or has no
// slash, gives no media type: what stands there may be the data.
func media(modality, url string) part {
	if len(url) >= 5 && strings.EqualFold(url[:5], "data:") {
		meta, _, found := strings.Cut(url[5:], ",")
		mime, _, _ := strings.Cut(meta, ";")
		if !found || len(mime) > maxMIMEType || !strings.Contains(mime, "/") {
			mime = ""
		}
		return part{Type: "blob", Modality: modality, MIMEType: mime}
	}
	return part{Type: "uri", Modality: modality, URI: url}
}

// compactJSON is v as compact JSON, with <, > and & left as they are.
func compactJSON(v any) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v) // the message shapes always encode: their raw arguments came from decoded JSON
	return strings.TrimSuffix(b.String(), "\n")
}

// cutUTF8 is s cut to at most n bytes, ending on a whole UTF-8 character.
func cutUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
