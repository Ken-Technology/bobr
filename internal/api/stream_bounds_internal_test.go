// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"log/slog"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/pricing"
)

// hangAdapter streams its chunks, then waits on the vendor until the attempt's context ends, as
// a vendor that stops sending does. Each stream runs a reader goroutine that ends only with the context, as an
// HTTP transport's does, and the adapter records that the wait saw the context end and that the stream was closed.
type hangAdapter struct {
	core.Adapter
	chunks   []*core.Chunk
	canceled atomic.Bool
	closed   atomic.Bool
	readers  sync.WaitGroup
}

func (*hangAdapter) Name() string { return "fake" }

func (a *hangAdapter) ChatStream(ctx context.Context, _ core.Target, _ *core.Request) (core.Stream, error) {
	a.readers.Go(func() { <-ctx.Done() })
	return &hangStream{a: a}, nil
}

type hangStream struct {
	a    *hangAdapter
	next int
}

func (s *hangStream) Next(ctx context.Context) (*core.Chunk, error) {
	if s.next < len(s.a.chunks) {
		s.next++
		return s.a.chunks[s.next-1], nil
	}
	<-ctx.Done()
	s.a.canceled.Store(true)
	return nil, ctx.Err()
}

func (s *hangStream) Close() error {
	s.a.closed.Store(true)
	return nil
}

// streamBounded runs one streamed attempt on ad to a target with route vendor rv, with the call's limits lim and a
// server idle timeout of a minute.
func streamBounded(ad core.Adapter, rv core.RouteVendor, lim streamLimits) (streamResult, *slowSink) {
	a := New(Parts{Log: slog.New(slog.DiscardHandler), Clock: fixedClock{}, Ledger: &rows{}, StreamIdleTimeout: time.Minute})
	ctx := context.Background()
	sink := &slowSink{}
	return a.sendStream(ctx, ctx, ad, core.Target{Route: rv}, &core.Request{}, sink, StreamStart{CallID: core.NewID()}, lim), sink
}

// waitGroupDone reports whether wg is done within d.
func waitGroupDone(wg *sync.WaitGroup, d time.Duration) bool {
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
		return true
	case <-time.After(d):
		return false
	}
}

// A vendor that sends no output within the route vendor's first_token_ms loses the attempt uncommitted, so the
// router may try the next vendor: the vendor's request is canceled and its stream closed, no goroutine of it is left,
// nothing went to the caller, and the usage is only what the vendor reported, with no estimate of tokens it never sent.
// The cut says the vendor sent nothing (FirstToken), so it counts toward the circuit.
func TestStreamFirstTokenMSCancelsTheVendor(t *testing.T) {
	ad := &hangAdapter{chunks: []*core.Chunk{
		{ID: "r1", Content: []core.ContentPart{{Type: core.PartText, Text: ""}}},     // a role chunk: no content
		{Usage: &core.Usage{InputTokens: 7}},                                         // the input, as Anthropic sends it at message_start
		{Content: []core.ContentPart{{Type: core.PartThinking, Signature: "sig-1"}}}, // a reasoning block's signature: no reasoning text
	}}
	start := time.Now()
	out, sink := streamBounded(ad, core.RouteVendor{FirstTokenMS: 100}, streamLimits{})
	if took := time.Since(start); took < 100*time.Millisecond || took > time.Second {
		t.Fatalf("the attempt took %v, want about 100ms", took)
	}
	if out.Err == nil || out.Err.Kind != core.ErrTimeout || out.Err.Message != "bobr: no output within the route vendor's first_token_ms" ||
		!out.Err.FirstToken || out.Committed || out.Response != nil || out.TTFT != 0 {
		t.Fatalf("result %+v, err %+v; want an uncommitted first_token_ms timeout", out, out.Err)
	}
	if u := out.Usage; u.InputTokens != 7 || u.OutputTokens != 0 || u.UnitsCounted {
		t.Fatalf("usage %+v, want the 7 input tokens the vendor reported and nothing estimated", u)
	}
	if !ad.canceled.Load() || !ad.closed.Load() {
		t.Fatalf("the vendor's wait saw a cancel: %v; the stream was closed: %v", ad.canceled.Load(), ad.closed.Load())
	}
	if !waitGroupDone(&ad.readers, 2*time.Second) {
		t.Fatal("the vendor stream's reader goroutine is still running after the attempt ended")
	}
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if len(sink.got) != 0 {
		t.Fatalf("the caller got %d chunks", len(sink.got))
	}
}

