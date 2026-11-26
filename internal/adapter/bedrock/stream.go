// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package bedrock

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws/protocol/eventstream"

	"github.com/Ken-Technology/bobr/internal/core"
)

// ConverseStream answers with AWS event-stream frames: binary messages whose :message-type header is event,
// exception or error, and whose payload is JSON. The eventstream module decodes them and checks both CRCs.

// eventStreamType is the Content-Type of a ConverseStream answer.
const eventStreamType = "application/vnd.amazon.eventstream"

// maxFrame is the largest frame a stream reads: 16 MiB, the event-stream format's own limit. A variable so a
// test can lower it.
var maxFrame = 16 << 20

// ChatStream posts req to /model/{id}/converse-stream and returns the stream of its events.
// A failure before the first frame is a *core.VendorError, by Chat's rules.
func (a *Adapter) ChatStream(ctx context.Context, t core.Target, req *core.Request) (core.Stream, error) {
	body, _, err := encodeRequest(req, t)
	if err != nil {
		return nil, err
	}
	hr, err := a.newRequest(ctx, t, "converse-stream", eventStreamType, body)
	if err != nil {
		return nil, err
	}
	resp, err := a.hc.Do(hr)
	if err != nil {
		return nil, transportError(ctx, err, false)
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
		if err != nil {
			ve := transportError(ctx, err, true)
			ve.HTTPStatus = resp.StatusCode
			return nil, ve
		}
		return nil, classify(resp.StatusCode, resp.Header, raw)
	}
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type"))), eventStreamType) {
		resp.Body.Close()
		return nil, &core.VendorError{Kind: core.ErrBadOutput, HTTPStatus: http.StatusOK, Message: "the vendor did not answer with an event stream"}
	}
	id := resp.Header.Get("x-amzn-RequestId")
	if id == "" {
		id = "gen-" + core.NewID()
	}
	return &converseStream{ctx: ctx, body: resp.Body, in: &frameReader{r: resp.Body}, dec: eventstream.NewDecoder(),
		calls: map[int]int{}, asText: map[int]bool{}, id: id, model: t.VendorModel}, nil
}

// converseStream reads AWS event-stream frames with the eventstream decoder. Every chunk carries the response
// id (x-amzn-RequestId, else one bobr makes, as Chat does) and the target's vendor model.
type converseStream struct {
	ctx       context.Context // the context the request was made with
	body      io.ReadCloser
	in        *frameReader // the body, as the decoder reads it
	dec       *eventstream.Decoder
	buf       []byte       // the payload buffer Decode reuses
	calls     map[int]int  // a toolUse block's contentBlockIndex to its call's Index
	asText    map[int]bool // the blocks of the forced output tool bobr_json: their input is the answer's text
	id, model string
	sawStop   bool  // messageStop came: the body may end
	err       error // what ended the stream, io.EOF included: every later Next returns it
	closed    bool
}

var _ core.Stream = (*converseStream)(nil)

// frameReader is the body as the decoder reads it, one frame at a time. It counts the frame's bytes, stops a
// frame over maxFrame and keeps the body's read error, so Next can tell a body that ended between two frames
// from one that ended inside a frame, and both from a transport that failed.
type frameReader struct {
	r   io.Reader
	n   int   // the bytes of the current frame read so far
	err error // the body's read error other than io.EOF
}

// errFrameTooLarge is the read error of a frame over maxFrame.
var errFrameTooLarge = errors.New("event-stream frame too large")

func (f *frameReader) Read(p []byte) (int, error) {
	if f.n >= maxFrame {
		return 0, errFrameTooLarge
	}
	n, err := f.r.Read(p[:min(len(p), maxFrame-f.n)])
	f.n += n
	if err != nil && !errors.Is(err, io.EOF) {
		f.err = err
	}
	return n, err
}

