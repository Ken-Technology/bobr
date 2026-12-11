// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package deepgram

import (
	"encoding/json"
	"errors"
	"strings"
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
	// The caller's messages are JSON text: a binary one, which the meter cannot read, never reaches the vendor.
	if plan.URL != "wss://api.deepgram.com/v2/speak?encoding=linear16&mip_opt_out=true&model=flux-drew-en&sample_rate=24000" || !plan.ExtraBodySent ||
		!plan.CallerTextOnly {
		t.Fatalf("URL %s, claim's body sent %v, text only %v", plan.URL, plan.ExtraBodySent, plan.CallerTextOnly)
	}
	plan, err = relayOf(t, target("https://api.eu.deepgram.com", "aura-2-thalia-en", optOut), core.RealtimeSpeak, "encoding=mulaw")
	if err != nil || plan.URL != "wss://api.eu.deepgram.com/v1/speak?encoding=mulaw&mip_opt_out=true&model=aura-2-thalia-en" || !plan.CallerTextOnly {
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

// With no SessionMetadata, a turn whose SpeechMetadata never reached bobr (the caller dropped, or closed the
// socket without a Close message) still bills its characters: the row bills the larger of the two counts.
func TestSpeakMeterLostSpeechMetadata(t *testing.T) {
	speak := func(m *speakMeter, text string) {
		b, _ := json.Marshal(map[string]string{"type": "Speak", "text": text})
		m.Message(true, true, b, int64(len(b)))
	}
	m := newSpeakMeter()
	speak(m, "a")
	m.Message(false, true, []byte(`{"type":"SpeechMetadata","sequence_id":1,"billable_character_count":1}`), 60)
	speak(m, strings.Repeat("x", 5000))
	m.Message(false, false, nil, 10000) // its audio
	if u := m.Usage(time.Second); u.Units != 5001 || !u.UnitsCounted {
		t.Fatalf("lost speech metadata: %+v", u)
	}
	m.Message(false, true, []byte(`{"type":"SessionMetadata","total_billable_character_count":4000}`), 60)
	if u := m.Usage(time.Second); u.Units != 4000 || u.UnitsCounted { // the vendor's session total stands
		t.Fatalf("session metadata: %+v", u)
	}
}

// A caller's Speak message counts the text a vendor could speak, whatever else it carries: a field the vendor
// ignores with any JSON type, a key repeated in another case or the same case, or an escaped key.
func TestSpeakMeterCallerText(t *testing.T) {
	for _, msg := range []string{
		`{"type":"Speak","text":"hello there","billable_character_count":"x"}`,
		`{"type":"Speak","text":"hello there","total_billable_character_count":1.5}`,
		`{"type":"Speak","text":"hello there","TEXT":""}`,
		`{"type":"Speak","Type":"x","text":"hello there"}`,
		`{"type":"Speak","text":"hello there","text":""}`,
		`{"type":"Speak","text":"","text":"hello there"}`,
		`{"Type":"Speak","TEXT":"hello there"}`,
		`{"type":"Clear","type":"Speak","t\u0065xt":"hello there"}`,
		`{"type":"Speak","text":"hello there","extra":{"text":"","type":"Flush"}}`,
	} {
		m := newSpeakMeter()
		m.Message(true, true, []byte(msg), int64(len(msg)))
		if u := m.Usage(time.Second); u.Units != 11 || !u.UnitsCounted {
			t.Errorf("%s: units %v counted %v, want 11 counted", msg, u.Units, u.UnitsCounted)
		}
	}
	for _, msg := range []string{
		`{"type":"Flush","text":"hello there"}`,
		`{"type":"speak","text":"hello there"}`,
		`{"text":"hello there"}`,
		`{"type":"Speak","text":11}`,
		`["Speak","hello there"]`,
		`hello there`,
	} {
		m := newSpeakMeter()
		m.Message(true, true, []byte(msg), int64(len(msg)))
		if u := m.Usage(time.Second); u.Units != 0 {
			t.Errorf("%s: units %v, want 0", msg, u.Units)
		}
	}
}
