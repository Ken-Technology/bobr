// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// audioGot is one request an audio test server got.
type audioGot struct {
	Path   string
	Header http.Header
	Body   []byte
}

// audioServer starts a server that records each request and answers with answer. It returns the target of a
// vendor on it (base URL <server>/v1, key "sk") and the requests so far.
func audioServer(t *testing.T, answer http.HandlerFunc) (core.Target, func() []audioGot) {
	t.Helper()
	var mu sync.Mutex
	var got []audioGot
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		got = append(got, audioGot{Path: r.URL.Path, Header: r.Header.Clone(), Body: body})
		mu.Unlock()
		answer(w, r)
	}))
	t.Cleanup(srv.Close)
	tg := core.Target{Vendor: "fake-a", Adapter: "openai", BaseURL: srv.URL + "/v1/", APIKey: "sk", VendorModel: "whisper-1"}
	return tg, func() []audioGot {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(got)
	}
}

// golden reads testdata/audio/<name>.
func golden(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "audio", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// answerFile answers 200 with a golden file as JSON.
func answerFile(t *testing.T, name string) http.HandlerFunc {
	body := golden(t, name)
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}
}

// answerJSON answers 200 with body as JSON.
func answerJSON(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	}
}

// formOf reads a multipart request body: its text fields, and its file part's file name, Content-Type and bytes.
func formOf(t *testing.T, g audioGot) (values map[string][]string, fileName, fileType string, file []byte) {
	t.Helper()
	_, params, err := mime.ParseMediaType(g.Header.Get("Content-Type"))
	if err != nil {
		t.Fatalf("Content-Type %q: %v", g.Header.Get("Content-Type"), err)
	}
	r := multipart.NewReader(bytes.NewReader(g.Body), params["boundary"])
	values = map[string][]string{}
	for {
		p, err := r.NextPart()
		if err == io.EOF {
			return values, fileName, fileType, file
		}
		if err != nil {
			t.Fatalf("%v: %s", err, g.Body)
		}
		b, _ := io.ReadAll(p)
		if p.FormName() == "file" {
			fileName, fileType, file = p.FileName(), p.Header.Get("Content-Type"), b
			continue
		}
		values[p.FormName()] = append(values[p.FormName()], string(b))
	}
}

func hello28() *core.SpeakRequest {
	return &core.SpeakRequest{Input: "Hello there, this is a test.", Voice: "alloy", MaxBytes: 25 << 20}
}

// The request is OpenAI's multipart body, byte for byte, and a verbose_json answer decodes field by field.
func TestTranscribeGolden(t *testing.T) {
	testBoundary = "bobr-golden-boundary"
	t.Cleanup(func() { testBoundary = "" })
	tg, got := audioServer(t, answerFile(t, "transcribe_verbose.json"))
	req := &core.TranscribeRequest{
		Media:    core.MediaInput{Data: []byte("RIFF...."), MIME: "audio/wav", Name: "a.wav"},
		Language: "en", ResponseFormat: core.TranscribeVerbose, TimestampGranularities: []string{"word"},
	}
	resp, err := New(nil).Transcribe(context.Background(), tg, req)
	if err != nil {
		t.Fatal(err)
	}

	g := got()[0]
	want := strings.ReplaceAll(string(golden(t, "transcribe_request.txt")), "\n", "\r\n") // multipart lines end in CRLF
	if string(g.Body) != want {
		t.Fatalf("body:\n%q\nwant:\n%q", g.Body, want)
	}
	if g.Path != "/v1/audio/transcriptions" || g.Header.Get("Authorization") != "Bearer sk" || g.Header.Get("Accept") != "application/json" ||
		g.Header.Get("Content-Type") != "multipart/form-data; boundary=bobr-golden-boundary" {
		t.Fatalf("request %s %v", g.Path, g.Header)
	}

	if resp.Text != "hello world" || resp.Language != "english" || resp.Duration != 12.5 {
		t.Fatalf("response = %+v", resp)
	}
	if len(resp.Segments) != 1 || resp.Segments[0] != (core.TranscribeSegment{ID: 0, Start: 0, End: 12.5, Text: "hello world"}) {
		t.Fatalf("segments = %+v", resp.Segments)
	}
	if !slices.Equal(resp.Words, []core.TranscribeWord{{Word: "hello", Start: 0, End: 0.5}, {Word: "world", Start: 0.6, End: 1.0}}) {
		t.Fatalf("words = %+v", resp.Words)
	}
	u := resp.Usage
	if u.Units != 12.5 || u.UnitKind != core.UnitSecond || u.UnitsCounted || u.InputTokens != 0 || u.Facts != nil ||
		string(u.Raw) != `{"type": "duration", "seconds": 12.5}` {
		t.Fatalf("usage = %+v raw %s", u, u.Raw)
	}
}