// Next returns the next chunk: io.EOF when the body ends between two frames after messageStop, else a
// *core.VendorError.
func (s *converseStream) Next(ctx context.Context) (*core.Chunk, error) {
	if s.err != nil {
		return nil, s.err
	}
	// A read in progress ends when ctx does, even when it is not the context the request was made with.
	stop := context.AfterFunc(ctx, func() { _ = s.body.Close() })
	defer stop()
	for {
		s.in.n, s.in.err = 0, nil
		msg, err := s.dec.Decode(s.in, s.buf[:0])
		if err != nil {
			s.err = s.decodeError(ctx, err)
			return nil, s.err
		}
		if msg.Payload != nil {
			s.buf = msg.Payload
		}
		c, err := s.frame(msg)
		if err != nil {
			s.err = err
			return nil, err
		}
		if c != nil {
			return c, nil
		}
	}
}

// decodeError is the error of a Decode that failed.
func (s *converseStream) decodeError(ctx context.Context, err error) error {
	ended := &core.VendorError{Kind: core.ErrServer, HTTPStatus: http.StatusOK, Message: "the answer ended early"}
	switch {
	case ctx.Err() != nil || s.in.err != nil:
		if s.in.err != nil {
			err = s.in.err
		}
		if ctx.Err() == nil {
			ctx = s.ctx // the request's own context may be what ended the read
		}
		ve := transportError(ctx, err, true)
		ve.HTTPStatus = http.StatusOK
		return ve
	case errors.Is(err, io.EOF) && s.in.n == 0: // the body ended between two frames
		if s.sawStop {
			return io.EOF
		}
		return ended
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return ended
	}
	// A CRC that does not match (eventstream.ChecksumError), a length the decoder refuses (LengthError), a
	// frame over maxFrame or a header it cannot read.
	return &core.VendorError{Kind: core.ErrServer, HTTPStatus: http.StatusOK, Message: "the vendor sent a damaged event-stream frame"}
}

// frame turns one frame into its chunk, nil for a frame that gives none, or the error the frame reports.
func (s *converseStream) frame(msg eventstream.Message) (*core.Chunk, error) {
	header := func(name string) string {
		if v := msg.Headers.Get(name); v != nil {
			return v.String()
		}
		return ""
	}
	switch header(":message-type") {
	case "event":
		return s.event(header(":event-type"), msg.Payload)
	case "exception":
		var p struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(msg.Payload, &p)
		return nil, streamError(header(":exception-type"), p.Message)
	case "error":
		ve := streamError(header(":error-code"), header(":error-message"))
		ve.Kind = core.ErrServer
		return nil, ve
	}
	return nil, nil // a message type added later
}

// streamError is the error of an exception frame of type typ: throttlingException rate_limit;
// validationException context_length when the message says the input is too long, else bad_request; any
// other (serviceUnavailableException, internalServerException, modelStreamErrorException) server_error. The
// message is the type, then the vendor's own message.
func streamError(typ, msg string) *core.VendorError {
	text := typ
	switch {
	case typ == "":
		text = msg
	case msg != "":
		text = typ + ": " + msg
	}
	if text == "" {
		text = "the vendor's stream failed"
	}
	ve := &core.VendorError{Kind: core.ErrServer, HTTPStatus: http.StatusOK, Message: cut(text, 300)}
	switch t := strings.ToLower(typ); {
	case t == "throttlingexception":
		ve.Kind = core.ErrRateLimit
	case t == "validationexception" && strings.Contains(strings.ToLower(msg), "too long"):
		ve.Kind = core.ErrContextLength
	case t == "validationexception":
		ve.Kind = core.ErrBadRequest
	}
	return ve
}

// wireStreamEvent is the part of an event's payload Next reads. encoding/json leaves out the padding field p and
// every field bobr does not know.
type wireStreamEvent struct {
	ContentBlockIndex int `json:"contentBlockIndex"`
	Start             *struct {
		ToolUse *struct {
			ToolUseID string `json:"toolUseId"`
			Name      string `json:"name"`
		} `json:"toolUse"`
	} `json:"start"`
	Delta *struct {
		Text    string `json:"text"`
		ToolUse *struct {
			Input string `json:"input"`
		} `json:"toolUse"`
		ReasoningContent *struct {
			Text      string `json:"text"`
			Signature string `json:"signature"`
		} `json:"reasoningContent"`
	} `json:"delta"`
	StopReason string          `json:"stopReason"`
	Usage      json.RawMessage `json:"usage"`
}

