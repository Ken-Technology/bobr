// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/adapter/base"
	"github.com/Ken-Technology/bobr/internal/core"
)

// StreamStart is what a streamed answer's headers say. It is known when the first chunk with content is ready.
type StreamStart struct {
	CallID     string
	Resolved   *core.Resolved
	Vendor     string
	FellBack   bool   // an earlier attempt of this call failed
	ResponseID string // the vendor's response id, or "chatcmpl-" + CallID when it sent none

	Trace  core.TraceContext // the call's trace context
	Cache  core.CacheLookup  // the response cache's answer for the call
	Budget *core.BudgetMark  // the committed attempt's budget mark; nil for none

	ThinkingCaller   core.ThinkingLevel // as CallResult.ThinkingCaller
	ThinkingRegistry core.ThinkingLevel // as CallResult.ThinkingRegistry

	RateWait  time.Duration       // as CallResult.RateWait
	RateLimit *core.RateLimitMark // as CallResult.RateLimit
	Renamed   []string            // as CallResult.Renamed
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
	Usage     core.Usage        // every usage the vendor sent, merged by mergeUsage; zero when it sent none
	Err       *core.VendorError // nil when the stream ended well
	Committed bool              // Begin ran
	TTFT      time.Duration     // from the attempt's start to its first content
	Response  *core.Response    // the assembled answer when the stream ended well, else nil

	FirstChunkAt time.Time // when Begin ran; zero when the attempt never committed
}

