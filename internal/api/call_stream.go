// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// StreamStart is what a streamed answer's headers say. It is known when the first chunk with content is ready.
type StreamStart struct {
	CallID     string
	Resolved   *core.Resolved
	Vendor     string
	FellBack   bool   // an earlier attempt of this call failed
	ResponseID string // the vendor's response id, or "chatcmpl-" + CallID when it sent none

	Cache core.CacheLookup  // the response cache's answer, for X-Bobr-Cache and its reason; never a hit
	Trace core.TraceContext // the call's trace context, for X-Bobr-Trace-Id
}

// StreamSink receives a streamed answer. It is format-neutral: the OpenAI route's sink writes OpenAI chunks,
// and another inbound format writes its own.
type StreamSink interface {
	// Begin is called once, before the first chunk: write the status and the headers.
	Begin(s StreamStart) error
	// Chunk writes one chunk and flushes it. An error means the caller is gone.
	Chunk(c *core.Chunk) error
}

// streamResult is what one streamed attempt ended with.
type streamResult struct {
	Usage     core.Usage        // the last usage the vendor sent; zero when it sent none
	Err       *core.VendorError // nil when the stream ended well
	Committed bool              // Begin ran
	TTFT      time.Duration     // from the attempt's start to its first content
	Response  *core.Response    // the assembled answer when the stream ended well, else nil
}

// streamedCall is one tool call of a streamed answer while its fragments arrive.
type streamedCall struct {
	id, name string
	args     strings.Builder
}

// The causes that end a streamed attempt's context besides the call's own.
var (
	errNoContent = errors.New("no content within the route vendor's timeout_ms")
	errIdle      = errors.New("the stream sent nothing for the idle timeout")
)

// defaultStreamIdle is the idle timeout when Parts.StreamIdleTimeout is 0.
const defaultStreamIdle = 60 * time.Second

// sendStream runs one streamed attempt on ad. ctx is the attempt's context from the router, call the call's own.
// It returns when the stream has ended.
//
// Chunks with no content (a role, reasoning, usage only) are held until the first chunk with content (text or
// a tool call delta). That chunk commits the attempt: sink.Begin, then the held chunks and every later one go to
// sink.Chunk in order. A failure before it leaves the attempt uncommitted, so the router may try another vendor.
// Until commit, the route vendor's timeout_ms bounds the attempt; after it only the call's deadline does. The
// router's own deadline on ctx is dropped, so a long answer is never cut at timeout_ms. At most the idle timeout
// passes between two chunks.
func (a *API) sendStream(ctx, call context.Context, ad core.Adapter, t core.Target, req *core.Request, sink StreamSink, start StreamStart) (out streamResult) {
	began := time.Now()
	sctx, cancel := context.WithCancelCause(context.WithoutCancel(ctx))
	defer cancel(nil)
	stopCall := context.AfterFunc(call, func() { cancel(context.Cause(call)) })
	defer stopCall()
	var noContent *time.Timer
	if t.Route.TimeoutMS > 0 {
		noContent = time.AfterFunc(time.Duration(t.Route.TimeoutMS)*time.Millisecond, func() { cancel(errNoContent) })
		defer noContent.Stop()
	}
	idle := a.p.StreamIdleTimeout
	if idle <= 0 {
		idle = defaultStreamIdle
	}
	idleTimer := time.AfterFunc(idle, func() { cancel(errIdle) })
	defer idleTimer.Stop()

	// What the stream said so far.
	var (
		id, model, finish string
		text              strings.Builder
		usage             core.Usage
		held              []*core.Chunk
		calls             = map[int]*streamedCall{} // by ToolCallDelta.Index
	)
	gone := func() *core.VendorError {
		return &core.VendorError{Kind: core.ErrCanceled, Message: "bobr: the caller went away"}
	}

	st, err := ad.ChatStream(sctx, t, req)
	var ve *core.VendorError
	switch {
	case err == nil && st == nil:
		out.Err = &core.VendorError{Kind: core.ErrServer, Message: "bobr: the adapter returned no stream"}
	case err == nil:
		defer st.Close()
	case errors.As(err, &ve) && ve != nil:
		out.Err = ve
	case errors.Is(err, core.ErrUnsupported):
		out.Err = &core.VendorError{Kind: core.ErrServer, Message: "bobr: adapter " + ad.Name() + " cannot stream yet"}
	default:
		out.Err = &core.VendorError{Kind: core.ErrServer, Message: "bobr: " + err.Error()}
	}

	for out.Err == nil {
		c, err := st.Next(sctx)
		idleTimer.Reset(idle)
		if err == io.EOF {
			break
		}
		if err != nil {
			if errors.As(err, &ve) && ve != nil {
				out.Err = ve
			} else {
				out.Err = &core.VendorError{Kind: core.ErrServer, Message: "bobr: " + err.Error()}
			}
			break
		}
		if c == nil {
			continue
		}
		if id == "" {
			id = c.ID
		}
		if model == "" {
			model = c.VendorModel
		}
		for _, p := range c.Content {
			if p.Type == core.PartText {
				text.WriteString(p.Text)
			}
		}
		for _, d := range c.ToolCalls {
			sc := calls[d.Index]
			if sc == nil {
				sc = &streamedCall{}
				calls[d.Index] = sc
			}
			if sc.id == "" {
				sc.id = d.ID
			}
			if sc.name == "" {
				sc.name = d.Name
			}
			sc.args.WriteString(d.Arguments)
		}
		if c.FinishReason != "" {
			finish = c.FinishReason
		}
		if c.Usage != nil {
			usage = *c.Usage
		}
		if !out.Committed {
			if !chunkHasContent(c) {
				held = append(held, c)
				continue
			}
			// Stop reports false when the timer has fired: timeout_ms passed before this content came.
			if noContent != nil && !noContent.Stop() {
				out.Err = streamTimeoutError(errNoContent, idle)
				break
			}
			start.ResponseID = id
			if start.ResponseID == "" {
				start.ResponseID = "chatcmpl-" + start.CallID
			}
			err := sink.Begin(start)
			out.Committed, out.TTFT = true, time.Since(began)
			if err != nil {
				out.Err = gone()
				break
			}
			for _, h := range held {
				if err := sink.Chunk(h); err != nil {
					out.Err = gone()
					break
				}
			}
			held = nil
			if out.Err != nil {
				break
			}
		}
		if err := sink.Chunk(c); err != nil {
			out.Err = gone()
		}
	}

	// A failure while the attempt's context had ended is reported by why it ended.
	if out.Err != nil && sctx.Err() != nil {
		out.Err = streamTimeoutError(context.Cause(sctx), idle)
	}
	if out.Err == nil && !out.Committed {
		if finish == "content_filter" {
			out.Err = &core.VendorError{Kind: core.ErrRefused, HTTPStatus: 200, Message: "the vendor refused to answer"}
		} else {
			out.Err = &core.VendorError{Kind: core.ErrEmptyOutput, HTTPStatus: 200, Message: "the vendor's stream had no content"}
		}
	}
	out.Usage = usage
	if out.Err == nil {
		if id == "" {
			id = "chatcmpl-" + start.CallID
		}
		if finish == "" {
			finish = "stop"
		}
		out.Response = &core.Response{ID: id, VendorModel: model, FinishReason: finish, Usage: usage}
		if s := text.String(); s != "" {
			out.Response.Content = []core.ContentPart{{Type: core.PartText, Text: s}}
		}
		out.Response.ToolCalls = assembleToolCalls(calls)
	}
	return out
}