// Each usage form OpenAI sends maps onto bobr's usage as the adapter's table says.
func TestTranscribeUsageForms(t *testing.T) {
	cases := []struct {
		name   string
		answer http.HandlerFunc
		want   core.Usage
	}{
		{"duration", answerJSON(`{"text":"a","usage":{"type":"duration","seconds":7}}`), core.Usage{Units: 7, UnitKind: core.UnitSecond}},
		// A copying host that leaves seconds out still bills the answer's own duration.
		{"duration, no seconds", answerJSON(`{"text":"a","duration":4.5,"usage":{"type":"duration"}}`), core.Usage{Units: 4.5, UnitKind: core.UnitSecond}},
		{"duration, seconds 0", answerJSON(`{"text":"a","duration":4.5,"usage":{"type":"duration","seconds":0}}`), core.Usage{Units: 4.5, UnitKind: core.UnitSecond}},
		{"tokens", answerFile(t, "transcribe_tokens.json"), core.Usage{InputTokens: 14, OutputTokens: 45, AudioInputTokens: 14}},
		{"no usage, a duration", answerJSON(`{"text":"a","duration":3.5}`), core.Usage{Units: 3.5, UnitKind: core.UnitSecond}},
		{"no usage, no duration", answerJSON(`{"text":""}`), core.Usage{}},
		{"an unknown usage type", answerJSON(`{"text":"a","usage":{"type":"minutes","minutes":2}}`), core.Usage{}},
	}
	for _, c := range cases {
		tg, _ := audioServer(t, c.answer)
		resp, err := New(nil).Transcribe(context.Background(), tg, &core.TranscribeRequest{Media: core.MediaInput{Data: []byte("x")}})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		u := resp.Usage
		u.Raw = nil
		if u.Units != c.want.Units || u.UnitKind != c.want.UnitKind || u.InputTokens != c.want.InputTokens ||
			u.OutputTokens != c.want.OutputTokens || u.AudioInputTokens != c.want.AudioInputTokens || u.UnitsCounted {
			t.Errorf("%s: usage = %+v, want %+v", c.name, u, c.want)
		}
	}

	// What bobr cannot read is bad_output.
	for _, body := range []string{`hello world`, `[]`, `null`, `{"text":"a","usage":{"type":"duration","seconds":-1}}`, `{"text":"a","duration":-2}`} {
		tg, _ := audioServer(t, answerJSON(body))
		resp, err := New(nil).Transcribe(context.Background(), tg, &core.TranscribeRequest{Media: core.MediaInput{Data: []byte("x")}})
		if ve := vendorError(t, err); ve.Kind != core.ErrBadOutput || resp != nil {
			t.Errorf("%s: %+v, %v", body, resp, err)
		}
	}
}

