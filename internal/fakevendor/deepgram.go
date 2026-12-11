// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"encoding/json"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"
)

// The deepgram format: prerecorded transcription on POST /v1/listen and speech on POST /v1/speak (Aura voices)
// and POST /v2/speak (Flux voices), which answer alike, with the key in "Authorization: Token <key>".

func init() {
	addFormat("POST /v1/listen", format{answer: deepgramListen, fail: deepgramFail, carries: tokenAuth("Token")})
	addFormat("POST /v1/speak", format{answer: deepgramSpeak, fail: deepgramFail, carries: tokenAuth("Token")})
	addFormat("POST /v2/speak", format{answer: deepgramSpeak, fail: deepgramFail, carries: tokenAuth("Token")})
}

// deepgramSpeechBytes is the length of every speech answer.
const deepgramSpeechBytes = 1024

// deepgramListen answers a transcription: a JSON body must hold a url, any other body must not be empty (else
// 400). The answer is always the same: "hello world", 12.5 seconds, two words and two utterances, each with
// its speaker, whether or not the request asked to diarize. With multichannel=true in the query (in any case, as
// Deepgram reads it) it answers two channels instead, "hello" (the word Hello) on channel 0 and "world." on
// channel 1, metadata.channels 2, and utterances that carry their channel.
func deepgramListen(w http.ResponseWriter, req Request, _ Reply) {
	if mt, _, _ := mime.ParseMediaType(req.Header.Get("Content-Type")); mt == "application/json" {
		var in struct {
			URL string `json:"url"`
		}
		if json.Unmarshal(req.Body, &in) != nil || in.URL == "" {
			deepgramFail(w, http.StatusBadRequest)
			return
		}
	} else if len(req.Body) == 0 {
		deepgramFail(w, http.StatusBadRequest)
		return
	}
	type word struct {
		Word           string  `json:"word"`
		Start          float64 `json:"start"`
		End            float64 `json:"end"`
		Confidence     float64 `json:"confidence"`
		Speaker        int     `json:"speaker"`
		PunctuatedWord string  `json:"punctuated_word"`
	}
	type utterance struct {
		ID         string  `json:"id"`
		Start      float64 `json:"start"`
		End        float64 `json:"end"`
		Transcript string  `json:"transcript"`
		Speaker    int     `json:"speaker"`
		Channel    *int    `json:"channel,omitempty"`
	}
	if q, _ := url.ParseQuery(req.Query); strings.EqualFold(q.Get("multichannel"), "true") {
		channel := func(transcript string, only word) map[string]any {
			return map[string]any{"alternatives": []any{map[string]any{"transcript": transcript, "confidence": 0.98, "words": []word{only}}}}
		}
		zero, one := 0, 1
		writeJSON(w, http.StatusOK, map[string]any{
			"metadata": map[string]any{"request_id": "fake-dg-request", "duration": 12.5, "channels": 2},
			"results": map[string]any{
				"channels": []any{
					channel("hello", word{Word: "hello", Start: 0.0, End: 0.5, Confidence: 0.99, Speaker: 0, PunctuatedWord: "Hello"}),
					channel("world.", word{Word: "world", Start: 0.6, End: 1.0, Confidence: 0.97, Speaker: 0, PunctuatedWord: "world."}),
				},
				"utterances": []utterance{
					{ID: "fake-u1", Start: 0.0, End: 0.5, Transcript: "Hello", Speaker: 0, Channel: &zero},
					{ID: "fake-u2", Start: 0.6, End: 1.0, Transcript: "world.", Speaker: 0, Channel: &one},
				},
			},
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"metadata": map[string]any{"request_id": "fake-dg-request", "duration": 12.5, "channels": 1},
		"results": map[string]any{
			"channels": []any{map[string]any{"alternatives": []any{map[string]any{
				"transcript": "hello world", "confidence": 0.98,
				"words": []word{
					{Word: "hello", Start: 0.0, End: 0.5, Confidence: 0.99, Speaker: 0, PunctuatedWord: "Hello"},
					{Word: "world", Start: 0.6, End: 1.0, Confidence: 0.97, Speaker: 1, PunctuatedWord: "world."},
				},
			}}}},
			"utterances": []utterance{
				{ID: "fake-u1", Start: 0.0, End: 0.5, Transcript: "Hello", Speaker: 0},
				{ID: "fake-u2", Start: 0.6, End: 1.0, Transcript: "world.", Speaker: 1},
			},
		},
	})
}

// deepgramSpeak answers speech: the JSON body must hold a non-empty text (else 400). The answer is 1,024 bytes of
// audio/mpeg in a fixed pattern, with dg-char-count the text's characters unless the reply's headers set it.
func deepgramSpeak(w http.ResponseWriter, req Request, _ Reply) {
	var in struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(req.Body, &in) != nil || in.Text == "" {
		deepgramFail(w, http.StatusBadRequest)
		return
	}
	audio := make([]byte, deepgramSpeechBytes)
	for i := range audio {
		audio[i] = byte(i % 251)
	}
	w.Header().Set("Content-Type", "audio/mpeg")
	if w.Header().Get("dg-char-count") == "" {
		w.Header().Set("dg-char-count", strconv.Itoa(utf8.RuneCountInString(in.Text)))
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(audio)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(audio)
}

// deepgramFail writes a Deepgram error answer.
func deepgramFail(w http.ResponseWriter, status int) {
	writeJSON(w, status, map[string]string{"err_code": "FAKE_ERROR", "err_msg": "fake vendor error " + strconv.Itoa(status)})
}
