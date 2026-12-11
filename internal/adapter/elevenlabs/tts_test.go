// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package elevenlabs

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// audio is a fake MP3 answer.
var audio = append([]byte("ID3"), bytes.Repeat([]byte{0xff, 0xfb}, 100)...)

// speak calls Speak on a stub vendor that answers the audio with the given headers.
func speak(t *testing.T, header map[string]string, tgt func(*core.Target), req *core.SpeakRequest) (*stubVendor, *core.SpeakResponse, error) {
	t.Helper()
	stub := newStub(t, 200, header, audio)
	tg := target(stub.URL, "eleven_flash_v2_5")
	if tgt != nil {
		tgt(&tg)
	}
	if req.MaxBytes == 0 {
		req.MaxBytes = 1 << 20
	}
	resp, err := New(stub.Client()).Speak(context.Background(), tg, req)
	return stub, resp, err
}

func TestSpeakGolden(t *testing.T) {
	stub, resp, err := speak(t, map[string]string{"Content-Type": "audio/mpeg", "character-cost": "28"}, nil,
		&core.SpeakRequest{Input: "Hello there, this is a test.", Voice: "v-123", ResponseFormat: "mp3", Instructions: "Speak warmly."})
	if err != nil {
		t.Fatal(err)
	}
	got := stub.last(t)
	if got.Method != "POST" || got.Path != "/v1/text-to-speech/v-123" || got.RawQuery != "output_format=mp3_44100_128" {
		t.Fatalf("sent %s %s?%s", got.Method, got.Path, got.RawQuery)
	}
	if got.Header.Get("xi-api-key") != "k-el" || got.Header.Get("Authorization") != "" ||
		got.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("headers %v", got.Header)
	}
	var want bytes.Buffer
	if err := json.Compact(&want, golden(t, "tts_request.json")); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Body, want.Bytes()) {
		t.Fatalf("body\n%s\nwant\n%s", got.Body, want.Bytes())
	}
	if !bytes.Equal(resp.Audio, audio) || resp.ContentType != "audio/mpeg" {
		t.Fatalf("answer %d bytes, %q", len(resp.Audio), resp.ContentType)
	}
	u := resp.Usage
	if u.Units != 28 || u.UnitKind != core.UnitCharacter || u.UnitsCounted || len(u.Facts) != 1 || u.Facts[core.FactVoice] != "v-123" {
		t.Fatalf("usage %+v", u)
	}
}

