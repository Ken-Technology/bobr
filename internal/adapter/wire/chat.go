// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package wire

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/Ken-Technology/bobr/internal/adapter/auth"
	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	for _, t := range []core.OperationType{core.TypeChat, core.TypeEmbedding, core.TypeRerank} {
		core.AddAdapterType("wire", t)
	}
}

// maxEvent is the largest server-sent event a wire stream reads.
const maxEvent = 1 << 20

// finishReasons are the finish reasons a wire answer may give; "" means stop.
var finishReasons = map[string]bool{"": true, "stop": true, "length": true, "tool_calls": true, "content_filter": true}

// chatBody is the body of POST {base_url}/chat and /chat/stream: the canonical request plus the vendor model.
type chatBody struct {
	Model string `json:"model"`
	*core.Request
}

// chatAnswer is a chat answer, decoded strictly: an answer field bobr does not model (format, extra) is unknown.
type chatAnswer struct {
	ID           string             `json:"id"`
	VendorModel  string             `json:"vendor_model"`
	Content      []core.ContentPart `json:"content"`
	ToolCalls    []core.ToolCall    `json:"tool_calls"`
	FinishReason string             `json:"finish_reason"`
	Usage        json.RawMessage    `json:"usage"`
}

// chunkAnswer is one stream event: a canonical chunk whose usage is read by readUsage.
type chunkAnswer struct {
	core.Chunk
	Usage json.RawMessage `json:"usage"`
}

// embedBody is the body of POST {base_url}/embed.
type embedBody struct {
	Model string `json:"model"`
	*core.EmbedRequest
}

// embedAnswer is an embeddings answer.
type embedAnswer struct {
	core.EmbedResponse
	Usage json.RawMessage `json:"usage"`
}

// rerankBody is the body of POST {base_url}/rerank.
type rerankBody struct {
	Model string `json:"model"`
	*core.RerankRequest
}

// rerankAnswer is a rerank answer.
type rerankAnswer struct {
	core.RerankResponse
	Usage json.RawMessage `json:"usage"`
}

// wireRequest is req as a wire vendor gets it: without Extra, Format and any part's Raw (only an adapter of the
// caller's own format passes those on), without the prompt's Variables and the SessionID (no adapter encodes
// them), without Temperature when the target takes none, and with Stream as given. req is not changed.
func wireRequest(req *core.Request, t core.Target, stream bool) *core.Request {
	r := *req
	if t.NoTemperature {
		r.Temperature = nil
	}
	r.Extra, r.Format, r.Stream = nil, "", stream
	r.Variables, r.SessionID = nil, ""
	r.System = withoutRaw(req.System)
	if req.Messages != nil {
		r.Messages = make([]core.Message, len(req.Messages))
		for i, m := range req.Messages {
			m.Content = withoutRaw(m.Content)
			r.Messages[i] = m
		}
	}
	return &r
}

// withoutRaw is a copy of parts with each part's Raw cleared.
func withoutRaw(parts []core.ContentPart) []core.ContentPart {
	if parts == nil {
		return nil
	}
	out := make([]core.ContentPart, len(parts))
	for i, p := range parts {
		p.Raw = nil
		out[i] = p
	}
	return out
}

// badOutput is a check that a 200 answer failed.
func badOutput(kind core.ErrorKind, msg string) *core.VendorError {
	return &core.VendorError{Kind: kind, HTTPStatus: http.StatusOK, Message: msg}
}

// Chat posts the request to {base_url}/chat and checks the answer. A failed check returns the answer, with its
// usage, and the error.
func (a *Adapter) Chat(ctx context.Context, t core.Target, req *core.Request) (*core.Response, error) {
	var ans chatAnswer
	if err := a.post(ctx, t, Paths[core.TypeChat], chatBody{Model: t.VendorModel, Request: wireRequest(req, t, false)}, &ans); err != nil {
		return nil, err
	}
	usage, err := readUsage(ans.Usage)
	if err != nil {
		return nil, err
	}
	resp := &core.Response{ID: ans.ID, VendorModel: cmp.Or(ans.VendorModel, t.VendorModel), Content: withoutRaw(ans.Content),
		ToolCalls: ans.ToolCalls, FinishReason: cmp.Or(ans.FinishReason, "stop"), Usage: usage}
	if !finishReasons[ans.FinishReason] {
		return resp, badOutput(core.ErrBadOutput, "bobr: the wire answer's finish_reason is not stop, length, tool_calls or content_filter")
	}
	if len(resp.ToolCalls) == 0 && !hasText(resp.Content) {
		return resp, badOutput(core.ErrEmptyOutput, "bobr: the wire answer has no text and no tool call")
	}
	return resp, nil
}

// hasText reports whether a text part holds any text.
func hasText(parts []core.ContentPart) bool {
	for _, p := range parts {
		if p.Type == core.PartText && p.Text != "" {
			return true
		}
	}
	return false
}