// A caller's text is sent as json, with no granularities: bobr reads the usage from the JSON answer.
func TestTranscribeTextAsksJSON(t *testing.T) {
	tg, got := audioServer(t, answerJSON(`{"text":"hello world"}`))
	req := &core.TranscribeRequest{Media: core.MediaInput{Data: []byte("x"), MIME: "audio/ogg"}, Prompt: "Names: Ada.",
		ResponseFormat: core.TranscribeText, TimestampGranularities: []string{"word"}, Diarize: true}
	resp, err := New(nil).Transcribe(context.Background(), tg, req)
	if err != nil || resp.Text != "hello world" {
		t.Fatalf("%+v, %v", resp, err)
	}
	values, _, _, _ := formOf(t, got()[0])
	if !slices.Equal(values["response_format"], []string{"json"}) || values["timestamp_granularities[]"] != nil ||
		values["diarize"] != nil || !slices.Equal(values["prompt"], []string{"Names: Ada."}) || values["language"] != nil {
		t.Fatalf("fields = %v", values)
	}
	if resp.Usage.Facts != nil {
		t.Fatalf("facts = %v", resp.Usage.Facts)
	}
}

// Media with no name gets "audio" and the extension of its MIME type; the part carries the MIME type.
func TestTranscribeFileName(t *testing.T) {
	cases := []struct {
		media                          core.MediaInput
		wantName, wantType, wantInBody string
	}{
		{core.MediaInput{MIME: "audio/mpeg"}, "audio.mp3", "audio/mpeg", `filename="audio.mp3"`},
		{core.MediaInput{MIME: "audio/x-m4a"}, "audio.m4a", "audio/x-m4a", `filename="audio.m4a"`},
		{core.MediaInput{MIME: "Audio/WAV; codecs=1"}, "audio.wav", "Audio/WAV; codecs=1", `filename="audio.wav"`},
		{core.MediaInput{MIME: "application/x-unknown"}, "audio", "application/x-unknown", `filename="audio"`},
		{core.MediaInput{}, "audio", "application/octet-stream", `filename="audio"`},
		{core.MediaInput{Name: `my "best" \ take.wav`, MIME: "audio/wav"}, `my "best" \ take.wav`, "audio/wav", `filename="my \"best\" \\ take.wav"`},
		{core.MediaInput{Name: "a\r\nX-Part: 1.wav", MIME: "audio/wav"}, "a%0D%0AX-Part: 1.wav", "audio/wav", `filename="a%0D%0AX-Part: 1.wav"`},
	}
	for _, c := range cases {
		tg, got := audioServer(t, answerJSON(`{"text":""}`))
		c.media.Data = []byte("ID3")
		if _, err := New(nil).Transcribe(context.Background(), tg, &core.TranscribeRequest{Media: c.media}); err != nil {
			t.Fatal(err)
		}
		g := got()[0]
		_, name, typ, file := formOf(t, g)
		if name != c.wantName || typ != c.wantType || string(file) != "ID3" || !bytes.Contains(g.Body, []byte(c.wantInBody)) {
			t.Errorf("%+v: file %q %q %q, body %q", c.media, name, typ, file, g.Body)
		}
	}
}

// Media whose bytes cannot be read is bad_request, and nothing is sent; the call's own end keeps its kind.
func TestTranscribeMultichannelUnavailable(t *testing.T) {
	tg, got := audioServer(t, answerJSON(`{"text":"a"}`))
	resp, err := New(nil).Transcribe(context.Background(), tg,
		&core.TranscribeRequest{Media: core.MediaInput{Data: []byte("RIFF")}, Multichannel: true})
	if ve := vendorError(t, err); resp != nil || ve.Kind != core.ErrUnavailable || !ve.NotSent || ve.Message != "bobr: openai cannot transcribe channels apart" {
		t.Fatalf("%+v, %+v", resp, ve)
	}
	if n := len(got()); n != 0 {
		t.Fatalf("the vendor got %d requests", n)
	}
}

