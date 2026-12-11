// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package elevenlabs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
)

// defaultSpeechMax is the audio cap when a request sets none: BOBR_SPEECH_MAX_BYTES's default.
const defaultSpeechMax = 25 << 20

// outputFormats maps a speech response_format to ElevenLabs' output_format, and contentTypes to the Content-Type
// the audio has when ElevenLabs sends no audio/ one. A format not listed is one ElevenLabs cannot give.
var (
	outputFormats = map[string]string{"": "mp3_44100_128", "mp3": "mp3_44100_128", "opus": "opus_48000_128", "pcm": "pcm_24000"}
	contentTypes  = map[string]string{"": "audio/mpeg", "mp3": "audio/mpeg", "opus": "audio/ogg", "pcm": "audio/pcm"}
)

// ttsBody is the JSON of a text-to-speech request.
type ttsBody struct {
	Text          string         `json:"text"`
	ModelID       string         `json:"model_id"`
	VoiceSettings *voiceSettings `json:"voice_settings,omitempty"`
}

// voiceSettings is a request's voice_settings: only the keys set are sent.
type voiceSettings struct {
	Stability       *float64 `json:"stability,omitempty"`
	SimilarityBoost *float64 `json:"similarity_boost,omitempty"`
	Style           *float64 `json:"style,omitempty"`
	UseSpeakerBoost *bool    `json:"use_speaker_boost,omitempty"`
	Speed           *float64 `json:"speed,omitempty"`
}

// Speak posts to {base_url}/v1/text-to-speech/{voice}?output_format=<f> and answers the audio, read up to
// req.MaxBytes. voice_settings carries exactly the keys the caller set; voice_settings.speed wins over the
// request's speed, which fills it when unset. With neither, no voice_settings is sent. It bills the characters
// ElevenLabs reports in character-cost, else the input's characters, counted. instructions is not sent:
// ElevenLabs takes none.
func (a *Adapter) Speak(ctx context.Context, t core.Target, req *core.SpeakRequest) (*core.SpeakResponse, error) {
	if req.Voice == "" || req.Voice == "." || req.Voice == ".." { // a dot segment would change the vendor path
		return nil, &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: elevenlabs needs a voice id in voice"}
	}
	f, ok := outputFormats[req.ResponseFormat]
	if !ok { // another vendor of the route may give it
		return nil, &core.VendorError{Kind: core.ErrUnavailable, NotSent: true, Message: "bobr: elevenlabs cannot give response_format " + req.ResponseFormat}
	}
	in := ttsBody{Text: req.Input, ModelID: t.VendorModel}
	vs := voiceSettings{}
	if s := req.VoiceSettings; s != nil {
		vs = voiceSettings{s.Stability, s.SimilarityBoost, s.Style, s.UseSpeakerBoost, s.Speed}
	}
	if vs.Speed == nil && req.Speed > 0 {
		speed := req.Speed
		vs.Speed = &speed
	}
	if vs != (voiceSettings{}) {
		in.VoiceSettings = &vs
	}
	body, err := json.Marshal(in)
	if err != nil {
		return nil, &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: the speech request could not be encoded"}
	}
	limit := req.MaxBytes
	if limit <= 0 {
		limit = defaultSpeechMax
	}
	status, h, raw, err := a.send(ctx, t, "/v1/text-to-speech/"+url.PathEscape(req.Voice), url.Values{"output_format": {f}},
		"application/json", "audio/*", body, limit)
	switch {
	case errors.Is(err, errOverCap):
		// The caller asked for more audio than bobr buffers; ElevenLabs still billed it.
		return &core.SpeakResponse{Usage: speechUsage(h, req)}, &core.VendorError{Kind: core.ErrBadRequest, HTTPStatus: status,
			Message: fmt.Sprintf("bobr: the audio is larger than %d bytes", limit)}
	case err != nil:
		return nil, err
	case status < 200 || status > 299:
		return nil, classify(status, h, raw)
	}
	out := &core.SpeakResponse{Audio: raw, ContentType: contentTypes[req.ResponseFormat], Usage: speechUsage(h, req)}
	if ct := h.Get("Content-Type"); strings.HasPrefix(strings.ToLower(ct), "audio/") {
		out.ContentType = ct
	}
	if len(raw) == 0 {
		return out, &core.VendorError{Kind: core.ErrEmptyOutput, HTTPStatus: status, Message: "bobr: elevenlabs answered no audio"}
	}
	return out, nil
}

// speechUsage is the usage of a speech answer: the character-cost header, a whole number of 0 or more, else the
// input's characters with UnitsCounted; fact voice is the voice, cut to 64 characters.
func speechUsage(h http.Header, req *core.SpeakRequest) core.Usage {
	u := core.Usage{UnitKind: core.UnitCharacter, Facts: map[string]string{core.FactVoice: cutRunes(req.Voice, core.MaxFactLen)}}
	if n, err := strconv.ParseInt(strings.TrimSpace(h.Get("character-cost")), 10, 64); err == nil && n >= 0 {
		u.Units = float64(n)
	} else {
		u.Units, u.UnitsCounted = float64(utf8.RuneCountInString(req.Input)), true
	}
	return u
}
