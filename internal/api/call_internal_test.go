// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// A try whose deadline has passed is a timeout, which moves on to the next vendor; only a cancel is canceled.
func TestAttemptTellsATimeoutFromACancel(t *testing.T) {
	a, _ := testAPI()
	do := func(context.Context, core.Adapter, core.Target) (core.Usage, error) {
		t.Fatal("do ran on a context that had already ended")
		return core.Usage{}, nil
	}
	expired, cancelExpired := context.WithDeadline(context.Background(), time.Now().Add(-time.Millisecond))
	defer cancelExpired()
	canceled, cancel := context.WithCancel(context.Background())
	cancel()

	for name, c := range map[string]struct {
		ctx  context.Context
		want core.ErrorKind
	}{
		"a passed deadline": {expired, core.ErrTimeout},
		"a cancel":          {canceled, core.ErrCanceled},
	} {
		_, err := a.attempt(c.ctx, &core.Snapshot{}, core.Target{Adapter: "openai"}, 0, do)
		if err == nil || err.Kind != c.want {
			t.Errorf("%s: error %+v, want kind %s", name, err, c.want)
		}
	}
}

// The native answer lists each row's usage without the vendor's raw object, and no rows as [].
func TestNativeAttemptsDropRawUsage(t *testing.T) {
	got := nativeAttempts([]core.CallRow{{Usage: core.Usage{InputTokens: 1, Raw: json.RawMessage(`{"x":1}`)}}})
	if len(got) != 1 || got[0].Usage.Raw != nil || got[0].Usage.InputTokens != 1 {
		t.Fatalf("attempts = %+v", got)
	}
	b, err := json.Marshal(nativeAttempts(nil))
	if err != nil || string(b) != "[]" {
		t.Fatalf("no rows marshal to %s (%v), want []", b, err)
	}
}

// chunkStream is a vendor stream of fixed chunks. Next fails once its context has ended, as an adapter's does.
type chunkStream struct {
	chunks []*core.Chunk
	next   int
}

func (s *chunkStream) Next(ctx context.Context) (*core.Chunk, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.next == len(s.chunks) {
		return nil, io.EOF
	}
	s.next++
	return s.chunks[s.next-1], nil
}

func (s *chunkStream) Close() error { return nil }

// chunkAdapter streams its chunks; its other methods are never called.
type chunkAdapter struct {
	core.Adapter
	chunks []*core.Chunk
}

func (chunkAdapter) Name() string { return "fake" }

func (a chunkAdapter) ChatStream(context.Context, core.Target, *core.Request) (core.Stream, error) {
	return &chunkStream{chunks: a.chunks}, nil
}

// slowSink keeps the chunks it receives, and blocks for wait on the first one, as a caller that stops reading does.
type slowSink struct {
	wait time.Duration
	mu   sync.Mutex
	got  []*core.Chunk
}

func (s *slowSink) Begin(StreamStart) error { return nil }

func (s *slowSink) Chunk(c *core.Chunk) error {
	s.mu.Lock()
	first := len(s.got) == 0
	s.got = append(s.got, c)
	s.mu.Unlock()
	if first {
		time.Sleep(s.wait)
	}
	return nil
}

func textParts(s string) []core.ContentPart {
	return []core.ContentPart{{Type: core.PartText, Text: s}}
}

// streamWith runs one streamed attempt of chunks to sink, with the server's idle timeout idle.
func streamWith(idle time.Duration, chunks []*core.Chunk, sink StreamSink) streamResult {
	a := New(Parts{Log: slog.New(slog.DiscardHandler), Clock: fixedClock{}, Ledger: &rows{}, StreamIdleTimeout: idle})
	ctx := context.Background()
	return a.sendStream(ctx, ctx, chunkAdapter{chunks: chunks}, core.Target{}, &core.Request{}, sink,
		StreamStart{CallID: core.NewID()}, streamLimits{})
}

// The idle timeout counts only the wait on the vendor: a caller that takes twice as long to read a chunk
// does not end the attempt.
func TestStreamIdleTimerSparesTheCallersRead(t *testing.T) {
	const idle = 100 * time.Millisecond
	sink := &slowSink{wait: 2 * idle}
	out := streamWith(idle, []*core.Chunk{
		{ID: "r1", Content: textParts("one")}, {Content: textParts(" two")}, {FinishReason: "stop"},
	}, sink)
	if out.Err != nil || out.Response == nil || out.Response.Content[0].Text != "one two" {
		t.Fatalf("err %+v, response %+v", out.Err, out.Response)
	}
}