func TestTranscribeMediaError(t *testing.T) {
	cases := []struct {
		media    core.MediaInput
		kind     core.ErrorKind
		wantText string
	}{
		{core.MediaInput{URL: "https://example.com/a.wav", Fetch: func(context.Context, string) ([]byte, string, error) {
			return nil, "", errors.New("boom")
		}}, core.ErrBadRequest, "bobr: the media could not be read: boom"},
		{core.MediaInput{URL: "https://example.com/a.wav", Fetch: func(context.Context, string) ([]byte, string, error) {
			return nil, "", &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: the media url answered HTTP 404"}
		}}, core.ErrBadRequest, "bobr: the media could not be read: the media url answered HTTP 404"},
		{core.MediaInput{URL: "https://example.com/a.wav"}, core.ErrBadRequest, "bobr: the media could not be read: the media is a URL and fetching media is off"},
		{core.MediaInput{}, core.ErrBadRequest, "bobr: the media could not be read: the media has no url and no data"},
		{core.MediaInput{URL: "https://example.com/a.wav", Fetch: func(context.Context, string) ([]byte, string, error) {
			return nil, "", &core.VendorError{Kind: core.ErrCanceled, Message: "canceled"}
		}}, core.ErrCanceled, "canceled"},
	}
	for _, c := range cases {
		tg, got := audioServer(t, answerJSON(`{"text":"a"}`))
		resp, err := New(nil).Transcribe(context.Background(), tg, &core.TranscribeRequest{Media: c.media})
		ve := vendorError(t, err)
		if resp != nil || ve.Kind != c.kind || !strings.HasPrefix(ve.Message, c.wantText) {
			t.Errorf("%+v: %+v, %v", c.media, resp, err)
		}
		if n := len(got()); n != 0 {
			t.Errorf("the vendor got %d requests", n)
		}
	}

	// A URL is fetched once and its bytes and type are sent.
	tg, got := audioServer(t, answerJSON(`{"text":"a"}`))
	fetches := 0
	media := core.MediaInput{URL: "https://example.com/a.ogg", Fetch: func(context.Context, string) ([]byte, string, error) {
		fetches++
		return []byte("OggS-fetched"), "audio/ogg", nil
	}}
	if _, err := New(nil).Transcribe(context.Background(), tg, &core.TranscribeRequest{Media: media}); err != nil {
		t.Fatal(err)
	}
	_, name, typ, file := formOf(t, got()[0])
	if fetches != 1 || name != "audio.ogg" || typ != "audio/ogg" || string(file) != "OggS-fetched" {
		t.Fatalf("fetches %d, file %q %q %q", fetches, name, typ, file)
	}
}

// The speech body is OpenAI's JSON, and the answer is the audio with its type; bobr counts the characters.
func TestSpeakGolden(t *testing.T) {
	audio := bytes.Repeat([]byte{0xFF, 0xF3}, 512)
	tg, got := audioServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write(audio)
	})
	tg.VendorModel = "tts-1"
	resp, err := New(nil).Speak(context.Background(), tg, hello28())
	if err != nil {
		t.Fatal(err)
	}
	g := got()[0]
	var want bytes.Buffer
	if err := json.Compact(&want, golden(t, "speech_request.json")); err != nil {
		t.Fatal(err)
	}
	if string(g.Body) != want.String() {
		t.Fatalf("body %s, want %s", g.Body, want.String())
	}
	if g.Path != "/v1/audio/speech" || g.Header.Get("Authorization") != "Bearer sk" || g.Header.Get("Content-Type") != "application/json" ||
		g.Header.Get("Accept") != "*/*" {
		t.Fatalf("request %s %v", g.Path, g.Header)
	}
	if !bytes.Equal(resp.Audio, audio) || resp.ContentType != "audio/mpeg" {
		t.Fatalf("audio %d bytes, %q", len(resp.Audio), resp.ContentType)
	}
	u := resp.Usage
	if u.Units != 28 || u.UnitKind != core.UnitCharacter || !u.UnitsCounted || len(u.Facts) != 1 || u.Facts[core.FactVoice] != "alloy" ||
		u.InputTokens != 0 || u.Raw != nil {
		t.Fatalf("usage = %+v", u)
	}

	// Every field set goes; a voice is cut to 64 characters in the fact; characters are runes, not bytes.
	req := &core.SpeakRequest{Input: "héllo", Voice: strings.Repeat("v", 70), ResponseFormat: "wav", Speed: 1.25,
		Instructions: "Speak slowly.", MaxBytes: 1 << 20}
	if resp, err = New(nil).Speak(context.Background(), tg, req); err != nil {
		t.Fatal(err)
	}
	var sent map[string]any
	if err := json.Unmarshal(got()[1].Body, &sent); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 6 || sent["response_format"] != "wav" || sent["speed"] != 1.25 || sent["instructions"] != "Speak slowly." ||
		sent["voice"] != strings.Repeat("v", 70) {
		t.Fatalf("sent %s", got()[1].Body)
	}
	if resp.Usage.Units != 5 || resp.Usage.Facts[core.FactVoice] != strings.Repeat("v", 64) {
		t.Fatalf("usage = %+v", resp.Usage)
	}

	// A voice with a control character is sent as it is, but makes no fact: the store would drop every fact.
	if resp, err = New(nil).Speak(context.Background(), tg, &core.SpeakRequest{Input: "hi", Voice: "al\u0001loy"}); err != nil {
		t.Fatal(err)
	}
	sent = nil
	if err := json.Unmarshal(got()[2].Body, &sent); err != nil || sent["voice"] != "al\u0001loy" {
		t.Fatalf("sent %s", got()[2].Body)
	}
	if resp.Usage.Units != 2 || resp.Usage.Facts != nil {
		t.Fatalf("usage = %+v", resp.Usage)
	}
}