// Many attempts cut at first_token_ms leave no goroutine behind: each one's context ends, so does its reader.
func TestStreamFirstTokenMSLeavesNoGoroutine(t *testing.T) {
	ad := &hangAdapter{}
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() {
			if out, _ := streamBounded(ad, core.RouteVendor{FirstTokenMS: 20}, streamLimits{}); out.Err == nil || out.Err.Kind != core.ErrTimeout {
				t.Errorf("err %+v, want a timeout", out.Err)
			}
		})
	}
	if !waitGroupDone(&wg, 10*time.Second) {
		t.Fatal("the attempts did not end")
	}
	if !waitGroupDone(&ad.readers, 2*time.Second) {
		t.Fatal("a vendor stream's reader goroutine is still running after its attempt ended")
	}
}

// A vendor whose first content comes within first_token_ms keeps the attempt, however long the answer then takes:
// the bound ends at the first content.
func TestStreamFirstTokenMSEndsAtTheFirstContent(t *testing.T) {
	ad := &pauseAdapter{chunks: []*core.Chunk{{ID: "r1", Content: textParts("one")}, {Content: textParts(" two")}, {FinishReason: "stop"}},
		pause: 250 * time.Millisecond, before: 1}
	out, _ := streamBounded(ad, core.RouteVendor{FirstTokenMS: 100}, streamLimits{})
	if out.Err != nil || !out.Committed || out.Response == nil || out.Response.Content[0].Text != "one two" {
		t.Fatalf("err %+v, response %+v", out.Err, out.Response)
	}
}

// The shortest first-content bound ends the attempt and names itself: first_token_ms, the call's
// X-Bobr-First-Token-Deadline-Ms or timeout_ms (shorter than first_token_ms only once a retry budget cut it).
func TestStreamShortestFirstBoundWins(t *testing.T) {
	for name, c := range map[string]struct {
		rv   core.RouteVendor
		lim  streamLimits
		want string
	}{
		"first_token_ms":         {core.RouteVendor{FirstTokenMS: 50, TimeoutMS: 400}, streamLimits{FirstToken: 400 * time.Millisecond}, "bobr: no output within the route vendor's first_token_ms"},
		"the call's deadline":    {core.RouteVendor{FirstTokenMS: 400}, streamLimits{FirstToken: 50 * time.Millisecond}, "bobr: no content within " + core.HeaderFirstTokenDeadline},
		"a timeout_ms cut short": {core.RouteVendor{FirstTokenMS: 400, TimeoutMS: 50}, streamLimits{}, "bobr: no content within the route vendor's timeout_ms"},
		"first_answer_ms":        {core.RouteVendor{FirstAnswerMS: 50, TimeoutMS: 400}, streamLimits{FirstToken: 400 * time.Millisecond}, firstAnswerCut},
		// A first_token_ms stored at or above first_answer_ms, past the write check, never ends the wait first.
		"first_answer_ms under a stored first_token_ms": {core.RouteVendor{FirstTokenMS: 400, FirstAnswerMS: 50}, streamLimits{}, firstAnswerCut},
		"the call's deadline under first_answer_ms":     {core.RouteVendor{FirstAnswerMS: 400}, streamLimits{FirstToken: 50 * time.Millisecond}, "bobr: no content within " + core.HeaderFirstTokenDeadline},
		"timeout_ms under first_answer_ms":              {core.RouteVendor{FirstAnswerMS: 400, TimeoutMS: 50}, streamLimits{}, "bobr: no content within the route vendor's timeout_ms"},
	} {
		start := time.Now()
		out, _ := streamBounded(&hangAdapter{}, c.rv, c.lim)
		if took := time.Since(start); took > 300*time.Millisecond {
			t.Errorf("%s: the attempt took %v", name, took)
		}
		if out.Err == nil || out.Err.Kind != core.ErrTimeout || out.Err.Message != c.want || out.Committed {
			t.Errorf("%s: err %+v, want %q", name, out.Err, c.want)
		}
	}
}

// After the first content, a gap longer than the route vendor's idle_ms ends the committed stream with a timeout
// that names it; the usage of what streamed is counted as for any stream that broke.
func TestStreamIdleMSAfterCommit(t *testing.T) {
	ad := &hangAdapter{chunks: []*core.Chunk{{ID: "r1", Content: textParts("one")}}}
	start := time.Now()
	out, sink := streamBounded(ad, core.RouteVendor{IdleMS: 100}, streamLimits{})
	if took := time.Since(start); took > time.Second {
		t.Fatalf("the stream took %v", took)
	}
	if out.Err == nil || out.Err.Kind != core.ErrTimeout || out.Err.Message != "bobr: the stream sent nothing for 100ms (the route vendor's idle_ms)" ||
		!out.Committed {
		t.Fatalf("err %+v, committed %v", out.Err, out.Committed)
	}
	if !ad.canceled.Load() || !ad.closed.Load() || !waitGroupDone(&ad.readers, 2*time.Second) {
		t.Fatalf("canceled %v, closed %v; want the vendor's request ended", ad.canceled.Load(), ad.closed.Load())
	}
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if len(sink.got) != 1 || sink.got[0].Content[0].Text != "one" {
		t.Fatalf("the caller got %d chunks, want the one with content", len(sink.got))
	}
}

