// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/ledger"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// The messages on a span. Each family's Text table says where its instrumentation writes them; they become
// the row's capture under the gateway's rules: never for a sensitive operation, and only when capture is on.
// Text never reaches a row or a log line.

const (
	maxTextSide = 1 << 20 // bytes of text kept per side
	maxIndexed  = 1000    // messages read of one TextIndexed source
	// maxCaptureSide is the most bytes of JSON the capture writer keeps of a side (capture.Options.MaxTextBytes
	// by default). It cuts a longer side mid-JSON, and the call detail then shows it as plain text.
	maxCaptureSide = 2 << 20
)

// captureText stores the span's messages as the row's capture and reports whether a sensitive
// operation's text was dropped. off is set when capture is off for the span's trace (traceCapture): its row keeps
// no text, whatever its own settings say.
func (in *Ingester) captureText(ctx context.Context, snap *core.Snapshot, m *mapped, row *core.CallRow, off bool) (dropped bool) {
	sensitive := row.Sensitive || sensitiveOperation(snap, row.Project, row.Operation)
	if !sensitive && (in.capturer == nil || off || !captureOn(snap, row)) {
		return false // nothing would be stored or counted: the text is not read
	}
	system, input, output, finish := texts(m.span)
	if len(system) == 0 && len(input) == 0 && len(output) == 0 {
		return false
	}
	if sensitive {
		return true
	}
	var req, resp []byte
	if len(system) > 0 || len(input) > 0 {
		req = fitJSON(textBytes(system)+textBytes(messageParts(input)), func(left int) any {
			system, input = cutParts(system, &left), cutMessages(input, &left)
			if input == nil {
				input = []core.Message{} // the call detail reads a request only with a list of messages
			}
			return core.Request{System: system, Messages: input}
		})
	}
	if len(output) > 0 {
		resp = fitJSON(textBytes(output), func(left int) any {
			output = cutParts(output, &left)
			return core.Response{Content: output, FinishReason: finish}
		})
	}
	row.HasCapture = in.capturer.Capture(ctx, *row, req, resp)
	return false
}

// fitJSON is build(n) as JSON, where n is the bytes of text a side holds and build cuts the side's text to left
// bytes. While the JSON is longer than maxCaptureSide (text JSON escapes, such as newlines and quotes, takes more
// bytes), the text is cut further by what is over: each byte of text takes at least one byte of JSON.
func fitJSON(n int, build func(left int) any) []byte {
	b := marshal(build(n))
	for len(b) > maxCaptureSide && n > 0 {
		n = max(n-(len(b)-maxCaptureSide), 0)
		b = marshal(build(n))
	}
	return b
}

// captureOn reports whether capture is on for the row as the gateway merges settings: the project's
// defaults, then the group, then the operation, then the overrides that match the row's operation, group,
// tenant and entity. An unknown operation has no settings of its own, so its defaults and the settings of the
// group its row lands in (unsorted, or bobr.group) decide. Variants and the per-call override are chosen per
// call and are not applied.
func captureOn(snap *core.Snapshot, row *core.CallRow) bool {
	s := snap.Settings.Defaults
	op, known := snap.Operations[row.Operation]
	group := row.Group
	if known {
		group = op.Group
	}
	if g, ok := snap.Groups[group]; ok {
		s = core.MergeSettings(s, g.Settings)
	}
	if known {
		s = core.MergeSettings(s, op.Settings)
	}
	for _, o := range registry.MatchingOverrides(snap, row.Operation, group, row.Tenant, row.Entity) {
		s = core.MergeSettings(s, o.Settings)
	}
	return s.Capture == nil || *s.Capture
}