// voice_settings is unavailable before any call: an OpenAI-compatible vendor takes none, and bobr never drops it.
func TestSpeakVoiceSettingsUnavailable(t *testing.T) {
	tg, got := audioServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("audio"))
	})
	s := 0.5
	req := hello28()
	req.VoiceSettings = &core.VoiceSettings{Stability: &s}
	_, err := New(nil).Speak(context.Background(), tg, req)
	if ve := vendorError(t, err); ve.Kind != core.ErrUnavailable || !ve.NotSent || ve.Message != "bobr: vendor fake-a takes no voice_settings" {
		t.Fatalf("voice_settings: %+v", ve)
	}
	if n := len(got()); n != 0 {
		t.Fatalf("the vendor got %d requests", n)
	}
}

// The vendor's Content-Type serves when it is audio or octet-stream, else the format's.
func TestSpeakContentType(t *testing.T) {
	cases := []struct{ header, format, want string }{
		{"", "opus", "audio/opus"},
		{"", "", "audio/mpeg"},
		{"text/plain; charset=utf-8", "flac", "audio/flac"},
		{"audio/wav", "pcm", "audio/wav"},
		{"application/octet-stream", "aac", "application/octet-stream"},
	}
	for _, c := range cases {
		tg, _ := audioServer(t, func(w http.ResponseWriter, _ *http.Request) {
			if c.header == "" {
				w.Header()["Content-Type"] = nil // no sniffing: no Content-Type at all
			} else {
				w.Header().Set("Content-Type", c.header)
			}
			_, _ = w.Write([]byte("audio"))
		})
		req := hello28()
		req.ResponseFormat = c.format
		resp, err := New(nil).Speak(context.Background(), tg, req)
		if err != nil || resp.ContentType != c.want {
			t.Errorf("%q %q: %+v, %v; want %s", c.header, c.format, resp, err, c.want)
		}
	}
}

