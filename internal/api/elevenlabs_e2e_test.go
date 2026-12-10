// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// elevenSetup starts bobr and a fake vendor that demands key k-el, registered as vendor fake-el on the
// elevenlabs adapter. Operations: call.voice (model el-voice, 0.00005 USD per character) and call.scribe
// (scribe-x, 0.0001 USD per second).
func elevenSetup(t *testing.T) (*servertest.Server, *fakevendor.Vendor) {
	t.Helper()
	srv := servertest.Start(t)
	fake := fakevendor.Start(t)
	fake.Key = "k-el"
	for _, args := range [][]string{
		{"vendor", "add", "fake-el", "--adapter", "elevenlabs", "--base-url", fake.URL},
		{"vendor", "key", "set", "fake-el", "--value", "k-el"},
		{"model", "add", "el-voice", "--type", "speech", "--tier", "fake-el=eleven_flash_v2_5"},
		{"price", "set", "el-voice", "--per-unit", "0.00005", "--unit-kind", "character"},
		{"model", "add", "scribe-x", "--type", "transcription", "--tier", "fake-el=scribe_v1"},
		{"price", "set", "scribe-x", "--per-unit", "0.0001", "--unit-kind", "second"},
		{"group", "add", "support"},
		{"op", "add", "call.voice", "--group", "support", "--type", "speech", "--model", "el-voice"},
		{"op", "add", "call.scribe", "--group", "support", "--type", "transcription", "--model", "scribe-x"},
	} {
		srv.MustCLI(t, args...)
	}
	return srv, fake
}

// elevenLogged is one request as the fake's GET /_fake/requests lists it.
type elevenLogged struct {
	Path    string            `json:"path"`
	Query   string            `json:"query"`
	Headers map[string]string `json:"headers"`
	Body    json.RawMessage   `json:"body"`
}

