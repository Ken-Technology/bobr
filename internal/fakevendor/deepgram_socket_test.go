// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/wsproto"
)

func dgDial(t *testing.T, v *Vendor, path, key string) (*wsproto.Conn, error) {
	t.Helper()
	c, _, err := wsproto.Dial(context.Background(), "ws"+strings.TrimPrefix(v.URL, "http")+path,
		http.Header{"Authorization": {"Token " + key}}, nil, nil)
	if err == nil {
		t.Cleanup(func() { c.Close() })
	}
	return c, err
}

func readText(t *testing.T, c *wsproto.Conn) string {
	t.Helper()
	for {
		f, err := c.ReadFrame(1 << 20)
		if err != nil {
			t.Fatal(err)
		}
		if f.Opcode == wsproto.OpText || f.Opcode == wsproto.OpClose {
			return string(f.Payload)
		}
	}
}

func TestDeepgramListenSocket(t *testing.T) {
	v := Start(t)
	v.Key = "k-dg"
	if _, err := dgDial(t, v, "/v1/listen?encoding=linear16&sample_rate=16000", "wrong"); err == nil {
		t.Fatal("a wrong key opened a socket")
	}
	c, err := dgDial(t, v, "/v1/listen?encoding=linear16&sample_rate=16000", "k-dg")
	if err != nil {
		t.Fatal(err)
	}
	_ = c.WriteRaw(wsproto.Encode(wsproto.OpBinary, make([]byte, 32000), true))
	if got := readText(t, c); !strings.Contains(got, `"type":"Results"`) {
		t.Fatalf("results: %s", got)
	}
	_ = c.WriteRaw(wsproto.Encode(wsproto.OpPing, []byte("p"), true))
	if f, err := c.ReadFrame(125); err != nil || f.Opcode != wsproto.OpPong || string(f.Payload) != "p" {
		t.Fatalf("pong: %+v %v", f, err)
	}
	_ = c.WriteRaw(wsproto.Encode(wsproto.OpText, []byte(`{"type":"Finalize"}`), true))
	if got := readText(t, c); !strings.Contains(got, `"from_finalize":true`) {
		t.Fatalf("finalize: %s", got)
	}
	_ = c.WriteRaw(wsproto.Encode(wsproto.OpText, []byte(`{"type":"CloseStream"}`), true))
	if got := readText(t, c); !strings.Contains(got, `"type":"Metadata"`) || !strings.Contains(got, `"duration":1`) {
		t.Fatalf("metadata: %s", got)
	}
	f, err := c.ReadFrame(125)
	if code, _ := wsproto.CloseCode(f.Payload); err != nil || f.Opcode != wsproto.OpClose || code != wsproto.CloseNormal {
		t.Fatalf("close: %+v %v", f, err)
	}
	_ = c.WriteRaw(wsproto.CloseFrame(wsproto.CloseNormal, "", true))
	reqs := v.Requests()
	last := reqs[len(reqs)-1]
	if last.Pattern != "GET /v1/listen" || len(last.Messages) != 3 || last.Messages[0].Text || len(last.Messages[0].Data) != 32000 ||
		string(last.Messages[1].Data) != `{"type":"Finalize"}` || string(last.Messages[2].Data) != `{"type":"CloseStream"}` {
		t.Fatalf("logged %s with %d messages", last.Pattern, len(last.Messages))
	}
}

func TestDeepgramFluxSocketAndScriptedRefusal(t *testing.T) {
	v := Start(t)
	v.Key = "k-dg"
	v.Script(Reply{Status: http.StatusTooManyRequests, Path: "/v2/listen"})
	_, err := dgDial(t, v, "/v2/listen", "k-dg")
	var he *wsproto.HandshakeError
	if !errors.As(err, &he) || he.Status != http.StatusTooManyRequests {
		t.Fatalf("scripted 429: %v", err)
	}
	c, err := dgDial(t, v, "/v2/listen?encoding=linear16&sample_rate=16000", "k-dg")
	if err != nil {
		t.Fatal(err)
	}
	if got := readText(t, c); !strings.Contains(got, `"type":"Connected"`) {
		t.Fatalf("connected: %s", got)
	}
	// A message in two fragments is one message.
	_ = c.WriteRaw(append(fragment(wsproto.OpBinary, make([]byte, 1600), false), fragment(wsproto.OpContinuation, make([]byte, 1600), true)...))
	if got := readText(t, c); !strings.Contains(got, `"type":"TurnInfo"`) || !strings.Contains(got, `"audio_window_end":0.1`) {
		t.Fatalf("turn info: %s", got)
	}
	_ = c.WriteRaw(wsproto.CloseFrame(wsproto.CloseNormal, "", true))
	if f, err := c.ReadFrame(125); err != nil || f.Opcode != wsproto.OpClose {
		t.Fatalf("close reply: %+v %v", f, err)
	}
	reqs := v.Requests()
	last := reqs[len(reqs)-1]
	if last.Pattern != "GET /v2/listen" || len(last.Messages) != 1 || len(last.Messages[0].Data) != 3200 {
		t.Fatalf("logged %s with %d messages", last.Pattern, len(last.Messages))
	}
}

func TestDeepgramListenSocketNeedsAnUpgrade(t *testing.T) {
	v := Start(t)
	resp, err := http.Get(v.URL + "/v1/listen")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("a plain GET: %d", resp.StatusCode)
	}
}

// fragment is one masked frame of op with payload, final or not.
func fragment(op byte, payload []byte, fin bool) []byte {
	b := wsproto.Encode(op, payload, true)
	if !fin {
		b[0] &^= 0x80
	}
	return b
}
