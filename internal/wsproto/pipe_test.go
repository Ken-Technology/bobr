// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package wsproto_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/wsproto"
)

// pair returns the two ends of one socket: the client's end (it masks) and the server's end.
func pair() (client, server *wsproto.Conn) {
	a, b := net.Pipe()
	return wsproto.NewConn(a, true), wsproto.NewConn(b, false)
}

// frames reads c's frames in the background until it ends.
func frames(c *wsproto.Conn) <-chan wsproto.Frame {
	ch := make(chan wsproto.Frame, 64)
	go func() {
		defer close(ch)
		for {
			f, err := c.ReadFrame(1 << 20)
			if err != nil {
				return
			}
			ch <- f
		}
	}()
	return ch
}

func next(t *testing.T, ch <-chan wsproto.Frame) wsproto.Frame {
	t.Helper()
	select {
	case f, ok := <-ch:
		if !ok {
			t.Fatal("the socket ended")
		}
		return f
	case <-time.After(5 * time.Second):
		t.Fatal("no frame within 5 s")
	}
	return wsproto.Frame{}
}

// relay starts a pipe between a fake caller and a fake vendor and returns their ends and the result.
func relay(t *testing.T, ctx context.Context, o wsproto.PipeOptions) (caller, vendor *wsproto.Conn, callerIn, vendorIn <-chan wsproto.Frame, done <-chan wsproto.PipeResult) {
	t.Helper()
	caller, callerEnd := pair()
	vendorEnd, vendor := pair()
	out := make(chan wsproto.PipeResult, 1)
	go func() { out <- wsproto.Pipe(ctx, callerEnd, vendorEnd, o) }()
	t.Cleanup(func() { caller.Close(); vendor.Close() })
	return caller, vendor, frames(caller), frames(vendor), out
}

func result(t *testing.T, done <-chan wsproto.PipeResult) wsproto.PipeResult {
	t.Helper()
	select {
	case r := <-done:
		return r
	case <-time.After(10 * time.Second):
		t.Fatal("the pipe did not end")
	}
	return wsproto.PipeResult{}
}

func TestPipeForwardsTapsAndCloses(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	caller, vendor, callerIn, vendorIn, done := relay(t, context.Background(), wsproto.PipeOptions{
		OnMessage: func(fromCaller, text bool, data []byte, size int64) {
			mu.Lock()
			defer mu.Unlock()
			seen = append(seen, fmt.Sprintf("%v %v %q %d", fromCaller, text, data, size))
		},
	})
	_ = caller.WriteRaw(wsproto.Encode(wsproto.OpBinary, make([]byte, 320), true))
	if f := next(t, vendorIn); f.Opcode != wsproto.OpBinary || len(f.Payload) != 320 || !f.Masked {
		t.Fatalf("vendor got %+v", f)
	}
	_ = caller.WriteRaw(wsproto.Encode(wsproto.OpPing, []byte("p"), true))
	if f := next(t, vendorIn); f.Opcode != wsproto.OpPing || string(f.Payload) != "p" {
		t.Fatalf("ping: %+v", f)
	}
	_ = vendor.WriteRaw(wsproto.Encode(wsproto.OpText, []byte(`{"type":"Results"}`), false))
	if f := next(t, callerIn); f.Opcode != wsproto.OpText || string(f.Payload) != `{"type":"Results"}` || f.Masked {
		t.Fatalf("caller got %+v", f)
	}
	_ = vendor.WriteRaw(wsproto.CloseFrame(wsproto.CloseNormal, "done", false))
	if code, reason := wsproto.CloseCode(next(t, callerIn).Payload); code != wsproto.CloseNormal || reason != "done" {
		t.Fatalf("caller's close: %d %q", code, reason)
	}
	_ = caller.WriteRaw(wsproto.CloseFrame(wsproto.CloseNormal, "", true))
	if f := next(t, vendorIn); f.Opcode != wsproto.OpClose {
		t.Fatalf("vendor did not get the close reply: %+v", f)
	}
	r := result(t, done)
	if r.ClosedBy != wsproto.ByVendor || r.Code != wsproto.CloseNormal || r.Reason != "done" || r.Err != nil {
		t.Fatalf("result = %+v", r)
	}
	mu.Lock()
	defer mu.Unlock()
	want := []string{`true false "" 320`, `false true "{\"type\":\"Results\"}" 18`}
	if fmt.Sprint(seen) != fmt.Sprint(want) {
		t.Fatalf("taps = %q, want %q", seen, want)
	}
}

