// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strconv"
	"unicode/utf8"
)

// The ElevenLabs format: text-to-speech and Scribe speech-to-text. The default key check applies, so
// "xi-api-key: <key>", a bare key, passes.
func init() {
	addFormat("POST /v1/text-to-speech/{voice}", format{answer: elevenTTS, fail: elevenFail})
	addFormat("POST /v1/speech-to-text", format{answer: elevenSTT, fail: elevenFail})
}

// elevenAudioBytes is the size of every speech answer.
const elevenAudioBytes = 2048

// elevenTTS answers a text-to-speech request: a JSON body with text and model_id gives 2,048 bytes of audio/mpeg,
// whatever the output_format, with character-cost the text's characters. Any other body is a 400.
func elevenTTS(w http.ResponseWriter, req Request, _ Reply) {
	var in struct {
		Text    string `json:"text"`
		ModelID string `json:"model_id"`
	}
	if json.Unmarshal(req.Body, &in) != nil || in.Text == "" || in.ModelID == "" {
		elevenDetail(w, http.StatusBadRequest, "the body must be JSON with text and model_id")
		return
	}
	audio := make([]byte, elevenAudioBytes)
	for i := range audio {
		audio[i] = byte(i % 251)
	}
	w.Header().Set("Content-Type", "audio/mpeg")
	w.Header().Set("character-cost", strconv.Itoa(utf8.RuneCountInString(in.Text)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(audio)
}

// elevenSTT answers a Scribe request: a multipart body with model_id and exactly one of file and cloud_storage_url
// gives the transcript "hello world" in English, two speakers, the last word ending at 12.5 seconds. Any other
// body is a 400.
func elevenSTT(w http.ResponseWriter, req Request, _ Reply) {
	fields, ok := elevenForm(req)
	_, file := fields["file"]
	_, byURL := fields["cloud_storage_url"]
	if !ok || fields["model_id"] == "" || file == byURL {
		elevenDetail(w, http.StatusBadRequest, "the body must be multipart with model_id and one of file and cloud_storage_url")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"language_code": "en", "language_probability": 0.98, "text": "hello world",
		"words": []map[string]any{
			{"text": "hello", "start": 0.0, "end": 0.5, "type": "word", "speaker_id": "speaker_0"},
			{"text": " ", "start": 0.5, "end": 0.6, "type": "spacing", "speaker_id": "speaker_0"},
			{"text": "world", "start": 0.6, "end": 12.5, "type": "word", "speaker_id": "speaker_1"},
		},
	})
}

// elevenForm reads a multipart request's parts by name, each part's content as text; false when the body is not
// multipart.
func elevenForm(req Request) (map[string]string, bool) {
	mt, params, err := mime.ParseMediaType(req.Header.Get("Content-Type"))
	if err != nil || mt != "multipart/form-data" || params["boundary"] == "" {
		return nil, false
	}
	fields := map[string]string{}
	mr := multipart.NewReader(bytes.NewReader(req.Body), params["boundary"])
	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			return fields, true
		}
		if err != nil {
			return nil, false
		}
		data, err := io.ReadAll(p)
		if err != nil {
			return nil, false
		}
		fields[p.FormName()] = string(data)
	}
}

// elevenFail writes ElevenLabs' error shape for status.
func elevenFail(w http.ResponseWriter, status int) {
	elevenDetail(w, status, fmt.Sprintf("fake vendor error %d", status))
}

// elevenDetail writes {"detail": {"status": "fake_error", "message": msg}} with status.
func elevenDetail(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"detail": map[string]string{"status": "fake_error", "message": msg}})
}