// idle_ms bounds only the gaps after the first content: a vendor slower than it to start, or that pauses longer
// than it between a role chunk and its first content, still answers.
func TestStreamIdleMSSparesTheStart(t *testing.T) {
	chunks := []*core.Chunk{{ID: "r1"}, {Content: textParts("hi")}, {FinishReason: "stop"}}
	ad := slowAdapter{chunkAdapter: chunkAdapter{chunks: chunks}, open: 150 * time.Millisecond, first: 150 * time.Millisecond}
	out, _ := streamBounded(ad, core.RouteVendor{IdleMS: 50}, streamLimits{})
	if out.Err != nil || out.Response == nil || out.Response.Content[0].Text != "hi" {
		t.Fatalf("err %+v, response %+v", out.Err, out.Response)
	}
	paused := &pauseAdapter{chunks: chunks, pause: 150 * time.Millisecond, before: 1}
	if out, _ := streamBounded(paused, core.RouteVendor{IdleMS: 50}, streamLimits{}); out.Err != nil || out.Response == nil {
		t.Fatalf("a pause before the first content: err %+v", out.Err)
	}
}

// pauseAdapter streams its chunks with a pause before chunk number before.
type pauseAdapter struct {
	core.Adapter
	chunks []*core.Chunk
	pause  time.Duration
	before int
}

func (*pauseAdapter) Name() string { return "fake" }

func (a *pauseAdapter) ChatStream(context.Context, core.Target, *core.Request) (core.Stream, error) {
	return &pauseStream{chunkStream: chunkStream{chunks: a.chunks}, a: a}, nil
}

type pauseStream struct {
	chunkStream
	a *pauseAdapter
}

func (s *pauseStream) Next(ctx context.Context) (*core.Chunk, error) {
	if s.next == s.a.before {
		if err := sleepCtx(ctx, s.a.pause); err != nil {
			return nil, err
		}
	}
	return s.chunkStream.Next(ctx)
}

// The shorter of idle_ms and the call's X-Bobr-Idle-Deadline-Ms bounds the gaps after the first content, and the
// timeout names the one that ended the stream.
func TestStreamShorterIdleBoundWins(t *testing.T) {
	for name, c := range map[string]struct {
		rv   core.RouteVendor
		lim  streamLimits
		want string
	}{
		"idle_ms":             {core.RouteVendor{IdleMS: 60}, streamLimits{Idle: 400 * time.Millisecond}, "bobr: the stream sent nothing for 60ms (the route vendor's idle_ms)"},
		"the call's deadline": {core.RouteVendor{IdleMS: 400}, streamLimits{Idle: 60 * time.Millisecond}, "bobr: the stream sent nothing for 60ms (" + core.HeaderIdleDeadline + ")"},
	} {
		out, _ := streamBounded(&hangAdapter{chunks: []*core.Chunk{{ID: "r1", Content: textParts("one")}}}, c.rv, c.lim)
		if out.Err == nil || out.Err.Kind != core.ErrTimeout || out.Err.Message != c.want || !out.Committed {
			t.Errorf("%s: err %+v, want %q", name, out.Err, c.want)
		}
	}
}

func thinkingParts(s string) []core.ContentPart {
	return []core.ContentPart{{Type: core.PartThinking, Text: s}}
}

// gapAdapter streams its chunks with a wait of gap before each one, as a vendor that streams steadily does.
type gapAdapter struct {
	core.Adapter
	chunks []*core.Chunk
	gap    time.Duration
}

func (*gapAdapter) Name() string { return "fake" }

func (a *gapAdapter) ChatStream(context.Context, core.Target, *core.Request) (core.Stream, error) {
	return &gapStream{chunkStream: chunkStream{chunks: a.chunks}, gap: a.gap}, nil
}

type gapStream struct {
	chunkStream
	gap time.Duration
}

func (s *gapStream) Next(ctx context.Context) (*core.Chunk, error) {
	if err := sleepCtx(ctx, s.gap); err != nil {
		return nil, err
	}
	return s.chunkStream.Next(ctx)
}