func TestPipeRewritesTheFirstCallerText(t *testing.T) {
	caller, _, _, vendorIn, _ := relay(t, context.Background(), wsproto.PipeOptions{
		FirstCallerText: func(msg []byte) ([]byte, error) { return append(msg, '!'), nil },
	})
	// The first message comes in two fragments; the vendor gets it whole, rewritten and masked.
	_ = caller.WriteRaw([]byte{0x01, 0x83, 0, 0, 0, 0, 'S', 'e', 't'})
	_ = caller.WriteRaw([]byte{0x80, 0x82, 0, 0, 0, 0, 'u', 'p'})
	if f := next(t, vendorIn); f.Opcode != wsproto.OpText || !f.Fin || !f.Masked || string(f.Payload) != "Setup!" {
		t.Fatalf("vendor got %+v %q", f, f.Payload)
	}
	_ = caller.WriteRaw(wsproto.Encode(wsproto.OpText, []byte("second"), true))
	if f := next(t, vendorIn); string(f.Payload) != "second" {
		t.Fatalf("second message: %q", f.Payload)
	}
}

func TestPipeRefusesTheFirstCallerText(t *testing.T) {
	refused := errors.New("no settings")
	caller, _, callerIn, vendorIn, done := relay(t, context.Background(), wsproto.PipeOptions{
		CloseWait:       100 * time.Millisecond,
		FirstCallerText: func([]byte) ([]byte, error) { return nil, refused },
	})
	_ = caller.WriteRaw(wsproto.Encode(wsproto.OpText, []byte("hello"), true))
	for _, in := range []<-chan wsproto.Frame{callerIn, vendorIn} {
		if code, _ := wsproto.CloseCode(next(t, in).Payload); code != wsproto.ClosePolicy {
			t.Fatalf("close code %d, want 1008", code)
		}
	}
	if r := result(t, done); r.ClosedBy != wsproto.ByBobr || r.Code != wsproto.ClosePolicy || !errors.Is(r.Err, refused) {
		t.Fatalf("result = %+v", r)
	}
}

func TestPipeCapsAMessage(t *testing.T) {
	caller, _, callerIn, vendorIn, done := relay(t, context.Background(), wsproto.PipeOptions{MaxMessage: 8, CloseWait: 100 * time.Millisecond})
	_ = caller.WriteRaw(wsproto.Encode(wsproto.OpBinary, make([]byte, 9), true))
	if code, _ := wsproto.CloseCode(next(t, callerIn).Payload); code != wsproto.CloseTooBig {
		t.Fatalf("caller's close %d, want 1009", code)
	}
	if code, _ := wsproto.CloseCode(next(t, vendorIn).Payload); code != wsproto.CloseGoingAway {
		t.Fatalf("vendor's close %d, want 1001", code)
	}
	if r := result(t, done); r.ClosedBy != wsproto.ByBobr || r.Fault != wsproto.ByCaller || r.Code != wsproto.CloseTooBig {
		t.Fatalf("result = %+v", r)
	}
}

func TestPipeEndsWithItsContext(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, _, callerIn, vendorIn, done := relay(t, ctx, wsproto.PipeOptions{CloseWait: 100 * time.Millisecond})
	for _, in := range []<-chan wsproto.Frame{callerIn, vendorIn} {
		if code, _ := wsproto.CloseCode(next(t, in).Payload); code != wsproto.CloseGoingAway {
			t.Fatalf("close code %d, want 1001", code)
		}
	}
	if r := result(t, done); r.ClosedBy != wsproto.ByBobr || r.Code != wsproto.CloseGoingAway || !errors.Is(r.Err, context.DeadlineExceeded) {
		t.Fatalf("result = %+v", r)
	}
}

func TestPipeVendorDrops(t *testing.T) {
	_, vendor, callerIn, _, done := relay(t, context.Background(), wsproto.PipeOptions{CloseWait: 100 * time.Millisecond})
	vendor.Close()
	if code, _ := wsproto.CloseCode(next(t, callerIn).Payload); code != wsproto.CloseInternal {
		t.Fatalf("caller's close %d, want 1011", code)
	}
	if r := result(t, done); r.ClosedBy != wsproto.ByVendor || r.Code != wsproto.CloseAbnormal {
		t.Fatalf("result = %+v", r)
	}
}

func TestPipeVendorStopsReading(t *testing.T) {
	caller, callerEnd := pair()
	vendorEnd, vendor := pair() // nothing reads the vendor's end: a write to it blocks
	defer caller.Close()
	defer vendor.Close()
	callerIn := frames(caller)
	done := make(chan wsproto.PipeResult, 1)
	go func() {
		done <- wsproto.Pipe(context.Background(), callerEnd, vendorEnd, wsproto.PipeOptions{WriteIdle: 50 * time.Millisecond, CloseWait: 100 * time.Millisecond})
	}()
	_ = caller.WriteRaw(wsproto.Encode(wsproto.OpBinary, []byte("audio"), true))
	if code, _ := wsproto.CloseCode(next(t, callerIn).Payload); code != wsproto.CloseInternal {
		t.Fatalf("caller's close %d, want 1011", code)
	}
	if r := result(t, done); r.ClosedBy != wsproto.ByVendor || r.Code != wsproto.CloseAbnormal || r.Err == nil {
		t.Fatalf("result = %+v", r)
	}
}