// marshal is v as JSON without HTML escaping, so a '<' in a text stays one byte.
func marshal(v any) []byte {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if enc.Encode(v) != nil {
		return nil
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n"))
}

// message is one message read from a span: its role as the span wrote it, its text parts and its finish reason.
type message struct {
	role   string
	parts  []core.ContentPart
	finish string
}

// texts reads every TextSource of every registered family by rank and returns the system parts, the
// input messages and the output parts the span holds. A source that is absent or does not parse adds
// nothing; the first family with input messages gives the input, and the first with output gives the output.
// Within a family the first source of a side that holds text gives that side. The request (system, then the
// input) and the response are each cut to maxTextSide bytes of text.
func texts(s *Span) (system []core.ContentPart, input []core.Message, output []core.ContentPart, finish string) {
	haveSystem := false
	for _, f := range families() {
		var fSystem, fInputSystem []core.ContentPart
		var fInput []core.Message
		var fOutput []core.ContentPart
		fFinish := ""
		for _, src := range f.Text {
			msgs := readSource(s.Attrs, src)
			switch src.Side {
			case "system":
				if len(fSystem) == 0 {
					for _, msg := range msgs {
						fSystem = append(fSystem, msg.parts...)
					}
				}
			case "input":
				if len(fInput) > 0 || len(fInputSystem) > 0 {
					continue
				}
				for _, msg := range msgs {
					if len(msg.parts) == 0 {
						continue
					}
					if r := role(msg.role); r == core.RoleSystem {
						fInputSystem = append(fInputSystem, msg.parts...)
					} else {
						fInput = append(fInput, core.Message{Role: r, Content: msg.parts})
					}
				}
			case "output":
				if len(fOutput) > 0 {
					continue
				}
				for _, msg := range msgs {
					fOutput = append(fOutput, msg.parts...)
					if fFinish == "" {
						fFinish = ledger.FinishReason(msg.finish)
					}
				}
			}
		}
		if fs := append(fSystem, fInputSystem...); !haveSystem && len(fs) > 0 {
			system, haveSystem = fs, true
		}
		if input == nil && len(fInput) > 0 {
			input = fInput
		}
		if output == nil && len(fOutput) > 0 {
			output, finish = fOutput, fFinish
		}
	}
	left := maxTextSide
	system, input = cutParts(system, &left), cutMessages(input, &left)
	left = maxTextSide
	output = cutParts(output, &left)
	return system, input, output, finish
}

// cutMessages cuts each message's parts with cutParts and drops the messages from the first one left with no
// text; nil when none is left.
func cutMessages(msgs []core.Message, left *int) []core.Message {
	for i := range msgs {
		msgs[i].Content = cutParts(msgs[i].Content, left)
		if len(msgs[i].Content) == 0 {
			msgs = msgs[:i]
			break
		}
	}
	if len(msgs) == 0 {
		return nil
	}
	return msgs
}

// messageParts is every part of msgs, in order.
func messageParts(msgs []core.Message) []core.ContentPart {
	var out []core.ContentPart
	for _, m := range msgs {
		out = append(out, m.Content...)
	}
	return out
}

// textBytes is the bytes of text parts hold.
func textBytes(parts []core.ContentPart) int {
	n := 0
	for _, p := range parts {
		n += len(p.Text)
	}
	return n
}

// cutParts keeps parts in order while *left bytes of text remain, cuts the part that passes the limit at a
// UTF-8 character boundary, drops the rest, and takes what it kept from *left.
func cutParts(parts []core.ContentPart, left *int) []core.ContentPart {
	for i := range parts {
		if len(parts[i].Text) <= *left {
			*left -= len(parts[i].Text)
			continue
		}
		cut := *left
		for cut > 0 && !utf8.RuneStart(parts[i].Text[cut]) {
			cut--
		}
		*left = 0
		if cut == 0 {
			return parts[:i]
		}
		parts[i].Text = parts[i].Text[:cut]
		return parts[:i+1]
	}
	return parts
}

// readSource reads one TextSource's messages from a span's attributes; nil when absent or not readable.
func readSource(attrs Attrs, src TextSource) []message {
	switch src.Shape {
	case TextJSON:
		v := attrs[src.Attr]
		if v == "" {
			return nil
		}
		var x any
		if json.Unmarshal([]byte(v), &x) != nil {
			return nil
		}
		return jsonMessages(x)
	case TextPlain:
		if v := attrs[src.Attr]; v != "" {
			return []message{{parts: []core.ContentPart{textPart(v)}}}
		}
	case TextIndexed:
		var out []message
		for i := range maxIndexed {
			prefix := src.Attr + "." + strconv.Itoa(i) + "."
			r, hasRole := attrs[prefix+src.RoleKey]
			content, hasContent := attrs[prefix+src.ContentKey]
			if !hasRole && !hasContent {
				break
			}
			out = append(out, message{role: r, parts: indexedContent(content)})
		}
		return out
	}
	return nil
}

// indexedContent is the text of one TextIndexed message: content that is a JSON string or a list of parts
// is read as such, anything else is the text.
func indexedContent(content string) []core.ContentPart {
	if content == "" {
		return nil
	}
	var x any
	if json.Unmarshal([]byte(content), &x) == nil {
		switch v := x.(type) {
		case string:
			return textParts(v)
		case []any:
			return contentParts(v)
		}
	}
	return []core.ContentPart{textPart(content)}
}

// jsonMessages reads parsed JSON as messages: a string is one text; an array is a list of messages (a part
// without a role joins a message without a role); an object with "messages" is that list, with a "system"
// string before it; an object with "role", "content" or "parts" is one message; an object with a "prompt"
// string is one user message.
func jsonMessages(x any) []message {
	switch v := x.(type) {
	case string:
		return []message{{parts: textParts(v)}}
	case []any:
		var out []message
		var loose []core.ContentPart // parts of the list that are not messages
		for _, e := range v {
			switch e := e.(type) {
			case string:
				loose = append(loose, textParts(e)...)
			case map[string]any:
				if _, hasRole := e["role"]; !hasRole && hasKey(e, "type") {
					loose = append(loose, contentParts([]any{e})...)
					continue
				}
				out = append(out, jsonMessage(e))
			}
		}
		if len(loose) > 0 {
			out = append(out, message{parts: loose})
		}
		return out
	case map[string]any:
		if list, ok := v["messages"].([]any); ok {
			var out []message
			if sys, ok := v["system"].(string); ok && sys != "" {
				out = append(out, message{role: string(core.RoleSystem), parts: textParts(sys)})
			}
			return append(out, jsonMessages(list)...)
		}
		if hasKey(v, "role") || hasKey(v, "content") || hasKey(v, "parts") {
			return []message{jsonMessage(v)}
		}
		var out []message
		if sys, ok := v["system"].(string); ok && sys != "" {
			out = append(out, message{role: string(core.RoleSystem), parts: textParts(sys)})
		}
		if p, ok := v["prompt"].(string); ok && p != "" {
			out = append(out, message{role: string(core.RoleUser), parts: textParts(p)})
		}
		return out
	}
	return nil
}

// jsonMessage reads one message object: its role, its text (content when a string, else the text parts of
// content or parts) and its finish_reason.
func jsonMessage(o map[string]any) message {
	msg := message{}
	msg.role, _ = o["role"].(string)
	msg.finish, _ = o["finish_reason"].(string)
	switch c := o["content"].(type) {
	case string:
		msg.parts = textParts(c)
	case []any:
		msg.parts = contentParts(c)
	}
	if p, ok := o["parts"].([]any); ok {
		msg.parts = append(msg.parts, contentParts(p)...)
	}
	return msg
}

// contentParts keeps the text of each part whose type is text (or input_text, output_text) or has no type:
// its "text", else its "content", when a string. A string in the list is a text. Other parts (images, tool
// calls) are skipped.
func contentParts(list []any) []core.ContentPart {
	var out []core.ContentPart
	for _, e := range list {
		switch p := e.(type) {
		case string:
			out = append(out, textParts(p)...)
		case map[string]any:
			switch t, _ := p["type"].(string); t {
			case "", "text", "input_text", "output_text":
			default:
				continue
			}
			if s, ok := p["text"].(string); ok {
				out = append(out, textParts(s)...)
			} else if s, ok := p["content"].(string); ok {
				out = append(out, textParts(s)...)
			}
		}
	}
	return out
}

// role maps a message's role to bobr's: developer is system, model (as Gemini writes it) is assistant, an
// unknown role is user.
func role(r string) core.Role {
	switch strings.ToLower(strings.TrimSpace(r)) {
	case "system", "developer":
		return core.RoleSystem
	case "assistant", "model":
		return core.RoleAssistant
	case "tool":
		return core.RoleTool
	}
	return core.RoleUser
}

func textPart(s string) core.ContentPart { return core.ContentPart{Type: core.PartText, Text: s} }

// textParts is s as one text part, or none when s is "".
func textParts(s string) []core.ContentPart {
	if s == "" {
		return nil
	}
	return []core.ContentPart{textPart(s)}
}

func hasKey(o map[string]any, k string) bool {
	_, ok := o[k]
	return ok
}