// A vendor that streams its reasoning is working: reasoning past first_token_ms, with gaps under idle_ms, keeps the
// attempt. The first reasoning delta ends first_token_ms, but the attempt commits only at the first text, as a
// route with no bounds of its own does: the caller's stream starts there, held chunks first.
func TestStreamReasoningEndsFirstTokenMS(t *testing.T) {
	chunks := []*core.Chunk{{ID: "r1", Content: thinkingParts("Let me")}}
	for range 14 {
		chunks = append(chunks, &core.Chunk{Content: thinkingParts(" think.")})
	}
	chunks = append(chunks, &core.Chunk{Content: textParts("hi")}, &core.Chunk{FinishReason: "stop"})
	start := time.Now()
	out, sink := streamBounded(&gapAdapter{chunks: chunks, gap: 20 * time.Millisecond}, core.RouteVendor{FirstTokenMS: 150, IdleMS: 150}, streamLimits{})
	if took := time.Since(start); took < 300*time.Millisecond {
		t.Fatalf("the stream took %v, want its 17 chunks 20 ms apart", took)
	}
	if out.Err != nil || !out.Committed || out.Response == nil || out.Response.Content[0].Text != "hi" {
		t.Fatalf("err %+v, committed %v, response %+v", out.Err, out.Committed, out.Response)
	}
	if out.TTFT < 280*time.Millisecond {
		t.Fatalf("ttft %v, want the commit at the text after 15 reasoning deltas, not at the first one", out.TTFT)
	}
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if len(sink.got) != len(chunks) {
		t.Fatalf("the sink got %d chunks, want all %d", len(sink.got), len(chunks))
	}
}

// Reasoning ends only first_token_ms: timeout_ms, the call's first-token deadline and the reserve still bound the
// wait for the first content, as on a route with no bounds of its own.
func TestStreamReasoningLeavesTimeoutMS(t *testing.T) {
	ad := &hangAdapter{chunks: []*core.Chunk{{ID: "r1", Content: thinkingParts("Let me think.")}}}
	out, sink := streamBounded(ad, core.RouteVendor{FirstTokenMS: 50, TimeoutMS: 200}, streamLimits{})
	if out.Err == nil || out.Err.Kind != core.ErrTimeout || out.Err.Message != "bobr: no content within the route vendor's timeout_ms" ||
		out.Err.FirstToken || out.Committed {
		t.Fatalf("err %+v, committed %v; want the timeout_ms timeout, uncommitted", out.Err, out.Committed)
	}
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if len(sink.got) != 0 {
		t.Fatalf("the caller got %d chunks", len(sink.got))
	}
}

// After reasoning and before any content, a gap longer than idle_ms ends the attempt uncommitted, as timeout_ms
// does: nothing went to the caller, so the router may retry or try another vendor. It is an idle timeout, not a
// first-token cut, so it never counts toward the circuit as one.
func TestStreamIdleMSAfterReasoningIsUncommitted(t *testing.T) {
	ad := &hangAdapter{chunks: []*core.Chunk{{ID: "r1", Content: thinkingParts(strings.Repeat("a thought ", 40))}}}
	start := time.Now()
	out, sink := streamBounded(ad, core.RouteVendor{FirstTokenMS: 2000, IdleMS: 100}, streamLimits{})
	if took := time.Since(start); took > time.Second {
		t.Fatalf("the attempt took %v, want about 100ms", took)
	}
	if out.Err == nil || out.Err.Kind != core.ErrTimeout || out.Err.Message != "bobr: the stream sent nothing for 100ms (the route vendor's idle_ms)" ||
		out.Err.FirstToken || out.Committed || out.Response != nil {
		t.Fatalf("err %+v, committed %v; want an uncommitted idle_ms timeout", out.Err, out.Committed)
	}
	if !ad.canceled.Load() || !ad.closed.Load() || !waitGroupDone(&ad.readers, 2*time.Second) {
		t.Fatalf("canceled %v, closed %v; want the vendor's request ended", ad.canceled.Load(), ad.closed.Load())
	}
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if len(sink.got) != 0 {
		t.Fatalf("the caller got %d chunks", len(sink.got))
	}
}

// After reasoning and then text, a gap longer than idle_ms ends the committed stream with a timeout, and the usage
// counts what streamed, reasoning included, as for any stream that broke.
func TestStreamIdleMSAfterReasoningAndText(t *testing.T) {
	ad := &hangAdapter{chunks: []*core.Chunk{{ID: "r1", Content: thinkingParts(strings.Repeat("a thought ", 40))}, {Content: textParts("one")}}}
	out, sink := streamBounded(ad, core.RouteVendor{FirstTokenMS: 2000, IdleMS: 100}, streamLimits{})
	if out.Err == nil || out.Err.Kind != core.ErrTimeout || out.Err.Message != "bobr: the stream sent nothing for 100ms (the route vendor's idle_ms)" ||
		!out.Committed {
		t.Fatalf("err %+v, committed %v", out.Err, out.Committed)
	}
	if u := out.Usage; u.OutputTokens+u.ReasoningTokens < 100 || !u.UnitsCounted {
		t.Fatalf("usage %+v, want the 400 bytes of reasoning counted", u)
	}
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if len(sink.got) != 2 || sink.got[1].Content[0].Text != "one" {
		t.Fatalf("the caller got %d chunks, want the reasoning and the text", len(sink.got))
	}
}