func TestSpeakSettingsAndFormats(t *testing.T) {
	// A speed sends voice_settings.speed.
	stub, _, err := speak(t, nil, nil, &core.SpeakRequest{Input: "Hi", Voice: "v-123", Speed: 1.1})
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal(stub.last(t).Body, &body); err != nil {
		t.Fatal(err)
	}
	if vs, _ := body["voice_settings"].(map[string]any); len(vs) != 1 || vs["speed"] != 1.1 {
		t.Fatalf("body %s", stub.last(t).Body)
	}

	// Each format sends its output_format and, with no audio Content-Type from the vendor, answers its own.
	for _, c := range []struct{ format, output, contentType string }{
		{"", "mp3_44100_128", "audio/mpeg"},
		{"mp3", "mp3_44100_128", "audio/mpeg"},
		{"opus", "opus_48000_128", "audio/ogg"},
		{"pcm", "pcm_24000", "audio/pcm"},
	} {
		stub, resp, err := speak(t, map[string]string{"Content-Type": "application/octet-stream"}, nil,
			&core.SpeakRequest{Input: "Hi", Voice: "v-123", ResponseFormat: c.format})
		if err != nil {
			t.Fatal(err)
		}
		if q := stub.last(t).RawQuery; q != "output_format="+c.output || resp.ContentType != c.contentType {
			t.Errorf("%q: query %q, content type %q", c.format, q, resp.ContentType)
		}
	}
	// ElevenLabs' own audio Content-Type wins.
	if _, resp, err := speak(t, map[string]string{"Content-Type": "audio/opus"}, nil,
		&core.SpeakRequest{Input: "Hi", Voice: "v-123", ResponseFormat: "opus"}); err != nil || resp.ContentType != "audio/opus" {
		t.Fatalf("content type %q, %v", resp.ContentType, err)
	}

	// A format ElevenLabs cannot give is unavailable, and an empty voice bad_request; neither sends a request.
	stub, _, err = speak(t, nil, nil, &core.SpeakRequest{Input: "Hi", Voice: "v-123", ResponseFormat: "wav"})
	if ve := vendorError(t, err, core.ErrUnavailable); !ve.NotSent || ve.Message != "bobr: elevenlabs cannot give response_format wav" || stub.requests() != 0 {
		t.Fatalf("wav: %v, %d requests", ve, stub.requests())
	}
	// So is a voice of . or .., which would change the vendor path.
	for _, voice := range []string{"", ".", ".."} {
		stub, _, err = speak(t, nil, nil, &core.SpeakRequest{Input: "Hi", Voice: voice})
		if ve := vendorError(t, err, core.ErrBadRequest); ve.Message != "bobr: elevenlabs needs a voice id in voice" || stub.requests() != 0 {
			t.Fatalf("voice %q: %v, %d requests", voice, ve, stub.requests())
		}
	}

	// The vendor's static query is sent, and never replaces output_format.
	stub, _, err = speak(t, nil, func(tg *core.Target) {
		tg.VendorSpec.Query = map[string]string{"enable_logging": "false", "output_format": "pcm_16000"}
	}, &core.SpeakRequest{Input: "Hi", Voice: "v-123"})
	if err != nil {
		t.Fatal(err)
	}
	if q := stub.last(t).RawQuery; q != "enable_logging=false&output_format=mp3_44100_128" {
		t.Fatalf("query %q", q)
	}

	// A 200 with no audio is empty_output, with the usage.
	empty := newStub(t, 200, map[string]string{"character-cost": "2"}, nil)
	resp, err := New(empty.Client()).Speak(context.Background(), target(empty.URL, "m"), &core.SpeakRequest{Input: "Hi", Voice: "v", MaxBytes: 1 << 20})
	vendorError(t, err, core.ErrEmptyOutput)
	if resp == nil || resp.Usage.Units != 2 {
		t.Fatalf("empty answer %+v", resp)
	}
}

func TestSpeakVoiceSettings(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	boost := true
	settings := &core.VoiceSettings{Stability: f(0.5), SimilarityBoost: f(0.75), UseSpeakerBoost: &boost}
	stub, _, err := speak(t, nil, nil, &core.SpeakRequest{Input: "Hi", Voice: "v-123", Speed: 1.1, VoiceSettings: settings})
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		VoiceSettings map[string]any `json:"voice_settings"`
	}
	if err := json.Unmarshal(stub.last(t).Body, &body); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"stability": 0.5, "similarity_boost": 0.75, "use_speaker_boost": true, "speed": 1.1}
	if !reflect.DeepEqual(body.VoiceSettings, want) {
		t.Fatalf("voice_settings %v, want %v", body.VoiceSettings, want)
	}

	// voice_settings.speed wins over speed.
	settings = &core.VoiceSettings{Speed: f(0.9)}
	stub, _, err = speak(t, nil, nil, &core.SpeakRequest{Input: "Hi", Voice: "v-123", Speed: 1.1, VoiceSettings: settings})
	if err != nil {
		t.Fatal(err)
	}
	body.VoiceSettings = nil
	if err := json.Unmarshal(stub.last(t).Body, &body); err != nil || !reflect.DeepEqual(body.VoiceSettings, map[string]any{"speed": 0.9}) {
		t.Fatalf("speed: %s (%v)", stub.last(t).Body, err)
	}

	// A zero and false are sent: they are set, not left out.
	off := false
	settings = &core.VoiceSettings{Style: f(0), UseSpeakerBoost: &off}
	stub, _, err = speak(t, nil, nil, &core.SpeakRequest{Input: "Hi", Voice: "v-123", VoiceSettings: settings})
	if err != nil {
		t.Fatal(err)
	}
	body.VoiceSettings = nil
	if err := json.Unmarshal(stub.last(t).Body, &body); err != nil ||
		!reflect.DeepEqual(body.VoiceSettings, map[string]any{"style": 0.0, "use_speaker_boost": false}) {
		t.Fatalf("zero values: %s (%v)", stub.last(t).Body, err)
	}

	// Neither speed nor settings: no voice_settings at all.
	stub, _, err = speak(t, nil, nil, &core.SpeakRequest{Input: "Hi", Voice: "v-123"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(stub.last(t).Body), "voice_settings") {
		t.Fatalf("no settings: %s", stub.last(t).Body)
	}
}

