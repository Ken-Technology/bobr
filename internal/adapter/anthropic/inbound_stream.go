// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package anthropic

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// StreamWriter writes canonical chunks as Anthropic server-sent events: message_start, then each content
// block as content_block_start, its deltas and content_block_stop, then message_delta and message_stop.
//
// Tool calls are kept until End: an OpenAI-format vendor may send the fragments of parallel calls
// interleaved, and an Anthropic block must be whole, so each call is written as one tool_use block at the end.
//
// Thinking text is held until its signature, which ends a thinking block, and goes out with it. Thinking that
// gets no signature before the next text or block is left out, as EncodeResponse leaves it out.
type StreamWriter struct {
	w       http.ResponseWriter
	rc      *http.ResponseController
	id      string // the message id when the first chunk has none
	model   string
	started bool
	open    string // the open block: "text", "thinking", "signed" (thinking whose signature has gone out), or "" for none
	index   int    // the index of the open block
	next    int    // the index of the next block opened
	finish  string
	usage   core.Usage
	calls   map[int]*inCall // the tool calls so far, by their index in the response
	held    strings.Builder // thinking text that waits for its signature
}

// inCall is one streamed tool call, kept until End.
type inCall struct {
	id, name string
	args     strings.Builder
}

// NewStreamWriter writes nothing yet. id is the message id to use when the first chunk has none;
// model is the name bobr resolved. Every event is flushed with http.NewResponseController(w).Flush();
// http.ErrNotSupported from it is ignored.
func NewStreamWriter(w http.ResponseWriter, id, model string) *StreamWriter {
	return &StreamWriter{w: w, rc: http.NewResponseController(w), id: id, model: model}
}

// inStreamEvent is the data of one event. Its fields are in the order Anthropic writes them.
type inStreamEvent struct {
	Type         string       `json:"type"`
	Message      *inMessage   `json:"message,omitempty"`
	Index        *int         `json:"index,omitempty"`
	ContentBlock any          `json:"content_block,omitempty"`
	Delta        any          `json:"delta,omitempty"`
	Usage        *inUsage     `json:"usage,omitempty"`
	Error        *inErrorBody `json:"error,omitempty"`
}

type inDeltaBody struct {
	Type        string `json:"type"`
	Text        string `json:"text,omitempty"`
	Thinking    string `json:"thinking,omitempty"`
	Signature   string `json:"signature,omitempty"`
	PartialJSON string `json:"partial_json,omitempty"`
}

type inStopDelta struct {
	StopReason   string  `json:"stop_reason"`
	StopSequence *string `json:"stop_sequence"`
}

type inErrorBody struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

// inEmptyBlock is the content_block of a block that its deltas fill.
var inEmptyBlock = map[string]json.RawMessage{
	"text":     json.RawMessage(`{"type":"text","text":""}`),
	"thinking": json.RawMessage(`{"type":"thinking","thinking":""}`),
}

// Write sends the events for one chunk.
func (s *StreamWriter) Write(c *core.Chunk) error {
	if err := s.inStart(c.ID); err != nil {
		return err
	}
	for _, p := range c.Content {
		var err error
		switch {
		case p.Type == core.PartText && p.Text != "":
			s.held.Reset()
			err = s.inDelta("text", inDeltaBody{Type: "text_delta", Text: p.Text})
		case len(p.Raw) > 0: // a block bobr does not model arrives whole, with no deltas
			s.held.Reset()
			if err = s.inOpen("raw", p.Raw); err == nil {
				err = s.inClose()
			}
		case p.Type == core.PartThinking:
			s.held.WriteString(p.Text)
			if p.Signature == "" {
				break
			}
			if s.held.Len() > 0 {
				err = s.inDelta("thinking", inDeltaBody{Type: "thinking_delta", Thinking: s.held.String()})
				s.held.Reset()
			}
			if err == nil {
				// The signature ends a thinking block: more thinking after it opens a new one.
				err = s.inDelta("thinking", inDeltaBody{Type: "signature_delta", Signature: p.Signature})
				s.open = "signed"
			}
		}
		if err != nil {
			return err
		}
	}
	for _, d := range c.ToolCalls {
		if s.calls == nil {
			s.calls = map[int]*inCall{}
		}
		call := s.calls[d.Index]
		if call == nil {
			call = &inCall{}
			s.calls[d.Index] = call
		}
		if d.ID != "" {
			call.id = d.ID
		}
		if d.Name != "" {
			call.name = d.Name
		}
		call.args.WriteString(d.Arguments)
	}
	if c.FinishReason != "" {
		s.finish = c.FinishReason
	}
	if c.Usage != nil {
		s.usage = *c.Usage
	}
	return nil
}