// lateAdapter sends its one chunk after a wait that ignores the attempt's context, as a vendor's chunk that was
// already on its way when the attempt was cut, and then waits on the vendor until the context ends.
type lateAdapter struct {
	core.Adapter
	chunk *core.Chunk
	wait  time.Duration
}

func (*lateAdapter) Name() string { return "fake" }

func (a *lateAdapter) ChatStream(context.Context, core.Target, *core.Request) (core.Stream, error) {
	return &lateStream{a: a}, nil
}

type lateStream struct {
	a    *lateAdapter
	sent bool
}

func (s *lateStream) Next(ctx context.Context) (*core.Chunk, error) {
	if !s.sent {
		s.sent = true
		time.Sleep(s.a.wait)
		return s.a.chunk, nil
	}
	<-ctx.Done()
	return nil, ctx.Err()
}

func (*lateStream) Close() error { return nil }

// Output that comes after first_token_ms passed is too late: the attempt is cut. But the vendor did send output, so
// the cut does not say it sent none (FirstToken), and it does not count toward the circuit at first_token_ms.
func TestStreamLateOutputIsNoFirstTokenCut(t *testing.T) {
	for name, c := range map[string]*core.Chunk{
		"reasoning": {ID: "r1", Content: thinkingParts("Let me think.")},
		"text":      {ID: "r1", Content: textParts("hi")},
	} {
		out, sink := streamBounded(&lateAdapter{chunk: c, wait: 150 * time.Millisecond}, core.RouteVendor{FirstTokenMS: 30}, streamLimits{})
		if out.Err == nil || out.Err.Kind != core.ErrTimeout || out.Err.Message != "bobr: no output within the route vendor's first_token_ms" ||
			out.Err.FirstToken || out.Committed {
			t.Errorf("%s: err %+v, committed %v; want an uncommitted first_token_ms timeout that is no first-token cut", name, out.Err, out.Committed)
		}
		sink.mu.Lock()
		if len(sink.got) != 0 {
			t.Errorf("%s: the caller got %d chunks", name, len(sink.got))
		}
		sink.mu.Unlock()
	}
}

const firstAnswerCut = "bobr: no answer within the route vendor's first_answer_ms"

// thinkAdapter streams reasoning with no end, the first chunk at once and then one every gap, as a model that thinks
// past every bound does. It records that a wait saw the attempt's context end.
type thinkAdapter struct {
	core.Adapter
	gap      time.Duration
	canceled atomic.Bool
}

func (*thinkAdapter) Name() string { return "fake" }

func (a *thinkAdapter) ChatStream(context.Context, core.Target, *core.Request) (core.Stream, error) {
	return &thinkStream{a: a}, nil
}

type thinkStream struct {
	a    *thinkAdapter
	sent bool
}

func (s *thinkStream) Next(ctx context.Context) (*core.Chunk, error) {
	if s.sent {
		if err := sleepCtx(ctx, s.a.gap); err != nil {
			s.a.canceled.Store(true)
			return nil, err
		}
	}
	s.sent = true
	return &core.Chunk{ID: "r1", Content: thinkingParts("Still thinking. ")}, nil
}

func (*thinkStream) Close() error { return nil }

