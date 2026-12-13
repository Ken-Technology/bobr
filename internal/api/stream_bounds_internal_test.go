// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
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
