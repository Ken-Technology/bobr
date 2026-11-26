// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package gemini

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// maxEvent is the largest server-sent event a stream reads.
const maxEvent = 8 << 20

// ChatStream posts req to models/{m}:streamGenerateContent?alt=sse and returns the stream. The body is the one
// Chat sends. A failure before the first event is a *core.VendorError, by Chat's rules.
func (a *Adapter) ChatStream(ctx context.Context, t core.Target, req *core.Request) (core.Stream, error) {
	body, _, err := encodeRequest(req, t)
	if err != nil {
		return nil, err
	}
	st := streamTarget(t)
	u, err := endpoint(st, "streamGenerateContent")
	if err != nil {
		return nil, err
	}
	resp, err := a.post(ctx, st, u, body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		raw, err := io.ReadAll(io.LimitReader(resp.Body, int64(maxAnswer)))
		if err != nil {
			ve := transportError(ctx, err, true)
			ve.HTTPStatus = resp.StatusCode
			return nil, ve
		}
		return nil, classify(resp.StatusCode, resp.Header, raw)
	}
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type"))), "text/event-stream") {
		resp.Body.Close()
		return nil, &core.VendorError{Kind: core.ErrBadOutput, HTTPStatus: http.StatusOK, Message: "the vendor did not answer with a stream"}
	}
	sc := bufio.NewScanner(resp.Body)
	// A line holds at most one event's data, its field name and a \r.
	sc.Buffer(make([]byte, 0, 64<<10), maxEvent+64)
	return &geminiStream{ctx: ctx, body: resp.Body, sc: sc, model: t.VendorModel}, nil
}

// streamTarget is t as the stream sends it: the vendor's static query with alt=sse, which wins over an alt the
// vendor sets, and the headers with Accept: text/event-stream, unless the vendor sets an Accept of its own, as
// its headers win over Chat's Accept. Post sets Accept before t.Headers, so this is how the stream changes it.
// t's own maps are not changed.
func streamTarget(t core.Target) core.Target {
	query := make(map[string]string, len(t.VendorSpec.Query)+1)
	for k, v := range t.VendorSpec.Query {
		query[k] = v
	}
	query["alt"] = "sse"
	t.VendorSpec.Query = query

	headers := map[string]string{"Accept": "text/event-stream"}
	for k, v := range t.Headers {
		if strings.EqualFold(k, "Accept") {
			delete(headers, "Accept")
		}
		headers[k] = v
	}
	t.Headers = headers
	return t
}

// geminiStream reads Gemini's server-sent events, by the rules of the HTML standard: lines end at \n (a
// trailing \r dropped), a line starting with ":" is a comment, the data lines of one event are joined with \n,
// a blank line ends the event, other fields are ignored, and an event with no data is skipped. Each event is
// one GenerateContentResponse. There is no [DONE]: the stream ends with the body.
type geminiStream struct {
	ctx       context.Context // the context the request was made with
	body      io.ReadCloser
	sc        *bufio.Scanner
	model     string // the target's vendor model, for events with no modelVersion
	id        string // the id of events with no responseId: generated once
	calls     int    // function calls delivered so far: the next one's Index
	sentText  bool   // a text part or a function call was delivered, so the answer has begun
	sawCall   bool
	sawFinish bool
	done      bool  // [DONE] or the end of the body after a finish reason: every later Next is io.EOF
	err       error // the error that ended the stream: every later Next returns it
	closed    bool
	// pending holds the usage of the last event that carried one, not yet delivered, as a chunk of its own.
	// Gemini puts usage on many events and its input count drops when the cached count first appears, while the
	// pipeline keeps the highest of each count it is sent. So the usage goes out once: on the chunk that ends the
	// answer, or alone just before the error or io.EOF that ends the stream.
	pending *core.Chunk
}

var _ core.Stream = (*geminiStream)(nil)

// eventTooLarge is the error of an event over maxEvent.
func eventTooLarge() *core.VendorError {
	return &core.VendorError{Kind: core.ErrBadOutput, HTTPStatus: http.StatusOK, Message: "the vendor sent an event larger than 8 MiB"}
}

