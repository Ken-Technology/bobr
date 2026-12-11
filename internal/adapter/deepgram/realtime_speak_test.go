// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package deepgram

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestRelaySpeak(t *testing.T) {
	tg := target("https://api.deepgram.com", "flux-drew-en", nil)
	tg.ExtraBody = map[string]json.RawMessage{"mip_opt_out": json.RawMessage(`true`)}
	plan, err := relayOf(t, tg, core.RealtimeSpeak, "encoding=linear16&sample_rate=24000")
	if err != nil {
		t.Fatal(err)
	}
	if plan.URL != "wss://api.deepgram.com/v2/speak?encoding=linear16&mip_opt_out=true&model=flux-drew-en&sample_rate=24000" || !plan.ExtraBodySent {
		t.Fatalf("URL %s, claim's body sent %v", plan.URL, plan.ExtraBodySent)
	}
	plan, err = relayOf(t, target("https://api.eu.deepgram.com", "aura-2-thalia-en", optOut), core.RealtimeSpeak, "encoding=mulaw")
	if err != nil || plan.URL != "wss://api.eu.deepgram.com/v1/speak?encoding=mulaw&mip_opt_out=true&model=aura-2-thalia-en" {
		t.Fatalf("v1: %v %v", plan, err)
	}
	_, err = relayOf(t, tg, core.RealtimeSpeak, "voice=x")
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != core.ErrBadRequest {
		t.Fatalf("unknown parameter: %v", err)
	}
}

func TestSpeakMeter(t *testing.T) {
	speak := func(m *speakMeter, text string) {
		b, _ := json.Marshal(map[string]string{"type": "Speak", "text": text})
		m.Message(true, true, b, int64(len(b)))
	}
	m := newSpeakMeter()
	speak(m, "héllo")
	speak(m, "there")
	m.Message(false, false, nil, 4096) // audio
	if u := m.Usage(time.Second); u.Units != 10 || !u.UnitsCounted || u.UnitKind != core.UnitCharacter || u.Facts[core.FactRealtime] != "speak" {
		t.Fatalf("counted: %+v", u)
	}
	m.Message(false, true, []byte(`{"type":"SpeechMetadata","billable_character_count":6}`), 50)
	m.Message(false, true, []byte(`{"type":"SpeechMetadata","billable_character_count":5}`), 50)
	m.Message(false, true, []byte(`{"type":"SessionMetadata"}`), 30)                                   // no total: the counts above stand
	m.Message(true, true, []byte(`{"type":"SessionMetadata","total_billable_character_count":1}`), 60) // only from the vendor
	if u := m.Usage(time.Second); u.Units != 11 || u.UnitsCounted {
		t.Fatalf("speech metadata: %+v", u)
	}
	m.Message(false, true, []byte(`{"type":"SessionMetadata","total_billable_character_count":12}`), 60)
	if u := m.Usage(time.Second); u.Units != 12 || u.UnitsCounted || len(u.Raw) == 0 {
		t.Fatalf("session metadata: %+v", u)
	}
}
