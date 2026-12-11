// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"sync"
	"testing"

	"github.com/Ken-Technology/bobr/internal/adapter/base"
	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/outbound"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// audioStub is an adapter that serves transcription and speech from what the test sets, and records each
// request it gets, as it stood when the attempt ended.
type audioStub struct {
	base.Base
	mu         sync.Mutex
	transcribe func(ctx context.Context, req *core.TranscribeRequest) (*core.TranscribeResponse, error)
	speak      func(ctx context.Context, req *core.SpeakRequest) (*core.SpeakResponse, error)
	gotT       []core.TranscribeRequest
	gotS       []core.SpeakRequest
}

func (*audioStub) Name() string { return "audiostub" }

func (s *audioStub) Transcribe(ctx context.Context, _ core.Target, req *core.TranscribeRequest) (*core.TranscribeResponse, error) {
	s.mu.Lock()
	fn := s.transcribe
	s.mu.Unlock()
	resp, err := fn(ctx, req)
	s.mu.Lock()
	s.gotT = append(s.gotT, *req)
	s.mu.Unlock()
	return resp, err
}

func (s *audioStub) Speak(ctx context.Context, _ core.Target, req *core.SpeakRequest) (*core.SpeakResponse, error) {
	s.mu.Lock()
	fn := s.speak
	s.mu.Unlock()
	resp, err := fn(ctx, req)
	s.mu.Lock()
	s.gotS = append(s.gotS, *req)
	s.mu.Unlock()
	return resp, err
}

func (s *audioStub) setTranscribe(fn func(ctx context.Context, req *core.TranscribeRequest) (*core.TranscribeResponse, error)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.transcribe = fn
}

func (s *audioStub) setSpeak(fn func(ctx context.Context, req *core.SpeakRequest) (*core.SpeakResponse, error)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.speak = fn
}

// lastT is the last transcription request the stub got.
func (s *audioStub) lastT(t *testing.T) core.TranscribeRequest {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.gotT) == 0 {
		t.Fatal("the stub got no transcription request")
	}
	return s.gotT[len(s.gotT)-1]
}

// lastS is the last speech request the stub got.
func (s *audioStub) lastS(t *testing.T) core.SpeakRequest {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.gotS) == 0 {
		t.Fatal("the stub got no speech request")
	}
	return s.gotS[len(s.gotS)-1]
}

// audioNone is an adapter registered for both audio types that serves neither.
type audioNone struct{ base.Base }

func (audioNone) Name() string { return "audionone" }

func init() {
	types := []core.OperationType{core.TypeTranscription, core.TypeSpeech}
	core.RegisterAdapter(core.AdapterInfo{Name: "audiostub", Types: types})
	core.RegisterAdapter(core.AdapterInfo{Name: "audionone", Types: types})
}

// audioHello is the stub's usual transcript: 12.5 seconds, one diarized segment and two words.
func audioHello() *core.TranscribeResponse {
	return &core.TranscribeResponse{
		Text: "hello world", Language: "en", Duration: 12.5,
		Segments: []core.TranscribeSegment{{ID: 0, Start: 0, End: 12.5, Text: "hello world", Speaker: "speaker_0"}},
		Words:    []core.TranscribeWord{{Word: "hello", Start: 0, End: 0.5}, {Word: "world", Start: 0.6, End: 1.1}},
		Usage:    core.Usage{Units: 12.5, UnitKind: core.UnitSecond},
	}
}

