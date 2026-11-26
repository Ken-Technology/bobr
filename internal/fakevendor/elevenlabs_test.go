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

// elevenPost posts body to v's path with the Content-Type and, when key is set, xi-api-key.
func elevenPost(t *testing.T, v *Vendor, path, contentType, key string, body []byte) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest("POST", v.URL+path, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", contentType)
	if key != "" {
		req.Header.Set("xi-api-key", key)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, b
}

// elevenDetailMessage is the message of an ElevenLabs error answer.
func elevenDetailMessage(t *testing.T, body []byte) string {
	t.Helper()
	var e struct {
		Detail struct {
			Status  string `json:"status"`
			Message string `json:"message"`
		} `json:"detail"`
	}
	if err := json.Unmarshal(body, &e); err != nil || e.Detail.Status != "fake_error" {
		t.Fatalf("not an ElevenLabs error: %s", body)
	}
	return e.Detail.Message
}

func TestElevenLabsTTS(t *testing.T) {
	v := Start(t)
	v.Key = "k-el"
	path := "/v1/text-to-speech/v-123?output_format=opus_48000_128"
	resp, body := elevenPost(t, v, path, "application/json", "k-el", []byte(`{"text": "héllo", "model_id": "m"}`))
	if resp.StatusCode != http.StatusOK || len(body) != 2048 || resp.Header.Get("Content-Type") != "audio/mpeg" ||
		resp.Header.Get("character-cost") != "5" {
		t.Fatalf("status %d, %d bytes, headers %v", resp.StatusCode, len(body), resp.Header)
	}
	if got := v.Requests(); len(got) != 1 || got[0].Path != "/v1/text-to-speech/v-123" || got[0].Query != "output_format=opus_48000_128" {
		t.Fatalf("logged %+v", got)
	}

	// No key: 401 in ElevenLabs' shape. No model_id: 400.
	resp, body = elevenPost(t, v, path, "application/json", "", []byte(`{"text": "héllo", "model_id": "m"}`))
	if resp.StatusCode != http.StatusUnauthorized || elevenDetailMessage(t, body) != "fake vendor error 401" {
		t.Fatalf("no key: %d %s", resp.StatusCode, body)
	}
	resp, body = elevenPost(t, v, path, "application/json", "k-el", []byte(`{"text": "héllo"}`))
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(elevenDetailMessage(t, body), "model_id") {
		t.Fatalf("no model_id: %d %s", resp.StatusCode, body)
	}

	// A scripted error answers in ElevenLabs' shape.
	v.Script(Reply{Status: http.StatusTooManyRequests})
	resp, body = elevenPost(t, v, path, "application/json", "k-el", []byte(`{"text": "héllo", "model_id": "m"}`))
	if resp.StatusCode != http.StatusTooManyRequests || elevenDetailMessage(t, body) != "fake vendor error 429" {
		t.Fatalf("scripted: %d %s", resp.StatusCode, body)
	}
}

// elevenMultipart builds a multipart body from name, value pairs; a name of "file" becomes a file part.
func elevenMultipart(t *testing.T, fields ...string) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for i := 0; i+1 < len(fields); i += 2 {
		if fields[i] == "file" {
			fw, err := w.CreateFormFile("file", "a.wav")
			if err != nil {
				t.Fatal(err)
			}
			_, _ = fw.Write([]byte(fields[i+1]))
			continue
		}
		if err := w.WriteField(fields[i], fields[i+1]); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), w.FormDataContentType()
}

func TestElevenLabsSTT(t *testing.T) {
	v := Start(t)
	v.Key = "k-el"
	for _, fields := range [][]string{
		{"model_id", "scribe_v1", "file", "RIFF"},
		{"model_id", "scribe_v1", "cloud_storage_url", "https://example.com/a.mp3"},
	} {
		body, ct := elevenMultipart(t, fields...)
		resp, raw := elevenPost(t, v, "/v1/speech-to-text", ct, "k-el", body)
		var out struct {
			LanguageCode string `json:"language_code"`
			Text         string `json:"text"`
			Words        []struct {
				Text      string  `json:"text"`
				End       float64 `json:"end"`
				Type      string  `json:"type"`
				SpeakerID string  `json:"speaker_id"`
			} `json:"words"`
		}
		if resp.StatusCode != http.StatusOK || json.Unmarshal(raw, &out) != nil {
			t.Fatalf("%v: %d %s", fields, resp.StatusCode, raw)
		}
		n := len(out.Words)
		if out.Text != "hello world" || out.LanguageCode != "en" || n != 3 || out.Words[n-1].End != 12.5 ||
			out.Words[0].SpeakerID != "speaker_0" || out.Words[n-1].SpeakerID != "speaker_1" || out.Words[1].Type != "spacing" {
			t.Fatalf("%v: answer %s", fields, raw)
		}
	}

	// Neither file nor cloud_storage_url, both, no model_id, or a body that is not multipart: 400.
	for _, fields := range [][]string{
		{"model_id", "scribe_v1"},
		{"model_id", "scribe_v1", "file", "RIFF", "cloud_storage_url", "https://example.com/a.mp3"},
		{"file", "RIFF"},
	} {
		body, ct := elevenMultipart(t, fields...)
		if resp, raw := elevenPost(t, v, "/v1/speech-to-text", ct, "k-el", body); resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("%v: %d %s", fields, resp.StatusCode, raw)
		}
	}
	if resp, raw := elevenPost(t, v, "/v1/speech-to-text", "application/json", "k-el", []byte(`{"model_id":"scribe_v1"}`)); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("json body: %d %s", resp.StatusCode, raw)
	}
}
