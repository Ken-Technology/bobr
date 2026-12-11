// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package deepgram

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Deepgram's text-to-speech endpoints: Aura voices on v1, Flux voices on v2.
const (
	speakPath     = "/v1/speak"
	fluxSpeakPath = "/v2/speak"
)

// defaultSpeechMax is the audio cap when a request carries none: the default of BOBR_SPEECH_MAX_BYTES.
const defaultSpeechMax = 25 << 20

// speakFormat is how one response_format is asked of Deepgram, and the Content-Type of its audio.
type speakFormat struct{ encoding, container, contentType string }

// speakFormats are the response formats Deepgram can give. "" means mp3. Deepgram's opus comes in an Ogg
// container, so its type is audio/ogg.
var speakFormats = map[string]speakFormat{
	"":     {"mp3", "", "audio/mpeg"},
	"mp3":  {"mp3", "", "audio/mpeg"},
	"opus": {"opus", "", "audio/ogg"},
	"aac":  {"aac", "", "audio/aac"},
	"flac": {"flac", "", "audio/flac"},
	"wav":  {"linear16", "wav", "audio/wav"},
	"pcm":  {"linear16", "none", "audio/pcm"},
}

// Speak posts {"text": <input>}. The model is the request's voice when it starts with "aura-" or "flux-"
// (Deepgram's voices are models), else the vendor model. A "flux-" model posts to {base_url}/v2/speak, any other
// to {base_url}/v1/speak, with the same query, body and headers. A speed goes in the query as speed=<value>;
// Deepgram's own range applies, and its 400 is bad_request. Instructions are not sent. voice_settings is
// unavailable: Deepgram takes none, and bobr never drops them. A privacy request claim's body fields go in the
// query (see withClaim). The answer is read up to req.MaxBytes; the usage is the characters Deepgram reports in
// dg-char-count, else the input's characters, counted by bobr. Every failure is a *core.VendorError; audio over
// the cap, or none, comes back as a response that carries the usage, together with the error.
func (a *Adapter) Speak(ctx context.Context, t core.Target, req *core.SpeakRequest) (*core.SpeakResponse, error) {
	f, ok := speakFormats[req.ResponseFormat]
	if !ok {
		// Another vendor of the route may give it.
		return nil, &core.VendorError{Kind: core.ErrUnavailable, NotSent: true, Message: "bobr: deepgram cannot give response_format " + req.ResponseFormat}
	}
	if req.VoiceSettings != nil { // another vendor of the route may take them
		return nil, &core.VendorError{Kind: core.ErrUnavailable, NotSent: true, Message: "bobr: deepgram takes no voice_settings; send speed"}
	}
	model := t.VendorModel
	if strings.HasPrefix(req.Voice, "aura-") || strings.HasPrefix(req.Voice, "flux-") {
		model = req.Voice
	}
	pairs := [][2]string{{"model", model}, {"encoding", f.encoding}}
	if f.container != "" {
		pairs = append(pairs, [2]string{"container", f.container})
	}
	if req.Speed > 0 {
		pairs = append(pairs, [2]string{"speed", strconv.FormatFloat(req.Speed, 'f', -1, 64)})
	}
	q, err := withClaim(query(t, pairs...), t)
	if err != nil {
		return nil, err
	}
	path := speakPath
	if strings.HasPrefix(q.Get("model"), "flux-") { // the model sent: a vendor's static query wins
		path = fluxSpeakPath
	}
	body, _ := json.Marshal(struct { // a struct of one string field always encodes
		Text string `json:"text"`
	}{req.Input})
	limit := req.MaxBytes
	if limit <= 0 {
		limit = defaultSpeechMax
	}

	status, h, raw, err := a.send(ctx, t, path, q, "application/json", body, limit)
	if errors.Is(err, errOverCap) {
		// The vendor made and billed the audio; bobr does not buffer that much.
		return &core.SpeakResponse{Usage: speakUsage(h, req.Input, q.Get("model"))},
			&core.VendorError{Kind: core.ErrBadRequest, HTTPStatus: status, Message: fmt.Sprintf("bobr: the audio is larger than %d bytes", limit)}
	}
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, classify(status, h, raw)
	}
	out := &core.SpeakResponse{Audio: raw, ContentType: f.contentType, Usage: speakUsage(h, req.Input, q.Get("model"))}
	if ct := h.Get("Content-Type"); strings.HasPrefix(strings.ToLower(ct), "audio/") {
		out.ContentType = ct
	}
	if len(raw) == 0 {
		return out, &core.VendorError{Kind: core.ErrEmptyOutput, HTTPStatus: status, Message: "the vendor answered no audio"}
	}
	return out, nil
}

// speakUsage is a speech call's usage: the dg-char-count header, a whole number of 0 or more, else the input's
// characters with UnitsCounted set. The voice fact is the model sent.
func speakUsage(h http.Header, input, model string) core.Usage {
	u := core.Usage{UnitKind: core.UnitCharacter, Facts: map[string]string{core.FactVoice: cutRunes(model, core.MaxFactLen)}}
	if n, err := strconv.ParseInt(strings.TrimSpace(h.Get("dg-char-count")), 10, 64); err == nil && n >= 0 {
		u.Units = float64(n)
		return u
	}
	u.Units, u.UnitsCounted = float64(utf8.RuneCountInString(input)), true
	return u
}
