// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/wsproto"
)

func TestDeepgramAgentSocket(t *testing.T) {
	v := Start(t)
	v.Key = "k-dg"
	c, err := dgDial(t, v, "/v1/agent/converse", "k-dg")
	if err != nil {
		t.Fatal(err)
	}
	if got := readText(t, c); !strings.Contains(got, `"type":"Welcome"`) {
		t.Fatalf("welcome: %s", got)
	}
	_ = c.WriteRaw(wsproto.Encode(wsproto.OpText, []byte(`{"type":"Settings","mip_opt_out":true}`), true))
	if got := readText(t, c); !strings.Contains(got, `"type":"SettingsApplied"`) {
		t.Fatalf("applied: %s", got)
	}
	_ = c.WriteRaw(wsproto.Encode(wsproto.OpBinary, make([]byte, 640), true))
	f, err := c.ReadFrame(1 << 20)
	if err != nil || f.Opcode != wsproto.OpBinary || len(f.Payload) != 640 {
		t.Fatalf("echoed audio: %+v %v", f, err)
	}
	// A socket whose first message is not Settings gets an Error and a 1008 close.
	c2, err := dgDial(t, v, "/v1/agent/converse", "k-dg")
	if err != nil {
		t.Fatal(err)
	}
	_ = readText(t, c2) // Welcome
	_ = c2.WriteRaw(wsproto.Encode(wsproto.OpBinary, make([]byte, 10), true))
	if got := readText(t, c2); !strings.Contains(got, `"type":"Error"`) {
		t.Fatalf("error: %s", got)
	}
	f, _ = c2.ReadFrame(125)
	if code, _ := wsproto.CloseCode(f.Payload); f.Opcode != wsproto.OpClose || code != wsproto.ClosePolicy {
		t.Fatalf("close: %+v", f)
	}
}
