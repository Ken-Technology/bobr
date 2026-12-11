// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package deepgram

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// mp3Head is a speech answer's headers: audio/mpeg and the characters Deepgram counted.
func mp3Head(chars string) map[string]string {
	h := map[string]string{"Content-Type": "audio/mpeg"}
	if chars != "" {
		h["dg-char-count"] = chars
	}
	return h
}

func TestSpeakGolden(t *testing.T) {
	audio := []byte("ID3-fake-audio")
	srv := newRecorder(t, 200, mp3Head("28"), audio)
	req := &core.SpeakRequest{Input: "Hello there, this is a test.", Voice: "aura-2-thalia-en", ResponseFormat: "mp3",
		Speed: 1.5, Instructions: "Speak calmly.", MaxBytes: 1 << 20}
	out, err := New(srv.Client()).Speak(context.Background(), target(srv.URL, "aura-2", nil), req)
	if err != nil {
		t.Fatal(err)
	}
	got := srv.one(t)
	if got.Method != "POST" || got.Path != "/v1/speak" || got.RawQuery != "encoding=mp3&model=aura-2-thalia-en&speed=1.5" {
		t.Fatalf("got %s %s?%s", got.Method, got.Path, got.RawQuery)
	}
	if got.Header.Get("Authorization") != "Token k-dg" || got.Header.Get("Content-Type") != "application/json" || got.Header.Get("Accept") != "*/*" {
		t.Fatalf("headers %v", got.Header)
	}
	if !sameJSON(t, got.Body, golden(t, "speak_request.json")) {
		t.Fatalf("body %s", got.Body)
	}
	if !bytes.Equal(out.Audio, audio) || out.ContentType != "audio/mpeg" {
		t.Fatalf("audio %q, type %q", out.Audio, out.ContentType)
	}
	u := out.Usage
	if u.Units != 28 || u.UnitKind != core.UnitCharacter || u.UnitsCounted || len(u.Facts) != 1 || u.Facts["voice"] != "aura-2-thalia-en" {
		t.Fatalf("usage %+v", u)
	}
}

func TestSpeakFluxAndSpeed(t *testing.T) {
	srv := newRecorder(t, 200, mp3Head("5"), []byte("ID3-a"))
	req := &core.SpeakRequest{Input: "Hello", Voice: "flux-aria-en", Speed: 0.85, MaxBytes: 1 << 20}
	if _, err := New(srv.Client()).Speak(context.Background(), target(srv.URL, "aura-2", nil), req); err != nil {
		t.Fatal(err)
	}
	// The same headers as /v1/speak: the answer is audio, not JSON.
	if got := srv.one(t); got.Path != "/v2/speak" || got.RawQuery != "encoding=mp3&model=flux-aria-en&speed=0.85" ||
		got.Header.Get("Accept") != "*/*" || got.Header.Get("Content-Type") != "application/json" || got.Header.Get("Authorization") != "Token k-dg" {
		t.Fatalf("got %s?%s, headers %v", got.Path, got.RawQuery, got.Header)
	}

	// No speed: none sent, and an aura voice stays on /v1/speak.
	srv = newRecorder(t, 200, mp3Head("5"), []byte("ID3-a"))
	req = &core.SpeakRequest{Input: "Hello", Voice: "aura-asteria-en", MaxBytes: 1 << 20}
	if _, err := New(srv.Client()).Speak(context.Background(), target(srv.URL, "aura-2", nil), req); err != nil {
		t.Fatal(err)
	}
	if got := srv.one(t); got.Path != "/v1/speak" || got.RawQuery != "encoding=mp3&model=aura-asteria-en" {
		t.Fatalf("got %s?%s", got.Path, got.RawQuery)
	}

	// A flux vendor model with a voice that is not a model goes to /v2/speak too.
	srv = newRecorder(t, 200, mp3Head("5"), []byte("ID3-a"))
	req = &core.SpeakRequest{Input: "Hello", Voice: "alloy", Speed: 1, MaxBytes: 1 << 20}
	if _, err := New(srv.Client()).Speak(context.Background(), target(srv.URL, "flux-aria-en", nil), req); err != nil {
		t.Fatal(err)
	}
	if got := srv.one(t); got.Path != "/v2/speak" || got.RawQuery != "encoding=mp3&model=flux-aria-en&speed=1" || got.Header.Get("Accept") != "*/*" {
		t.Fatalf("got %s?%s, Accept %q", got.Path, got.RawQuery, got.Header.Get("Accept"))
	}
}