// Next returns the next chunk; io.EOF when the body ends after an event with a finish reason, or after
// data: [DONE]. Every other error is a *core.VendorError.
func (s *geminiStream) Next(ctx context.Context) (*core.Chunk, error) {
	if s.err != nil {
		return nil, s.err
	}
	if s.done {
		return nil, io.EOF
	}
	c, err := s.next(ctx)
	if err == nil {
		return c, nil
	}
	if err == io.EOF {
		s.done = true
	} else {
		s.err = err
	}
	// The stream ends here. A usage not yet delivered comes first, alone, and the error or io.EOF on the next
	// call, so the attempt's row records what the vendor billed: the pipeline keeps no chunk returned beside an
	// error.
	if p := s.pending; p != nil {
		s.pending = nil
		return p, nil
	}
	return nil, err
}

func (s *geminiStream) next(ctx context.Context) (*core.Chunk, error) {
	// A read in progress ends when ctx does, even when it is not the context the request was made with.
	stop := context.AfterFunc(ctx, func() { _ = s.body.Close() })
	defer stop()
	var data bytes.Buffer
	has := false
	for s.sc.Scan() {
		line := s.sc.Bytes()
		if len(line) == 0 {
			if !has {
				continue
			}
			c, err := s.event(data.Bytes())
			if c == nil && err == nil { // an event with nothing in it: read on
				data.Reset()
				has = false
				continue
			}
			return c, err
		}
		if line[0] == ':' {
			continue
		}
		field, value, _ := bytes.Cut(line, []byte(":"))
		if string(field) != "data" {
			continue
		}
		value = bytes.TrimPrefix(value, []byte(" "))
		if has {
			data.WriteByte('\n')
		}
		data.Write(value)
		has = true
		if data.Len() > maxEvent {
			return nil, eventTooLarge()
		}
	}
	if err := s.sc.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return nil, eventTooLarge()
		}
		if ctx.Err() == nil {
			ctx = s.ctx // the request's own context may be what ended the read
		}
		return nil, transportError(ctx, err, true)
	}
	// The body ended. An event with no blank line after it is dropped, as the standard says.
	if s.sawFinish {
		s.done = true
		return nil, io.EOF
	}
	return nil, &core.VendorError{Kind: core.ErrServer, Message: "the answer ended early"}
}

// streamEvent is one event: a generateContent answer, or Google's error object.
type streamEvent struct {
	answer
	Error *apiError `json:"error"`
}

