// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package wsproto_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"math/big"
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
	var mu sync.Mutex
	var seen []string
	caller, _, _, vendorIn, _ := relay(t, context.Background(), wsproto.PipeOptions{
		FirstCallerText: func(msg []byte) ([]byte, error) { return append(msg, '!'), nil },
		OnMessage: func(fromCaller, text bool, data []byte, size int64) {
			mu.Lock()
			defer mu.Unlock()
			seen = append(seen, fmt.Sprintf("%q %d", data, size))
		},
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
	mu.Lock()
	defer mu.Unlock()
	if len(seen) == 0 || seen[0] != `"Setup!" 6` { // the meter sees what the vendor got
		t.Fatalf("taps = %q", seen)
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

// tapped waits for OnMessage's next tap and fails unless it is want.
func tapped(t *testing.T, taps <-chan string, want string) {
	t.Helper()
	select {
	case got := <-taps:
		if got != want {
			t.Fatalf("tap %s, want %s", got, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("no tap %s within 5 s", want)
	}
}

func TestPipeChecksEachCallerText(t *testing.T) {
	refused := errors.New("an endpoint")
	var mu sync.Mutex
	var checked []string
	// OnMessage runs after a message went out, on its direction's own goroutine, so the two directions' taps
	// come in no set order: the test waits for each message's tap before it sends the next message.
	taps := make(chan string, 16)
	caller, vendor, callerIn, vendorIn, done := relay(t, context.Background(), wsproto.PipeOptions{
		CloseWait:       100 * time.Millisecond,
		FirstCallerText: func(msg []byte) ([]byte, error) { return msg, nil },
		CallerText: func(msg []byte) error {
			mu.Lock()
			defer mu.Unlock()
			checked = append(checked, string(msg))
			if string(msg) == "bad" {
				return refused
			}
			return nil
		},
		OnMessage: func(fromCaller, text bool, data []byte, size int64) {
			taps <- fmt.Sprintf("%t %q %d", fromCaller, data, size)
		},
	})
	_ = caller.WriteRaw(wsproto.Encode(wsproto.OpText, []byte("first"), true)) // FirstCallerText's, not checked
	if f := next(t, vendorIn); string(f.Payload) != "first" {
		t.Fatalf("first: %q", f.Payload)
	}
	tapped(t, taps, `true "first" 5`)
	_ = caller.WriteRaw(wsproto.Encode(wsproto.OpText, []byte("ok"), true))
	if f := next(t, vendorIn); string(f.Payload) != "ok" || !f.Fin {
		t.Fatalf("ok: %+v", f)
	}
	tapped(t, taps, `true "ok" 2`)
	// A fragmented message is held until it is whole, then checked and sent whole; a ping inside it goes on.
	_ = caller.WriteRaw([]byte{0x01, 0x82, 0, 0, 0, 0, 'g', 'o'})
	_ = caller.WriteRaw(wsproto.Encode(wsproto.OpPing, []byte("p"), true))
	if f := next(t, vendorIn); f.Opcode != wsproto.OpPing {
		t.Fatalf("the ping waited: %+v", f)
	}
	_ = caller.WriteRaw([]byte{0x80, 0x82, 0, 0, 0, 0, 'o', 'd'})
	if f := next(t, vendorIn); f.Opcode != wsproto.OpText || !f.Fin || !f.Masked || string(f.Payload) != "good" {
		t.Fatalf("whole: %+v %q", f, f.Payload)
	}
	tapped(t, taps, `true "good" 4`)
	// Binary messages and the vendor's text are not checked.
	_ = caller.WriteRaw(wsproto.Encode(wsproto.OpBinary, []byte("bad"), true))
	if f := next(t, vendorIn); f.Opcode != wsproto.OpBinary {
		t.Fatalf("binary: %+v", f)
	}
	tapped(t, taps, `true "" 3`)
	_ = vendor.WriteRaw(wsproto.Encode(wsproto.OpText, []byte("bad"), false))
	if f := next(t, callerIn); string(f.Payload) != "bad" {
		t.Fatalf("vendor text: %q", f.Payload)
	}
	tapped(t, taps, `false "bad" 3`)
	// A refused message, even in fragments, never reaches the vendor: both sides get 1008.
	_ = caller.WriteRaw([]byte{0x01, 0x81, 0, 0, 0, 0, 'b'})
	_ = caller.WriteRaw([]byte{0x80, 0x82, 0, 0, 0, 0, 'a', 'd'})
	for _, in := range []<-chan wsproto.Frame{callerIn, vendorIn} {
		if f := next(t, in); f.Opcode != wsproto.OpClose {
			t.Fatalf("got %+v before the close", f)
		} else if code, _ := wsproto.CloseCode(f.Payload); code != wsproto.ClosePolicy {
			t.Fatalf("close code %d, want 1008", code)
		}
	}
	if r := result(t, done); r.ClosedBy != wsproto.ByBobr || r.Code != wsproto.ClosePolicy || !errors.Is(r.Err, refused) ||
		r.Reason != "bobr: a message was refused" {
		t.Fatalf("result = %+v", r)
	}
	mu.Lock()
	defer mu.Unlock()
	if fmt.Sprint(checked) != "[ok good bad]" {
		t.Fatalf("checked %q", checked)
	}
	select { // Pipe has returned, so every tap is in: the refused message has none
	case s := <-taps:
		t.Fatalf("an extra tap %s", s)
	default:
	}
}

func TestPipeCapsAMessage(t *testing.T) {
	for name, sent := range map[string][][]byte{
		"one frame": {wsproto.Encode(wsproto.OpBinary, make([]byte, 9), true)},
		// Each fragment fits; the message does not.
		"two fragments": {{0x02, 0x85, 0, 0, 0, 0, 1, 2, 3, 4, 5}, {0x80, 0x85, 0, 0, 0, 0, 6, 7, 8, 9, 10}},
	} {
		t.Run(name, func(t *testing.T) {
			caller, _, callerIn, vendorIn, done := relay(t, context.Background(), wsproto.PipeOptions{MaxMessage: 8, CloseWait: 100 * time.Millisecond})
			for _, b := range sent {
				_ = caller.WriteRaw(b)
			}
			if code, _ := wsproto.CloseCode(next(t, callerIn).Payload); code != wsproto.CloseTooBig {
				t.Fatalf("caller's close %d, want 1009", code)
			}
			f := next(t, vendorIn)
			for f.Opcode != wsproto.OpClose { // a fragment that fit went through first
				f = next(t, vendorIn)
			}
			if code, _ := wsproto.CloseCode(f.Payload); code != wsproto.CloseGoingAway {
				t.Fatalf("vendor's close %d, want 1001", code)
			}
			if r := result(t, done); r.ClosedBy != wsproto.ByBobr || r.Fault != wsproto.ByCaller || r.Code != wsproto.CloseTooBig {
				t.Fatalf("result = %+v", r)
			}
		})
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

// closeOf skips the data frames ch gets and returns the code of its close.
func closeOf(t *testing.T, ch <-chan wsproto.Frame) int {
	t.Helper()
	for {
		if f := next(t, ch); f.Opcode == wsproto.OpClose {
			code, _ := wsproto.CloseCode(f.Payload)
			return code
		}
	}
}

func TestPipeCallerDrops(t *testing.T) {
	caller, _, _, vendorIn, done := relay(t, context.Background(), wsproto.PipeOptions{CloseWait: 100 * time.Millisecond})
	caller.Close()
	if code := closeOf(t, vendorIn); code != wsproto.CloseGoingAway {
		t.Fatalf("vendor's close %d, want 1001", code)
	}
	if r := result(t, done); r.ClosedBy != wsproto.ByCaller || r.Code != wsproto.CloseAbnormal {
		t.Fatalf("result = %+v", r)
	}
}

func TestPipeRuleBreaks(t *testing.T) {
	for name, tc := range map[string]struct {
		fromCaller bool
		frames     [][]byte
	}{
		"a masked frame from the vendor": {false, [][]byte{wsproto.Encode(wsproto.OpText, []byte("x"), true)}},
		"a new message inside one":       {true, [][]byte{{0x01, 0x81, 0, 0, 0, 0, 'a'}, wsproto.Encode(wsproto.OpText, []byte("b"), true)}},
		"a continuation with no message": {true, [][]byte{{0x80, 0x81, 0, 0, 0, 0, 'a'}}},
		"a close with a 1-byte body":     {true, [][]byte{{0x88, 0x81, 0, 0, 0, 0, 0x03}}},
	} {
		t.Run(name, func(t *testing.T) {
			caller, vendor, callerIn, vendorIn, done := relay(t, context.Background(), wsproto.PipeOptions{CloseWait: 100 * time.Millisecond})
			src, fault, srcIn, dstIn := caller, wsproto.ByCaller, callerIn, vendorIn
			if !tc.fromCaller {
				src, fault, srcIn, dstIn = vendor, wsproto.ByVendor, vendorIn, callerIn
			}
			for _, b := range tc.frames {
				_ = src.WriteRaw(b)
			}
			if code := closeOf(t, srcIn); code != wsproto.CloseProtocolError {
				t.Fatalf("%s's close %d, want 1002", fault, code)
			}
			if code := closeOf(t, dstIn); code != wsproto.CloseGoingAway {
				t.Fatalf("the other side's close %d, want 1001", code)
			}
			if r := result(t, done); r.ClosedBy != wsproto.ByBobr || r.Fault != fault || r.Code != wsproto.CloseProtocolError || !errors.Is(r.Err, wsproto.ErrProtocol) {
				t.Fatalf("result = %+v", r)
			}
		})
	}
}

func TestPipeRefusesABinaryFirstMessage(t *testing.T) {
	caller, _, callerIn, vendorIn, done := relay(t, context.Background(), wsproto.PipeOptions{
		CloseWait:       100 * time.Millisecond,
		FirstCallerText: func(msg []byte) ([]byte, error) { return msg, nil },
	})
	_ = caller.WriteRaw(wsproto.Encode(wsproto.OpBinary, []byte{1, 2}, true))
	for _, in := range []<-chan wsproto.Frame{callerIn, vendorIn} { // the vendor never gets the message
		if f := next(t, in); f.Opcode != wsproto.OpClose {
			t.Fatalf("got %+v before the close", f)
		} else if code, _ := wsproto.CloseCode(f.Payload); code != wsproto.ClosePolicy {
			t.Fatalf("close code %d, want 1008", code)
		}
	}
	if r := result(t, done); r.ClosedBy != wsproto.ByBobr || r.Code != wsproto.ClosePolicy || !errors.Is(r.Err, wsproto.ErrFirstNotText) {
		t.Fatalf("result = %+v", r)
	}
}

// With CallerTextOnly, a binary message from the caller closes both sides with 1008 before the vendor gets any of
// it, while text from the caller and binary from the vendor go through.
func TestPipeRefusesCallerBinaryWhenTextOnly(t *testing.T) {
	taps := make(chan string, 16) // the two directions' taps come in no set order: wait for each (see tapped)
	caller, vendor, callerIn, vendorIn, done := relay(t, context.Background(), wsproto.PipeOptions{
		CloseWait:      100 * time.Millisecond,
		CallerTextOnly: true,
		OnMessage: func(fromCaller, text bool, data []byte, size int64) {
			taps <- fmt.Sprintf("%v %v %d", fromCaller, text, size)
		},
	})
	_ = caller.WriteRaw(wsproto.Encode(wsproto.OpText, []byte(`hi`), true))
	if f := next(t, vendorIn); f.Opcode != wsproto.OpText || string(f.Payload) != "hi" {
		t.Fatalf("vendor got %+v", f)
	}
	tapped(t, taps, "true true 2")
	_ = vendor.WriteRaw(wsproto.Encode(wsproto.OpBinary, []byte{9, 9, 9}, false))
	if f := next(t, callerIn); f.Opcode != wsproto.OpBinary {
		t.Fatalf("caller got %+v", f)
	}
	tapped(t, taps, "false false 3")
	// The first fragment of a binary message: refused before any of it goes on.
	_ = caller.WriteRaw([]byte{0x02, 0x82, 0, 0, 0, 0, '{', '}'})
	for _, in := range []<-chan wsproto.Frame{callerIn, vendorIn} { // the vendor never gets the message
		if f := next(t, in); f.Opcode != wsproto.OpClose {
			t.Fatalf("got %+v before the close", f)
		} else if code, _ := wsproto.CloseCode(f.Payload); code != wsproto.ClosePolicy {
			t.Fatalf("close code %d, want 1008", code)
		}
	}
	if r := result(t, done); r.ClosedBy != wsproto.ByBobr || r.Code != wsproto.ClosePolicy || !errors.Is(r.Err, wsproto.ErrCallerBinary) {
		t.Fatalf("result = %+v", r)
	}
	select { // Pipe has returned, so every tap is in: the refused message has none
	case s := <-taps:
		t.Fatalf("an extra tap %s", s)
	default:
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

// A side that reads slowly is not a side that stopped: WriteIdle bounds each wait, not a whole frame.
func TestPipeKeepsASlowReader(t *testing.T) {
	caller, callerEnd := pair()
	a, b := net.Pipe()
	defer caller.Close()
	defer b.Close()
	callerIn := frames(caller)
	frame := wsproto.Encode(wsproto.OpBinary, make([]byte, 768<<10), true)
	got := make(chan struct{})
	go func() { // the vendor takes 8 KiB every 5 ms: the frame takes about half a second
		buf := make([]byte, 8<<10)
		for total := 0; total < len(frame); {
			n, err := b.Read(buf)
			if err != nil {
				return
			}
			total += n
			time.Sleep(5 * time.Millisecond)
		}
		close(got)
	}()
	go wsproto.Pipe(context.Background(), callerEnd, wsproto.NewConn(a, true), wsproto.PipeOptions{WriteIdle: 300 * time.Millisecond})
	_ = caller.WriteRaw(frame)
	select {
	case <-got:
	case f := <-callerIn:
		t.Fatalf("the caller got %+v", f)
	case <-time.After(5 * time.Second):
		t.Fatal("the vendor did not get the frame")
	}
}

// When the context ends, a side that is not reading does not hold Pipe past CloseWait.
func TestPipeEndsWithinCloseWait(t *testing.T) {
	caller, callerEnd := pair() // nothing reads the caller's end
	vendorEnd, vendor := pair()
	defer caller.Close()
	defer vendor.Close()
	_ = frames(vendor)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	r := wsproto.Pipe(ctx, callerEnd, vendorEnd, wsproto.PipeOptions{WriteIdle: 3 * time.Second, CloseWait: 100 * time.Millisecond})
	if took := time.Since(start); took > time.Second {
		t.Fatalf("Pipe took %v", took)
	}
	if r.ClosedBy != wsproto.ByBobr || r.Code != wsproto.CloseGoingAway {
		t.Fatalf("result = %+v", r)
	}
}

func TestPipeClosesWithTheCause(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	_, _, callerIn, vendorIn, done := relay(t, ctx, wsproto.PipeOptions{CloseWait: 100 * time.Millisecond})
	cancel(errors.New("bobr: the server is stopping"))
	for _, in := range []<-chan wsproto.Frame{callerIn, vendorIn} {
		if code, reason := wsproto.CloseCode(next(t, in).Payload); code != wsproto.CloseGoingAway || reason != "bobr: the server is stopping" {
			t.Fatalf("close %d %q", code, reason)
		}
	}
	if r := result(t, done); !errors.Is(r.Err, context.Canceled) || r.Reason != "bobr: the server is stopping" {
		t.Fatalf("result = %+v", r)
	}
}

// When bobr ends the socket, a side that answers bobr's close at once (with its code and no reason, as a vendor
// may) does not get its answer to the other side ahead of bobr's own close: each side gets bobr's reason. Each
// round is a race between bobr's close to the caller and the vendor's answer, so it runs many.
func TestPipeKeepsItsCloseWhenASideAnswers(t *testing.T) {
	for i := range 300 {
		caller, callerEnd := pair()
		vendorEnd, vendor := pair()
		callerIn := frames(caller)
		go func() {
			for {
				f, err := vendor.ReadFrame(1 << 20)
				if err != nil {
					return
				}
				if f.Opcode == wsproto.OpClose {
					code, _ := wsproto.CloseCode(f.Payload)
					_ = vendor.WriteRaw(wsproto.CloseFrame(code, "", false))
				}
			}
		}()
		ctx, cancel := context.WithCancelCause(context.Background())
		done := make(chan wsproto.PipeResult, 1)
		go func() { done <- wsproto.Pipe(ctx, callerEnd, vendorEnd, wsproto.PipeOptions{CloseWait: time.Second}) }()
		cancel(errors.New("bobr: the server is stopping"))
		f := next(t, callerIn)
		_ = caller.WriteRaw(wsproto.CloseFrame(wsproto.CloseGoingAway, "", true)) // the caller's reply
		r := result(t, done)
		caller.Close()
		vendor.Close()
		if code, reason := wsproto.CloseCode(f.Payload); f.Opcode != wsproto.OpClose || code != wsproto.CloseGoingAway || reason != "bobr: the server is stopping" {
			t.Fatalf("round %d: the caller's close %d %q", i, code, reason)
		}
		if r.ClosedBy != wsproto.ByBobr || r.Reason != "bobr: the server is stopping" {
			t.Fatalf("round %d: result = %+v", i, r)
		}
	}
}

// tlsPair is pair over TLS: the client's end dialed, the server's end accepted, on net.Pipe, which holds
// nothing, so a write blocks until the other end reads.
func tlsPair(t *testing.T) (client, server *wsproto.Conn) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{"vendor.test"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	a, b := net.Pipe()
	tc := tls.Client(a, &tls.Config{RootCAs: roots, ServerName: "vendor.test"})
	ts := tls.Server(b, &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}})
	errs := make(chan error, 1)
	go func() { errs <- ts.Handshake() }()
	if err := tc.Handshake(); err != nil {
		t.Fatal(err)
	}
	if err := <-errs; err != nil {
		t.Fatal(err)
	}
	return wsproto.NewConn(tc, true), wsproto.NewConn(ts, false)
}

// A TLS side that stopped reading does not hold Pipe 5 s past CloseWait: tls.Conn.Close gives its close notice
// that long, whatever write deadline was set before it.
func TestPipeBoundsTheTLSCloseNotice(t *testing.T) {
	caller, callerEnd := pair()
	vendorEnd, vendor := tlsPair(t)
	defer caller.Close()
	defer vendor.Close()
	_ = frames(caller)
	read := make(chan wsproto.Frame, 1)
	go func() { // the vendor reads bobr's close, then nothing more
		f, _ := vendor.ReadFrame(1 << 20)
		read <- f
	}()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	r := wsproto.Pipe(ctx, callerEnd, vendorEnd, wsproto.PipeOptions{CloseWait: 100 * time.Millisecond})
	if took := time.Since(start); took > 2500*time.Millisecond { // CloseWait, then at most a second for the notice
		t.Fatalf("Pipe took %v", took)
	}
	if r.ClosedBy != wsproto.ByBobr || r.Code != wsproto.CloseGoingAway || r.Reason != "bobr: the socket's time is up" {
		t.Fatalf("result = %+v", r)
	}
	if code, _ := wsproto.CloseCode((<-read).Payload); code != wsproto.CloseGoingAway {
		t.Fatalf("the vendor's close %d, want 1001", code)
	}
}

// Messages read after bobr closed the other side never reach it, so the meter does not count them.
func TestPipeCountsOnlyWhatWentOut(t *testing.T) {
	var mu sync.Mutex
	taps := 0
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	caller, _, callerIn, vendorIn, done := relay(t, ctx, wsproto.PipeOptions{
		CloseWait: 300 * time.Millisecond,
		OnMessage: func(bool, bool, []byte, int64) { mu.Lock(); taps++; mu.Unlock() },
	})
	next(t, callerIn) // bobr's 1001 to each side
	next(t, vendorIn)
	for range 3 {
		_ = caller.WriteRaw(wsproto.Encode(wsproto.OpBinary, []byte("audio"), true))
	}
	result(t, done)
	mu.Lock()
	defer mu.Unlock()
	if taps != 0 {
		t.Fatalf("%d messages counted after bobr's close", taps)
	}
}

// With CallerBinary, each whole binary message from the caller is checked before the vendor gets any of it: a
// fragmented one is held until it is whole and sent as one frame, and a refused one closes both sides with 1008.
// The caller's text and the vendor's binary are not checked, and OnMessage still gets no data for a binary message.
func TestPipeChecksEachCallerBinary(t *testing.T) {
	refused := errors.New("a JSON object")
	var mu sync.Mutex
	var checked []string
	taps := make(chan string, 16) // the two directions' taps come in no set order: wait for each (see tapped)
	caller, vendor, callerIn, vendorIn, done := relay(t, context.Background(), wsproto.PipeOptions{
		CloseWait: 100 * time.Millisecond,
		CallerBinary: func(msg []byte) error {
			mu.Lock()
			defer mu.Unlock()
			checked = append(checked, string(msg))
			if string(msg) == "bad" {
				return refused
			}
			return nil
		},
		OnMessage: func(fromCaller, text bool, data []byte, size int64) {
			taps <- fmt.Sprintf("%t %t %q %d", fromCaller, text, data, size)
		},
	})
	_ = caller.WriteRaw(wsproto.Encode(wsproto.OpBinary, []byte("ok"), true))
	if f := next(t, vendorIn); f.Opcode != wsproto.OpBinary || string(f.Payload) != "ok" || !f.Fin {
		t.Fatalf("ok: %+v", f)
	}
	tapped(t, taps, `true false "" 2`)
	// A fragmented message is held until it is whole, then checked and sent whole; a ping inside it goes on.
	_ = caller.WriteRaw([]byte{0x02, 0x82, 0, 0, 0, 0, 'g', 'o'})
	_ = caller.WriteRaw(wsproto.Encode(wsproto.OpPing, []byte("p"), true))
	if f := next(t, vendorIn); f.Opcode != wsproto.OpPing {
		t.Fatalf("the ping waited: %+v", f)
	}
	_ = caller.WriteRaw([]byte{0x80, 0x82, 0, 0, 0, 0, 'o', 'd'})
	if f := next(t, vendorIn); f.Opcode != wsproto.OpBinary || !f.Fin || !f.Masked || string(f.Payload) != "good" {
		t.Fatalf("whole: %+v %q", f, f.Payload)
	}
	tapped(t, taps, `true false "" 4`)
	// The caller's text and the vendor's binary are not checked.
	_ = caller.WriteRaw(wsproto.Encode(wsproto.OpText, []byte("bad"), true))
	if f := next(t, vendorIn); f.Opcode != wsproto.OpText {
		t.Fatalf("text: %+v", f)
	}
	tapped(t, taps, `true true "bad" 3`)
	_ = vendor.WriteRaw(wsproto.Encode(wsproto.OpBinary, []byte("bad"), false))
	if f := next(t, callerIn); f.Opcode != wsproto.OpBinary {
		t.Fatalf("vendor binary: %+v", f)
	}
	tapped(t, taps, `false false "" 3`)
	// A refused message, even in fragments, never reaches the vendor: both sides get 1008.
	_ = caller.WriteRaw([]byte{0x02, 0x81, 0, 0, 0, 0, 'b'})
	_ = caller.WriteRaw([]byte{0x80, 0x82, 0, 0, 0, 0, 'a', 'd'})
	for _, in := range []<-chan wsproto.Frame{callerIn, vendorIn} {
		if f := next(t, in); f.Opcode != wsproto.OpClose {
			t.Fatalf("got %+v before the close", f)
		} else if code, _ := wsproto.CloseCode(f.Payload); code != wsproto.ClosePolicy {
			t.Fatalf("close code %d, want 1008", code)
		}
	}
	if r := result(t, done); r.ClosedBy != wsproto.ByBobr || r.Code != wsproto.ClosePolicy || !errors.Is(r.Err, refused) ||
		r.Reason != "bobr: a message was refused" {
		t.Fatalf("result = %+v", r)
	}
	mu.Lock()
	defer mu.Unlock()
	if fmt.Sprint(checked) != "[ok good bad]" {
		t.Fatalf("checked %q", checked)
	}
	select { // Pipe has returned, so every tap is in: the refused message has none
	case s := <-taps:
		t.Fatalf("an extra tap %s", s)
	default:
	}
}
