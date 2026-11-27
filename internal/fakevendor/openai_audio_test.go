// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"
)

// openAIAudioPost posts body to v's path with the key sk-fake and returns the status, headers and body.
func openAIAudioPost(t *testing.T, v *Vendor, path, contentType, body string) (int, http.Header, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, v.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Authorization", "Bearer sk-fake")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, resp.Header, b
}

// openAIAudioForm builds a multipart transcription body: a file part when file is set, then the fields in pairs
// of name and value. It returns the body and its Content-Type.
func openAIAudioForm(t *testing.T, file bool, fields ...string) (string, string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if file {
		fw, err := w.CreateFormFile("file", "a.wav")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = fw.Write([]byte("RIFF...."))
	}
	for i := 0; i+1 < len(fields); i += 2 {
		_ = w.WriteField(fields[i], fields[i+1])
	}
	_ = w.Close()
	return buf.String(), w.FormDataContentType()
}

func TestOpenAIAudioTranscribe(t *testing.T) {
	v := Start(t)
	v.Key = "sk-fake"
	transcribe := func(file bool, fields ...string) (int, http.Header, map[string]any, []byte) {
		t.Helper()
		body, ct := openAIAudioForm(t, file, fields...)
		status, h, b := openAIAudioPost(t, v, "/v1/audio/transcriptions", ct, body)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		return status, h, m, b
	}

	status, _, m, b := transcribe(true, "model", "whisper-1")
	if usage, _ := m["usage"].(map[string]any); status != http.StatusOK || m["text"] != "hello world" ||
		usage["type"] != "duration" || usage["seconds"] != 12.5 || m["duration"] != nil {
		t.Fatalf("json: %d %s", status, b)
	}
	if status, _, m, b = transcribe(true, "model", "whisper-1", "response_format", "json"); status != http.StatusOK || m["text"] != "hello world" {
		t.Fatalf("json asked: %d %s", status, b)
	}

	status, _, m, b = transcribe(true, "model", "whisper-1", "response_format", "verbose_json")
	segments, _ := m["segments"].([]any)
	if status != http.StatusOK || m["task"] != "transcribe" || m["language"] != "english" || m["duration"] != 12.5 ||
		m["text"] != "hello world" || len(segments) != 1 || m["usage"] != nil || m["words"] != nil {
		t.Fatalf("verbose_json: %d %s", status, b)
	}
	status, _, m, b = transcribe(true, "model", "whisper-1", "response_format", "verbose_json",
		"timestamp_granularities[]", "segment", "timestamp_granularities[]", "word")
	words, _ := m["words"].([]any)
	if status != http.StatusOK || len(words) != 2 || words[1].(map[string]any)["word"] != "world" || words[1].(map[string]any)["end"] != 1.0 {
		t.Fatalf("words: %d %s", status, b)
	}

	status, h, _, b := transcribe(true, "model", "whisper-1", "response_format", "text")
	if status != http.StatusOK || string(b) != "hello world" || !strings.HasPrefix(h.Get("Content-Type"), "text/plain") {
		t.Fatalf("text: %d %v %s", status, h, b)
	}

	// Refused: 400 in OpenAI's error shape.
	for _, c := range []struct {
		file   bool
		fields []string
	}{
		{false, []string{"model", "whisper-1"}},
		{true, nil},
		{true, []string{"model", "whisper-1", "response_format", "srt-ish"}},
	} {
		status, _, m, b := transcribe(c.file, c.fields...)
		if e, _ := m["error"].(map[string]any); status != http.StatusBadRequest || e["message"] == nil || e["type"] != "invalid_request_error" {
			t.Errorf("%+v: %d %s", c, status, b)
		}
	}
	status, _, b = openAIAudioPost(t, v, "/v1/audio/transcriptions", "application/json", `{"model":"whisper-1"}`)
	if status != http.StatusBadRequest {
		t.Errorf("JSON body: %d %s", status, b)
	}
	if got := v.Requests(); len(got) != 9 || got[0].Path != "/v1/audio/transcriptions" || got[0].Pattern != "POST /v1/audio/transcriptions" {
		t.Fatalf("requests = %d", len(got))
	}
}

func TestOpenAIAudioSpeech(t *testing.T) {
	v := Start(t)
	v.Key = "sk-fake"
	status, h, b := openAIAudioPost(t, v, "/v1/audio/speech", "application/json", `{"model":"tts-1","input":"Hello there.","voice":"alloy"}`)
	if status != http.StatusOK || len(b) != 1024 || h.Get("Content-Type") != "audio/mpeg" || !bytes.Equal(b, openAIAudioSpeechBytes) {
		t.Fatalf("mp3: %d %v %d bytes", status, h, len(b))
	}
	status, h, b = openAIAudioPost(t, v, "/v1/audio/speech", "application/json",
		`{"model":"tts-1","input":"Hello there.","voice":"alloy","response_format":"flac"}`)
	if status != http.StatusOK || len(b) != 1024 || h.Get("Content-Type") != "audio/flac" {
		t.Fatalf("flac: %d %v %d bytes", status, h, len(b))
	}

	for _, body := range []string{`{"model":"tts-1","input":"Hello there."}`, `{"model":"tts-1","voice":"alloy"}`,
		`{"input":"Hello there.","voice":"alloy"}`, `not json`} {
		status, _, b := openAIAudioPost(t, v, "/v1/audio/speech", "application/json", body)
		var e struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if status != http.StatusBadRequest || json.Unmarshal(b, &e) != nil || e.Error.Message == "" {
			t.Errorf("%s: %d %s", body, status, b)
		}
	}

	// A wrong key: 401 in OpenAI's error shape.
	req, _ := http.NewRequest(http.MethodPost, v.URL+"/v1/audio/speech", strings.NewReader(`{"model":"tts-1","input":"a","voice":"alloy"}`))
	req.Header.Set("Authorization", "Bearer sk-wrong")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized || !strings.Contains(string(b), `"error"`) {
		t.Fatalf("wrong key: %d %s", resp.StatusCode, b)
	}

	// A scripted failure answers in OpenAI's error shape.
	v.Script(Reply{Status: http.StatusTooManyRequests, RetryAfter: "3"})
	status, h, b = openAIAudioPost(t, v, "/v1/audio/speech", "application/json", `{"model":"tts-1","input":"a","voice":"alloy"}`)
	if status != http.StatusTooManyRequests || h.Get("Retry-After") != "3" || !strings.Contains(string(b), "fake vendor error 429") {
		t.Fatalf("scripted: %d %v %s", status, h, b)
	}
}
