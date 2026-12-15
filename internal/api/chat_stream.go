// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"runtime/debug"
	"strconv"

	"github.com/Ken-Technology/bobr/internal/adapter/openai"
	"github.com/Ken-Technology/bobr/internal/core"
)

// chatCompletionsStream answers a streamed chat request with server-sent events: 200 text/event-stream with
// the X-Bobr-* headers (no X-Bobr-Cost: they go out before the cost is known), one data: event per chunk,
// the usage chunk when the caller asked for it with stream_options.include_usage, then data: [DONE].
// A cache hit is replayed the same way. A call that fails before its first content answers as a call that is
// not streamed. A failure after it ends the stream with one error event in OpenAI's error shape and no [DONE].
// X-Bobr-Overhead-Ms follows the last event as a trailer, on success and after an error event.
// When the call asked with X-Bobr-Attempts: 1, the comment ": bobr-attempts <value>" (encoded as the X-Bobr-Attempts
// header, but every attempt, those that failed before the stream began included, never cut to the header's cap) goes
// right before the stream's last event, data: [DONE] or the error event, so a client that stops at either has read it.
// A panic in the attempt is the attempt's server_error (sendStream). A panic after the headers anywhere else ends
// the stream with an error event too (endPanickedStream).
func (a *API) chatCompletionsStream(w http.ResponseWriter, r *http.Request, in CallInput) {
	var opts struct {
		IncludeUsage bool `json:"include_usage"`
	}
	s := &sseSink{w: w, rc: http.NewResponseController(w), created: a.p.Clock.Now().Unix()}
	defer a.endPanickedStream(r, s)
	s.includeUsage = json.Unmarshal(in.Request.Extra["stream_options"], &opts) == nil && opts.IncludeUsage
	in.Sink = s
	res := a.Call(r.Context(), in)

	if !s.began {
		if res.Err == nil {
			res.Err = errors.New("the streamed call succeeded without sending a chunk")
		}
		setCallHeaders(w, res)
		a.writeCallError(w, FormatOpenAI, res)
		return
	}
	if res.Err == nil {
		if s.includeUsage && s.usage != nil {
			if b, err := openai.EncodeUsageChunk(*s.usage, s.id, s.model, s.created); err == nil {
				_ = s.write(b)
			}
		}
		s.writeAttempts(res)
		s.ended = true
		_ = s.write([]byte("[DONE]"))
		w.Header().Set(core.HeaderOverheadMS, strconv.FormatInt(res.Overhead.Milliseconds(), 10)) // a trailer: Begin declared it
		return
	}
	// The stream has started: the error goes in the stream, and its row is the committed attempt's.
	status, code := callErrorStatus(res.Err)
	message := callErrorMessage(res)
	if status == http.StatusInternalServerError {
		a.p.Log.Error("call failed", "call_id", res.CallID, "err", res.Err)
		message = internalMessage
	}
	s.writeAttempts(res)
	s.writeError(code, message)
	w.Header().Set(core.HeaderOverheadMS, strconv.FormatInt(res.Overhead.Milliseconds(), 10))
}

// internalMessage is the message of an internal error, whose details only the server log has.
const internalMessage = "internal error; the server log has the details"

// endPanickedStream is deferred by chatCompletionsStream. Once the stream's headers are out, the route's recover
// (wrap) can no longer answer 500, and net/http would end the body as if it were whole, with neither [DONE] nor
// an error event, so a client could not tell a crash from a cut connection. So a panic after Begin is recovered
// here: it is logged at error level, and the stream ends with an error event, code internal, the shape of a
// vendor's failure after content. A panic before Begin is left to wrap, which answers 500 internal.
func (a *API) endPanickedStream(r *http.Request, s *sseSink) {
	if !s.began {
		return
	}
	v := recover()
	if v == nil {
		return
	}
	if v == http.ErrAbortHandler {
		panic(v)
	}
	// The type and the stack only: the value might hold request or answer text.
	a.p.Log.Error("panic", "route", r.Pattern, "call_id", s.callID, "type", fmt.Sprintf("%T", v), "stack", string(debug.Stack()))
	if !s.ended {
		s.writeError("internal", internalMessage)
	}
}