// elevenRequests reads the fake's request log over GET /_fake/requests.
func elevenRequests(t *testing.T, fake *fakevendor.Vendor) []elevenLogged {
	t.Helper()
	resp, err := http.Get(fake.URL + "/_fake/requests")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct {
		Requests []elevenLogged `json:"requests"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out.Requests
}

// elevenParts reads the multipart body of a logged request: each part's content by name, and the file names.
func elevenParts(t *testing.T, r elevenLogged) (values, files map[string]string) {
	t.Helper()
	var body string
	if err := json.Unmarshal(r.Body, &body); err != nil {
		t.Fatalf("the logged body is not text: %s", r.Body)
	}
	_, params, err := mime.ParseMediaType(r.Headers["Content-Type"])
	if err != nil {
		t.Fatal(err)
	}
	values, files = map[string]string{}, map[string]string{}
	mr := multipart.NewReader(bytes.NewReader([]byte(body)), params["boundary"])
	for {
		p, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			return values, files
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(p)
		values[p.FormName()] = string(b)
		if p.FileName() != "" {
			files[p.FormName()] = p.FileName()
		}
	}
}

func TestElevenLabsSpeechEndToEnd(t *testing.T) {
	srv, fake := elevenSetup(t)
	resp, body := srv.Do(t, "POST", "/v1/audio/speech",
		`{"model": "any", "input": "Hello there, this is a test.", "voice": "v-123", "response_format": "mp3"}`,
		core.HeaderOperation, "call.voice")
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "audio/mpeg" || len(body) != 2048 ||
		resp.Header.Get(core.HeaderVendor) != "fake-el" {
		t.Fatalf("status %d, %d bytes, headers %v", resp.StatusCode, len(body), resp.Header)
	}
	got := elevenRequests(t, fake)
	if len(got) != 1 {
		t.Fatalf("the fake got %d requests", len(got))
	}
	var sent struct {
		Text    string `json:"text"`
		ModelID string `json:"model_id"`
	}
	if err := json.Unmarshal(got[0].Body, &sent); err != nil {
		t.Fatalf("%v: %s", err, got[0].Body)
	}
	if got[0].Path != "/v1/text-to-speech/v-123" || got[0].Query != "output_format=mp3_44100_128" ||
		got[0].Headers["Xi-Api-Key"] != "k-el" || got[0].Headers["Authorization"] != "" ||
		sent.ModelID != "eleven_flash_v2_5" || sent.Text != "Hello there, this is a test." {
		t.Fatalf("the fake got %+v", got[0])
	}
	row := audioOneRow(t, srv, resp)
	if row.Type != core.TypeSpeech || row.Status != "ok" || row.Vendor != "fake-el" || row.Usage.Units != 28 ||
		row.Usage.UnitKind != core.UnitCharacter || row.Usage.UnitsCounted || math.Abs(row.CostUSD-0.0014) > 1e-12 ||
		row.CostSource != core.CostPriceTable || row.Usage.Facts[core.FactVoice] != "v-123" {
		t.Fatalf("row = %+v", row)
	}
}

func TestElevenLabsVoiceSettingsEndToEnd(t *testing.T) {
	srv, fake := elevenSetup(t)
	resp, raw := srv.Do(t, "POST", "/v1/audio/speech",
		`{"input": "Hi", "voice": "v-123", "voice_settings": {"stability": 0.5, "similarity_boost": 0.75}}`, core.HeaderOperation, "call.voice")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("speech: %d %s", resp.StatusCode, raw)
	}
	got := elevenRequests(t, fake)
	if len(got) != 1 || !strings.Contains(string(got[0].Body), `"voice_settings":{"stability":0.5,"similarity_boost":0.75}`) {
		t.Fatalf("the fake got %+v", got)
	}
	for _, bad := range []string{
		`{"input": "Hi", "voice": "v-123", "voice_settings": {"stability": 2}}`,
		`{"input": "Hi", "voice": "v-123", "voice_settings": {"pitch": 1}}`,
		`{"input": "Hi", "voice": "v-123", "voice_settings": {}}`,
		`{"input": "Hi", "voice": "v-123", "voice_settings": {"use_speaker_boost": "yes"}}`,
		`{"input": "Hi", "voice": "v-123", "voice_settings": {"speed": 5}}`,
		`{"input": "Hi", "voice": "v-123", "voice_settings": {"stability": null}}`,
		`{"input": "Hi", "voice": "v-123", "voice_settings": [0.5]}`,
	} {
		if resp, raw := srv.Do(t, "POST", "/v1/audio/speech", bad, core.HeaderOperation, "call.voice"); resp.StatusCode != http.StatusBadRequest ||
			!strings.Contains(string(raw), "voice_settings") {
			t.Errorf("%s: %d %s", bad, resp.StatusCode, raw)
		}
	}
	if n := len(elevenRequests(t, fake)); n != 1 {
		t.Fatalf("a bad voice_settings reached the vendor: %d requests", n)
	}
}

func TestElevenLabsTranscriptionEndToEnd(t *testing.T) {
	srv, fake := elevenSetup(t)
	form, ct := audioForm(t, "a.wav", "audio/wav", []byte("RIFF....WAVE"), "model", "whisper-1", "response_format", "json")
	resp, body := srv.Do(t, "POST", "/v1/audio/transcriptions", form, "Content-Type", ct, core.HeaderOperation, "call.scribe")
	var out struct {
		Text string `json:"text"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &out) != nil || out.Text != "hello world" {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	got := elevenRequests(t, fake)
	if len(got) != 1 || got[0].Path != "/v1/speech-to-text" || got[0].Headers["Xi-Api-Key"] != "k-el" {
		t.Fatalf("the fake got %+v", got)
	}
	values, files := elevenParts(t, got[0])
	if values["model_id"] != "scribe_v1" || values["file"] != "RIFF....WAVE" || files["file"] != "a.wav" {
		t.Fatalf("parts %v, files %v", values, files)
	}
	if _, ok := values["cloud_storage_url"]; ok {
		t.Fatalf("parts %v", values)
	}
	row := audioOneRow(t, srv, resp)
	if row.Type != core.TypeTranscription || row.Status != "ok" || row.Usage.Units != 12.5 || row.Usage.UnitKind != core.UnitSecond ||
		math.Abs(row.CostUSD-0.00125) > 1e-12 || row.CostSource != core.CostPriceTable {
		t.Fatalf("row = %+v", row)
	}
}

func TestElevenLabsTranscriptionByURL(t *testing.T) {
	srv, fake := elevenSetup(t)
	resp, body := srv.Do(t, "POST", "/v1/audio/transcriptions", `{"url": "https://example.com/a.mp3"}`, core.HeaderOperation, "call.scribe")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	got := elevenRequests(t, fake)
	if len(got) != 1 {
		t.Fatalf("the fake got %d requests", len(got))
	}
	values, _ := elevenParts(t, got[0])
	if values["cloud_storage_url"] != "https://example.com/a.mp3" || values["model_id"] != "scribe_v1" {
		t.Fatalf("parts %v", values)
	}
	if _, ok := values["file"]; ok {
		t.Fatalf("bobr sent the file of a URL ElevenLabs fetches itself: %v", values)
	}
}