// audioSetup starts bobr with the stub serving vendor stub-a and audionone serving none-a. Operations:
// call.transcribe (model whisper-s, 0.0001 USD per second) and call.tts (tts-s, 0.000015 USD per character) on
// stub-a; call.transcribe-none and call.tts-none on none-a.
func audioSetup(t *testing.T, tweaks ...func(*api.Parts)) (*servertest.Server, *audioStub) {
	t.Helper()
	stub := &audioStub{
		transcribe: func(context.Context, *core.TranscribeRequest) (*core.TranscribeResponse, error) {
			return audioHello(), nil
		},
		speak: func(context.Context, *core.SpeakRequest) (*core.SpeakResponse, error) {
			return &core.SpeakResponse{Audio: []byte("ID3"), Usage: core.Usage{Units: 3, UnitKind: core.UnitCharacter}}, nil
		},
	}
	tweaks = append([]func(*api.Parts){func(p *api.Parts) {
		p.Adapters["audiostub"] = stub
		p.Adapters["audionone"] = audioNone{}
	}}, tweaks...)
	srv := servertest.Start(t, tweaks...)
	for _, args := range [][]string{
		{"vendor", "add", "stub-a", "--adapter", "audiostub", "--base-url", "http://127.0.0.1:9"},
		{"vendor", "key", "set", "stub-a", "--value", "k"},
		{"vendor", "add", "none-a", "--adapter", "audionone", "--base-url", "http://127.0.0.1:9"},
		{"vendor", "key", "set", "none-a", "--value", "k"},
		{"model", "add", "whisper-s", "--type", "transcription", "--tier", "stub-a=whisper-1"},
		{"price", "set", "whisper-s", "--per-unit", "0.0001", "--unit-kind", "second"},
		{"model", "add", "tts-s", "--type", "speech", "--tier", "stub-a=tts-1"},
		{"price", "set", "tts-s", "--per-unit", "0.000015", "--unit-kind", "character"},
		{"model", "add", "whisper-n", "--type", "transcription", "--tier", "none-a=whisper-1"},
		{"model", "add", "tts-n", "--type", "speech", "--tier", "none-a=tts-1"},
		{"group", "add", "support"},
		{"op", "add", "call.transcribe", "--group", "support", "--type", "transcription", "--model", "whisper-s"},
		{"op", "add", "call.tts", "--group", "support", "--type", "speech", "--model", "tts-s"},
		{"op", "add", "call.transcribe-none", "--group", "support", "--type", "transcription", "--model", "whisper-n"},
		{"op", "add", "call.tts-none", "--group", "support", "--type", "speech", "--model", "tts-n"},
	} {
		srv.MustCLI(t, args...)
	}
	return srv, stub
}

