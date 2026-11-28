// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// TestStalledReaderIsCutOff checks that a caller that stops reading a stream, and keeps its connection open,
// is cut off once a write blocks for writeIdle, so its call frees the vendor's only concurrency slot.
func TestStalledReaderIsCutOff(t *testing.T) {
	t.Cleanup(server.SetWriteIdle(300 * time.Millisecond))
	srv := servertest.Start(t)
	fv := fakevendor.Start(t)
	srv.RegisterSlice(t, fv, nil)

	// fake-a takes one call at a time.
	obj, err := srv.Store.GetObject(context.Background(), "demo", core.KindModel, "small-1")
	if err != nil {
		t.Fatal(err)
	}
	var model core.ModelSpec
	if err := json.Unmarshal(obj.Spec, &model); err != nil {
		t.Fatal(err)
	}
	model.Route[0].Vendors[0].Limits.Concurrency = 1
	spec, _ := json.Marshal(map[string]any{"spec": model})
	if resp, body := srv.Do(t, "PUT", "/admin/v1/objects/model/small-1", string(spec), core.HeaderReason, "one at a time"); resp.StatusCode != 200 {
		t.Fatalf("limit fake-a: %d %s", resp.StatusCode, body)
	}

	// Every answer streams 20000 pieces of 1 KiB: far more than the socket buffers hold.
	piece := strings.Repeat("x", 1024)
	pieces := make([]string, 20000)
	for i := range pieces {
		pieces[i] = piece
	}
	fv.SetDefault(fakevendor.Reply{Stream: &fakevendor.StreamReply{Pieces: pieces}})
	const body = `{"model":"small-1","messages":[{"role":"user","content":"hi"}],"stream":true}`

	// The stalled caller: it reads the status line, then nothing more, and keeps the connection open. It calls
	// bobr's handler on a listener whose connections have a small send buffer, so the stream's writes block
	// after some 40 KiB. Loopback grows a send buffer to a few MiB, which a busy machine took seconds to fill.
	hs := httptest.NewUnstartedServer(srv.Handler)
	hs.Listener = smallSendBuffers{hs.Listener}
	hs.Start()
	defer hs.Close()
	conn, err := net.Dial("tcp", hs.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.(*net.TCPConn).SetReadBuffer(4096)
	fmt.Fprintf(conn, "POST /v1/chat/completions HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer %s\r\n%s: support.reply\r\n%s: stalled\r\n"+
		"Content-Type: application/json\r\nContent-Length: %d\r\n\r\n%s",
		hs.Listener.Addr(), srv.AdminKey, core.HeaderOperation, core.HeaderTenant, len(body), body)
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	status, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil || !strings.HasPrefix(status, "HTTP/1.1 200") {
		t.Fatalf("stalled call: status line %q, %v", status, err)
	}

	// A normal caller gets the slot once the stalled call is cut off, and its whole answer: a short one, so the
	// test does not wait on 20 MiB more. The calls refused meanwhile never reach fake-a, so this reply is the
	// next it gives. Without the cut-off the stalled call holds the slot until the test ends.
	fv.Script(fakevendor.Reply{Stream: &fakevendor.StreamReply{Pieces: []string{"Hello", " again"}}})
	start := time.Now()
	deadline := start.Add(60 * time.Second)
	for {
		req, _ := http.NewRequest("POST", srv.URL+"/v1/chat/completions", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+srv.AdminKey)
		req.Header.Set(core.HeaderOperation, "support.reply")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode == 200 {
			if !strings.Contains(string(got), `"Hello"`) || !strings.Contains(string(got), `" again"`) || !strings.HasSuffix(string(got), "data: [DONE]\n\n") {
				t.Fatalf("the normal call's answer is not whole: %.500s", got)
			}
			t.Logf("the normal call got the slot after %v", time.Since(start).Round(time.Millisecond))
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the normal call still answers %d after 60 seconds: %.300s", resp.StatusCode, got)
		}
		time.Sleep(50 * time.Millisecond)
	}

	// The stalled call ended as canceled.
	srv.Settle(t)
	rows, _, err := srv.Store.ListCalls(context.Background(), "demo", core.CallFilter{Tenant: "stalled"})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Status != "error" || rows[0].ErrorKind != "canceled" {
		var got []string
		for _, r := range rows {
			got = append(got, r.Status+" "+string(r.ErrorKind))
		}
		t.Fatalf("the stalled call's rows: %q, want one error canceled", got)
	}
}

// TestDeadlineWriterKeepsFlusher checks that a handler behind the wrapper still flushes, through
// http.ResponseController and through http.Flusher, so a stream reaches the client piece by piece.
func TestDeadlineWriterKeepsFlusher(t *testing.T) {
	read := make(chan struct{})
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w = server.WithWriteDeadline(w)
		f, ok := w.(http.Flusher)
		if !ok {
			t.Error("the wrapper is not an http.Flusher")
			return
		}
		_, _ = io.WriteString(w, "one\n")
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Errorf("ResponseController.Flush: %v", err)
		}
		// Each wait also ends when the client hangs up, so a failed check ends the test instead of
		// leaving hs.Close to wait on this handler.
		select { // the client read "one" before the handler returned: it was flushed
		case <-read:
		case <-r.Context().Done():
			return
		}
		_, _ = io.WriteString(w, "two\n")
		f.Flush()
		select {
		case <-read:
		case <-r.Context().Done():
		}
	}))
	defer hs.Close()

	resp, err := http.Get(hs.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	br := bufio.NewReader(resp.Body)
	for _, want := range []string{"one\n", "two\n"} {
		line := make(chan string, 1)
		go func() { s, _ := br.ReadString('\n'); line <- s }()
		select {
		case got := <-line:
			if got != want {
				t.Fatalf("read %q, want %q", got, want)
			}
		case <-time.After(5 * time.Second):
			close(read)
			t.Fatalf("%q was not flushed within 5 seconds", want)
		}
		read <- struct{}{}
	}
}

