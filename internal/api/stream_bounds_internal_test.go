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

// A vendor that sends no content within the route vendor's first_token_ms loses the attempt uncommitted, so the
// router may try the next vendor: the vendor's request is canceled and its stream closed, no goroutine of it is left,
// nothing went to the caller, and the usage is only what the vendor reported, with no estimate of tokens it never sent.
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
	if out.Err == nil || out.Err.Kind != core.ErrTimeout || out.Err.Message != "bobr: no content within the route vendor's first_token_ms" ||
		out.Committed || out.Response != nil || out.TTFT != 0 {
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
		"first_token_ms":         {core.RouteVendor{FirstTokenMS: 50, TimeoutMS: 400}, streamLimits{FirstToken: 400 * time.Millisecond}, "bobr: no content within the route vendor's first_token_ms"},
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

// Reasoning text is first content: a vendor that streams its reasoning for longer than first_token_ms, and than
// idle_ms, before its first text keeps the attempt. The reasoning commits it, and each reasoning delta restarts the
// idle_ms wait.
func TestStreamReasoningIsFirstContent(t *testing.T) {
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
	if out.Err != nil || !out.Committed || out.Response == nil || out.Response.Content[0].Text != "hi" || out.TTFT >= 150*time.Millisecond {
		t.Fatalf("err %+v, committed %v, ttft %v, response %+v", out.Err, out.Committed, out.TTFT, out.Response)
	}
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if len(sink.got) != len(chunks) {
		t.Fatalf("the sink got %d chunks, want all %d", len(sink.got), len(chunks))
	}
}

// After reasoning committed the attempt, a gap longer than idle_ms ends it as for any committed stream, and the
// row counts the reasoning streamed: the vendor billed it.
func TestStreamIdleMSAfterReasoning(t *testing.T) {
	ad := &hangAdapter{chunks: []*core.Chunk{{ID: "r1", Content: thinkingParts(strings.Repeat("a thought ", 40))}}}
	out, _ := streamBounded(ad, core.RouteVendor{FirstTokenMS: 2000, IdleMS: 100}, streamLimits{})
	if out.Err == nil || out.Err.Kind != core.ErrTimeout || out.Err.Message != "bobr: the stream sent nothing for 100ms (the route vendor's idle_ms)" ||
		!out.Committed {
		t.Fatalf("err %+v, committed %v", out.Err, out.Committed)
	}
	if u := out.Usage; u.OutputTokens+u.ReasoningTokens < 100 || !u.UnitsCounted {
		t.Fatalf("usage %+v, want the 400 bytes of reasoning counted", u)
	}
	if !ad.canceled.Load() || !ad.closed.Load() {
		t.Fatalf("canceled %v, closed %v; want the vendor's request ended", ad.canceled.Load(), ad.closed.Load())
	}
}

// A stream that ends with reasoning alone is not an answer, as one that is not streamed is not: the reasoning
// committed it, so it fails with empty_output, or refused when the vendor's finish says so, its usage counts the
// reasoning, and the vendor's finish never goes to the caller before the error.
func TestStreamReasoningAloneIsNoAnswer(t *testing.T) {
	for finish, want := range map[string]core.ErrorKind{"stop": core.ErrEmptyOutput, "length": core.ErrEmptyOutput, "content_filter": core.ErrRefused} {
		ad := chunkAdapter{chunks: []*core.Chunk{{ID: "r1", Content: thinkingParts(strings.Repeat("hmm ", 50))}, {FinishReason: finish}}}
		out, sink := streamBounded(ad, core.RouteVendor{FirstTokenMS: 1000}, streamLimits{})
		if out.Err == nil || out.Err.Kind != want || !out.Committed || out.Response != nil {
			t.Errorf("finish %s: err %+v, committed %v, response %+v; want %s", finish, out.Err, out.Committed, out.Response, want)
			continue
		}
		if u := out.Usage; u.OutputTokens+u.ReasoningTokens < 50 {
			t.Errorf("finish %s: usage %+v, want the reasoning counted", finish, u)
		}
		sink.mu.Lock()
		for _, c := range sink.got {
			if c.FinishReason != "" {
				t.Errorf("finish %s: the sink got the finish", finish)
			}
		}
		sink.mu.Unlock()
	}
}