// Audio over the cap is bad_request, and the counted usage is kept: the vendor billed it. So are no audio and
// an answer cut short.
func TestSpeakOverCap(t *testing.T) {
	var size atomic.Int64
	tg, _ := audioServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write(make([]byte, size.Load()))
	})
	req := hello28()
	req.MaxBytes = 100

	size.Store(100)
	resp, err := New(nil).Speak(context.Background(), tg, req)
	if err != nil || len(resp.Audio) != 100 {
		t.Fatalf("at the cap: %+v, %v", resp, err)
	}

	size.Store(101)
	resp, err = New(nil).Speak(context.Background(), tg, req)
	ve := vendorError(t, err)
	if ve.Kind != core.ErrBadRequest || ve.Message != "bobr: the audio is larger than 100 bytes" || resp == nil ||
		resp.Audio != nil || resp.Usage.Units != 28 || !resp.Usage.UnitsCounted {
		t.Fatalf("over the cap: %+v, %v", resp, err)
	}

	size.Store(0)
	resp, err = New(nil).Speak(context.Background(), tg, req)
	if ve := vendorError(t, err); ve.Kind != core.ErrEmptyOutput || resp == nil || resp.Usage.Units != 28 {
		t.Fatalf("no audio: %+v, %v", resp, err)
	}

	tg, _ = audioServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "1024")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ID3"))
	})
	resp, err = New(nil).Speak(context.Background(), tg, req)
	if ve := vendorError(t, err); ve.Kind != core.ErrServer || resp == nil || resp.Usage.Units != 28 {
		t.Fatalf("cut short: %+v, %v", resp, err)
	}
}

// Each error class, from the vendor's recorded bodies, maps through classify for both calls; a non-200 speech
// answer carries no usage.
func TestAudioErrorClasses(t *testing.T) {
	cases := []struct {
		status int
		file   string
		kind   core.ErrorKind
	}{
		{429, "error_rate_limit.json", core.ErrRateLimit},
		{429, "error_quota.json", core.ErrBilling},
		{401, "error_auth.json", core.ErrAuth},
		{404, "error_not_found.json", core.ErrUnavailable},
		{400, "error_bad_request.json", core.ErrBadRequest},
		{400, "error_refused.json", core.ErrRefused},
		{500, "error_server.json", core.ErrServer},
		{504, "error_timeout.json", core.ErrTimeout},
	}
	for _, c := range cases {
		body := golden(t, c.file)
		tg, _ := audioServer(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Retry-After", "2")
			w.WriteHeader(c.status)
			_, _ = w.Write(body)
		})
		tr, err := New(nil).Transcribe(context.Background(), tg, &core.TranscribeRequest{Media: core.MediaInput{Data: []byte("x")}})
		if ve := vendorError(t, err); tr != nil || ve.Kind != c.kind || ve.HTTPStatus != c.status || ve.RetryAfter == 0 {
			t.Errorf("transcribe %s: %+v, %+v", c.file, tr, ve)
		}
		sp, err := New(nil).Speak(context.Background(), tg, hello28())
		if ve := vendorError(t, err); sp != nil || ve.Kind != c.kind || ve.HTTPStatus != c.status {
			t.Errorf("speak %s: %+v, %+v", c.file, sp, ve)
		}
	}

	// A connection closed with no answer is server_error.
	tg, _ := audioServer(t, func(w http.ResponseWriter, _ *http.Request) {
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_ = conn.Close()
		}
	})
	_, err := New(nil).Transcribe(context.Background(), tg, &core.TranscribeRequest{Media: core.MediaInput{Data: []byte("x")}})
	if ve := vendorError(t, err); ve.Kind != core.ErrServer || ve.Message != "connection failed" {
		t.Errorf("transcribe, closed: %+v", ve)
	}
	sp, err := New(nil).Speak(context.Background(), tg, hello28())
	if ve := vendorError(t, err); sp != nil || ve.Kind != core.ErrServer || ve.Message != "connection failed" {
		t.Errorf("speak, closed: %+v, %+v", sp, ve)
	}
}

// A key header and the target's headers go on both calls, as on chat.
func TestAudioHeaders(t *testing.T) {
	tg, got := audioServer(t, answerJSON(`{"text":"a"}`))
	tg.KeyHeader = "api-key"
	tg.Headers = map[string]string{core.HeaderHop: "1"}
	if _, err := New(nil).Transcribe(context.Background(), tg, &core.TranscribeRequest{Media: core.MediaInput{Data: []byte("x")}}); err != nil {
		t.Fatal(err)
	}
	_, _ = New(nil).Speak(context.Background(), tg, hello28())
	for _, g := range got() {
		if g.Header.Get("api-key") != "sk" || g.Header.Get("Authorization") != "" || g.Header.Get(core.HeaderHop) != "1" {
			t.Errorf("%s: headers %v", g.Path, g.Header)
		}
	}
}