// End finishes the stream: with err nil, it closes the open block, writes each tool call as a whole tool_use
// block in index order, and sends message_delta and message_stop; with err set, it drops the tool calls and
// sends one error event, whose message inErrorMessage writes. Call it exactly once.
func (s *StreamWriter) End(err error) error {
	if err != nil {
		return s.inSend(inStreamEvent{Type: "error", Error: &inErrorBody{Type: inErrorType(err), Message: inErrorMessage(err)}})
	}
	if err := s.inStart(""); err != nil {
		return err
	}
	if err := s.inClose(); err != nil {
		return err
	}
	if err := s.inToolCalls(); err != nil {
		return err
	}
	// Anthropic's message_delta usage is cumulative: it carries the totals.
	delta := inStopDelta{StopReason: inStopReason(s.finish, len(s.calls) > 0)}
	if err := s.inSend(inStreamEvent{Type: "message_delta", Delta: delta, Usage: inUsageOf(s.usage)}); err != nil {
		return err
	}
	return s.inSend(inStreamEvent{Type: "message_stop"})
}

// inErrorMessage is the message of a stream's error event. Like the answer of a call that is not streamed, it
// never holds an address or a key: auth and billing get fixed text, a vendor error keeps its message (its kind
// when it has none), core.Errorf's text for a request bobr refused is kept, and any other error points to the
// server log.
func inErrorMessage(err error) string {
	var ve *core.VendorError
	switch {
	case errors.As(err, &ve):
		switch {
		case ve.Kind == core.ErrAuth:
			return "the vendor did not accept the key bobr holds for it"
		case ve.Kind == core.ErrBilling:
			return "the vendor account is out of credit or over its quota"
		case ve.Message != "":
			return ve.Message
		}
		return string(ve.Kind)
	case errors.Is(err, core.ErrInvalid), errors.Is(err, core.ErrNotFound):
		return err.Error()
	}
	return "internal error; the server log has the details"
}

// inToolCalls writes each kept tool call, in index order, as content_block_start with an empty input, one
// input_json_delta with all its arguments, and content_block_stop.
func (s *StreamWriter) inToolCalls() error {
	for _, i := range slices.Sorted(maps.Keys(s.calls)) {
		call := s.calls[i]
		block, err := json.Marshal(inToolUseBlock{Type: "tool_use", ID: call.id, Name: call.name, Input: json.RawMessage("{}")})
		if err != nil {
			return err
		}
		args := call.args.String()
		if strings.TrimSpace(args) == "" {
			args = "{}"
		}
		if err := s.inOpen("tool_use", block); err != nil {
			return err
		}
		if err := s.inSend(inStreamEvent{Type: "content_block_delta", Index: &s.index,
			Delta: inDeltaBody{Type: "input_json_delta", PartialJSON: args}}); err != nil {
			return err
		}
		if err := s.inClose(); err != nil {
			return err
		}
	}
	return nil
}

// inStart sends message_start once, with id when it is not "", else the writer's id, as inMessageID writes it.
func (s *StreamWriter) inStart(id string) error {
	if s.started {
		return nil
	}
	s.started = true
	if id == "" {
		id = s.id
	}
	msg := &inMessage{ID: inMessageID(id), Type: "message", Role: "assistant", Model: s.model, Content: []any{},
		Usage: struct {
			InputTokens  int64 `json:"input_tokens"`
			OutputTokens int64 `json:"output_tokens"`
		}{}}
	return s.inSend(inStreamEvent{Type: "message_start", Message: msg})
}

// inDelta sends one delta into a block of kind, first opening one when the open block is another kind.
func (s *StreamWriter) inDelta(kind string, delta inDeltaBody) error {
	if s.open != kind {
		if err := s.inOpen(kind, inEmptyBlock[kind]); err != nil {
			return err
		}
	}
	return s.inSend(inStreamEvent{Type: "content_block_delta", Index: &s.index, Delta: delta})
}

// inOpen closes the open block and starts a block of kind with content_block block.
func (s *StreamWriter) inOpen(kind string, block json.RawMessage) error {
	if err := s.inClose(); err != nil {
		return err
	}
	s.open, s.index = kind, s.next
	s.next++
	return s.inSend(inStreamEvent{Type: "content_block_start", Index: &s.index, ContentBlock: block})
}

// inClose sends content_block_stop for the open block, if there is one.
func (s *StreamWriter) inClose() error {
	if s.open == "" {
		return nil
	}
	s.open = ""
	return s.inSend(inStreamEvent{Type: "content_block_stop", Index: &s.index})
}

// inSend writes one event and flushes it.
func (s *StreamWriter) inSend(ev inStreamEvent) error {
	data, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	if h := s.w.Header(); h.Get("Content-Type") == "" {
		h.Set("Content-Type", "text/event-stream")
	}
	if _, err := fmt.Fprintf(s.w, "event: %s\ndata: %s\n\n", ev.Type, data); err != nil {
		return err
	}
	if err := s.rc.Flush(); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return err
	}
	return nil
}