// event turns the data of one event into a chunk. A nil chunk with a nil error means the event held nothing.
func (s *geminiStream) event(data []byte) (*core.Chunk, error) {
	if string(data) == "[DONE]" { // Google sends none; a proxy may add it
		s.done = true
		return nil, io.EOF
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' || !json.Valid(trimmed) {
		return nil, &core.VendorError{Kind: core.ErrBadOutput, HTTPStatus: http.StatusOK, Message: "the vendor sent an event that is not JSON"}
	}
	var e streamEvent
	_ = json.Unmarshal(trimmed, &e) // lenient, as Chat's answer is: a field of the wrong type is left empty
	if e.Error != nil {
		ve := classify(e.Error.Code, nil, trimmed) // the status first, then the code the event names
		ve.HTTPStatus = http.StatusOK              // what the vendor answered the request with
		return nil, ve
	}

	c := &core.Chunk{ID: e.ResponseID, VendorModel: e.ModelVersion}
	if c.ID == "" {
		if s.id == "" {
			s.id = "gen-" + core.NewID()
		}
		c.ID = s.id
	}
	if c.VendorModel == "" {
		c.VendorModel = s.model
	}
	if present(e.UsageMetadata) {
		u := decodeUsage(e.UsageMetadata) // the latest replaces the one before: the last event's usage is complete
		s.pending = &core.Chunk{ID: c.ID, VendorModel: c.VendorModel, Usage: &u}
	}
	// A failure here ends the stream: Next sends the pending usage before it.
	bad := func(kind core.ErrorKind, msg string) *core.VendorError {
		return &core.VendorError{Kind: kind, HTTPStatus: http.StatusOK, Message: msg}
	}

	if r := e.PromptFeedback.BlockReason; r != "" {
		if !s.sentText {
			return nil, bad(core.ErrRefused, "the vendor blocked the prompt: "+cut(r, 64))
		}
		c.FinishReason = "content_filter"
		s.end(c)
		return c, nil
	}

	reason := ""
	if len(e.Candidates) > 0 {
		cand := e.Candidates[0]
		reason = cand.FinishReason
		var tail []core.ContentPart // the signatures of function calls, which go after the content, as in Chat
		for _, p := range cand.Content.Parts {
			switch {
			case p.FunctionCall != nil:
				args := p.FunctionCall.Args
				if !present(args) {
					args = json.RawMessage("{}")
				}
				id := p.FunctionCall.ID
				if id == "" {
					id = fmt.Sprintf("call_%d", s.calls)
				}
				c.ToolCalls = append(c.ToolCalls, core.ToolCallDelta{Index: s.calls, ID: id, Name: p.FunctionCall.Name, Arguments: string(args)})
				s.calls++
				if p.ThoughtSignature != "" {
					tail = append(tail, core.ContentPart{Type: core.PartThinking, Signature: p.ThoughtSignature})
				}
			case p.Thought:
				text := ""
				if p.Text != nil {
					text = *p.Text
				}
				c.Content = append(c.Content, core.ContentPart{Type: core.PartThinking, Text: text, Signature: p.ThoughtSignature})
			default:
				if p.ThoughtSignature != "" {
					c.Content = append(c.Content, core.ContentPart{Type: core.PartThinking, Signature: p.ThoughtSignature})
				}
				switch {
				case p.InlineData != nil:
					c.Content = append(c.Content, core.ContentPart{Type: core.PartImage,
						ImageURL: "data:" + p.InlineData.MimeType + ";base64," + p.InlineData.Data})
				case p.Text != nil && *p.Text != "":
					c.Content = append(c.Content, core.ContentPart{Type: core.PartText, Text: *p.Text})
				}
			}
		}
		c.Content = append(c.Content, tail...)
	}
	if len(c.ToolCalls) > 0 {
		s.sawCall = true
	}

	switch {
	case reason == "":
	case reason == "STOP":
		c.FinishReason = "stop"
		if s.sawCall {
			c.FinishReason = "tool_calls"
		}
	case reason == "MAX_TOKENS":
		c.FinishReason = "length"
	case refusedReasons[reason]:
		if !s.sentText {
			return nil, bad(core.ErrRefused, "the vendor stopped the answer: "+cut(reason, 64))
		}
		c.FinishReason = "content_filter"
	case reason == "MALFORMED_FUNCTION_CALL", reason == "UNEXPECTED_TOOL_CALL":
		return nil, bad(core.ErrBadOutput, "the vendor's answer ended with "+reason+": its tool call cannot be used")
	default:
		c.FinishReason = "stop"
	}
	if c.FinishReason != "" {
		s.end(c)
	}
	if len(c.Content) == 0 && len(c.ToolCalls) == 0 && c.FinishReason == "" { // its usage, if any, is pending
		return nil, nil
	}
	if len(c.ToolCalls) > 0 || hasText(c.Content) {
		s.sentText = true
	}
	return c, nil
}

// end marks c as the chunk that ends the answer and puts the pending usage on it.
func (s *geminiStream) end(c *core.Chunk) {
	s.sawFinish = true
	if s.pending != nil {
		c.Usage, s.pending = s.pending.Usage, nil
	}
}

// hasText reports whether parts hold text: with a function call, what makes the pipeline begin the answer.
// Thinking alone does not, so a safety stop after thinking alone is still refused.
func hasText(parts []core.ContentPart) bool {
	for _, p := range parts {
		if p.Type == core.PartText && p.Text != "" {
			return true
		}
	}
	return false
}

// Close closes the body. It is safe to call twice.
func (s *geminiStream) Close() error {
	if s.closed {
		return nil
	}
	s.closed = true
	return s.body.Close()
}