// A privacy claim's request fields go in both bodies. A field bobr wrote with another value refuses the call with
// kind privacy and sends nothing, in the transcription form as in the speech body.
func TestAudioExtraBody(t *testing.T) {
	tg, got := audioServer(t, answerJSON(`{"text":"a"}`))
	tg.ExtraBody = map[string]json.RawMessage{"zdr": json.RawMessage(`true`), "data_collection": json.RawMessage(`"deny"`),
		"model": json.RawMessage(`"other-model"`)}
	_, err := New(nil).Transcribe(context.Background(), tg, &core.TranscribeRequest{Media: core.MediaInput{Data: []byte("x")}})
	if ve, ok := errors.AsType[*core.VendorError](err); !ok || ve.Kind != core.ErrPrivacy || !ve.NotSent || len(got()) != 0 {
		t.Fatalf("transcription with a claim's other model: %v, %d requests; want a privacy refusal, not sent", err, len(got()))
	}
	_, err = New(nil).Speak(context.Background(), tg, hello28())
	if ve, ok := errors.AsType[*core.VendorError](err); !ok || ve.Kind != core.ErrPrivacy || !ve.NotSent || len(got()) != 0 {
		t.Fatalf("speech with a claim's other model: %v, %d requests; want a privacy refusal, not sent", err, len(got()))
	}
	delete(tg.ExtraBody, "model")
	if _, err := New(nil).Transcribe(context.Background(), tg, &core.TranscribeRequest{Media: core.MediaInput{Data: []byte("x")}}); err != nil {
		t.Fatal(err)
	}
	values, _, _, _ := formOf(t, got()[0])
	if !slices.Equal(values["zdr"], []string{"true"}) || !slices.Equal(values["data_collection"], []string{"deny"}) ||
		!slices.Equal(values["model"], []string{"whisper-1"}) {
		t.Fatalf("fields = %v", values)
	}
	_, _ = New(nil).Speak(context.Background(), tg, hello28())
	var sent map[string]any
	if err := json.Unmarshal(got()[1].Body, &sent); err != nil {
		t.Fatal(err)
	}
	if sent["zdr"] != true || sent["data_collection"] != "deny" || sent["model"] != "whisper-1" {
		t.Fatalf("sent %s", got()[1].Body)
	}
}