// ChatStream posts the request with "stream": true to {base_url}/chat/stream and returns the stream. A failure
// before the first event is a *core.VendorError.
func (a *Adapter) ChatStream(ctx context.Context, t core.Target, req *core.Request) (core.Stream, error) {
	resp, err := a.send(ctx, t, StreamPath, "text/event-stream", chatBody{Model: t.VendorModel, Request: wireRequest(req, t, true)})
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		return nil, failure(resp)
	}
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type"))), "text/event-stream") {
		resp.Body.Close()
		return nil, badOutput(core.ErrBadOutput, "the vendor did not answer with a stream")
	}
	sc := bufio.NewScanner(resp.Body)
	// A line holds at most one event's data, its field name and a \r.
	sc.Buffer(make([]byte, 0, 64<<10), maxEvent+64)
	return &stream{ctx: ctx, body: resp.Body, sc: sc, model: t.VendorModel}, nil
}

// stream reads a wire stream's server-sent events, by the rules of the HTML standard: lines end at \n (a
// trailing \r dropped), a line starting with ":" is a comment, the data lines of one event are joined with \n, a
// blank line ends the event, "event" names its type, other fields are ignored, and an event with no data is
// skipped. data: [DONE] ends the stream; an event of type error carries the error envelope.
type stream struct {
	ctx    context.Context // the context the request was made with
	body   io.ReadCloser
	sc     *bufio.Scanner
	model  string // the target's vendor model, for a first chunk that names none
	chunks int    // chunks returned
	err    error  // the error that ended the stream: io.EOF after [DONE]
	closed bool
}

var _ core.Stream = (*stream)(nil)

// Next returns the next chunk; io.EOF after data: [DONE]. Every other error is a *core.VendorError, and every
// later Next returns it again.
func (s *stream) Next(ctx context.Context) (*core.Chunk, error) {
	if s.err != nil {
		return nil, s.err
	}
	c, err := s.next(ctx)
	if err != nil {
		s.err = err
	}
	return c, err
}

func (s *stream) next(ctx context.Context) (*core.Chunk, error) {
	// A read in progress ends when ctx does, even when it is not the context the request was made with.
	stop := context.AfterFunc(ctx, func() { _ = s.body.Close() })
	defer stop()
	var data bytes.Buffer
	has, kind := false, ""
	for s.sc.Scan() {
		line := s.sc.Bytes()
		if len(line) == 0 {
			if !has {
				kind = ""
				continue
			}
			return s.event(kind, data.Bytes())
		}
		if line[0] == ':' {
			continue
		}
		field, value, _ := bytes.Cut(line, []byte(":"))
		value = bytes.TrimPrefix(value, []byte(" "))
		switch string(field) {
		case "event":
			kind = string(value)
		case "data":
			if has {
				data.WriteByte('\n')
			}
			data.Write(value)
			has = true
			if data.Len() > maxEvent {
				return nil, eventTooLarge()
			}
		}
	}
	if err := s.sc.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return nil, eventTooLarge()
		}
		if ctx.Err() == nil {
			ctx = s.ctx // the request's own context may be what ended the read
		}
		ve := transportError(ctx, err)
		if ve.Kind == core.ErrServer {
			ve.Message = "the stream ended early"
		}
		return nil, ve
	}
	// The body ended before [DONE]. An event with no blank line after it is dropped, as the standard says.
	return nil, &core.VendorError{Kind: core.ErrServer, Message: "the stream ended early"}
}

// eventTooLarge is the error of an event over maxEvent.
func eventTooLarge() *core.VendorError {
	return badOutput(core.ErrBadOutput, "bobr: the vendor sent an event larger than 1 MiB")
}

// event handles the data of one event of type kind.
func (s *stream) event(kind string, data []byte) (*core.Chunk, error) {
	if kind == "error" {
		ve := classify(http.StatusOK, nil, data)
		if ve.Message == "HTTP 200" {
			ve.Message = "the vendor sent an error event"
		}
		return nil, ve
	}
	if string(data) == "[DONE]" {
		return nil, io.EOF
	}
	var ans chunkAnswer
	if err := decodeStrict(data, &ans); err != nil {
		return nil, badOutput(core.ErrBadOutput, "bobr: the vendor sent an event that does not match the protocol: "+err.Error())
	}
	if !finishReasons[ans.FinishReason] {
		return nil, badOutput(core.ErrBadOutput, "bobr: the wire chunk's finish_reason is not stop, length, tool_calls or content_filter")
	}
	c := ans.Chunk
	c.Content = withoutRaw(c.Content)
	c.Usage = nil
	if len(ans.Usage) > 0 && string(ans.Usage) != "null" {
		u, err := readUsage(ans.Usage)
		if err != nil {
			return nil, err
		}
		c.Usage = &u
	}
	if s.chunks == 0 && c.VendorModel == "" {
		c.VendorModel = s.model
	}
	s.chunks++
	return &c, nil
}