// A vendor that streams only reasoning past the route vendor's first_answer_ms loses the attempt uncommitted, though
// its reasoning ends first_token_ms: the vendor's request is canceled, nothing went to the caller, and the cut says
// first_answer_ms cut it (FirstAnswer) while the vendor was thinking (Thinking), so it never counts toward the
// circuit. The vendor billed the reasoning it streamed, so the usage is estimated from it, with the cost source
// estimate. Each vendor here sends no text ever, so only first_answer_ms can end its attempt; the one that sends its
// reasoning at once has a second of first_token_ms to spare, so a loaded machine does not turn its cut into that one.
func TestStreamFirstAnswerMSCutsReasoning(t *testing.T) {
	stall := &hangAdapter{chunks: []*core.Chunk{{ID: "r1", Content: thinkingParts("Let me think.")}}}
	stallAfterFirstToken := &hangAdapter{chunks: []*core.Chunk{{ID: "r1", Content: thinkingParts("Let me think.")}}}
	endless := &thinkAdapter{gap: 5 * time.Millisecond}
	for name, c := range map[string]struct {
		ad       core.Adapter
		rv       core.RouteVendor
		canceled func() bool
	}{
		"reasoning, then a stall":         {stall, core.RouteVendor{FirstAnswerMS: 100}, stall.canceled.Load},
		"reasoning that never stops":      {endless, core.RouteVendor{FirstAnswerMS: 100, IdleMS: 60000}, endless.canceled.Load},
		"reasoning within first_token_ms": {stallAfterFirstToken, core.RouteVendor{FirstTokenMS: 1000, FirstAnswerMS: 1100}, stallAfterFirstToken.canceled.Load},
	} {
		start := time.Now()
		out, sink := streamBounded(c.ad, c.rv, streamLimits{})
		if took := time.Since(start); took < time.Duration(c.rv.FirstAnswerMS)*time.Millisecond {
			t.Errorf("%s: the attempt took %v, under first_answer_ms", name, took)
		}
		if out.Err == nil || out.Err.Kind != core.ErrTimeout || out.Err.Message != firstAnswerCut || !out.Err.Thinking ||
			!out.Err.FirstAnswer || out.Err.FirstToken || out.Committed || out.Response != nil || out.TTFT != 0 {
			t.Errorf("%s: result %+v, err %+v; want an uncommitted first_answer_ms timeout of a thinking vendor", name, out, out.Err)
		}
		if u := out.Usage; u.OutputTokens < 1 || !u.UnitsCounted {
			t.Errorf("%s: usage %+v, want the streamed reasoning counted", name, u)
		}
		if !c.canceled() {
			t.Errorf("%s: the vendor's wait saw no cancel", name)
		}
		sink.mu.Lock()
		if len(sink.got) != 0 {
			t.Errorf("%s: the caller got %d chunks", name, len(sink.got))
		}
		sink.mu.Unlock()
	}
	for _, ad := range []*hangAdapter{stall, stallAfterFirstToken} {
		if !ad.closed.Load() || !waitGroupDone(&ad.readers, 2*time.Second) {
			t.Fatalf("closed %v; want the vendor's stream closed and its reader ended", ad.closed.Load())
		}
	}
}

// A vendor that sends no output at all within first_answer_ms loses the attempt as at first_token_ms. The cut says
// first_answer_ms cut it (FirstAnswer) and not that the vendor was thinking, so a gate counts it only as a plain
// timeout, and the usage is only what the vendor reported, with nothing estimated: it streamed nothing.
func TestStreamFirstAnswerMSCutsSilence(t *testing.T) {
	ad := &hangAdapter{chunks: []*core.Chunk{
		{ID: "r1", Content: []core.ContentPart{{Type: core.PartText, Text: ""}}}, // a role chunk: no content
		{Usage: &core.Usage{InputTokens: 7}},
	}}
	start := time.Now()
	out, sink := streamBounded(ad, core.RouteVendor{FirstAnswerMS: 100}, streamLimits{})
	if took := time.Since(start); took < 100*time.Millisecond {
		t.Fatalf("the attempt took %v, under first_answer_ms", took)
	}
	if out.Err == nil || out.Err.Kind != core.ErrTimeout || out.Err.Message != firstAnswerCut || !out.Err.FirstAnswer ||
		out.Err.Thinking || out.Err.FirstToken || out.Committed || out.Response != nil || out.TTFT != 0 {
		t.Fatalf("result %+v, err %+v; want an uncommitted first_answer_ms timeout with no output", out, out.Err)
	}
	if u := out.Usage; u.InputTokens != 7 || u.OutputTokens != 0 || u.UnitsCounted {
		t.Fatalf("usage %+v, want the 7 input tokens the vendor reported and nothing estimated", u)
	}
	if !ad.canceled.Load() || !ad.closed.Load() || !waitGroupDone(&ad.readers, 2*time.Second) {
		t.Fatalf("canceled %v, closed %v; want the vendor's request ended", ad.canceled.Load(), ad.closed.Load())
	}
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if len(sink.got) != 0 {
		t.Fatalf("the caller got %d chunks", len(sink.got))
	}
}

