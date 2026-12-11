// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"encoding/json"
	"net/http"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/wsproto"
)

func init() {
	addFormat("GET /v1/speak", format{answer: deepgramSpeakSocket(false), fail: deepgramFail, carries: tokenAuth("Token")})
	addFormat("GET /v2/speak", format{answer: deepgramSpeakSocket(true), fail: deepgramFail, carries: tokenAuth("Token")})
}

// deepgramSpeakSocket is /v1/speak (flux false) or /v2/speak (flux true). Speak texts wait until Flush, which
// answers 2 bytes of audio per character. v1 sends Metadata first and Flushed after the audio. v2 sends
// SpeechStarted before the audio and SpeechMetadata with billable_character_count after it. On both, Clear drops
// the waiting texts and answers Cleared, and Interrupt drops them and answers SpeechInterrupted. Close ends the
// socket with a 1000 close, after SessionMetadata with total_billable_character_count on v2.
func deepgramSpeakSocket(flux bool) func(w http.ResponseWriter, req Request, _ Reply) {
	return func(w http.ResponseWriter, req Request, _ Reply) {
		socket(w, req, http.Header{"dg-request-id": {dgSocketID}}, func(s *fakeSocket) {
			if !flux {
				s.sendJSON(map[string]any{"type": "Metadata", "request_id": dgSocketID,
					"model_name": req.in.URL.Query().Get("model"), "model_version": "fake", "model_uuid": "fake"})
			}
			pending, total, seq := 0, 0, 0
			for {
				msg, ok := s.read()
				if !ok {
					return
				}
				var in struct {
					Type string `json:"type"`
					Text string `json:"text"`
				}
				if !msg.Text || json.Unmarshal(msg.Data, &in) != nil {
					continue
				}
				switch in.Type {
				case "Speak":
					pending += utf8.RuneCountInString(in.Text)
				case "Flush":
					seq++
					if flux {
						s.sendJSON(map[string]any{"type": "SpeechStarted", "sequence_id": seq})
					}
					s.sendBinary(make([]byte, 2*pending))
					if flux {
						s.sendJSON(map[string]any{"type": "SpeechMetadata", "sequence_id": seq, "billable_character_count": pending})
					} else {
						s.sendJSON(map[string]any{"type": "Flushed", "sequence_id": seq})
					}
					total += pending
					pending = 0
				case "Clear":
					pending = 0
					s.sendJSON(map[string]any{"type": "Cleared", "sequence_id": seq})
				case "Interrupt":
					pending = 0
					s.sendJSON(map[string]any{"type": "SpeechInterrupted", "sequence_id": seq})
				case "Close":
					if flux {
						s.sendJSON(map[string]any{"type": "SessionMetadata", "total_billable_character_count": total})
					}
					s.close(wsproto.CloseNormal, "")
					return
				}
			}
		})
	}
}