// Close closes the body. It is safe to call twice.
func (s *stream) Close() error {
	if s.closed {
		return nil
	}
	s.closed = true
	return s.body.Close()
}

// Embed posts the inputs to {base_url}/embed and checks the vectors: one per input, all of one length above 0.
func (a *Adapter) Embed(ctx context.Context, t core.Target, req *core.EmbedRequest) (*core.EmbedResponse, error) {
	var ans embedAnswer
	if err := a.post(ctx, t, Paths[core.TypeEmbedding], embedBody{Model: t.VendorModel, EmbedRequest: req}, &ans); err != nil {
		return nil, err
	}
	usage, err := readUsage(ans.Usage)
	if err != nil {
		return nil, err
	}
	resp := &ans.EmbedResponse
	resp.Usage = usage
	if len(resp.Vectors) == 0 {
		return resp, badOutput(core.ErrEmptyOutput, "bobr: the wire answer has no vector")
	}
	if len(resp.Vectors) != len(req.Input) {
		return resp, badOutput(core.ErrBadOutput, fmt.Sprintf("bobr: the wire answer has %d vectors for %d inputs", len(resp.Vectors), len(req.Input)))
	}
	for _, v := range resp.Vectors {
		if len(v) == 0 || len(v) != len(resp.Vectors[0]) {
			return resp, badOutput(core.ErrBadOutput, "bobr: the wire answer's vectors are not all of one length above 0")
		}
	}
	return resp, nil
}

// Rerank posts the query and documents to {base_url}/rerank and checks that each result names a document once.
func (a *Adapter) Rerank(ctx context.Context, t core.Target, req *core.RerankRequest) (*core.RerankResponse, error) {
	var ans rerankAnswer
	if err := a.post(ctx, t, Paths[core.TypeRerank], rerankBody{Model: t.VendorModel, RerankRequest: req}, &ans); err != nil {
		return nil, err
	}
	usage, err := readUsage(ans.Usage)
	if err != nil {
		return nil, err
	}
	resp := &ans.RerankResponse
	resp.Usage = usage
	seen := make(map[int]bool, len(resp.Results))
	for _, r := range resp.Results {
		if r.Index < 0 || r.Index >= len(req.Documents) || seen[r.Index] {
			return resp, badOutput(core.ErrBadOutput, fmt.Sprintf("bobr: the wire answer's result index %d is outside the documents or repeated", r.Index))
		}
		seen[r.Index] = true
	}
	return resp, nil
}

// send posts body as JSON to the target's base URL plus path, with the headers post sends and accept as Accept,
// and returns the answer unread. It is for the answers post cannot decode: a stream and audio bytes. Every
// failure but an auth.Apply error is a *core.VendorError, and no message holds the URL or the key.
func (a *Adapter) send(ctx context.Context, t core.Target, path, accept string, body any) (*http.Response, error) {
	raw, err := json.Marshal(body)
	if err == nil {
		raw, err = withExtraBody(raw, t.ExtraBody)
	}
	if err != nil {
		return nil, &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: the wire request could not be encoded"}
	}
	u := strings.TrimRight(t.BaseURL, "/") + path
	if len(t.VendorSpec.Query) > 0 {
		q := url.Values{}
		for k, v := range t.VendorSpec.Query {
			q.Set(k, v)
		}
		u += "?" + q.Encode()
	}
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(raw))
	if err != nil {
		return nil, &core.VendorError{Kind: core.ErrServer, Message: "bobr: the wire vendor's base URL is not valid"}
	}
	hr.Header.Set("Content-Type", "application/json")
	hr.Header.Set("Accept", accept)
	hr.Header.Set(VersionHeader, Version)
	for k, v := range t.Headers {
		hr.Header.Set(k, v)
	}
	if err := auth.Apply(ctx, a.hc, hr, t); err != nil { // the key goes last, so a header cannot replace it
		return nil, err
	}
	resp, err := a.hc.Do(hr)
	if err != nil {
		return nil, transportError(ctx, err)
	}
	return resp, nil
}

// failure is the error of a non-200 answer: its body, at most maxAnswer bytes, read as the error envelope.
func failure(resp *http.Response) *core.VendorError {
	data, _ := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	return classify(resp.StatusCode, resp.Header, data)
}

// decodeStrict decodes one JSON object from data into out: an unknown field, a value that is not an object
// and data after it are errors. The error text is cut to 300 bytes.
func decodeStrict(data []byte, out any) error {
	if t := bytes.TrimLeft(data, " \t\r\n"); len(t) == 0 || t[0] != '{' {
		return errors.New("not a JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	err := dec.Decode(out)
	if err == nil && dec.Decode(&struct{}{}) != io.EOF {
		err = errors.New("data after the JSON value")
	}
	if err != nil {
		return errors.New(cleanMessage(err.Error(), 300))
	}
	return nil
}