// A vendor whose answer starts within first_answer_ms, as text or as a tool call, after reasoning or not, keeps the
// attempt: the bound ends at the commit, so the answer then runs on past it. Each answer starts at once, a second
// within the bound, so a loaded machine still commits in time, and pauses for 1.5 times the bound after its first
// content: the bound passes during that pause, as a sleep never ends early.
func TestStreamFirstAnswerMSEndsAtTheCommit(t *testing.T) {
	think := &core.Chunk{ID: "r1", Content: thinkingParts("Let me think.")}
	for name, c := range map[string]struct {
		chunks    []*core.Chunk
		text, arg string
	}{
		"text":                 {[]*core.Chunk{{ID: "r1", Content: textParts("one")}, {Content: textParts(" two")}, {FinishReason: "stop"}}, "one two", ""},
		"text after reasoning": {[]*core.Chunk{think, {Content: textParts("one")}, {Content: textParts(" two")}, {FinishReason: "stop"}}, "one two", ""},
		"a tool call after reasoning": {[]*core.Chunk{think, {ToolCalls: []core.ToolCallDelta{{Index: 0, ID: "call_1", Name: "lookup", Arguments: `{"q":`}}},
			{ToolCalls: []core.ToolCallDelta{{Index: 0, Arguments: `"x"}`}}}, {FinishReason: "tool_calls"}}, "", `{"q":"x"}`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ad := &pauseAdapter{chunks: c.chunks, pause: 1500 * time.Millisecond, before: len(c.chunks) - 2}
			out, sink := streamBounded(ad, core.RouteVendor{FirstAnswerMS: 1000}, streamLimits{})
			if out.Err != nil || !out.Committed || out.Response == nil {
				t.Fatalf("err %+v, committed %v; want the whole answer", out.Err, out.Committed)
			}
			switch r := out.Response; {
			case c.text != "" && (len(r.Content) != 1 || r.Content[0].Text != c.text):
				t.Errorf("content %+v, want %q", r.Content, c.text)
			case c.arg != "" && (len(r.ToolCalls) != 1 || r.ToolCalls[0].Name != "lookup" || string(r.ToolCalls[0].Arguments) != c.arg):
				t.Errorf("tool calls %+v, want lookup with %s", r.ToolCalls, c.arg)
			}
			sink.mu.Lock()
			defer sink.mu.Unlock()
			if len(sink.got) != len(c.chunks) {
				t.Errorf("the caller got %d chunks, want all %d", len(sink.got), len(c.chunks))
			}
		})
	}
}

// Text that comes after first_answer_ms passed is too late: the attempt is cut, as at timeout_ms, and the cut is a
// first_answer_ms cut (FirstAnswer). The vendor sent no reasoning, so it is no Thinking cut: a gate counts it as a
// plain timeout.
func TestStreamLateTextIsAFirstAnswerCut(t *testing.T) {
	out, sink := streamBounded(&lateAdapter{chunk: &core.Chunk{ID: "r1", Content: textParts("hi")}, wait: 300 * time.Millisecond},
		core.RouteVendor{FirstAnswerMS: 30}, streamLimits{})
	if out.Err == nil || out.Err.Kind != core.ErrTimeout || out.Err.Message != firstAnswerCut || !out.Err.FirstAnswer || out.Err.Thinking ||
		out.Committed {
		t.Fatalf("err %+v, committed %v; want an uncommitted first_answer_ms timeout, no Thinking", out.Err, out.Committed)
	}
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if len(sink.got) != 0 {
		t.Fatalf("the caller got %d chunks", len(sink.got))
	}
}

// A stream that ends on an error after reasoning, before its first text, was billed for the reasoning, though an
// OpenAI-format vendor reports usage only in its last chunk: whichever bound cut it, first_answer_ms, idle_ms or
// timeout_ms, its usage is estimated as a broken stream's is. The input is at least bobr's count of the request, the
// output at least the reasoning's bytes over 4, and the usage counted, so its cost source is estimate. A stream that
// reached its end with reasoning alone keeps the usage the vendor sent.
func TestStreamCutAfterReasoningIsEstimated(t *testing.T) {
	const reasoning = "Let me think about the sea for a while." // 39 bytes: 10 tokens
	req := &core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: textParts("Write three words about the sea, please.")}}}
	run := func(ad core.Adapter, rv core.RouteVendor) streamResult {
		a := New(Parts{Log: slog.New(slog.DiscardHandler), Clock: fixedClock{}, Ledger: &rows{}, StreamIdleTimeout: time.Minute})
		ctx := context.Background()
		return a.sendStream(ctx, ctx, ad, core.Target{Route: rv}, req, &slowSink{}, StreamStart{CallID: core.NewID()}, streamLimits{})
	}
	think := func() *hangAdapter {
		return &hangAdapter{chunks: []*core.Chunk{{ID: "r1", Content: thinkingParts(reasoning)}, {Usage: &core.Usage{InputTokens: 3}}}}
	}
	for name, c := range map[string]struct {
		rv   core.RouteVendor
		want string
	}{
		"first_answer_ms": {core.RouteVendor{FirstAnswerMS: 50}, firstAnswerCut},
		"idle_ms":         {core.RouteVendor{IdleMS: 50}, "bobr: the stream sent nothing for 50ms (the route vendor's idle_ms)"},
		"timeout_ms":      {core.RouteVendor{TimeoutMS: 50}, "bobr: no content within the route vendor's timeout_ms"},
	} {
		out := run(think(), c.rv)
		if out.Err == nil || out.Err.Kind != core.ErrTimeout || out.Err.Message != c.want || out.Committed {
			t.Errorf("%s: err %+v, committed %v; want an uncommitted timeout", name, out.Err, out.Committed)
		}
		// "Write three words about the sea, please." is 40 bytes: 10 tokens, over the 3 the vendor reported.
		if u := out.Usage; u.InputTokens != 10 || u.OutputTokens != 10 || !u.UnitsCounted {
			t.Errorf("%s: usage %+v, want 10 input and 10 output tokens, counted", name, u)
		}
	}

	ended := chunkAdapter{chunks: []*core.Chunk{{ID: "r1", Content: thinkingParts(reasoning)},
		{FinishReason: "stop", Usage: &core.Usage{InputTokens: 3, OutputTokens: 2}}}}
	out := run(ended, core.RouteVendor{})
	if out.Err == nil || out.Err.Kind != core.ErrEmptyOutput || out.Committed {
		t.Fatalf("err %+v, committed %v; want an uncommitted empty_output", out.Err, out.Committed)
	}
	if u := out.Usage; u.InputTokens != 3 || u.OutputTokens != 2 || u.UnitsCounted {
		t.Fatalf("usage %+v, want the vendor's 3 and 2 tokens as it sent them", u)
	}
}

