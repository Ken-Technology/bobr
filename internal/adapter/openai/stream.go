// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package openai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/Ken-Technology/bobr/internal/adapter/base"
	"github.com/Ken-Technology/bobr/internal/core"
)

// maxEvent is the largest server-sent event a stream reads.
const maxEvent = 8 << 20

// ChatStream posts req with "stream": true, and stream_options as t.Dialect.StreamUsage says, to t.BaseURL +
// "/chat/completions" and returns the stream. A failure before the first event is a *core.VendorError, by the
// same rules as Chat's.
func (a *Adapter) ChatStream(ctx context.Context, t core.Target, req *core.Request) (core.Stream, error) {
	s, err := a.openStream(ctx, t, req)
	if err != nil {
		return nil, err // never a nil *chatStream inside the interface
	}
	return s, nil
}

// openStream is ChatStream with the stream as its own type, which Chat reads for a host whose dialect says upstream
// stream (chatFromStream).
func (a *Adapter) openStream(ctx context.Context, t core.Target, req *core.Request) (*chatStream, error) {
	body, err := encodeStreamRequest(req, t)
	if err != nil {
		return nil, encodeError(err)
	}
	hr, err := newRequest(ctx, t, body, "text/event-stream")
	if err != nil {
		return nil, err
	}
	resp, err := a.hc.Do(hr)
	if err != nil {
		return nil, transportError(ctx, err, false)
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
		return nil, classify(resp.StatusCode, resp.Header, raw)
	}
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type"))), "text/event-stream") {
		resp.Body.Close()
		return nil, &core.VendorError{Kind: core.ErrBadOutput, HTTPStatus: http.StatusOK, Message: "the vendor did not answer with a stream"}
	}
	sc := bufio.NewScanner(resp.Body)
	// A line holds at most one event's data, its field name and a \r.
	sc.Buffer(make([]byte, 0, 64<<10), maxEvent+64)
	return &chatStream{ctx: ctx, body: resp.Body, sc: sc, costField: t.Dialect.CostField,
		count: t.Dialect.StreamUsage == core.DialectNone, inBytes: inputBytes(req), fast: t.Route.Speed != "",
		upstream: t.Dialect.Upstream == core.DialectStream}, nil
}

// encodeStreamRequest is EncodeRequest with "stream": true set, and stream_options set by setStreamOptions:
// {"include_usage": true} by default, replacing a stream_options the caller sent in Extra, so the vendor
// reports usage in its last chunk; none at all for a host whose dialect says always or none. A privacy claim's
// stream or stream_options must hold what is set here (withChatClaim), else nothing is sent.
func encodeStreamRequest(req *core.Request, t core.Target) ([]byte, error) {
	body, err := EncodeRequest(req, t)
	if err != nil {
		return nil, err
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, err
	}
	m["stream"] = json.RawMessage(`true`)
	setStreamOptions(m, t.Dialect)
	if body, err = json.Marshal(m); err != nil {
		return nil, err
	}
	return withChatClaim(body, t)
}

// chatStream reads server-sent events from a vendor's answer, by the rules of the HTML standard: lines end
// at \n (a trailing \r dropped), a line starting with ":" is a comment, the data lines of one event are joined
// with \n, a blank line ends the event, other fields are ignored, and an event with no data is skipped.
type chatStream struct {
	ctx       context.Context // the context the request was made with
	body      io.ReadCloser
	sc        *bufio.Scanner
	sawFinish bool // a chunk had a finish reason: a body that ends without [DONE] after it ended well
	done      bool // [DONE] came: every later Next is io.EOF
	closed    bool

	// dialects: the cost the host reports, and the usage bobr counts for a host that sends none.
	costField      string // t.Dialect.CostField: openrouter reads usage.cost
	count          bool   // stream_usage none: with no usage from the host, the stream ends with a counted one
	sawUsage       bool   // a chunk carried usage: nothing is counted
	inBytes        int    // the request's text, as inputBytes counts it
	outBytes       int    // the streamed text, and each tool call's name and arguments
	reasoningBytes int    // the streamed reasoning text

	// upstream stream (chatFromStream): an error event's type names its kind (typedError), and the refusal deltas,
	// which no chunk carries, are kept.
	upstream bool
	refusal  strings.Builder

	// fast is set for a fast route entry. Each chunk is read for the speed it says it was served at (servedSpeed),
	// and speed is the last one said. Every usage the stream returns carries the fact speed it bills at (markSpeed),
	// which marked holds, and last is the last such usage: a chunk that says another speed after it carries it again
	// with that speed (event), so a stream that breaks later still bills the last speed it said.
	fast   bool
	speed  string
	marked string
	last   *core.Usage
}

// markSpeed sets the fact speed on u, a usage of a fast entry's stream: fast when the last chunk so far that said a
// speed said fast (servedFast), else standard. Every usage carries it, so the stream's last word wins (the pipeline
// keeps each fact's last value).
func (s *chatStream) markSpeed(u *core.Usage) {
	if !s.fast {
		return
	}
	s.marked = core.SpeedStandard
	if servedFast(s.speed) {
		s.marked = core.SpeedFast
	}
	base.MarkSpeed(u, s.marked)
	s.last = u
}

var _ core.Stream = (*chatStream)(nil)

