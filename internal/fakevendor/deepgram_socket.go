// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/Ken-Technology/bobr/internal/wsproto"
)

// Deepgram's live sockets, with the key in "Authorization: Token <key>". Each answers on its own; a queued
// Reply with a Status refuses the upgrade with it.

func init() {
	addFormat("GET /v1/listen", format{answer: deepgramListenSocket, fail: deepgramFail, carries: tokenAuth("Token")})
	addFormat("GET /v2/listen", format{answer: deepgramFluxSocket, fail: deepgramFail, carries: tokenAuth("Token")})
}

// dgSocketID is the request id every fake socket reports, in dg-request-id and in its messages.
const dgSocketID = "fake-dg-socket"

// dgSeconds is the seconds of audio bytes on req's socket: 2 bytes a sample for linear16 (the default), 1 for
// mulaw and alaw, at sample_rate (default 16000) and channels (default 1).
func dgSeconds(req Request, bytes int) float64 {
	q := req.in.URL.Query()
	rate, _ := strconv.Atoi(q.Get("sample_rate"))
	if rate <= 0 {
		rate = 16000
	}
	ch, _ := strconv.Atoi(q.Get("channels"))
	width := 2
	if e := q.Get("encoding"); e == "mulaw" || e == "alaw" {
		width = 1
	}
	return float64(bytes) / float64(rate*width*max(ch, 1))
}

// dgType is the "type" of a JSON control message, or "".
func dgType(data []byte) string {
	var in struct {
		Type string `json:"type"`
	}
	_ = json.Unmarshal(data, &in)
	return in.Type
}

// deepgramListenSocket is /v1/listen: each binary message is answered with a final Results message saying
// "hello"; {"type":"Finalize"} with a Results message marked from_finalize; {"type":"CloseStream"} with a
// Metadata message holding the duration of all the audio, then a 1000 close. KeepAlive is ignored.
func deepgramListenSocket(w http.ResponseWriter, req Request, _ Reply) {
	socket(w, req, http.Header{"dg-request-id": {dgSocketID}}, func(s *fakeSocket) {
		audio := 0
		results := func(fromFinalize bool) {
			s.sendJSON(map[string]any{"type": "Results", "is_final": true, "speech_final": true, "from_finalize": fromFinalize,
				"duration": dgSeconds(req, audio), "channel": map[string]any{"alternatives": []any{
					map[string]any{"transcript": "hello", "confidence": 0.98, "words": []any{}}}},
				"metadata": map[string]any{"request_id": dgSocketID}})
		}
		for {
			msg, ok := s.read()
			if !ok {
				return
			}
			if !msg.Text {
				audio += len(msg.Data)
				results(false)
				continue
			}
			switch dgType(msg.Data) {
			case "Finalize":
				results(true)
			case "CloseStream":
				s.sendJSON(map[string]any{"type": "Metadata", "request_id": dgSocketID, "duration": dgSeconds(req, audio), "channels": 1})
				s.close(wsproto.CloseNormal, "")
				return
			}
		}
	})
}

// deepgramFluxSocket is /v2/listen: Connected first, a TurnInfo Update saying "hello" for each binary message,
// and a 1000 close on {"type":"CloseStream"}. It reports no Metadata, as Flux does not.
func deepgramFluxSocket(w http.ResponseWriter, req Request, _ Reply) {
	socket(w, req, http.Header{"dg-request-id": {dgSocketID}}, func(s *fakeSocket) {
		s.sendJSON(map[string]any{"type": "Connected", "request_id": dgSocketID, "sequence_id": 0})
		audio, seq := 0, 0
		for {
			msg, ok := s.read()
			if !ok {
				return
			}
			if !msg.Text {
				audio += len(msg.Data)
				seq++
				s.sendJSON(map[string]any{"type": "TurnInfo", "event": "Update", "turn_index": 0, "sequence_id": seq,
					"transcript": "hello", "audio_window_start": 0, "audio_window_end": dgSeconds(req, audio)})
				continue
			}
			if dgType(msg.Data) == "CloseStream" {
				s.close(wsproto.CloseNormal, "")
				return
			}
		}
	})
}