// An Anthropic-format vendor reports a prompt's cached part apart from its input (cache_read_input_tokens), at the
// stream's start. A cut after reasoning tops the input up only by what no count the vendor sent holds: a request bobr
// counts at 10,005 tokens, of which the vendor reported 12 as input and 10,000 as read from its cache, keeps both
// counts as sent, so the cached part is not billed again at the input rate. The reasoning still raises the output,
// and the cost is an estimate that bills the cache read at its own rate.
func TestStreamCutAfterReasoningKeepsCachedInput(t *testing.T) {
	const reasoning = "Let me think about the sea for a while." // 39 bytes: 10 tokens
	req := &core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: textParts(strings.Repeat("sea ", 10005))}}}
	ad := &hangAdapter{chunks: []*core.Chunk{
		{ID: "r1", Usage: &core.Usage{InputTokens: 12, CacheReadTokens: 10000}},
		{Content: thinkingParts(reasoning)},
	}}
	rv := core.RouteVendor{FirstAnswerMS: 50}
	a := New(Parts{Log: slog.New(slog.DiscardHandler), Clock: fixedClock{}, Ledger: &rows{}, StreamIdleTimeout: time.Minute})
	ctx := context.Background()
	out := a.sendStream(ctx, ctx, ad, core.Target{Route: rv}, req, &slowSink{}, StreamStart{CallID: core.NewID()}, streamLimits{})
	if out.Err == nil || out.Err.Kind != core.ErrTimeout || out.Err.Message != firstAnswerCut || out.Committed {
		t.Fatalf("err %+v, committed %v; want an uncommitted first_answer_ms timeout", out.Err, out.Committed)
	}
	u := out.Usage
	if u.InputTokens != 12 || u.CacheReadTokens != 10000 || u.CacheWriteTokens != 0 || u.OutputTokens != 10 || !u.UnitsCounted {
		t.Fatalf("usage %+v, want 12 input and 10,000 cache read tokens as sent, 10 output tokens, counted", u)
	}
	cost, src := pricing.Pricer{}.Cost(core.ModelSpec{Price: core.Price{Input: 1, CacheRead: 0.1, Output: 2}}, rv, u)
	if want := (12*1 + 10000*0.1 + 10*2) / 1e6; math.Abs(cost-want) > 1e-12 || src != core.CostEstimate {
		t.Fatalf("cost %g (%s), want %g (estimate)", cost, src, want)
	}
}

// estimateBroken holds bobr's count of the request against every prompt count the vendor sent, cache reads and both
// cache writes included, and adds only what none of them covers to the input.
func TestEstimateBrokenCountsEachCacheClass(t *testing.T) {
	for name, c := range map[string]struct {
		u     core.Usage
		input int64 // the input tokens after the estimate
	}{
		"cache read":       {core.Usage{InputTokens: 12, CacheReadTokens: 1000}, 12},
		"cache write":      {core.Usage{InputTokens: 12, CacheWriteTokens: 1000}, 12},
		"cache write long": {core.Usage{InputTokens: 12, CacheWriteLongTokens: 1000}, 12},
		"short of it":      {core.Usage{InputTokens: 12, CacheReadTokens: 900}, 100},
		"none reported":    {core.Usage{}, 1000},
	} {
		u := c.u
		estimateBroken(&u, 1000, 0)
		if u.InputTokens != c.input || u.CacheReadTokens != c.u.CacheReadTokens || u.CacheWriteTokens != c.u.CacheWriteTokens ||
			u.CacheWriteLongTokens != c.u.CacheWriteLongTokens || u.UnitsCounted != (c.input != c.u.InputTokens) {
			t.Errorf("%s: usage %+v, want %d input tokens and the cache counts as sent", name, u, c.input)
		}
	}
}