// eventTooLarge is the error of an event over maxEvent.
func eventTooLarge() *core.VendorError {
	return &core.VendorError{Kind: core.ErrBadOutput, HTTPStatus: http.StatusOK, Message: "the vendor sent an event larger than 8 MiB"}
}

// Next returns the next chunk; io.EOF after data: [DONE], or when the body ends after a chunk with a finish reason.
// For a host whose dialect sends no usage (stream_usage none) that sent none, the end is first one chunk with only
// the usage bobr counted. Every other error is a *core.VendorError.
func (s *chatStream) Next(ctx context.Context) (*core.Chunk, error) {
	if s.done {
		return nil, io.EOF
	}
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
			return s.event(data.Bytes())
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
		return s.end()
	}
	return nil, &core.VendorError{Kind: core.ErrServer, Message: "the answer ended early"}
}

// end ends the stream: every later Next is io.EOF. It returns the counted usage chunk when the stream counts and
// no chunk carried usage, else io.EOF.
func (s *chatStream) end() (*core.Chunk, error) {
	s.done = true
	if s.count && !s.sawUsage {
		u := countedUsage(s.inBytes, s.outBytes, s.reasoningBytes)
		s.markSpeed(u)
		return &core.Chunk{Usage: u}, nil
	}
	return nil, io.EOF
}

// event handles the data of one event.
func (s *chatStream) event(data []byte) (*core.Chunk, error) {
	if string(data) == "[DONE]" {
		return s.end()
	}
	c, err := DecodeChunk(data)
	if err != nil {
		if s.upstream {
			return nil, typedError(data, err)
		}
		return nil, err
	}
	// A host's reasoning delta, in reasoning_content or reasoning, goes first as a thinking part. On upstream stream
	// a refusal delta is kept for the whole answer (chatFromStream), and counted as output.
	var d struct {
		Choices []struct {
			Delta struct {
				ReasoningContent json.RawMessage `json:"reasoning_content"`
				Reasoning        json.RawMessage `json:"reasoning"`
				Refusal          json.RawMessage `json:"refusal"`
			} `json:"delta"`
		} `json:"choices"`
	}
	if json.Unmarshal(data, &d) == nil && len(d.Choices) > 0 {
		if r := reasoningText(d.Choices[0].Delta.ReasoningContent, d.Choices[0].Delta.Reasoning); r != "" {
			c.Content = append([]core.ContentPart{{Type: core.PartThinking, Text: r}}, c.Content...)
			s.reasoningBytes += len(r)
		}
		var r string
		if s.upstream && json.Unmarshal(d.Choices[0].Delta.Refusal, &r) == nil && r != "" {
			s.refusal.WriteString(r)
			s.outBytes += len(r)
		}
	}
	for _, p := range c.Content {
		if p.Type == core.PartText {
			s.outBytes += len(p.Text)
		}
	}
	for _, tc := range c.ToolCalls { // a tool call is output too
		s.outBytes += len(tc.Name) + len(tc.Arguments)
	}
	if s.fast {
		if said := servedSpeed(data); said != "" {
			s.speed = said
		}
	}
	if c.Usage != nil {
		s.sawUsage = true
		if s.costField == core.DialectOpenRouter {
			c.Usage.VendorCostUSD = vendorCost(data)
		}
		s.markSpeed(c.Usage)
	} else if s.last != nil && servedFast(s.speed) != (s.marked == core.SpeedFast) {
		// A chunk that says another speed than the last usage bills carries that usage again with the speed it says,
		// so a stream that breaks later still bills it. The counts and the cost are the same, and the stream's merge
		// keeps the higher of each count, so nothing is counted twice; only the fact changes, in a map of its own.
		u := *s.last
		c.Usage = &u
		s.markSpeed(c.Usage)
	}
	if c.FinishReason != "" {
		s.sawFinish = true
	}
	return c, nil
}

// errorTypeStatus is the HTTP status each error type a host names in an error event pairs with, as its error
// answers with that status name it: a rate limit 429, a billing failure 402, a request the host does not take 400.
var errorTypeStatus = map[string]int{"rate_limit_exceeded": 429, "billing_error": 402, "invalid_request_error": 400}

// typedError is the error of an error event on a host whose dialect says upstream stream. A host that wants every
// chat streamed reports in the stream what it answers with a status otherwise, so an event DecodeChunk reads as a
// server_error, the kind of an event that names neither a content filter nor billing, gets the kind classify gives
// the status its error.type pairs with (errorTypeStatus): rate_limit_exceeded is a rate limit, billing_error billing,
// invalid_request_error a bad request, or what its code says, such as context_length_exceeded. Its HTTP status stays
// 200, the status the vendor answered.
func typedError(data []byte, err error) error {
	ve, ok := err.(*core.VendorError)
	if !ok || ve.Kind != core.ErrServer || ve.HTTPStatus != http.StatusOK {
		return err
	}
	e := readError(data)
	typ, _ := e.Type.(string)
	status, ok := errorTypeStatus[typ]
	if !ok {
		return err
	}
	out := classify(status, nil, data)
	out.HTTPStatus = http.StatusOK
	return out
}

// Close closes the body. It is safe to call twice.
func (s *chatStream) Close() error {
	if s.closed {
		return nil
	}
	s.closed = true
	return s.body.Close()
}
