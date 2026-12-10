// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package wsproto_test

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/wsproto"
)

func TestAcceptKey(t *testing.T) {
	if got := wsproto.AcceptKey("dGhlIHNhbXBsZSBub25jZQ=="); got != "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=" {
		t.Fatalf("AcceptKey = %q", got)
	}
}

// echoServer accepts every upgrade on any path but /busy (429) and sends back each data message it reads,
// until a close, which it answers with the same code.
func echoServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/busy" {
			w.Header().Set("Retry-After", "2")
			http.Error(w, `{"err_msg":"busy"}`, http.StatusTooManyRequests)
			return
		}
		c, err := wsproto.Accept(w, r, http.Header{"X-Test": {"yes"}})
		if err != nil {
			return
		}
		defer c.Close()
		for {
			f, err := c.ReadFrame(1 << 20)
			if err != nil {
				return
			}
			switch f.Opcode {
			case wsproto.OpClose:
				code, _ := wsproto.CloseCode(f.Payload)
				_ = c.WriteRaw(wsproto.CloseFrame(code, "", false))
				return
			case wsproto.OpText, wsproto.OpBinary:
				_ = c.WriteRaw(wsproto.Encode(f.Opcode, f.Payload, false))
			}
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func wsURL(srv *httptest.Server, path string) string {
	return "ws" + strings.TrimPrefix(srv.URL, "http") + path
}

func TestDialAcceptEcho(t *testing.T) {
	srv := echoServer(t)
	c, resp, err := wsproto.Dial(context.Background(), wsURL(srv, "/x?a=1"), http.Header{"Authorization": {"Token k"}}, &net.Dialer{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if resp.StatusCode != http.StatusSwitchingProtocols || resp.Header.Get("X-Test") != "yes" {
		t.Fatalf("handshake: %d %v", resp.StatusCode, resp.Header)
	}
	big := strings.Repeat("a", 70000) // a 64-bit length
	for _, msg := range []string{"hello", strings.Repeat("b", 300), big} {
		if err := c.WriteRaw(wsproto.Encode(wsproto.OpText, []byte(msg), true)); err != nil {
			t.Fatal(err)
		}
		f, err := c.ReadFrame(1 << 20)
		if err != nil || f.Opcode != wsproto.OpText || string(f.Payload) != msg || f.Masked || !f.Fin {
			t.Fatalf("echo of %d bytes: %d bytes, %v", len(msg), len(f.Payload), err)
		}
	}
	if err := c.WriteRaw(wsproto.CloseFrame(wsproto.CloseNormal, "bye", true)); err != nil {
		t.Fatal(err)
	}
	f, err := c.ReadFrame(125)
	if code, _ := wsproto.CloseCode(f.Payload); err != nil || f.Opcode != wsproto.OpClose || code != wsproto.CloseNormal {
		t.Fatalf("close reply: %+v %v", f, err)
	}
}

func TestDialRefused(t *testing.T) {
	srv := echoServer(t)
	_, _, err := wsproto.Dial(context.Background(), wsURL(srv, "/busy"), nil, &net.Dialer{}, nil)
	var he *wsproto.HandshakeError
	if !errors.As(err, &he) || he.Status != http.StatusTooManyRequests || he.Header.Get("Retry-After") != "2" || !strings.Contains(string(he.Body), "busy") {
		t.Fatalf("err = %v", err)
	}
}

func TestCheckUpgrade(t *testing.T) {
	r := httptest.NewRequest("GET", "/v1/realtime/listen", nil)
	if wsproto.CheckUpgrade(r) == nil {
		t.Fatal("a plain GET passed")
	}
	r.Header.Set("Connection", "keep-alive, Upgrade")
	r.Header.Set("Upgrade", "websocket")
	r.Header.Set("Sec-WebSocket-Version", "13")
	r.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
	if err := wsproto.CheckUpgrade(r); err != nil {
		t.Fatal(err)
	}
}

func TestReadFrameRules(t *testing.T) {
	for name, tc := range map[string]struct {
		client bool   // the reading side
		raw    []byte // what the other side sends
		want   error
	}{
		"unmasked to a server": {false, wsproto.Encode(wsproto.OpText, []byte("x"), false), wsproto.ErrProtocol},
		"masked to a client":   {true, wsproto.Encode(wsproto.OpText, []byte("x"), true), wsproto.ErrProtocol},
		"rsv1 set":             {true, []byte{0xC1, 0x00}, wsproto.ErrProtocol},
		"fragmented ping":      {true, []byte{0x09, 0x00}, wsproto.ErrProtocol},
		"reserved opcode":      {true, []byte{0x83, 0x00}, wsproto.ErrProtocol},
		"over max":             {true, wsproto.Encode(wsproto.OpBinary, make([]byte, 9), false), wsproto.ErrTooBig},
	} {
		t.Run(name, func(t *testing.T) {
			a, b := net.Pipe()
			defer a.Close()
			defer b.Close()
			go func() { _, _ = b.Write(tc.raw) }()
			_ = a.SetDeadline(time.Now().Add(5 * time.Second))
			if _, err := wsproto.NewConn(a, tc.client).ReadFrame(8); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

// wrapped stands for a server's writer wrapper: it reaches the connection only through Unwrap.
type wrapped struct{ http.ResponseWriter }

func (w wrapped) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func TestAcceptClearsTheDeadline(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The server's write deadline, set before the handler, must not cut the socket off.
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(50 * time.Millisecond))
		c, err := wsproto.Accept(wrapped{w}, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer c.Close()
		time.Sleep(150 * time.Millisecond)
		_ = c.WriteRaw(wsproto.Encode(wsproto.OpText, []byte("late"), false))
	}))
	defer srv.Close()
	c, _, err := wsproto.Dial(context.Background(), wsURL(srv, "/"), nil, &net.Dialer{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if f, err := c.ReadFrame(125); err != nil || string(f.Payload) != "late" {
		t.Fatalf("frame %q, %v", f.Payload, err)
	}
}

// A caller that hangs up must not end the request's context: a Pipe on a context made from it would then
// see bobr end the socket instead of the caller.
func TestAcceptLeavesTheRequestContext(t *testing.T) {
	got := make(chan error, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := wsproto.Accept(w, r, nil)
		if err != nil {
			got <- err
			return
		}
		defer c.Close()
		_, _ = c.ReadFrame(125) // ends when the client hangs up
		got <- r.Context().Err()
	}))
	defer srv.Close()
	c, _, err := wsproto.Dial(context.Background(), wsURL(srv, "/"), nil, &net.Dialer{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = c.Close()
	select {
	case err := <-got:
		if err != nil {
			t.Fatalf("the request's context ended with the socket: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the server did not see the client hang up")
	}
}

func TestAcceptKeepsBytesSentWithTheUpgrade(t *testing.T) {
	got := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := wsproto.Accept(w, r, nil)
		if err != nil {
			got <- err.Error()
			return
		}
		defer c.Close()
		f, err := c.ReadFrame(125)
		if err != nil {
			got <- err.Error()
			return
		}
		got <- string(f.Payload)
	}))
	defer srv.Close()
	nc, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	// One write: the server's reader takes the frame in with the request.
	upgrade := "GET / HTTP/1.1\r\nHost: x\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n" +
		"Sec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n\r\n"
	if _, err := nc.Write(append([]byte(upgrade), wsproto.Encode(wsproto.OpText, []byte("early"), true)...)); err != nil {
		t.Fatal(err)
	}
	select {
	case s := <-got:
		if s != "early" {
			t.Fatalf("the server read %q", s)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the server read nothing")
	}
}

func TestDialNeverOffersOrTakesAnExtension(t *testing.T) {
	offered := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		offered <- r.Header.Get("Sec-WebSocket-Extensions")
		nc, rw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer nc.Close()
		_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " +
			wsproto.AcceptKey(r.Header.Get("Sec-WebSocket-Key")) + "\r\nSec-WebSocket-Extensions: permessage-deflate\r\n\r\n")
		_ = rw.Flush()
	}))
	defer srv.Close()
	_, _, err := wsproto.Dial(context.Background(), wsURL(srv, "/"), http.Header{"Sec-WebSocket-Extensions": {"permessage-deflate"}}, &net.Dialer{}, nil)
	if !errors.Is(err, wsproto.ErrProtocol) {
		t.Fatalf("err = %v, want a protocol error", err)
	}
	if ext := <-offered; ext != "" {
		t.Fatalf("Dial offered %q", ext)
	}
}

func TestDialEndsWithItsContext(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() { // reads the upgrade and never answers it
		if c, err := ln.Accept(); err == nil {
			defer c.Close()
			_, _ = io.Copy(io.Discard, c)
		}
	}()
	ctx, cancel := context.WithCancel(context.Background()) // no deadline: only its end can stop the handshake
	time.AfterFunc(50*time.Millisecond, cancel)
	done := make(chan error, 1)
	go func() {
		_, _, err := wsproto.Dial(ctx, "ws://"+ln.Addr().String()+"/", nil, &net.Dialer{}, nil)
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Dial went on after its context ended")
	}
}