// A privacy claim's request fields are fields of the transcription form, after bobr's, in name order: a JSON string
// as its text, any other value as its JSON, service_tier and stream like any other field. A field the form already
// writes must hold the claim's value, once, and is then sent once. Another value, a field the form writes more than
// once, the file part, or a value that is not JSON is refused with kind privacy before anything is sent, as on a
// JSON body: the call never goes out without a field its vendor's claim relies on. A security rule.
func TestTranscribeClaimFields(t *testing.T) {
	tg, got := audioServer(t, answerJSON(`{"text":"a"}`))
	media := core.MediaInput{Data: []byte("x"), MIME: "audio/wav"}
	claim := func(kv ...string) core.Target {
		c := tg
		c.ExtraBody = map[string]json.RawMessage{}
		for i := 0; i < len(kv); i += 2 {
			c.ExtraBody[kv[i]] = json.RawMessage(kv[i+1])
		}
		return c
	}
	conflict := func(key string) string {
		return "bobr: the request writes " + key + ", which a privacy claim sets to another value: the call was not sent"
	}
	for _, c := range []struct {
		name  string
		claim []string
		req   core.TranscribeRequest
		want  string
	}{
		{"the route's model", []string{"model", `"other-model"`}, core.TranscribeRequest{Media: media}, conflict("model")},
		{"the caller's language", []string{"zdr", `true`, "language", `"de"`}, core.TranscribeRequest{Media: media, Language: "en"}, conflict("language")},
		{"the caller's prompt", []string{"prompt", `"p"`}, core.TranscribeRequest{Media: media, Prompt: "q"}, conflict("prompt")},
		{"the format bobr asks for", []string{"response_format", `"text"`}, core.TranscribeRequest{Media: media}, conflict("response_format")},
		{"the file part", []string{"file", `"x"`}, core.TranscribeRequest{Media: media}, conflict("file")},
		{"a field written twice", []string{"timestamp_granularities[]", `"word"`}, core.TranscribeRequest{Media: media,
			ResponseFormat: core.TranscribeVerbose, TimestampGranularities: []string{"segment", "word"}}, conflict("timestamp_granularities[]")},
		{"a value that is not JSON", []string{"zdr", `tru`}, core.TranscribeRequest{Media: media},
			"bobr: the request cannot add zdr, which a privacy claim sets: its value is not JSON: the call was not sent"},
	} {
		_, err := New(nil).Transcribe(context.Background(), claim(c.claim...), &c.req)
		if ve, ok := errors.AsType[*core.VendorError](err); !ok || ve.Kind != core.ErrPrivacy || !ve.NotSent || ve.Message != c.want {
			t.Errorf("%s: %v, want a privacy refusal, not sent: %q", c.name, err, c.want)
		}
	}
	if n := len(got()); n != 0 {
		t.Fatalf("%d requests sent, want none", n)
	}

	// The same value goes once, as the form writes it; the claim's other fields follow bobr's, in name order.
	req := &core.TranscribeRequest{Media: media, Language: "en", ResponseFormat: core.TranscribeVerbose, TimestampGranularities: []string{"word"}}
	c := claim("zdr", `true`, "data_collection", `"deny"`, "service_tier", `"flex"`, "temperature", `0.5`, "model", `"whisper-1"`,
		"language", `"en"`, "timestamp_granularities[]", `"word"`)
	if _, err := New(nil).Transcribe(context.Background(), c, req); err != nil {
		t.Fatal(err)
	}
	g := got()[0]
	values, _, _, _ := formOf(t, g)
	for k, want := range map[string]string{"zdr": "true", "data_collection": "deny", "service_tier": "flex", "temperature": "0.5",
		"model": "whisper-1", "language": "en", "timestamp_granularities[]": "word", "response_format": "verbose_json"} {
		if !slices.Equal(values[k], []string{want}) {
			t.Errorf("field %s = %q, want %q once", k, values[k], want)
		}
	}
	_, params, _ := mime.ParseMediaType(g.Header.Get("Content-Type"))
	r := multipart.NewReader(bytes.NewReader(g.Body), params["boundary"])
	var names []string
	for {
		p, err := r.NextPart()
		if err != nil {
			break
		}
		names = append(names, p.FormName())
	}
	want := []string{"model", "file", "language", "response_format", "timestamp_granularities[]", "data_collection", "service_tier", "temperature", "zdr"}
	if !slices.Equal(names, want) {
		t.Errorf("fields in order %q, want %q", names, want)
	}
}

func TestAudioTypesRegistered(t *testing.T) {
	info, ok := core.LookupAdapter("openai")
	if !ok {
		t.Fatal("openai is not registered")
	}
	for _, typ := range []core.OperationType{core.TypeChat, core.TypeTranscription, core.TypeSpeech} {
		if !slices.Contains(info.Types, typ) {
			t.Errorf("types %v lack %s", info.Types, typ)
		}
	}
	var ad core.Adapter = New(nil)
	if _, ok := core.AdapterAs[core.Transcriber](ad); !ok {
		t.Error("the adapter is not a Transcriber")
	}
	if _, ok := core.AdapterAs[core.Speaker](ad); !ok {
		t.Error("the adapter is not a Speaker")
	}
}
