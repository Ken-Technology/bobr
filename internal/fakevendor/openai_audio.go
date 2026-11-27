// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"slices"
)

// The "openai audio" format: OpenAI's transcription and speech paths.
func init() {
	addFormat("POST /v1/audio/transcriptions", format{answer: openAIAudioTranscribe, fail: openAIFail})
	addFormat("POST /v1/audio/speech", format{answer: openAIAudioSpeech, fail: openAIFail})
}

// openAIAudioSpeechBytes is the audio every speech answer holds: 1,024 bytes of a fixed pattern.
var openAIAudioSpeechBytes = bytes.Repeat([]byte{0xFF, 0xF3}, 512)

// openAIAudioTranscribe reads a multipart transcription body, which must hold file and model, and answers "hello
// world" in the response_format asked: json (or none) with a 12.5-second duration usage, verbose_json with the
// duration, one segment and, when timestamp_granularities[] holds word, two words, or text as text/plain.
func openAIAudioTranscribe(w http.ResponseWriter, req Request, _ Reply) {
	values, hasFile, err := openAIAudioReadForm(req)
	switch {
	case err != nil:
		openAIAudioInvalid(w, "the body must be multipart/form-data")
		return
	case !hasFile:
		openAIAudioInvalid(w, "file is required")
		return
	case openAIAudioFirst(values["model"]) == "":
		openAIAudioInvalid(w, "model is required")
		return
	}
	switch openAIAudioFirst(values["response_format"]) {
	case "", "json":
		writeJSON(w, http.StatusOK, map[string]any{"text": "hello world", "usage": map[string]any{"type": "duration", "seconds": 12.5}})
	case "verbose_json":
		answer := map[string]any{"task": "transcribe", "language": "english", "duration": 12.5, "text": "hello world",
			"segments": []map[string]any{{"id": 0, "start": 0, "end": 12.5, "text": "hello world"}}}
		if slices.Contains(values["timestamp_granularities[]"], "word") {
			answer["words"] = []map[string]any{{"word": "hello", "start": 0, "end": 0.5}, {"word": "world", "start": 0.6, "end": 1.0}}
		}
		writeJSON(w, http.StatusOK, answer)
	case "text":
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "hello world")
	default:
		openAIAudioInvalid(w, "response_format must be json, text or verbose_json")
	}
}

// openAIAudioReadForm reads a multipart body: its text fields, and whether it holds a file part.
func openAIAudioReadForm(req Request) (map[string][]string, bool, error) {
	mt, params, err := mime.ParseMediaType(req.Header.Get("Content-Type"))
	if err != nil || mt != "multipart/form-data" || params["boundary"] == "" {
		return nil, false, errors.New("not multipart")
	}
	r := multipart.NewReader(bytes.NewReader(req.Body), params["boundary"])
	values := map[string][]string{}
	hasFile := false
	for {
		p, err := r.NextPart()
		if err == io.EOF {
			return values, hasFile, nil
		}
		if err != nil {
			return nil, false, err
		}
		b, err := io.ReadAll(p)
		if err != nil {
			return nil, false, err
		}
		if p.FormName() == "file" && p.FileName() != "" {
			hasFile = hasFile || len(b) > 0
			continue
		}
		values[p.FormName()] = append(values[p.FormName()], string(b))
	}
}

// openAIAudioSpeech reads a JSON speech body, which must hold model, input and voice, and answers
// openAIAudioSpeechBytes with the Content-Type of its response_format.
func openAIAudioSpeech(w http.ResponseWriter, req Request, _ Reply) {
	var in struct {
		Model          string `json:"model"`
		Input          string `json:"input"`
		Voice          string `json:"voice"`
		ResponseFormat string `json:"response_format"`
	}
	if json.Unmarshal(req.Body, &in) != nil {
		openAIAudioInvalid(w, "the body must be a JSON object")
		return
	}
	for _, f := range []struct{ name, value string }{{"model", in.Model}, {"input", in.Input}, {"voice", in.Voice}} {
		if f.value == "" {
			openAIAudioInvalid(w, f.name+" is required")
			return
		}
	}
	w.Header().Set("Content-Type", openAIAudioContentType(in.ResponseFormat))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(openAIAudioSpeechBytes)
}

// openAIAudioContentType is the Content-Type of a speech format, as OpenAI sends it.
func openAIAudioContentType(format string) string {
	switch format {
	case "", "mp3":
		return "audio/mpeg"
	case "opus", "aac", "flac", "wav", "pcm":
		return "audio/" + format
	}
	return "application/octet-stream"
}

// openAIAudioInvalid writes OpenAI's 400 for a request it refuses.
func openAIAudioInvalid(w http.ResponseWriter, msg string) {
	writeJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{
		"message": msg, "type": "invalid_request_error", "param": nil, "code": nil,
	}})
}

// openAIAudioFirst is the first of values, or "".
func openAIAudioFirst(values []string) string {
	if len(values) == 0 {
		return ""
	}
	return values[0]
}
