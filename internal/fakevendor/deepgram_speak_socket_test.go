// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/wsproto"
)

func TestDeepgramSpeakSockets(t *testing.T) {
	v := Start(t)
	v.Key = "k-dg"
	// v1: Metadata first; Flush answers the audio (2 bytes a character) then Flushed.
	c, err := dgDial(t, v, "/v1/speak?model=aura-2-thalia-en&encoding=linear16", "k-dg")
	if err != nil {
		t.Fatal(err)
	}
	if got := readText(t, c); !strings.Contains(got, `"type":"Metadata"`) {
		t.Fatalf("metadata: %s", got)
	}
	_ = c.WriteRaw(wsproto.Encode(wsproto.OpText, []byte(`{"type":"Speak","text":"hello"}`), true))
	_ = c.WriteRaw(wsproto.Encode(wsproto.OpText, []byte(`{"type":"Flush"}`), true))
	f, err := c.ReadFrame(1 << 20)
	if err != nil || f.Opcode != wsproto.OpBinary || len(f.Payload) != 10 {
		t.Fatalf("audio: %+v %v", f, err)
	}
	if got := readText(t, c); !strings.Contains(got, `"type":"Flushed"`) {
		t.Fatalf("flushed: %s", got)
	}
	// v2: Flush answers SpeechStarted, audio, SpeechMetadata; Close answers SessionMetadata and a 1000 close.
	c2, err := dgDial(t, v, "/v2/speak?model=flux-drew-en", "k-dg")
	if err != nil {
		t.Fatal(err)
	}
	_ = c2.WriteRaw(wsproto.Encode(wsproto.OpText, []byte(`{"type":"Speak","text":"hi there"}`), true))
	_ = c2.WriteRaw(wsproto.Encode(wsproto.OpText, []byte(`{"type":"Flush"}`), true))
	if got := readText(t, c2); !strings.Contains(got, `"type":"SpeechStarted"`) {
		t.Fatalf("started: %s", got)
	}
	if got := readText(t, c2); !strings.Contains(got, `"billable_character_count":8`) {
		t.Fatalf("speech metadata: %s", got)
	}
	_ = c2.WriteRaw(wsproto.Encode(wsproto.OpText, []byte(`{"type":"Close"}`), true))
	if got := readText(t, c2); !strings.Contains(got, `"total_billable_character_count":8`) {
		t.Fatalf("session metadata: %s", got)
	}
}