// streamEvents are the event types Next reads past their type. Any other is skipped.
var streamEvents = map[string]bool{"messageStart": true, "contentBlockStart": true, "contentBlockDelta": true,
	"contentBlockStop": true, "messageStop": true, "metadata": true}

// event turns one event into its chunk, or nil for an event that carries nothing bobr delivers.
func (s *converseStream) event(typ string, payload []byte) (*core.Chunk, error) {
	if !streamEvents[typ] {
		return nil, nil
	}
	var ev wireStreamEvent
	if err := json.Unmarshal(payload, &ev); err != nil {
		msg := "the vendor sent an event that is not JSON"
		if json.Valid(payload) {
			msg = "the vendor sent an event bobr cannot read"
		}
		return nil, &core.VendorError{Kind: core.ErrBadOutput, HTTPStatus: http.StatusOK, Message: msg}
	}
	block := ev.ContentBlockIndex
	switch typ {
	case "contentBlockStart":
		if ev.Start == nil || ev.Start.ToolUse == nil {
			return nil, nil
		}
		if ev.Start.ToolUse.Name == jsonTool {
			s.asText[block] = true
			return nil, nil
		}
		n := len(s.calls)
		s.calls[block] = n
		c := s.chunk()
		c.ToolCalls = []core.ToolCallDelta{{Index: n, ID: ev.Start.ToolUse.ToolUseID, Name: ev.Start.ToolUse.Name}}
		return c, nil
	case "contentBlockDelta":
		d := ev.Delta
		switch {
		case d == nil:
		case d.Text != "":
			return s.chunk(core.ContentPart{Type: core.PartText, Text: d.Text}), nil
		case d.ToolUse != nil && d.ToolUse.Input != "":
			if s.asText[block] {
				return s.chunk(core.ContentPart{Type: core.PartText, Text: d.ToolUse.Input}), nil
			}
			if n, ok := s.calls[block]; ok {
				c := s.chunk()
				c.ToolCalls = []core.ToolCallDelta{{Index: n, Arguments: d.ToolUse.Input}}
				return c, nil
			}
		case d.ReasoningContent != nil && d.ReasoningContent.Text != "":
			return s.chunk(core.ContentPart{Type: core.PartThinking, Text: d.ReasoningContent.Text}), nil
		case d.ReasoningContent != nil && d.ReasoningContent.Signature != "":
			return s.chunk(core.ContentPart{Type: core.PartThinking, Signature: d.ReasoningContent.Signature}), nil
		}
	case "messageStop":
		s.sawStop = true
		c := s.chunk()
		c.FinishReason = s.finish(ev.StopReason)
		return c, nil
	case "metadata":
		if !present(ev.Usage) {
			return nil, nil
		}
		u := usage(bytes.Clone(ev.Usage)) // the payload buffer is reused: Raw must not point into it
		c := s.chunk()
		c.Usage = &u
		return c, nil
	}
	return nil, nil // messageStart and contentBlockStop carry nothing to deliver
}

// finish is the finish reason of a stop reason, by Chat's table.
func (s *converseStream) finish(stop string) string {
	switch stop {
	case "max_tokens", "model_context_window_exceeded":
		return "length"
	case "guardrail_intervened", "content_filtered":
		return "content_filter"
	case "tool_use":
		if len(s.calls) == 0 && len(s.asText) > 0 {
			return "stop" // the forced output tool is the answer's text, not a call to make
		}
		return "tool_calls"
	}
	if len(s.calls) > 0 {
		return "tool_calls"
	}
	return "stop" // end_turn, stop_sequence and any value added later
}

// chunk is a chunk of this answer with the given content.
func (s *converseStream) chunk(parts ...core.ContentPart) *core.Chunk {
	return &core.Chunk{ID: s.id, VendorModel: s.model, Content: parts}
}

// Close closes the body. It is safe to call twice.
func (s *converseStream) Close() error {
	if s.closed {
		return nil
	}
	s.closed = true
	return s.body.Close()
}