// sseSink writes OpenAI chunks as server-sent events.
type sseSink struct {
	w            http.ResponseWriter
	rc           *http.ResponseController
	includeUsage bool
	created      int64
	id, model    string      // the response id and the model every chunk names
	callID       string      // the call's id, from Begin
	began        bool        // Begin ran: the status and the headers have gone out
	ended        bool        // [DONE] has been written
	roleSent     bool        // a chunk has gone out, with "role": "assistant"
	usage        *core.Usage // the last usage a chunk carried
}

var _ StreamSink = (*sseSink)(nil)

// Begin writes the call headers (the trace, cache, budget, rate limit, thinking override and renamed headers among them),
// 200 and the event-stream headers, and flushes them. X-Bobr-Cost and X-Bobr-Overhead-Ms are left out: neither is
// known before the stream ends. The overhead is declared as a trailer instead.
func (s *sseSink) Begin(st StreamStart) error {
	s.began = true
	setCallHeaders(s.w, &CallResult{CallID: st.CallID, Resolved: st.Resolved, Vendor: st.Vendor, FellBack: st.FellBack,
		Trace: st.Trace, Cache: st.Cache, Budget: st.Budget, ThinkingCaller: st.ThinkingCaller, ThinkingRegistry: st.ThinkingRegistry,
		RateWait: st.RateWait, RateLimit: st.RateLimit, Renamed: st.Renamed})
	h := s.w.Header()
	h.Del(core.HeaderCost)
	h.Del(core.HeaderOverheadMS)
	h.Set("Trailer", core.HeaderOverheadMS)
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	s.w.WriteHeader(http.StatusOK)
	s.id, s.callID = st.ResponseID, st.CallID
	if st.Resolved != nil {
		s.model = st.Resolved.ModelName
	}
	return s.rc.Flush()
}

// Chunk keeps c's usage, for the usage chunk at the end, and writes c when it has text, a tool call delta or
// a finish reason. The first chunk written carries "role": "assistant".
func (s *sseSink) Chunk(c *core.Chunk) error {
	if c.Usage != nil {
		u := *c.Usage
		s.usage = &u
	}
	if !chunkHasContent(c) && c.FinishReason == "" {
		return nil
	}
	b, err := openai.EncodeChunk(c, s.id, s.model, s.created, !s.roleSent)
	if err != nil {
		return err
	}
	s.roleSent = true
	return s.write(b)
}

// writeError sends the error event that ends a stream after its headers: OpenAI's error shape, type
// server_error, and no [DONE] after it.
func (s *sseSink) writeError(code, message string) {
	var e openAIError
	e.Error.Message, e.Error.Type, e.Error.Code = message, "server_error", code
	b, _ := json.Marshal(e)
	_ = s.write(b)
}

// streamAttemptsComment names the SSE comment that lists a stream's attempts. SSE clients skip a line that starts
// with a colon, so a client that did not ask sees nothing new.
const streamAttemptsComment = "bobr-attempts"

// writeAttempts sends the comment ": bobr-attempts <value>" with every attempt of the call, when it asked for them
// with X-Bobr-Attempts: 1. The value is encoded as the X-Bobr-Attempts header is, base64url JSON with no text of the
// call, but holds every attempt: the body has no header buffer to outgrow, so maxAttemptsHeader does not apply.
func (s *sseSink) writeAttempts(res *CallResult) {
	if !res.Attempts {
		return
	}
	v := attemptsValue(res.Rows)
	if v == "" {
		return
	}
	if _, err := fmt.Fprintf(s.w, ": %s %s\n\n", streamAttemptsComment, v); err == nil {
		_ = s.rc.Flush()
	}
}

// write sends one event and flushes it.
func (s *sseSink) write(data []byte) error {
	if _, err := fmt.Fprintf(s.w, "data: %s\n\n", data); err != nil {
		return err
	}
	return s.rc.Flush()
}
