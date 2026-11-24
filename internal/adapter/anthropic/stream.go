// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package anthropic

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sync"

	"github.com/Ken-Technology/bobr/internal/core"
)

// ChatStream posts the request with "stream": true and returns the events as chunks.
// A non-200 answer is classified like Chat and returned as the error, with a nil stream.
func (a *Adapter) ChatStream(ctx context.Context, t core.Target, req *core.Request) (core.Stream, error) {
	body, err := wireEncode(req, t, true)
	if err != nil {
		return nil, err
	}
	resp, err := a.wirePost(ctx, t, body, "text/event-stream")
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		raw, err := io.ReadAll(io.LimitReader(resp.Body, wireMaxAnswer))
		if err != nil {
			ve := wireTransportError(ctx, err, true)
			ve.HTTPStatus = resp.StatusCode
			return nil, ve
		}
		return nil, wireClassify(resp.StatusCode, resp.Header, raw)
	}
	return &wireStream{body: resp.Body, r: bufio.NewReader(resp.Body), tools: map[int]int{}, asText: map[int]bool{}}, nil
}

// wireStream implements core.Stream over Anthropic's server-sent events.
type wireStream struct {
	body io.ReadCloser
	r    *bufio.Reader

	id, model string
	usage     wireUsage       // the usage so far: message_start's, each field replaced by the message_delta events that carry it
	raw       json.RawMessage // the last usage object the vendor sent
	stop      string          // the stop_reason of the last message_delta that set one

	tools     map[int]int  // a tool_use block's index to its tool call's index in the response
	asText    map[int]bool // the tool_use blocks toolAsText accepts: their input is the answer's text
	calls     int          // tool calls started so far
	textTools int          // tool_use blocks read as text so far

	done bool  // message_stop came: every later Next is io.EOF
	err  error // the error that ended the stream: every later Next returns it

	closeOnce sync.Once
	closeErr  error
}

// Next returns the next chunk, io.EOF after the last one, or the *core.VendorError that ended the stream.
func (s *wireStream) Next(ctx context.Context) (*core.Chunk, error) {
	if s.done {
		return nil, io.EOF
	}
	if s.err != nil {
		return nil, s.err
	}
	if ctx.Err() != nil {
		return nil, s.wireFail(wireStreamStopped(ctx))
	}
	// A read blocks until the vendor sends more, so ctx ends it by closing the body.
	stop := context.AfterFunc(ctx, func() { _ = s.Close() })
	defer func() {
		if !stop() && s.err == nil && !s.done {
			s.err = wireStreamStopped(ctx) // the body is closed: the stream cannot go on
		}
	}()
	for {
		data, err := s.wireEvent()
		var ve *core.VendorError
		switch {
		case err == nil:
		case ctx.Err() != nil:
			return nil, s.wireFail(wireStreamStopped(ctx))
		case errors.As(err, &ve):
			return nil, s.wireFail(ve)
		case errors.Is(err, io.EOF):
			return nil, s.wireFail(&core.VendorError{Kind: core.ErrServer, HTTPStatus: http.StatusOK, Message: "the answer ended early"})
		default:
			ve = wireTransportError(ctx, err, true)
			ve.HTTPStatus = http.StatusOK
			return nil, s.wireFail(ve)
		}
		c, err := s.wireHandle(data)
		if err != nil {
			return nil, s.wireFail(err)
		}
		if c != nil {
			return c, nil
		}
	}
}

// Close closes the body. It is safe to call twice.
func (s *wireStream) Close() error {
	s.closeOnce.Do(func() { s.closeErr = s.body.Close() })
	return s.closeErr
}

// wireFail keeps err as the error that ended the stream, closes the body and returns err.
func (s *wireStream) wireFail(err error) error {
	s.err = err
	_ = s.Close()
	return err
}

// wireStreamStopped is the error of a stream whose context ended after the vendor began to answer.
func wireStreamStopped(ctx context.Context) *core.VendorError {
	ve := wireTransportError(ctx, ctx.Err(), true)
	ve.HTTPStatus = http.StatusOK
	return ve
}

