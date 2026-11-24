// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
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
func (a *API) chatCompletionsStream(w http.ResponseWriter, r *http.Request, in CallInput) {
	var opts struct {
		IncludeUsage bool `json:"include_usage"`
	}
	s := &sseSink{w: w, rc: http.NewResponseController(w), created: a.p.Clock.Now().Unix()}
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
		_ = s.write([]byte("[DONE]"))
		w.Header().Set(core.HeaderOverheadMS, strconv.FormatInt(res.Overhead.Milliseconds(), 10)) // a trailer: Begin declared it
		return
	}
	// The stream has started: the error goes in the stream, and its row is the committed attempt's.
	var e openAIError
	status, code := callErrorStatus(res.Err)
	e.Error.Message, e.Error.Type, e.Error.Code = callErrorMessage(res), "server_error", code
	if status == http.StatusInternalServerError {
		a.p.Log.Error("call failed", "call_id", res.CallID, "err", res.Err)
		e.Error.Message = "internal error; the server log has the details"
	}
	b, _ := json.Marshal(e)
	_ = s.write(b)
	w.Header().Set(core.HeaderOverheadMS, strconv.FormatInt(res.Overhead.Milliseconds(), 10))
}

// sseSink writes OpenAI chunks as server-sent events.
type sseSink struct {
	w            http.ResponseWriter
	rc           *http.ResponseController
	includeUsage bool
	created      int64
	id, model    string      // the response id and the model every chunk names
	began        bool        // Begin ran: the status and the headers have gone out
	roleSent     bool        // a chunk has gone out, with "role": "assistant"
	usage        *core.Usage // the last usage a chunk carried
}

var _ StreamSink = (*sseSink)(nil)

// Begin writes the call headers (the trace, cache, budget and thinking override headers among them), 200 and
// the event-stream headers, and flushes them. X-Bobr-Cost and X-Bobr-Overhead-Ms are left out: neither is
// known before the stream ends. The overhead is declared as a trailer instead.
func (s *sseSink) Begin(st StreamStart) error {
	s.began = true
	setCallHeaders(s.w, &CallResult{CallID: st.CallID, Resolved: st.Resolved, Vendor: st.Vendor, FellBack: st.FellBack,
		Trace: st.Trace, Cache: st.Cache, Budget: st.Budget, ThinkingCaller: st.ThinkingCaller, ThinkingRegistry: st.ThinkingRegistry})
	h := s.w.Header()
	h.Del(core.HeaderCost)
	h.Del(core.HeaderOverheadMS)
	h.Set("Trailer", core.HeaderOverheadMS)
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	s.w.WriteHeader(http.StatusOK)
	s.id = st.ResponseID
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

// write sends one event and flushes it.
func (s *sseSink) write(data []byte) error {
	if _, err := fmt.Fprintf(s.w, "data: %s\n\n", data); err != nil {
		return err
	}
	return s.rc.Flush()
}