func TestSpeakVoiceSettingsUnavailable(t *testing.T) {
	srv := newRecorder(t, 200, mp3Head("5"), []byte("ID3-a"))
	stability := 0.5
	req := &core.SpeakRequest{Input: "Hello", Voice: "aura-2-thalia-en", MaxBytes: 1 << 20,
		VoiceSettings: &core.VoiceSettings{Stability: &stability}}
	_, err := New(srv.Client()).Speak(context.Background(), target(srv.URL, "aura-2", nil), req)
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != core.ErrUnavailable || !ve.NotSent {
		t.Fatalf("voice_settings: %v", err)
	}
	if n := len(srv.requests()); n != 0 {
		t.Fatalf("the vendor got %d requests", n)
	}
}

func TestSpeakModelFromTarget(t *testing.T) {
	srv := newRecorder(t, 200, mp3Head("2"), []byte("ID3"))
	tg := target(srv.URL, "aura-2-zeus-en", map[string]string{"mip_opt_out": "true"})
	out, err := New(srv.Client()).Speak(context.Background(), tg, &core.SpeakRequest{Input: "Hi", Voice: "alloy", MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	if got := srv.one(t); got.RawQuery != "encoding=mp3&mip_opt_out=true&model=aura-2-zeus-en" {
		t.Fatalf("query %s", got.RawQuery)
	}
	if out.Usage.Facts["voice"] != "aura-2-zeus-en" {
		t.Fatalf("usage %+v", out.Usage)
	}

	// The voice fact is cut to 64 characters.
	srv = newRecorder(t, 200, mp3Head("2"), []byte("ID3"))
	long := "aura-" + strings.Repeat("v", 80)
	out, err = New(srv.Client()).Speak(context.Background(), target(srv.URL, "aura-2", nil), &core.SpeakRequest{Input: "Hi", Voice: long, MaxBytes: 1 << 20})
	if err != nil || out.Usage.Facts["voice"] != long[:64] || srv.one(t).RawQuery != "encoding=mp3&model="+long {
		t.Fatalf("usage %+v, %v", out, err)
	}
}

func TestSpeakFormats(t *testing.T) {
	for _, c := range []struct {
		format, query, contentType, answerType string
	}{
		{"", "encoding=mp3&model=aura-2", "audio/mpeg", "application/octet-stream"},
		{"opus", "encoding=opus&model=aura-2", "audio/ogg", ""},
		{"aac", "encoding=aac&model=aura-2", "audio/aac", ""},
		{"flac", "encoding=flac&model=aura-2", "audio/flac", ""},
		{"wav", "container=wav&encoding=linear16&model=aura-2", "audio/wav", ""},
		{"pcm", "container=none&encoding=linear16&model=aura-2", "audio/pcm", ""},
		{"wav", "container=wav&encoding=linear16&model=aura-2", "audio/x-wav", "audio/x-wav"}, // Deepgram's own audio type wins
	} {
		head := map[string]string{"dg-char-count": "2"}
		if c.answerType != "" {
			head["Content-Type"] = c.answerType
		}
		srv := newRecorder(t, 200, head, []byte("RIFF"))
		out, err := New(srv.Client()).Speak(context.Background(), target(srv.URL, "aura-2", nil),
			&core.SpeakRequest{Input: "Hi", ResponseFormat: c.format, MaxBytes: 1 << 20})
		if err != nil {
			t.Fatalf("%q: %v", c.format, err)
		}
		if got := srv.one(t); got.RawQuery != c.query || out.ContentType != c.contentType {
			t.Fatalf("%q: query %s, type %q", c.format, got.RawQuery, out.ContentType)
		}
	}

	// A format Deepgram cannot give is unavailable, so another vendor of the route may serve it, and nothing is sent.
	srv := newRecorder(t, 200, mp3Head("2"), []byte("ID3"))
	_, err := New(srv.Client()).Speak(context.Background(), target(srv.URL, "aura-2", nil),
		&core.SpeakRequest{Input: "Hi", ResponseFormat: "ulaw", MaxBytes: 1 << 20})
	if ve := vendorError(t, err); ve.Kind != core.ErrUnavailable || !ve.NotSent || ve.Message != "bobr: deepgram cannot give response_format ulaw" {
		t.Fatalf("ulaw: %+v", ve)
	}
	if n := len(srv.requests()); n != 0 {
		t.Fatalf("the server got %d requests", n)
	}
}

func TestSpeakCountedWithoutHeader(t *testing.T) {
	for _, header := range []string{"", "many", "-3", "2.5"} {
		srv := newRecorder(t, 200, mp3Head(header), []byte("ID3"))
		out, err := New(srv.Client()).Speak(context.Background(), target(srv.URL, "aura-2", nil),
			&core.SpeakRequest{Input: "héllo wörld", MaxBytes: 1 << 20})
		if err != nil {
			t.Fatal(err)
		}
		if u := out.Usage; u.Units != 11 || !u.UnitsCounted || u.UnitKind != core.UnitCharacter {
			t.Fatalf("dg-char-count %q: usage %+v", header, u)
		}
	}
	// A count of 0 is Deepgram's, not an estimate.
	srv := newRecorder(t, 200, mp3Head("0"), []byte("ID3"))
	out, err := New(srv.Client()).Speak(context.Background(), target(srv.URL, "aura-2", nil), &core.SpeakRequest{Input: "Hi", MaxBytes: 1 << 20})
	if err != nil || out.Usage.Units != 0 || out.Usage.UnitsCounted {
		t.Fatalf("zero: %+v, %v", out, err)
	}
}

func TestSpeakOverCap(t *testing.T) {
	speak := func(t *testing.T, audio []byte, head map[string]string) (*core.SpeakResponse, error) {
		t.Helper()
		srv := newRecorder(t, 200, head, audio)
		return New(srv.Client()).Speak(context.Background(), target(srv.URL, "aura-2", nil),
			&core.SpeakRequest{Input: "Hello", Voice: "aura-2-thalia-en", MaxBytes: 8})
	}

	// One byte over the cap: bad_request, with the usage Deepgram billed.
	out, err := speak(t, []byte("123456789"), mp3Head("5"))
	if ve := vendorError(t, err); ve.Kind != core.ErrBadRequest || ve.Message != "bobr: the audio is larger than 8 bytes" {
		t.Fatalf("over: %+v", ve)
	}
	if out == nil || out.Audio != nil || out.Usage.Units != 5 || out.Usage.UnitsCounted || out.Usage.Facts["voice"] != "aura-2-thalia-en" {
		t.Fatalf("over: %+v", out)
	}
	// Without dg-char-count the usage is counted from the input.
	out, err = speak(t, []byte("123456789"), mp3Head(""))
	if vendorError(t, err).Kind != core.ErrBadRequest || out == nil || out.Usage.Units != 5 || !out.Usage.UnitsCounted {
		t.Fatalf("over, counted: %+v, %v", out, err)
	}

	// Exactly the cap is served.
	if out, err = speak(t, []byte("12345678"), mp3Head("5")); err != nil || string(out.Audio) != "12345678" {
		t.Fatalf("at the cap: %+v, %v", out, err)
	}

	// A 200 with no audio is empty_output, with the usage.
	out, err = speak(t, nil, mp3Head("5"))
	if ve := vendorError(t, err); ve.Kind != core.ErrEmptyOutput || out == nil || out.Usage.Units != 5 {
		t.Fatalf("empty: %+v, %+v", out, ve)
	}
}