// assembleToolCalls turns the kept fragments into tool calls in Index order. Arguments that are empty are {}.
// Arguments that are not JSON are kept as a JSON string: the stream has already gone to the caller, and the
// answer must still marshal for capture.
func assembleToolCalls(calls map[int]*streamedCall) []core.ToolCall {
	if len(calls) == 0 {
		return nil
	}
	out := make([]core.ToolCall, 0, len(calls))
	for _, i := range slices.Sorted(maps.Keys(calls)) {
		sc := calls[i]
		args := json.RawMessage(sc.args.String())
		switch {
		case len(strings.TrimSpace(string(args))) == 0:
			args = json.RawMessage("{}")
		case !json.Valid(args):
			args, _ = json.Marshal(string(args))
		}
		out = append(out, core.ToolCall{ID: sc.id, Name: sc.name, Arguments: args})
	}
	return out
}

// streamTimeoutError is the error of a streamed attempt whose context ended with cause.
func streamTimeoutError(cause error, idle time.Duration) *core.VendorError {
	switch {
	case errors.Is(cause, errNoContent):
		return &core.VendorError{Kind: core.ErrTimeout, Message: "bobr: no content within the route vendor's timeout_ms"}
	case errors.Is(cause, errIdle):
		return &core.VendorError{Kind: core.ErrTimeout, Message: "bobr: the stream sent nothing for " + idle.String()}
	case errors.Is(cause, context.DeadlineExceeded):
		return &core.VendorError{Kind: core.ErrTimeout, Message: "bobr: the call's deadline passed"}
	}
	return &core.VendorError{Kind: core.ErrCanceled, Message: "bobr: the caller went away"}
}

// chunkHasContent reports whether c has a text part with text or a tool call delta.
func chunkHasContent(c *core.Chunk) bool {
	if len(c.ToolCalls) > 0 {
		return true
	}
	for _, p := range c.Content {
		if p.Type == core.PartText && p.Text != "" {
			return true
		}
	}
	return false
}