// audioForm builds a multipart transcription body: the file part (when data is not nil), then the fields in
// pairs of name and value. It returns the body and its Content-Type.
func audioForm(t *testing.T, fileName, fileType string, data []byte, fields ...string) (string, string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if data != nil {
		h := textproto.MIMEHeader{}
		h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename=%q`, fileName))
		h.Set("Content-Type", fileType)
		pw, err := w.CreatePart(h)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = pw.Write(data)
	}
	for i := 0; i+1 < len(fields); i += 2 {
		if err := w.WriteField(fields[i], fields[i+1]); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.String(), w.FormDataContentType()
}

// audioCapture returns a call's captured request and answer.
func audioCapture(t *testing.T, srv *servertest.Server, callID string) (request, response string) {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/calls/"+callID+"/capture", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("capture: %d %s", resp.StatusCode, body)
	}
	var c struct {
		Request  string `json:"request"`
		Response string `json:"response"`
	}
	if err := json.Unmarshal(body, &c); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return c.Request, c.Response
}

// audioOneRow returns the one ledger row of a call.
func audioOneRow(t *testing.T, srv *servertest.Server, resp *http.Response) core.CallRow {
	t.Helper()
	rows := embedAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
	if len(rows) != 1 {
		t.Fatalf("attempts = %+v", rows)
	}
	return rows[0]
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func TestAudioTranscriptionRoute(t *testing.T) {
	srv, stub := audioSetup(t)
	const marker = "MARKER-7f3a-in-the-audio"
	audio := []byte("RIFF....WAVEfmt " + marker + "....data")
	transcribe := func(body, contentType, op string) (*http.Response, []byte) {
		t.Helper()
		return srv.Do(t, "POST", "/v1/audio/transcriptions", body, "Content-Type", contentType, core.HeaderOperation, op)
	}

	// Multipart, verbose_json: the stub gets the bytes and the fields, and the answer is OpenAI's verbose shape.
	body, ct := audioForm(t, `clips\call.wav`, "audio/wav", audio, "model", "whisper-1", "language", "en",
		"prompt", "Names: Ada, Brook.", "response_format", "verbose_json", "temperature", "0.2")
	resp, raw := transcribe(body, ct, "call.transcribe")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "stub-a" || resp.Header.Get(core.HeaderModel) != "whisper-s" ||
		resp.Header.Get(core.HeaderCost) != "0.00125" || !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		t.Fatalf("status %d headers %v: %s", resp.StatusCode, resp.Header, raw)
	}
	want := `{"task":"transcribe","language":"en","duration":12.5,"text":"hello world",` +
		`"segments":[{"id":0,"start":0,"end":12.5,"text":"hello world","speaker":"speaker_0"}],` +
		`"words":[{"word":"hello","start":0,"end":0.5},{"word":"world","start":0.6,"end":1.1}]}`
	if !sameJSON(t, decode(t, raw), want) {
		t.Fatalf("answer %s, want %s", raw, want)
	}
	got := stub.lastT(t)
	if !bytes.Equal(got.Media.Data, audio) || got.Media.Name != "call.wav" || got.Media.MIME != "audio/wav" || got.Media.URL != "" ||
		got.Language != "en" || got.Prompt != "Names: Ada, Brook." || got.ResponseFormat != core.TranscribeVerbose || got.Diarize {
		t.Fatalf("the stub got %+v", got)
	}
	row := audioOneRow(t, srv, resp)
	if row.Type != core.TypeTranscription || row.Status != "ok" || row.Usage.Units != 12.5 || row.Usage.UnitKind != core.UnitSecond ||
		row.CostUSD != 0.00125 || row.CostSource != core.CostPriceTable || !row.HasCapture {
		t.Fatalf("row = %+v", row)
	}
	capReq, capResp := audioCapture(t, srv, row.CallID)
	var cr struct {
		Language string               `json:"language"`
		Prompt   string               `json:"prompt"`
		Media    []core.CapturedMedia `json:"media"`
	}
	if err := json.Unmarshal([]byte(capReq), &cr); err != nil {
		t.Fatalf("%v: %s", err, capReq)
	}
	wantMedia := core.CapturedMedia{Role: "input", MIME: "audio/wav", Size: int64(len(audio)), SHA256: sha256Hex(audio)}
	if cr.Language != "en" || cr.Prompt != "Names: Ada, Brook." || len(cr.Media) != 1 || cr.Media[0] != wantMedia {
		t.Fatalf("captured request %s", capReq)
	}
	if !strings.Contains(capResp, `"text":"hello world"`) || !strings.Contains(capResp, `"speaker":"speaker_0"`) {
		t.Fatalf("captured answer %s", capResp)
	}
	if strings.Contains(capReq+capResp, marker) || strings.Contains(capReq+capResp, "RIFF") {
		t.Fatalf("the capture holds the audio: %s %s", capReq, capResp)
	}

	// The same answer as json, and as text.
	body, ct = audioForm(t, "a.wav", "audio/wav", audio, "response_format", "json")
	if resp, raw = transcribe(body, ct, "call.transcribe"); resp.StatusCode != http.StatusOK || strings.TrimSpace(string(raw)) != `{"text":"hello world"}` {
		t.Fatalf("json: %d %s", resp.StatusCode, raw)
	}
	body, ct = audioForm(t, "a.wav", "audio/wav", audio, "response_format", "text")
	if resp, raw = transcribe(body, ct, "call.transcribe"); resp.StatusCode != http.StatusOK || string(raw) != "hello world" ||
		resp.Header.Get("Content-Type") != "text/plain; charset=utf-8" {
		t.Fatalf("text: %d %v %s", resp.StatusCode, resp.Header, raw)
	}
	// With no response_format, timestamp granularities from both field names reach the stub.
	body, ct = audioForm(t, "a.wav", "audio/wav", audio, "timestamp_granularities[]", "word", "timestamp_granularities[]", "segment",
		"diarize", "true")
	if resp, raw = transcribe(body, ct, "call.transcribe"); resp.StatusCode != http.StatusOK || strings.TrimSpace(string(raw)) != `{"text":"hello world"}` {
		t.Fatalf("default format: %d %s", resp.StatusCode, raw)
	}
	if got = stub.lastT(t); strings.Join(got.TimestampGranularities, ",") != "word,segment" || !got.Diarize || got.ResponseFormat != core.TranscribeJSON {
		t.Fatalf("the stub got %+v", got)
	}

	// An empty transcript is a valid answer: silence.
	stub.setTranscribe(func(context.Context, *core.TranscribeRequest) (*core.TranscribeResponse, error) {
		return &core.TranscribeResponse{Usage: core.Usage{Units: 1, UnitKind: core.UnitSecond}}, nil
	})
	body, ct = audioForm(t, "a.wav", "audio/wav", audio, "response_format", "verbose_json")
	if resp, raw = transcribe(body, ct, "call.transcribe"); resp.StatusCode != http.StatusOK ||
		!sameJSON(t, decode(t, raw), `{"task":"transcribe","language":"","duration":0,"text":"","segments":[]}`) {
		t.Fatalf("silence: %d %s", resp.StatusCode, raw)
	}
	stub.setTranscribe(func(context.Context, *core.TranscribeRequest) (*core.TranscribeResponse, error) {
		return audioHello(), nil
	})

	// JSON with a URL: the stub gets the URL as it is and nothing is fetched; the capture keeps the host only.
	resp, raw = srv.Do(t, "POST", "/v1/audio/transcriptions", `{"url":"https://example.com/a.mp3?sig=s3cret","diarize":true}`,
		core.HeaderOperation, "call.transcribe")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("url: %d %s", resp.StatusCode, raw)
	}
	if got = stub.lastT(t); got.Media.URL != "https://example.com/a.mp3?sig=s3cret" || !got.Diarize || got.Media.Data != nil {
		t.Fatalf("the stub got %+v", got)
	}
	capReq, _ = audioCapture(t, srv, resp.Header.Get(core.HeaderCallID))
	var byURL struct {
		Media []core.CapturedMedia `json:"media"`
	}
	if err := json.Unmarshal([]byte(capReq), &byURL); err != nil || len(byURL.Media) != 1 ||
		byURL.Media[0] != (core.CapturedMedia{Role: "input", Host: "example.com"}) || strings.Contains(capReq, "s3cret") {
		t.Fatalf("captured request %s", capReq)
	}

	// JSON with data as a data URI: the stub gets the bytes and their type.
	resp, raw = srv.Do(t, "POST", "/v1/audio/transcriptions", `{"data":"data:audio/ogg;base64,T2dnUw==","name":"v.ogg"}`,
		core.HeaderOperation, "call.transcribe")
	if got = stub.lastT(t); resp.StatusCode != http.StatusOK || string(got.Media.Data) != "OggS" || got.Media.MIME != "audio/ogg" ||
		got.Media.Name != "v.ogg" {
		t.Fatalf("data: %d %s, the stub got %+v", resp.StatusCode, raw, got)
	}

	// A stub that needs the bytes, with the default media client: a loopback URL is refused, as bad_request.
	media := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("ID3-fetched-audio"))
	}))
	defer media.Close()
	needBytes := func(ctx context.Context, req *core.TranscribeRequest) (*core.TranscribeResponse, error) {
		if _, err := req.Media.Bytes(ctx); err != nil {
			return nil, err
		}
		return audioHello(), nil
	}
	stub.setTranscribe(needBytes)
	urlBody := `{"url":"` + media.URL + `/a.mp3?sig=s3cret"}`
	resp, raw = srv.Do(t, "POST", "/v1/audio/transcriptions", urlBody, core.HeaderOperation, "call.transcribe")
	wantOpenAIError(t, resp, raw, http.StatusBadRequest, "bad_request", "")
	if !strings.Contains(string(raw), "bobr: the media url could not be fetched: no connection, or its address is one bobr may not fetch") ||
		strings.Contains(string(raw), "s3cret") {
		t.Fatalf("default client: %s", raw)
	}
	if row = audioOneRow(t, srv, resp); row.Status != "error" || row.ErrorKind != core.ErrBadRequest {
		t.Fatalf("row = %+v", row)
	}
	stub.setTranscribe(func(context.Context, *core.TranscribeRequest) (*core.TranscribeResponse, error) {
		return audioHello(), nil
	})

	// Bodies bobr refuses: 400 invalid, one refused transcription row, nothing sent.
	stub.mu.Lock()
	before := len(stub.gotT)
	stub.mu.Unlock()
	srt, srtType := audioForm(t, "a.wav", "audio/wav", audio, "response_format", "srt")
	noFile, noFileType := audioForm(t, "", "", nil, "model", "whisper-1")
	streamed, streamedType := audioForm(t, "a.wav", "audio/wav", audio, "stream", "true")
	for _, c := range []struct{ name, body, ct, msg string }{
		{"srt", srt, srtType, "response_format must be json, text or verbose_json"},
		{"no file", noFile, noFileType, "file is required"},
		{"stream", streamed, streamedType, "stream is not supported; bobr answers the whole transcription"},
		{"text/plain", "hello", "text/plain", "Content-Type must be multipart/form-data or application/json"},
		{"two media", `{"url":"https://example.com/a.mp3","data":"aGk="}`, "application/json", "give exactly one of url and data"},
		{"a bad granularity", `{"data":"aGk=","timestamp_granularities":["char"]}`, "application/json",
			"timestamp_granularities may hold only segment and word"},
		{"a long language", `{"data":"aGk=","language":"` + strings.Repeat("e", 33) + `"}`, "application/json",
			"language must be at most 32 bytes"},
		{"diarize", `{"data":"aGk=","diarize":"yes"}`, "application/json", "diarize must be true or false"},
		{"prompt", `{"data":"aGk=","prompt":7}`, "application/json", "prompt must be a string"},
		{"not an object", `["a"]`, "application/json", "the body must be a JSON object"},
	} {
		resp, raw := transcribe(c.body, c.ct, "call.transcribe")
		wantOpenAIError(t, resp, raw, http.StatusBadRequest, "invalid", c.msg)
		if row := audioOneRow(t, srv, resp); row.Status != "refused" || row.Type != core.TypeTranscription {
			t.Fatalf("%s: row = %+v", c.name, row)
		}
	}
	stub.mu.Lock()
	if len(stub.gotT) != before {
		t.Fatalf("a refused body reached the stub")
	}
	stub.mu.Unlock()

	// A vendor whose adapter has no transcription.
	body, ct = audioForm(t, "a.wav", "audio/wav", audio)
	resp, raw = transcribe(body, ct, "call.transcribe-none")
	wantOpenAIError(t, resp, raw, http.StatusBadRequest, "bad_request", "")
	if !strings.Contains(string(raw), "bobr: vendor none-a cannot serve transcription") {
		t.Fatalf("audionone: %s", raw)
	}

	// A sensitive operation answers and keeps no capture.
	srv.MustCLI(t, "op", "add", "call.secret", "--group", "support", "--type", "transcription", "--model", "whisper-s", "--sensitive")
	body, ct = audioForm(t, "a.wav", "audio/wav", audio, "response_format", "verbose_json")
	resp, raw = transcribe(body, ct, "call.secret")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("sensitive: %d %s", resp.StatusCode, raw)
	}
	if row = audioOneRow(t, srv, resp); row.HasCapture || !row.Sensitive {
		t.Fatalf("sensitive row = %+v", row)
	}
	resp, raw = srv.Do(t, "GET", "/admin/v1/calls/"+row.CallID+"/capture", "")
	wantError(t, resp, raw, http.StatusNotFound, "not_found", "")
}

// multichannel reaches the adapter from the form and from JSON, and verbose_json renders the channels beside
// the segments.
func TestAudioTranscriptionMultichannel(t *testing.T) {
	srv, stub := audioSetup(t)
	zero, one := 0, 1
	stub.setTranscribe(func(context.Context, *core.TranscribeRequest) (*core.TranscribeResponse, error) {
		return &core.TranscribeResponse{
			Text: "hello\nworld.", Language: "en", Duration: 12.5,
			Channels: []core.TranscribeChannel{
				{Channel: 0, Text: "hello", Language: "en", Words: []core.TranscribeWord{{Word: "hello", Start: 0, End: 0.5}}},
				{Channel: 1, Text: "world."},
			},
			Segments: []core.TranscribeSegment{
				{ID: 0, Start: 0, End: 0.5, Text: "hello", Channel: &zero},
				{ID: 1, Start: 0.6, End: 1, Text: "world.", Channel: &one},
			},
			Usage: core.Usage{Units: 25, UnitKind: core.UnitSecond},
		}, nil
	})
	transcribe := func(body, contentType string) (*http.Response, []byte) {
		t.Helper()
		return srv.Do(t, "POST", "/v1/audio/transcriptions", body, "Content-Type", contentType, core.HeaderOperation, "call.transcribe")
	}

	body, ct := audioForm(t, "a.wav", "audio/wav", []byte("RIFF"), "multichannel", "true", "response_format", "verbose_json")
	resp, raw := transcribe(body, ct)
	want := `{"task":"transcribe","language":"en","duration":12.5,"text":"hello\nworld.",` +
		`"segments":[{"id":0,"start":0,"end":0.5,"text":"hello","channel":0},{"id":1,"start":0.6,"end":1,"text":"world.","channel":1}],` +
		`"channels":[{"channel":0,"text":"hello","language":"en","words":[{"word":"hello","start":0,"end":0.5}]},{"channel":1,"text":"world."}]}`
	if resp.StatusCode != http.StatusOK || !sameJSON(t, decode(t, raw), want) {
		t.Fatalf("verbose: %d %s, want %s", resp.StatusCode, raw, want)
	}
	if got := stub.lastT(t); !got.Multichannel {
		t.Fatalf("the stub got %+v", got)
	}
	capReq, _ := audioCapture(t, srv, resp.Header.Get(core.HeaderCallID))
	if !strings.Contains(capReq, `"multichannel":true`) {
		t.Fatalf("captured request %s", capReq)
	}

	resp, raw = transcribe(`{"data":"aGk=","multichannel":true}`, "application/json")
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(raw)) != `{"text":"hello\nworld."}` || !stub.lastT(t).Multichannel {
		t.Fatalf("json: %d %s", resp.StatusCode, raw)
	}
	body, ct = audioForm(t, "a.wav", "audio/wav", []byte("RIFF"), "multichannel", "false")
	if resp, raw = transcribe(body, ct); resp.StatusCode != http.StatusOK || stub.lastT(t).Multichannel {
		t.Fatalf("false: %d %s", resp.StatusCode, raw)
	}

	maybe, maybeType := audioForm(t, "a.wav", "audio/wav", []byte("RIFF"), "multichannel", "maybe")
	for _, c := range []struct{ body, ct string }{{maybe, maybeType}, {`{"data":"aGk=","multichannel":"yes"}`, "application/json"}} {
		resp, raw := transcribe(c.body, c.ct)
		wantOpenAIError(t, resp, raw, http.StatusBadRequest, "invalid", "multichannel must be true or false")
	}
}

// A media URL the adapter needs as bytes is fetched with the route's media client, and not at all when
// fetching is off.
func TestAudioTranscriptionFetch(t *testing.T) {
	media := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get(core.HeaderOperation) != "" {
			http.Error(w, "unexpected header", http.StatusTeapot)
			return
		}
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("ID3-fetched-audio"))
	}))
	defer media.Close()
	urlBody := `{"url":"` + media.URL + `/a.mp3?sig=s3cret"}`
	needBytes := func(ctx context.Context, req *core.TranscribeRequest) (*core.TranscribeResponse, error) {
		if _, err := req.Media.Bytes(ctx); err != nil {
			return nil, err
		}
		return audioHello(), nil
	}

	srv, stub := audioSetup(t, func(p *api.Parts) { p.MediaClient = outbound.NewClient(false) })
	stub.setTranscribe(needBytes)
	resp, raw := srv.Do(t, "POST", "/v1/audio/transcriptions", urlBody, core.HeaderOperation, "call.transcribe")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("fetch: %d %s", resp.StatusCode, raw)
	}
	if got := stub.lastT(t); string(got.Media.Data) != "ID3-fetched-audio" || got.Media.MIME != "audio/mpeg" {
		t.Fatalf("the stub got %+v", got)
	}
	capReq, _ := audioCapture(t, srv, resp.Header.Get(core.HeaderCallID))
	fetched := []byte("ID3-fetched-audio")
	if !strings.Contains(capReq, `"media":[{"role":"input","mime":"audio/mpeg","size":17,"sha256":"`+sha256Hex(fetched)+`"}]`) ||
		strings.Contains(capReq, "s3cret") {
		t.Fatalf("captured request %s", capReq)
	}

	// Fetching off: Bytes refuses the URL. The same server checks the media body cap.
	srv, stub = audioSetup(t, func(p *api.Parts) {
		p.MediaClient = outbound.NewClient(false)
		p.MediaFetchOff = true
		p.MediaMaxBytes = 1 << 20
	})
	stub.setTranscribe(needBytes)
	resp, raw = srv.Do(t, "POST", "/v1/audio/transcriptions", urlBody, core.HeaderOperation, "call.transcribe")
	wantOpenAIError(t, resp, raw, http.StatusBadRequest, "bad_request", "")
	if !strings.Contains(string(raw), "bobr: the media is a URL and fetching media is off (BOBR_MEDIA_FETCH=off); send the bytes") {
		t.Fatalf("fetch off: %s", raw)
	}
	if row := audioOneRow(t, srv, resp); row.Status != "error" || row.ErrorKind != core.ErrBadRequest || row.Type != core.TypeTranscription {
		t.Fatalf("row = %+v", row)
	}

	body, ct := audioForm(t, "a.wav", "audio/wav", bytes.Repeat([]byte("a"), 2<<20))
	resp, raw = srv.Do(t, "POST", "/v1/audio/transcriptions", body, "Content-Type", ct, core.HeaderOperation, "call.transcribe")
	wantOpenAIError(t, resp, raw, http.StatusRequestEntityTooLarge, "invalid", "the body is larger than 1 MiB")
	if row := audioOneRow(t, srv, resp); row.Status != "refused" || row.Type != core.TypeTranscription {
		t.Fatalf("413 row = %+v", row)
	}
}

func TestAudioSpeechRoute(t *testing.T) {
	srv, stub := audioSetup(t)
	speech := func(body, op string) (*http.Response, []byte) {
		t.Helper()
		return srv.Do(t, "POST", "/v1/audio/speech", body, core.HeaderOperation, op)
	}
	audio := make([]byte, 1024)
	for i := range audio {
		audio[i] = byte(i * 7)
	}
	stub.setSpeak(func(context.Context, *core.SpeakRequest) (*core.SpeakResponse, error) {
		return &core.SpeakResponse{Audio: audio, Usage: core.Usage{Units: 28, UnitKind: core.UnitCharacter, UnitsCounted: true}}, nil
	})
	resp, raw := speech(`{"model":"any","input":"Hello there, this is a test.","voice":"alloy"}`, "call.tts")
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "audio/mpeg" || !bytes.Equal(raw, audio) ||
		resp.Header.Get("Content-Length") != "1024" || resp.Header.Get(core.HeaderCost) != "0.00042" ||
		resp.Header.Get(core.HeaderVendor) != "stub-a" || resp.Header.Get(core.HeaderModel) != "tts-s" {
		t.Fatalf("status %d headers %v: %d bytes", resp.StatusCode, resp.Header, len(raw))
	}
	got := stub.lastS(t)
	if got.Input != "Hello there, this is a test." || got.Voice != "alloy" || got.MaxBytes != 25<<20 || got.ResponseFormat != "" {
		t.Fatalf("the stub got %+v", got)
	}
	row := audioOneRow(t, srv, resp)
	if row.Type != core.TypeSpeech || row.Status != "ok" || row.Usage.Units != 28 || !row.Usage.UnitsCounted ||
		row.Usage.UnitKind != core.UnitCharacter || row.CostUSD != 0.00042 || !row.HasCapture {
		t.Fatalf("row = %+v", row)
	}
	capReq, capResp := audioCapture(t, srv, row.CallID)
	if !strings.Contains(capReq, `"input":"Hello there, this is a test."`) || !strings.Contains(capReq, `"voice":"alloy"`) {
		t.Fatalf("captured request %s", capReq)
	}
	var cr struct {
		ContentType string               `json:"content_type"`
		Usage       core.Usage           `json:"usage"`
		Media       []core.CapturedMedia `json:"media"`
	}
	if err := json.Unmarshal([]byte(capResp), &cr); err != nil {
		t.Fatalf("%v: %s", err, capResp)
	}
	if cr.ContentType != "audio/mpeg" || cr.Usage.Units != 28 || len(cr.Media) != 1 ||
		cr.Media[0] != (core.CapturedMedia{Role: "output", MIME: "audio/mpeg", Size: 1024, SHA256: sha256Hex(audio)}) {
		t.Fatalf("captured answer %s", capResp)
	}

	// The stub's own content type wins; else the format's.
	stub.setSpeak(func(context.Context, *core.SpeakRequest) (*core.SpeakResponse, error) {
		return &core.SpeakResponse{Audio: audio, ContentType: "audio/wav", Usage: core.Usage{Units: 2, UnitKind: core.UnitCharacter}}, nil
	})
	if resp, raw = speech(`{"input":"Hi","response_format":"opus"}`, "call.tts"); resp.StatusCode != http.StatusOK ||
		resp.Header.Get("Content-Type") != "audio/wav" {
		t.Fatalf("stub type: %d %v", resp.StatusCode, resp.Header)
	}
	stub.setSpeak(func(context.Context, *core.SpeakRequest) (*core.SpeakResponse, error) {
		return &core.SpeakResponse{Audio: audio, Usage: core.Usage{Units: 2, UnitKind: core.UnitCharacter}}, nil
	})
	if resp, raw = speech(`{"input":"Hi","response_format":"opus","speed":1.5,"instructions":"calm","stream_format":"audio"}`, "call.tts"); resp.StatusCode != http.StatusOK ||
		resp.Header.Get("Content-Type") != "audio/opus" {
		t.Fatalf("opus: %d %v", resp.StatusCode, resp.Header)
	}
	if got = stub.lastS(t); got.ResponseFormat != "opus" || got.Speed != 1.5 || got.Instructions != "calm" {
		t.Fatalf("the stub got %+v", got)
	}

	// A voice object gives its id.
	if resp, raw = speech(`{"input":"Hi","voice":{"id":"v-1"}}`, "call.tts"); resp.StatusCode != http.StatusOK || stub.lastS(t).Voice != "v-1" {
		t.Fatalf("voice object: %d %s, the stub got %+v", resp.StatusCode, raw, stub.lastS(t))
	}

	// voice_settings reaches the adapter with exactly the keys set (null is not set, 0 and false are), and the
	// capture keeps it.
	resp, raw = speech(`{"input":"Hi","voice_settings":{"stability":0,"similarity_boost":0.75,"style":null,"use_speaker_boost":false,"speed":4}}`, "call.tts")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("voice_settings: %d %s", resp.StatusCode, raw)
	}
	wantSettings := `{"stability":0,"similarity_boost":0.75,"use_speaker_boost":false,"speed":4}`
	if vs, _ := json.Marshal(stub.lastS(t).VoiceSettings); string(vs) != wantSettings {
		t.Fatalf("the stub got voice_settings %s", vs)
	}
	if capReq, _ = audioCapture(t, srv, resp.Header.Get(core.HeaderCallID)); !strings.Contains(capReq, `"voice_settings":`+wantSettings) {
		t.Fatalf("captured request %s", capReq)
	}
	if resp, raw = speech(`{"input":"Hi","voice_settings":null}`, "call.tts"); resp.StatusCode != http.StatusOK || stub.lastS(t).VoiceSettings != nil {
		t.Fatalf("voice_settings null: %d %s", resp.StatusCode, raw)
	}

	// No audio is empty_output.
	stub.setSpeak(func(context.Context, *core.SpeakRequest) (*core.SpeakResponse, error) {
		return &core.SpeakResponse{Usage: core.Usage{Units: 2, UnitKind: core.UnitCharacter}}, nil
	})
	resp, raw = speech(`{"input":"Hi"}`, "call.tts")
	wantOpenAIError(t, resp, raw, http.StatusBadGateway, "empty_output", "")
	if row = audioOneRow(t, srv, resp); row.ErrorKind != core.ErrEmptyOutput || row.Usage.Units != 2 {
		t.Fatalf("row = %+v", row)
	}

	// Bodies bobr refuses: 400 invalid, one refused speech row.
	for _, c := range []struct{ body, msg string }{
		{`{"input":""}`, "input must be a non-empty string"},
		{`{"voice":"alloy"}`, "input must be a non-empty string"},
		{`{"input":"Hi","response_format":"ogg"}`, "response_format must be mp3, opus, aac, flac, wav or pcm"},
		{`{"input":"Hi","speed":5}`, "speed must be from 0.25 to 4"},
		{`{"input":"Hi","speed":"fast"}`, "speed must be from 0.25 to 4"},
		{`{"input":"Hi","stream_format":"sse"}`, "stream_format must be audio; bobr answers the whole audio"},
		{`{"input":"Hi","voice":{"name":"x"}}`, "voice must be a string or an object with an id"},
		{`{"input":"Hi","voice":7}`, "voice must be a string or an object with an id"},
		{`{"input":"Hi","model":7}`, "model must be a string"},
		{`{"input":"Hi","instructions":["x"]}`, "instructions must be a string"},
		{`{"input":"Hi","voice_settings":{"stability":1.5}}`, "voice_settings.stability must be a number from 0 to 1"},
		{`{"input":"Hi","voice_settings":{"similarity_boost":-0.1}}`, "voice_settings.similarity_boost must be a number from 0 to 1"},
		{`{"input":"Hi","voice_settings":{"style":"high"}}`, "voice_settings.style must be a number from 0 to 1"},
		{`{"input":"Hi","voice_settings":{"speed":0.1}}`, "voice_settings.speed must be a number from 0.25 to 4"},
		{`{"input":"Hi","voice_settings":{"use_speaker_boost":1}}`, "voice_settings.use_speaker_boost must be true or false"},
		{`{"input":"Hi","voice_settings":{"stability":0.5,"pitch":1}}`,
			"voice_settings has an unknown key; the keys are stability, similarity_boost, style, use_speaker_boost and speed"},
		{`{"input":"Hi","voice_settings":{}}`, "voice_settings must be an object with at least one setting"},
		{`{"input":"Hi","voice_settings":{"style":null}}`, "voice_settings must be an object with at least one setting"},
		{`{"input":"Hi","voice_settings":"calm"}`, "voice_settings must be an object with at least one setting"},
		{`"Hi"`, "the body must be a JSON object"},
	} {
		resp, raw := speech(c.body, "call.tts")
		wantOpenAIError(t, resp, raw, http.StatusBadRequest, "invalid", c.msg)
		if row := audioOneRow(t, srv, resp); row.Status != "refused" || row.Type != core.TypeSpeech {
			t.Fatalf("%s: row = %+v", c.body, row)
		}
	}

	// A vendor whose adapter has no speech.
	resp, raw = speech(`{"input":"Hi"}`, "call.tts-none")
	wantOpenAIError(t, resp, raw, http.StatusBadRequest, "bad_request", "")
	if !strings.Contains(string(raw), "bobr: vendor none-a cannot serve speech") {
		t.Fatalf("audionone: %s", raw)
	}

	// A body over 1 MiB is refused before it is read whole.
	resp, raw = speech(`{"input":"`+strings.Repeat("a", 1<<20)+`"}`, "call.tts")
	wantOpenAIError(t, resp, raw, http.StatusRequestEntityTooLarge, "invalid", "the body is larger than 1 MiB")
}

// Audio over BOBR_SPEECH_MAX_BYTES is bad_request, and the row keeps what the vendor billed.
func TestAudioSpeechTooLarge(t *testing.T) {
	srv, stub := audioSetup(t, func(p *api.Parts) { p.SpeechMaxBytes = 1 << 20 })
	stub.setSpeak(func(_ context.Context, req *core.SpeakRequest) (*core.SpeakResponse, error) {
		return &core.SpeakResponse{Audio: make([]byte, req.MaxBytes+1), Usage: core.Usage{Units: 28, UnitKind: core.UnitCharacter}}, nil
	})
	resp, raw := srv.Do(t, "POST", "/v1/audio/speech", `{"input":"Hello there, this is a test."}`, core.HeaderOperation, "call.tts")
	wantOpenAIError(t, resp, raw, http.StatusBadRequest, "bad_request", "")
	if !strings.Contains(string(raw), "bobr: the audio is larger than 1048576 bytes") {
		t.Fatalf("too large: %s", raw)
	}
	if got := stub.lastS(t); got.MaxBytes != 1<<20 {
		t.Fatalf("MaxBytes %d", got.MaxBytes)
	}
	if row := audioOneRow(t, srv, resp); row.Status != "error" || row.ErrorKind != core.ErrBadRequest || row.Usage.Units != 28 || row.CostUSD != 0.00042 {
		t.Fatalf("row = %+v", row)
	}
}