// streamLimits are a call's own bounds on each streamed attempt; 0 means none.
type streamLimits struct {
	FirstToken time.Duration // X-Bobr-First-Token-Deadline-Ms
	Idle       time.Duration // X-Bobr-Idle-Deadline-Ms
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

// errFirstToken ends an attempt that sent no content within the caller's first-token deadline.
var errFirstToken = errors.New("no content within " + core.HeaderFirstTokenDeadline)

// errRouteFirstToken ends an attempt that sent no output, reasoning included, within the route vendor's
// first_token_ms.
var errRouteFirstToken = errors.New("no output within the route vendor's first_token_ms")

// errRouteFirstAnswer ends an attempt that sent no text or tool call delta, reasoning or not, within the route
// vendor's first_answer_ms.
var errRouteFirstAnswer = errors.New("no answer within the route vendor's first_answer_ms")

// routeIdle names the route vendor's idle_ms in the error of a stream it ended.
const routeIdle = "the route vendor's idle_ms"

// defaultStreamIdle is the idle timeout when Parts.StreamIdleTimeout is 0.
const defaultStreamIdle = 60 * time.Second

// sendStream runs one streamed attempt on ad. ctx is the attempt's context from the router, call the call's own.
// It returns when the stream has ended.
//
// Chunks with no content (a role, reasoning, usage only) are held until the first chunk with content (text or
// a tool call delta). That chunk commits the attempt: sink.Begin, then the held chunks and every later one go to
// sink.Chunk in order. A failure before it leaves the attempt uncommitted, so the router may try another vendor.
// Until commit, the shortest of the route vendor's timeout_ms and first_answer_ms, the call's first-token deadline and
// the route's reserve for its last tier (core.ReserveAt) bounds the attempt; after it only the call's deadline does. The
// router's own deadline on ctx is dropped, so a long answer is never cut at timeout_ms or at the reserve. The
// server's idle timeout bounds every wait for a chunk, the first included: that
// wait starts before ChatStream, which waits on the vendor too. The call's idle deadline, when shorter, bounds each
// gap between two chunks, so it starts at the vendor's first one.
//
// The route vendor's first_token_ms and idle_ms turn on the vendor's first output: content or reasoning text, since
// a vendor that streams its reasoning is working. first_token_ms, when shorter than the bounds above, bounds the
// wait for that output, so it only cuts an attempt that sent none (FirstToken). From that output on, idle_ms, when
// shorter than the other idle bounds, bounds each gap. Neither moves the commit: a gap after reasoning, before any
// content, fails the attempt uncommitted, as timeout_ms does, so the route's rules pick what runs next. The route
// vendor's first_answer_ms, unlike first_token_ms, does not end at reasoning: it bounds the wait for the first
// content, as timeout_ms does for a stream, so a vendor that streams only reasoning past it is cut. Its cut says so
// (FirstAnswer), and one after reasoning also says the vendor was thinking (Thinking).
//
// A stream that ends on an error after the vendor's first output, committed or not, was billed for what the vendor
// streamed, though an OpenAI-format vendor reports usage only in its last chunk: its usage is estimated
// (estimateBroken). One that reached its end keeps the usage the vendor reported.
//
// A finish reason that says the answer failed (core.FailedFinish) is bad_output: uncommitted, the router may try
// another vendor; after commit the caller's stream ends with its error event, never with a finish reason.
//
// A panic in the adapter's stream or in the sink ends the attempt as a server_error, committed or not, so the
// attempt's row is written and the inbound route ends the stream with its error event. Only the panic's type and
// the stack are logged: its value might hold request or answer text.
func (a *API) sendStream(ctx, call context.Context, ad core.Adapter, t core.Target, req *core.Request, sink StreamSink,
	start StreamStart, lim streamLimits) (out streamResult) {
	began := time.Now()
	sctx, cancel := context.WithCancelCause(context.WithoutCancel(ctx))
	defer cancel(nil)
	stopCall := context.AfterFunc(call, func() { cancel(context.Cause(call)) })
	defer stopCall()
	var noContent *time.Timer
	first, firstCause := routeTimeout(t.Route.TimeoutMS), errNoContent
	if fa := routeTimeout(t.Route.FirstAnswerMS); fa > 0 && (first <= 0 || fa < first) {
		first, firstCause = fa, errRouteFirstAnswer
	}
	if lim.FirstToken > 0 && (first <= 0 || lim.FirstToken < first) {
		first, firstCause = lim.FirstToken, errFirstToken
	}
	if at, ok := core.ReserveAt(ctx); ok { // the route's reserve for its last tier, from the deadline dropped above
		if d := max(time.Until(at), time.Nanosecond); first <= 0 || d < first {
			first, firstCause = d, core.ErrReserve
		}
	}
	if first > 0 {
		noContent = time.AfterFunc(first, func() { cancel(firstCause) })
		defer noContent.Stop()
	}
	var noOutput *time.Timer // the route vendor's first_token_ms, when it ends the wait before the bounds above can
	if ft := routeTimeout(t.Route.FirstTokenMS); ft > 0 && (first <= 0 || ft < first) {
		noOutput = time.AfterFunc(ft, func() { cancel(errRouteFirstToken) })
		defer noOutput.Stop()
	}
	idle := a.p.StreamIdleTimeout
	if idle <= 0 {
		idle = defaultStreamIdle
	}
	idleTimer := time.AfterFunc(idle, func() { cancel(errIdle) })
	defer idleTimer.Stop()
	idleFrom := "" // what set the idle bound when not the server: the call's idle deadline or the route vendor's idle_ms

	// What the stream said so far.
	var (
		id, model, finish string
		text              strings.Builder
		thinking          int               // the bytes of thinking text
		output            bool              // the vendor sent content or reasoning text
		ended             bool              // the vendor's stream reached its end (io.EOF)
		failed            *core.VendorError // the vendor ended its answer as failed (core.FailedFinish)
		usage             core.Usage
		held              []*core.Chunk
		calls             = map[int]*streamedCall{} // by ToolCallDelta.Index
	)
	gone := func() *core.VendorError {
		return &core.VendorError{Kind: core.ErrCanceled, Message: "bobr: the caller went away"}
	}
	// Runs after the recover below, so a panic after the first output is estimated too.
	defer func() {
		if out.Err != nil && (out.Committed || output) && !ended {
			streamed := text.Len() + thinking
			for _, sc := range calls {
				streamed += sc.args.Len()
			}
			estimateBroken(&out.Usage, inputTokens(req), streamed)
		}
	}()
	defer func() {
		if v := recover(); v != nil {
			a.p.Log.Error("panic", "call_id", start.CallID, "vendor", t.Vendor, "type", fmt.Sprintf("%T", v), "stack", string(debug.Stack()))
			out.Err, out.Usage, out.Response = &core.VendorError{Kind: core.ErrServer, Message: "bobr: the attempt panicked"}, usage, nil
		}
	}()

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

	for waits := 0; out.Err == nil; waits++ {
		// Only the wait on the vendor counts toward the idle timeout, never the time the sink takes to write.
		// The first wait goes on from before ChatStream.
		if waits > 0 {
			idleTimer.Reset(idle)
		}
		c, err := st.Next(sctx)
		idleTimer.Stop()
		if err == nil && lim.Idle > 0 && lim.Idle < idle {
			idle, idleFrom = lim.Idle, core.HeaderIdleDeadline // the gap between two chunks: it starts at the vendor's first one
		}
		if err == io.EOF {
			ended = true
			break
		}
		if err != nil && failed != nil {
			break // only the usage was left to read: the answer had failed already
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
			switch p.Type {
			case core.PartText:
				text.WriteString(p.Text)
			case core.PartThinking:
				thinking += len(p.Text)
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
			mergeUsage(&usage, *c.Usage)
		}
		if failed == nil {
			failed = core.FailedFinish(c.FinishReason)
		}
		if failed != nil {
			continue // the caller sees no finish: the stream is read to its end for the usage alone
		}
		if !output && (text.Len() > 0 || thinking > 0 || len(calls) > 0) {
			output = true
			// Stop reports false when the timer has fired: first_token_ms passed before this output came.
			if noOutput != nil && !noOutput.Stop() {
				out.Err = streamTimeoutError(errRouteFirstToken, idle)
				break
			}
			if ri := routeTimeout(t.Route.IdleMS); ri > 0 && ri < idle {
				idle, idleFrom = ri, routeIdle // each gap from here, before the first content too
			}
		}
		if !out.Committed {
			if !chunkHasContent(c) {
				// A chunk with nothing a sink uses is not held: a vendor may send empty deltas for minutes.
				if len(c.Content) == 0 && len(c.ToolCalls) == 0 && c.FinishReason == "" && c.Usage == nil {
					continue
				}
				held = append(held, c)
				continue
			}
			// Stop reports false when the timer has fired: the first-content bound passed before this content came.
			if noContent != nil && !noContent.Stop() {
				out.Err = streamTimeoutError(firstCause, idle)
				out.Err.Thinking = errors.Is(firstCause, errRouteFirstAnswer) && thinking > 0
				break
			}
			start.ResponseID = id
			if start.ResponseID == "" {
				start.ResponseID = "chatcmpl-" + start.CallID
			}
			err := sink.Begin(start)
			out.Committed, out.TTFT, out.FirstChunkAt = true, time.Since(began), a.p.Clock.Now()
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
		cause := context.Cause(sctx)
		out.Err = streamTimeoutError(cause, idle)
		if idleFrom != "" && errors.Is(cause, errIdle) {
			out.Err.Message += " (" + idleFrom + ")"
		}
		// A cut that came with the first output, as the timer fired, does not say the vendor sent none.
		out.Err.FirstToken = errors.Is(cause, errRouteFirstToken) && !output
		out.Err.Thinking = errors.Is(cause, errRouteFirstAnswer) && thinking > 0
	}
	if out.Err == nil {
		out.Err = failed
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

// estimateBroken raises the usage of a stream that broke after the vendor's first output, committed or not (a cut
// after reasoning, before the first text, included), to what bobr counts: the prompt's tokens, input and cache reads
// and writes together, to at least inputTokens of the request, and output tokens, reasoning included, to at least
// the streamed text, thinking and tool arguments (streamed bytes) over 4. The vendor billed what it streamed, but an
// OpenAI-format vendor reports usage only in its last chunk, so without this the row would cost nothing. Only the
// part of the prompt no count holds is added, to the input: Anthropic reports the cached part apart, at the stream's
// start, and it is not billed again at the input rate. A raised count sets UnitsCounted, so the row's cost source is
// estimate; counts the vendor sent that are higher stay.
func estimateBroken(u *core.Usage, input, streamed int) {
	raised := false
	have := u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens + u.CacheWriteLongTokens
	if n := int64(input); have < n {
		u.InputTokens, raised = u.InputTokens+n-have, true
	}
	if n := base.TokensFromBytes(streamed); u.OutputTokens+u.ReasoningTokens < n {
		u.OutputTokens, raised = n-u.ReasoningTokens, true
	}
	u.UnitsCounted = u.UnitsCounted || raised
}

// mergeUsage folds one chunk's usage into a stream's: each count keeps the higher of the two, so a vendor that
// reports the input early (Anthropic at message_start) and the totals at the end counts each token once, and a
// stream that ends early keeps what was reported. The vendor's cost, its usage object and the unit kind are the
// last ones sent, and each fact the last value sent for its key. A usage bobr counted (UnitsCounted) marks the
// stream's as counted.
func mergeUsage(u *core.Usage, c core.Usage) {
	u.UnitsCounted = u.UnitsCounted || c.UnitsCounted
	u.InputTokens = max(u.InputTokens, c.InputTokens)
	u.CacheReadTokens = max(u.CacheReadTokens, c.CacheReadTokens)
	u.CacheWriteTokens = max(u.CacheWriteTokens, c.CacheWriteTokens)
	u.CacheWriteLongTokens = max(u.CacheWriteLongTokens, c.CacheWriteLongTokens)
	u.ReasoningTokens = max(u.ReasoningTokens, c.ReasoningTokens)
	u.OutputTokens = max(u.OutputTokens, c.OutputTokens)
	u.Units = max(u.Units, c.Units)
	u.AudioInputTokens = max(u.AudioInputTokens, c.AudioInputTokens)
	u.ImageInputTokens = max(u.ImageInputTokens, c.ImageInputTokens)
	u.AudioOutputTokens = max(u.AudioOutputTokens, c.AudioOutputTokens)
	u.ImageOutputTokens = max(u.ImageOutputTokens, c.ImageOutputTokens)
	if c.VendorCostUSD != nil {
		cost := *c.VendorCostUSD
		u.VendorCostUSD = &cost
	}
	if len(c.Raw) > 0 {
		u.Raw = c.Raw
	}
	if c.UnitKind != "" {
		u.UnitKind = c.UnitKind
	}
	if len(c.Facts) > 0 {
		facts := maps.Clone(u.Facts) // never the map of a chunk the sink holds
		if facts == nil {
			facts = map[string]string{}
		}
		maps.Copy(facts, c.Facts)
		u.Facts = facts
	}
}

// replayStream sends a stored answer to sink as a stream: Begin, one chunk with its content and its tool
// calls (each a ToolCallDelta with Index i and the whole arguments), then one chunk with its finish reason
// and usage. It returns when the chunks went out, with the time Begin ran, or the sink's first error.
func replayStream(sink StreamSink, start StreamStart, resp *core.Response, now func() time.Time) (firstChunkAt time.Time, err error) {
	if err := sink.Begin(start); err != nil {
		return time.Time{}, err
	}
	firstChunkAt = now()
	c := &core.Chunk{ID: resp.ID, VendorModel: resp.VendorModel, Content: resp.Content}
	for i, tc := range resp.ToolCalls {
		c.ToolCalls = append(c.ToolCalls, core.ToolCallDelta{Index: i, ID: tc.ID, Name: tc.Name, Arguments: string(tc.Arguments)})
	}
	if err := sink.Chunk(c); err != nil {
		return firstChunkAt, err
	}
	usage := resp.Usage
	return firstChunkAt, sink.Chunk(&core.Chunk{ID: resp.ID, VendorModel: resp.VendorModel, FinishReason: resp.FinishReason, Usage: &usage})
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

// routeTimeout is a route vendor's timeout_ms as a Duration. It is capped first, in 64 bits on every platform:
// a larger value would wrap to a Duration that is negative, which would drop the bound, or far too short.
func routeTimeout(ms int) time.Duration {
	return time.Duration(min(int64(ms), math.MaxInt64/int64(time.Millisecond))) * time.Millisecond
}

// streamTimeoutError is the error of a streamed attempt whose context ended with cause.
func streamTimeoutError(cause error, idle time.Duration) *core.VendorError {
	switch {
	case errors.Is(cause, errNoContent):
		return &core.VendorError{Kind: core.ErrTimeout, Message: "bobr: no content within the route vendor's timeout_ms"}
	case errors.Is(cause, errFirstToken):
		return &core.VendorError{Kind: core.ErrTimeout, Message: "bobr: no content within " + core.HeaderFirstTokenDeadline}
	case errors.Is(cause, errRouteFirstToken):
		return &core.VendorError{Kind: core.ErrTimeout, Message: "bobr: no output within the route vendor's first_token_ms"}
	case errors.Is(cause, errRouteFirstAnswer):
		return &core.VendorError{Kind: core.ErrTimeout, FirstAnswer: true, Message: "bobr: no answer within the route vendor's first_answer_ms"}
	case errors.Is(cause, errIdle):
		return &core.VendorError{Kind: core.ErrTimeout, Message: "bobr: the stream sent nothing for " + idle.String()}
	case errors.Is(cause, core.ErrReserve):
		return &core.VendorError{Kind: core.ErrTimeout, Reserve: true, Message: core.ErrReserve.Error()}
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
