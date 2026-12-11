// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/outbound"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// openAIAudioSetup starts bobr with the slice on a fake vendor, then model whisper-x (fake-a whisper-1, 0.0001
// USD per second) on operation call.transcribe, and model tts-x (fake-a tts-1, 0.000015 USD per character) on
// operation call.tts.
func openAIAudioSetup(t *testing.T, tweaks ...func(*api.Parts)) (*servertest.Server, *fakevendor.Vendor) {
	t.Helper()
	srv := servertest.Start(t, tweaks...)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	for _, args := range [][]string{
		{"model", "add", "whisper-x", "--type", "transcription", "--tier", "fake-a=whisper-1"},
		{"price", "set", "whisper-x", "--per-unit", "0.0001", "--unit-kind", "second"},
		{"op", "add", "call.transcribe", "--group", "support", "--type", "transcription", "--model", "whisper-x"},
		{"model", "add", "tts-x", "--type", "speech", "--tier", "fake-a=tts-1"},
		{"price", "set", "tts-x", "--per-unit", "0.000015", "--unit-kind", "character"},
		{"op", "add", "call.tts", "--group", "support", "--type", "speech", "--model", "tts-x"},
	} {
		srv.MustCLI(t, args...)
	}
	return srv, fakeA
}

// openAIAudioSent reads the fake's last request as a multipart transcription body: its text fields and its file.
func openAIAudioSent(t *testing.T, fakeA *fakevendor.Vendor) (fakevendor.Request, map[string][]string, *multipart.Part, []byte) {
	t.Helper()
	reqs := fakeA.Requests()
	if len(reqs) == 0 {
		t.Fatal("the fake vendor got no request")
	}
	last := reqs[len(reqs)-1]
	mt, params, err := mime.ParseMediaType(last.Header.Get("Content-Type"))
	if err != nil || mt != "multipart/form-data" {
		t.Fatalf("the fake got Content-Type %q", last.Header.Get("Content-Type"))
	}
	r := multipart.NewReader(bytes.NewReader(last.Body), params["boundary"])
	values := map[string][]string{}
	var filePart *multipart.Part
	var file []byte
	for {
		p, err := r.NextPart()
		if err == io.EOF {
			return last, values, filePart, file
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(p)
		if p.FormName() == "file" {
			filePart, file = p, b
			continue
		}
		values[p.FormName()] = append(values[p.FormName()], string(b))
	}
}

func TestOpenAIAudioTranscriptionEndToEnd(t *testing.T) {
	srv, fakeA := openAIAudioSetup(t)
	audio := bytes.Repeat([]byte("RIFFdata"), 8000) // 64,000 bytes
	body, ct := audioForm(t, "call.wav", "audio/wav", audio, "model", "any", "response_format", "verbose_json")
	resp, raw := srv.Do(t, "POST", "/v1/audio/transcriptions", body, "Content-Type", ct, core.HeaderOperation, "call.transcribe")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-a" {
		t.Fatalf("status %d headers %v: %s", resp.StatusCode, resp.Header, raw)
	}
	var out struct {
		Text     string  `json:"text"`
		Duration float64 `json:"duration"`
		Language string  `json:"language"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.Text != "hello world" || out.Duration != 12.5 || out.Language != "english" {
		t.Fatalf("answer %s: %v", raw, err)
	}

	sent, values, filePart, file := openAIAudioSent(t, fakeA)
	if sent.Path != "/v1/audio/transcriptions" || sent.Header.Get("Authorization") != "Bearer sk-fake-a" ||
		strings.Join(values["model"], ",") != "whisper-1" || strings.Join(values["response_format"], ",") != "verbose_json" {
		t.Fatalf("the fake got %s %v %v", sent.Path, sent.Header, values)
	}
	if filePart == nil || filePart.FileName() != "call.wav" || filePart.Header.Get("Content-Type") != "audio/wav" || !bytes.Equal(file, audio) {
		t.Fatalf("the fake got file %v (%d bytes)", filePart, len(file))
	}

	row := audioOneRow(t, srv, resp)
	if row.Type != core.TypeTranscription || row.Status != "ok" || row.Vendor != "fake-a" || row.Usage.Units != 12.5 ||
		row.Usage.UnitKind != core.UnitSecond || row.Usage.UnitsCounted || row.CostUSD != 0.00125 {
		t.Fatalf("row = %+v", row)
	}

	// The default json answer reports its seconds in usage; the route answers the text alone.
	body, ct = audioForm(t, "call.wav", "audio/wav", audio, "model", "any")
	resp, raw = srv.Do(t, "POST", "/v1/audio/transcriptions", body, "Content-Type", ct, core.HeaderOperation, "call.transcribe")
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(raw)) != `{"text":"hello world"}` {
		t.Fatalf("json: %d %s", resp.StatusCode, raw)
	}
	if row = audioOneRow(t, srv, resp); row.Usage.Units != 12.5 || row.CostUSD != 0.00125 {
		t.Fatalf("json row = %+v", row)
	}

	// A vendor failure maps through classify and leaves an error row.
	fakeA.Script(fakevendor.Reply{Status: http.StatusTooManyRequests, Path: "/v1/audio/transcriptions"})
	resp, raw = srv.Do(t, "POST", "/v1/audio/transcriptions", body, "Content-Type", ct, core.HeaderOperation, "call.transcribe")
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("429: %d %s", resp.StatusCode, raw)
	}
	if row = audioOneRow(t, srv, resp); row.Status != "error" || row.ErrorKind != core.ErrRateLimit || row.CostUSD != 0 {
		t.Fatalf("429 row = %+v", row)
	}
}

// OpenAI cannot fetch a URL, so the adapter fetches it once and sends its bytes, named by the fetched type.
func TestOpenAIAudioTranscriptionByURL(t *testing.T) {
	var hits atomic.Int32
	audio := []byte("RIFF....WAVEfmt fetched-by-bobr....data")
	media := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "audio/wav")
		_, _ = w.Write(audio)
	}))
	defer media.Close()
	srv, fakeA := openAIAudioSetup(t, func(p *api.Parts) { p.MediaClient = outbound.NewClient(false) })

	resp, raw := srv.Do(t, "POST", "/v1/audio/transcriptions", `{"url":"`+media.URL+`/a.wav","model":"any"}`,
		core.HeaderOperation, "call.transcribe")
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(raw)) != `{"text":"hello world"}` {
		t.Fatalf("status %d: %s", resp.StatusCode, raw)
	}
	if n := hits.Load(); n != 1 {
		t.Fatalf("the media URL was fetched %d times", n)
	}
	_, values, filePart, file := openAIAudioSent(t, fakeA)
	if filePart == nil || filePart.FileName() != "audio.wav" || filePart.Header.Get("Content-Type") != "audio/wav" ||
		!bytes.Equal(file, audio) || strings.Join(values["model"], ",") != "whisper-1" {
		t.Fatalf("the fake got file %v %q, fields %v", filePart, file, values)
	}
	if row := audioOneRow(t, srv, resp); row.Status != "ok" || row.Usage.Units != 12.5 || row.CostUSD != 0.00125 {
		t.Fatalf("row = %+v", row)
	}
}

func TestOpenAIAudioSpeechEndToEnd(t *testing.T) {
	srv, fakeA := openAIAudioSetup(t)
	resp, raw := srv.Do(t, "POST", "/v1/audio/speech", `{"model":"any","input":"Hello there, this is a test.","voice":"alloy"}`,
		core.HeaderOperation, "call.tts")
	if resp.StatusCode != http.StatusOK || len(raw) != 1024 || resp.Header.Get("Content-Type") != "audio/mpeg" {
		t.Fatalf("status %d, Content-Type %q, %d bytes: %.200s", resp.StatusCode, resp.Header.Get("Content-Type"), len(raw), raw)
	}
	reqs := fakeA.Requests()
	sent := reqs[len(reqs)-1]
	if sent.Path != "/v1/audio/speech" || string(sent.Body) != `{"model":"tts-1","input":"Hello there, this is a test.","voice":"alloy"}` {
		t.Fatalf("the fake got %s %s", sent.Path, sent.Body)
	}
	row := audioOneRow(t, srv, resp)
	if row.Type != core.TypeSpeech || row.Status != "ok" || row.Usage.Units != 28 || !row.Usage.UnitsCounted ||
		row.Usage.UnitKind != core.UnitCharacter || row.Usage.Facts[core.FactVoice] != "alloy" || row.CostUSD != 0.00042 {
		t.Fatalf("row = %+v", row)
	}

	// Another format: the vendor's Content-Type comes through.
	resp, raw = srv.Do(t, "POST", "/v1/audio/speech", `{"model":"any","input":"Hi.","voice":"alloy","response_format":"flac"}`,
		core.HeaderOperation, "call.tts")
	if resp.StatusCode != http.StatusOK || len(raw) != 1024 || resp.Header.Get("Content-Type") != "audio/flac" {
		t.Fatalf("flac: status %d, Content-Type %q, %d bytes", resp.StatusCode, resp.Header.Get("Content-Type"), len(raw))
	}

	// Audio over BOBR_SPEECH_MAX_BYTES is bad_request, and the row keeps the counted characters.
	srv, _ = openAIAudioSetup(t, func(p *api.Parts) { p.SpeechMaxBytes = 1000 })
	resp, raw = srv.Do(t, "POST", "/v1/audio/speech", `{"model":"any","input":"Hello there, this is a test.","voice":"alloy"}`,
		core.HeaderOperation, "call.tts")
	wantOpenAIError(t, resp, raw, http.StatusBadRequest, "bad_request", "")
	if !strings.Contains(string(raw), "bobr: the audio is larger than 1000 bytes") {
		t.Fatalf("over the cap: %s", raw)
	}
	if row := audioOneRow(t, srv, resp); row.Status != "error" || row.ErrorKind != core.ErrBadRequest || row.Usage.Units != 28 ||
		!row.Usage.UnitsCounted || row.CostUSD != 0.00042 {
		t.Fatalf("over the cap row = %+v", row)
	}
}

// A request claim's body field is a field of the transcription form. One that the caller's form sets to another
// value is refused before anything is sent: the attempt's row is refused, kind privacy, and does not say privacy
// met, and with no other vendor that meets zdr the call fails closed. The same value goes once. A security rule: a
// call never goes out without a field its vendor's claim relies on.
func TestOpenAIAudioTranscriptionClaimFields(t *testing.T) {
	srv, fakeA := openAIAudioSetup(t)
	srv.MustCLI(t, "set", "vendor", "fake-a", "--patch",
		`{"privacy":{"zdr":"request","request":{"body":{"zdr":true,"language":"de"}}}}`, "--reason", "test: a claim on the form")
	audio := []byte("RIFFdata")
	body, ct := audioForm(t, "call.wav", "audio/wav", audio, "model", "any", "language", "en")
	resp, raw := srv.Do(t, "POST", "/v1/audio/transcriptions", body, "Content-Type", ct, core.HeaderOperation, "call.transcribe",
		core.HeaderPrivacy, "zdr")
	if resp.StatusCode == http.StatusOK {
		t.Fatalf("a zdr call whose form contradicts the claim: %d %s", resp.StatusCode, raw)
	}
	if n := len(fakeA.Requests()); n != 0 {
		t.Fatalf("the vendor got %d requests", n)
	}
	if row := audioOneRow(t, srv, resp); row.Vendor != "fake-a" || row.Status != "refused" || row.ErrorKind != core.ErrPrivacy ||
		row.PrivacyMet || row.Privacy != "zdr" {
		t.Fatalf("row %+v, want a refused privacy row at fake-a that does not say privacy_met", row)
	}

	body, ct = audioForm(t, "call.wav", "audio/wav", audio, "model", "any", "language", "de")
	resp, raw = srv.Do(t, "POST", "/v1/audio/transcriptions", body, "Content-Type", ct, core.HeaderOperation, "call.transcribe",
		core.HeaderPrivacy, "zdr")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-a" {
		t.Fatalf("a zdr call whose form agrees with the claim: %d %s", resp.StatusCode, raw)
	}
	if _, values, _, _ := openAIAudioSent(t, fakeA); strings.Join(values["zdr"], ",") != "true" || strings.Join(values["language"], ",") != "de" {
		t.Fatalf("the fake got fields %v, want zdr true and language de once", values)
	}
	if row := audioOneRow(t, srv, resp); row.Status != "ok" || !row.PrivacyMet {
		t.Fatalf("row %+v, want ok with privacy met", row)
	}
}