// wireEvent reads the next event that has data and returns its data: the data lines of the event, joined by
// newlines. Anthropic names the event in its data's type too, so the event: line is not needed.
func (s *wireStream) wireEvent() ([]byte, error) {
	var data []byte
	has := false
	for {
		line, err := s.wireLine()
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		eof := err != nil // the line read is the body's last, perhaps without its line end
		line = bytes.TrimRight(line, "\r\n")
		if v, ok := bytes.CutPrefix(line, []byte("data:")); ok {
			v = bytes.TrimPrefix(v, []byte(" "))
			if has {
				data = append(data, '\n')
			}
			if data, has = append(data, v...), true; len(data) > wireMaxAnswer {
				return nil, &core.VendorError{Kind: core.ErrBadOutput, HTTPStatus: http.StatusOK, Message: "an event of the vendor's stream is larger than 32 MiB"}
			}
		}
		// event:, id:, retry: and comment lines are not needed.
		switch {
		case (len(line) == 0 || eof) && has:
			return data, nil // the event is complete; at the body's end, also without the blank line after it
		case eof:
			return nil, io.EOF
		}
	}
}

// wireLine reads one line, of any length up to 32 MiB, with its line end. A line can be longer than the
// reader's buffer, so it is read in pieces.
func (s *wireStream) wireLine() ([]byte, error) {
	var line []byte
	for {
		piece, err := s.r.ReadSlice('\n')
		line = append(line, piece...)
		if len(line) > wireMaxAnswer {
			return nil, &core.VendorError{Kind: core.ErrBadOutput, HTTPStatus: http.StatusOK, Message: "an event of the vendor's stream is larger than 32 MiB"}
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return line, err
		}
	}
}

// wireEventTypes are the events Next reads past their type. Any other (ping, content_block_stop, an event
// added later) gives nothing.
var wireEventTypes = map[string]bool{
	"message_start": true, "content_block_start": true, "content_block_delta": true,
	"message_delta": true, "message_stop": true, "error": true,
}