// Chunks that carry nothing a sink uses are not held before the first content, however many there are.
func TestStreamHoldsNoEmptyChunks(t *testing.T) {
	chunks := make([]*core.Chunk, 0, 1002)
	for range 1000 {
		chunks = append(chunks, &core.Chunk{ID: "r1", VendorModel: "m1"})
	}
	chunks = append(chunks, &core.Chunk{Content: textParts("hi")}, &core.Chunk{FinishReason: "stop"})
	sink := &slowSink{}
	out := streamWith(time.Minute, chunks, sink)
	if out.Err != nil || out.Response == nil || out.Response.ID != "r1" || out.Response.VendorModel != "m1" {
		t.Fatalf("err %+v, response %+v", out.Err, out.Response)
	}
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if len(sink.got) != 2 || sink.got[0].Content[0].Text != "hi" || sink.got[1].FinishReason != "stop" {
		t.Fatalf("the sink got %d chunks, want the text and the finish", len(sink.got))
	}
}

// sleepCtx waits d, or until ctx ends, as an adapter's wait on the vendor does.
func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// slowAdapter streams its chunks after it waits open in ChatStream, as for the vendor's headers, and first
// before the first chunk.
type slowAdapter struct {
	chunkAdapter
	open, first time.Duration
}

func (a slowAdapter) ChatStream(ctx context.Context, _ core.Target, _ *core.Request) (core.Stream, error) {
	if err := sleepCtx(ctx, a.open); err != nil {
		return nil, err
	}
	return &slowStream{chunkStream: chunkStream{chunks: a.chunks}, first: a.first}, nil
}

type slowStream struct {
	chunkStream
	first time.Duration
}

func (s *slowStream) Next(ctx context.Context) (*core.Chunk, error) {
	if s.next == 0 {
		if err := sleepCtx(ctx, s.first); err != nil {
			return nil, err
		}
	}
	return s.chunkStream.Next(ctx)
}

// streamOn runs one streamed attempt on ad to target t, with the server's idle timeout idle.
func streamOn(idle time.Duration, ad core.Adapter, t core.Target) streamResult {
	a := New(Parts{Log: slog.New(slog.DiscardHandler), Clock: fixedClock{}, Ledger: &rows{}, StreamIdleTimeout: idle})
	ctx := context.Background()
	return a.sendStream(ctx, ctx, ad, t, &core.Request{}, &slowSink{}, StreamStart{CallID: core.NewID()}, streamLimits{})
}

// A timeout_ms too large for a Duration bounds nothing: it never wraps to a bound that ends the stream at once.
// 18446744073710 ms wrapped to under a millisecond, and the largest int to a negative Duration.
func TestStreamHugeTimeoutMS(t *testing.T) {
	chunks := []*core.Chunk{{ID: "r1", Content: textParts("hi")}, {FinishReason: "stop"}}
	for _, ms := range []int{18446744073710, math.MaxInt} {
		out := streamOn(time.Minute, slowAdapter{chunkAdapter: chunkAdapter{chunks: chunks}, first: 50 * time.Millisecond},
			core.Target{Route: core.RouteVendor{TimeoutMS: ms}})
		if out.Err != nil || out.Response == nil || out.Response.Content[0].Text != "hi" {
			t.Fatalf("timeout_ms %d: err %+v, response %+v", ms, out.Err, out.Response)
		}
	}
}

// The server's idle timeout bounds the wait for the first chunk from before ChatStream: a vendor that takes most
// of it to answer the request, then most of it again to send its first chunk, has been idle for longer than it.
func TestStreamIdleTimeoutCountsTheRequest(t *testing.T) {
	const idle = 500 * time.Millisecond
	chunks := []*core.Chunk{{ID: "r1", Content: textParts("hi")}, {FinishReason: "stop"}}
	out := streamOn(idle, slowAdapter{chunkAdapter: chunkAdapter{chunks: chunks}, open: 350 * time.Millisecond, first: 350 * time.Millisecond},
		core.Target{})
	if out.Err == nil || out.Err.Kind != core.ErrTimeout || out.Err.Message != "bobr: the stream sent nothing for 500ms" || out.Committed {
		t.Fatalf("err %+v, committed %v; want the idle timeout before any content", out.Err, out.Committed)
	}
}