func TestSpeakVoiceEscaped(t *testing.T) {
	stub, _, err := speak(t, nil, nil, &core.SpeakRequest{Input: "Hi", Voice: "a/b"})
	if err != nil {
		t.Fatal(err)
	}
	if p := stub.last(t).EscapedPath; p != "/v1/text-to-speech/a%2Fb" {
		t.Fatalf("path %q", p)
	}
}

// Proves the estimate flag: with no character-cost, bobr counts the input's characters and says so.
func TestSpeakCountedWithoutHeader(t *testing.T) {
	for _, header := range []map[string]string{nil, {"character-cost": "lots"}, {"character-cost": "-3"}} {
		_, resp, err := speak(t, header, nil, &core.SpeakRequest{Input: "Grüße, Welt", Voice: "v-123"})
		if err != nil {
			t.Fatal(err)
		}
		if u := resp.Usage; u.Units != 11 || !u.UnitsCounted || u.UnitKind != core.UnitCharacter {
			t.Fatalf("%v: usage %+v", header, u)
		}
	}
	// A long voice is cut to 64 characters in the fact.
	_, resp, err := speak(t, nil, nil, &core.SpeakRequest{Input: "Hi", Voice: strings.Repeat("v", 80)})
	if err != nil || resp.Usage.Facts[core.FactVoice] != strings.Repeat("v", 64) {
		t.Fatalf("fact %q, %v", resp.Usage.Facts[core.FactVoice], err)
	}
}

func TestSpeakOverCap(t *testing.T) {
	// Exactly the cap is fine.
	_, resp, err := speak(t, map[string]string{"character-cost": "28"}, nil,
		&core.SpeakRequest{Input: "Hi", Voice: "v-123", MaxBytes: int64(len(audio))})
	if err != nil || len(resp.Audio) != len(audio) {
		t.Fatalf("at the cap: %v", err)
	}
	// One byte over is bad_request, with the usage the vendor billed.
	_, resp, err = speak(t, map[string]string{"character-cost": "28"}, nil,
		&core.SpeakRequest{Input: "Hi", Voice: "v-123", MaxBytes: int64(len(audio) - 1)})
	ve := vendorError(t, err, core.ErrBadRequest)
	if want := "bobr: the audio is larger than 202 bytes"; ve.Message != want {
		t.Fatalf("message %q, want %q", ve.Message, want)
	}
	if resp == nil || resp.Audio != nil || resp.Usage.Units != 28 || resp.Usage.UnitKind != core.UnitCharacter {
		t.Fatalf("answer %+v", resp)
	}
}

func TestSpeakKeyHeader(t *testing.T) {
	stub, _, err := speak(t, nil, func(tg *core.Target) { tg.KeyHeader = "X-Key" }, &core.SpeakRequest{Input: "Hi", Voice: "v-123"})
	if err != nil {
		t.Fatal(err)
	}
	h := stub.last(t).Header
	if h.Get("X-Key") != "k-el" || h.Get("xi-api-key") != "" || h.Get("Authorization") != "" {
		t.Fatalf("headers %v", h)
	}
	// A vendor header cannot replace the key.
	stub, _, err = speak(t, nil, func(tg *core.Target) { tg.Headers = map[string]string{"xi-api-key": "other", "X-Team": "a"} },
		&core.SpeakRequest{Input: "Hi", Voice: "v-123"})
	if err != nil {
		t.Fatal(err)
	}
	if h = stub.last(t).Header; h.Get("xi-api-key") != "k-el" || h.Get("X-Team") != "a" {
		t.Fatalf("headers %v", h)
	}
}
