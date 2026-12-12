// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server"
	"github.com/Ken-Technology/bobr/internal/wsproto"
)

// liveSocket registers a Deepgram vendor on fv (vendor fake-dg, model live-1, operation support.listen) and opens a
// listen socket through bobr, with a goroutine reading its frames.
func liveSocket(t *testing.T, fv *fakevendor.Vendor, base, key string) (*wsproto.Conn, <-chan wsproto.Frame) {
	t.Helper()
	for _, w := range [][2]string{
		{"/admin/v1/objects/vendor/fake-dg", `{"spec":{"adapter":"deepgram","base_url":"` + fv.URL + `","key_ref":"fake-dg"}}`},
		{"/admin/v1/secrets/fake-dg", `{"value":"k-dg"}`},
		{"/admin/v1/objects/model/live-1", `{"spec":{"types":["realtime"],"route":[{"vendors":[{"vendor":"fake-dg","vendor_model":"nova-3"}]}]}}`},
		{"/admin/v1/objects/operation/support.listen", `{"spec":{"group":"support","type":"realtime","settings":{"model":"live-1"}}}`},
	} {
		req, _ := http.NewRequest("PUT", base+w[0], strings.NewReader(w[1]))
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("X-Bobr-Reason", "test")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 200 && resp.StatusCode != 204 {
			t.Fatalf("PUT %s: %d", w[0], resp.StatusCode)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	h := http.Header{"Authorization": {"Bearer " + key}, "X-Bobr-Operation": {"support.listen"}}
	conn, _, err := wsproto.Dial(ctx, "ws"+strings.TrimPrefix(base, "http")+"/v1/realtime/listen?encoding=linear16&sample_rate=16000", h, nil, nil)
	if err != nil {
		t.Fatalf("socket: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	in := make(chan wsproto.Frame, 16)
	go func() {
		defer close(in)
		for {
			f, err := conn.ReadFrame(1 << 20)
			if err != nil {
				return
			}
			in <- f
		}
	}()
	return conn, in
}

func nextFrame(t *testing.T, in <-chan wsproto.Frame) wsproto.Frame {
	t.Helper()
	select {
	case f, ok := <-in:
		if !ok {
			t.Fatal("the socket ended")
		}
		return f
	case <-time.After(10 * time.Second):
		t.Fatal("no frame within 10 s")
	}
	return wsproto.Frame{}
}

// A stop lets an open realtime socket finish: it keeps relaying after the listener has closed, past the wait for
// the requests in flight, Serve returns once it ends, and its row is ok.
func TestStopLetsARealtimeSocketFinish(t *testing.T) {
	t.Cleanup(server.SetStopWait(100 * time.Millisecond))
	fv := fakevendor.Start(t)
	base, key, dbURL, stop, done := serveSlice(t, fv, 30*time.Second)
	conn, in := liveSocket(t, fv, base, key)
	stop()
	for i := 0; ; i++ { // the stop has begun once the listener refuses
		resp, err := http.Get(base + "/healthz")
		if err != nil {
			break
		}
		resp.Body.Close()
		if i == 100 {
			t.Fatal("the listener still answers after the stop")
		}
		time.Sleep(20 * time.Millisecond)
	}
	// Past stopWait, only the drain holds the ledger open.
	time.Sleep(500 * time.Millisecond)
	_ = conn.WriteRaw(wsproto.Encode(wsproto.OpBinary, make([]byte, 32000), true)) // 1 second of audio
	if f := nextFrame(t, in); !strings.Contains(string(f.Payload), `"type":"Results"`) {
		t.Fatalf("results during the stop: %s", f.Payload)
	}
	select {
	case err := <-done:
		t.Fatalf("Serve returned %v while a socket was open", err)
	default:
	}
	_ = conn.WriteRaw(wsproto.CloseFrame(wsproto.CloseNormal, "", true))
	if f := nextFrame(t, in); f.Opcode != wsproto.OpClose {
		t.Fatalf("close reply: %+v", f)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve returned %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Serve did not return after the last socket ended")
	}
	if rows := ledgerRows(t, dbURL); len(rows) != 1 || strings.TrimSpace(rows[0]) != "ok" {
		t.Fatalf("ledger rows = %q", rows)
	}
}

// A socket that outlasts BOBR_SHUTDOWN_TIMEOUT is closed with 1001, and its row is written before the ledger
// closes.
func TestStopClosesARealtimeSocketAtTheTimeout(t *testing.T) {
	fv := fakevendor.Start(t)
	base, key, dbURL, stop, done := serveSlice(t, fv, 300*time.Millisecond)
	conn, in := liveSocket(t, fv, base, key)
	stop()
	f := nextFrame(t, in)
	if code, reason := wsproto.CloseCode(f.Payload); f.Opcode != wsproto.OpClose || code != wsproto.CloseGoingAway || reason != "bobr: the server is stopping" {
		t.Fatalf("close = %d %q", code, reason)
	}
	_ = conn.WriteRaw(wsproto.CloseFrame(wsproto.CloseGoingAway, "", true))
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve returned %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("Serve did not return")
	}
	if rows := ledgerRows(t, dbURL); len(rows) != 1 || rows[0] != "error canceled" {
		t.Fatalf("ledger rows = %q", rows)
	}
}