// TestSlowReaderGetsALargeWrite checks that a client reading steadily, too slowly to take one large Write
// within writeIdle, still gets all of it: the deadline moves for each piece of the Write, not once per
// Write. An answer that writeJSON encodes goes out in one Write.
func TestSlowReaderGetsALargeWrite(t *testing.T) {
	t.Cleanup(server.SetWriteIdle(300 * time.Millisecond))
	body := bytes.Repeat([]byte("x"), 4<<20)
	hs := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w = server.WithWriteDeadline(w)
		_, _ = w.Write(body)
	}))
	hs.Listener = smallSendBuffers{hs.Listener}
	hs.Start()
	defer hs.Close()

	// The client's buffer is small too, so the 4 MiB wait on its reading, not in the kernel.
	conn, err := net.Dial("tcp", hs.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.(*net.TCPConn).SetReadBuffer(32 << 10)
	fmt.Fprintf(conn, "GET / HTTP/1.1\r\nHost: bobr\r\n\r\n")
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	// 4 MiB a second: the whole answer takes about a second, over three times writeIdle, while one
	// 64 KiB piece takes about 16 ms.
	const rate = 4 << 20
	start := time.Now()
	buf := make([]byte, 32<<10)
	got := 0
	for {
		n, err := resp.Body.Read(buf)
		got += n
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("cut off after %d of %d bytes, %s in: %v", got, len(body), time.Since(start).Round(time.Millisecond), err)
		}
		time.Sleep(time.Until(start.Add(time.Duration(got) * time.Second / rate)))
	}
	if got != len(body) {
		t.Fatalf("read %d bytes, want %d", got, len(body))
	}
}

// smallSendBuffers is a listener whose connections have a small send buffer, so a large write waits
// on the client's reading.
type smallSendBuffers struct{ net.Listener }

func (l smallSendBuffers) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if tc, ok := c.(*net.TCPConn); ok {
		_ = tc.SetWriteBuffer(32 << 10)
	}
	return c, err
}

// syncBuffer is a log's output, safe to read while the server writes it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