// wireEventBody is the part of an event Next reads.
type wireEventBody struct {
	Index   int `json:"index"`
	Message struct {
		ID    string          `json:"id"`
		Model string          `json:"model"`
		Usage json.RawMessage `json:"usage"`
	} `json:"message"`
	ContentBlock json.RawMessage `json:"content_block"`
	Delta        json.RawMessage `json:"delta"`
	Usage        json.RawMessage `json:"usage"`
	Error        struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

// wireDelta is the part of a content_block_delta's delta Next reads.
type wireDelta struct {
	Type        string `json:"type"`
	Text        string `json:"text"`
	Thinking    string `json:"thinking"`
	Signature   string `json:"signature"`
	PartialJSON string `json:"partial_json"`
}

// wireDeltaTypes are the deltas Next reads past their type.
var wireDeltaTypes = map[string]bool{"text_delta": true, "thinking_delta": true, "signature_delta": true, "input_json_delta": true}

// wireHandle applies one event's data and returns the chunk it gives, or nil for none.
func (s *wireStream) wireHandle(data []byte) (*core.Chunk, error) {
	unreadable := &core.VendorError{Kind: core.ErrBadOutput, HTTPStatus: http.StatusOK, Message: "the vendor's stream has an event bobr cannot read"}
	var head wireType
	if json.Unmarshal(data, &head) != nil {
		return nil, unreadable
	}
	if !wireEventTypes[head.Type] {
		return nil, nil
	}
	var ev wireEventBody
	if json.Unmarshal(data, &ev) != nil {
		return nil, unreadable
	}
	switch head.Type {
	case "message_start":
		s.id, s.model = ev.Message.ID, ev.Message.Model
		if err := s.wireKeepUsage(ev.Message.Usage); err != nil {
			return nil, unreadable
		}
		if !wirePresent(ev.Message.Usage) {
			return nil, nil
		}
		// The input is billed from here on, even when the stream ends early: send what is known now, the
		// input and the cache reads and writes. The totals still come at message_stop.
		u := s.usage.wireCore(nil)
		c := s.wireChunk()
		c.Usage = &core.Usage{InputTokens: u.InputTokens, CacheReadTokens: u.CacheReadTokens,
			CacheWriteTokens: u.CacheWriteTokens, CacheWriteLongTokens: u.CacheWriteLongTokens}
		return c, nil
	case "content_block_start":
		var b wireBlockHead
		if json.Unmarshal(ev.ContentBlock, &b.wireType) != nil || wireHeadTypes[b.Type] && json.Unmarshal(ev.ContentBlock, &b) != nil {
			return nil, unreadable
		}
		switch b.Type {
		case "text":
			if b.Text != "" {
				return s.wireChunk(core.ContentPart{Type: core.PartText, Text: b.Text}), nil
			}
		case "tool_use":
			if toolAsText(b.Name) {
				s.asText[ev.Index] = true
				s.textTools++
				return nil, nil
			}
			n := s.calls
			s.calls++
			s.tools[ev.Index] = n
			c := s.wireChunk()
			c.ToolCalls = []core.ToolCallDelta{{Index: n, ID: b.ID, Name: b.Name}}
			return c, nil
		case "redacted_thinking":
			return s.wireChunk(core.ContentPart{Type: core.PartThinking, Raw: ev.ContentBlock}), nil
		}
	case "content_block_delta":
		var t wireType
		var d wireDelta
		if json.Unmarshal(ev.Delta, &t) != nil || wireDeltaTypes[t.Type] && json.Unmarshal(ev.Delta, &d) != nil {
			return nil, unreadable
		}
		switch t.Type {
		case "text_delta":
			if d.Text != "" {
				return s.wireChunk(core.ContentPart{Type: core.PartText, Text: d.Text}), nil
			}
		case "thinking_delta":
			return s.wireChunk(core.ContentPart{Type: core.PartThinking, Text: d.Thinking}), nil
		case "signature_delta":
			return s.wireChunk(core.ContentPart{Type: core.PartThinking, Signature: d.Signature}), nil
		case "input_json_delta":
			if d.PartialJSON == "" {
				return nil, nil
			}
			if s.asText[ev.Index] {
				return s.wireChunk(core.ContentPart{Type: core.PartText, Text: d.PartialJSON}), nil
			}
			if n, ok := s.tools[ev.Index]; ok {
				c := s.wireChunk()
				c.ToolCalls = []core.ToolCallDelta{{Index: n, Arguments: d.PartialJSON}}
				return c, nil
			}
		}
	case "message_delta":
		var d struct {
			StopReason *string `json:"stop_reason"`
		}
		if wirePresent(ev.Delta) && json.Unmarshal(ev.Delta, &d) != nil {
			return nil, unreadable
		}
		if d.StopReason != nil {
			s.stop = *d.StopReason
		}
		if err := s.wireKeepUsage(ev.Usage); err != nil {
			return nil, unreadable
		}
	case "message_stop":
		s.done = true
		c := s.wireChunk()
		c.FinishReason = wireFinish(s.stop)
		if s.textTools > 0 && s.calls == 0 && c.FinishReason == "tool_calls" {
			c.FinishReason = "stop" // the forced output tool is the answer's text, not a call to make
		}
		u := s.usage.wireCore(s.raw)
		c.Usage = &u
		return c, nil
	case "error":
		msg := wireCut(ev.Error.Message, 300)
		if msg == "" {
			msg = "the vendor's stream failed"
		}
		return nil, &core.VendorError{Kind: wireKindForType(ev.Error.Type), HTTPStatus: http.StatusOK, Message: msg}
	}
	return nil, nil
}

// wireKeepUsage replaces each usage field the object raw carries, and keeps raw as the usage as sent.
// A missing or null object changes nothing.
func (s *wireStream) wireKeepUsage(raw json.RawMessage) error {
	if !wirePresent(raw) {
		return nil
	}
	var u wireUsage
	if err := json.Unmarshal(raw, &u); err != nil {
		return err
	}
	s.usage.wireMerge(u)
	s.raw = raw
	return nil
}

// wireChunk is a chunk of this message with the given content.
func (s *wireStream) wireChunk(parts ...core.ContentPart) *core.Chunk {
	return &core.Chunk{ID: s.id, VendorModel: s.model, Content: parts}
}
