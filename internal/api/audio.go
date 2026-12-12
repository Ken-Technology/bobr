// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"slices"
	"strconv"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/media"
)

// maxSpeechBody is the largest speech request body: JSON text, never media.
const maxSpeechBody = 1 << 20

// maxTranscribeLanguage is the longest language a transcription call may name, in bytes.
const maxTranscribeLanguage = 32

// maxDetectLanguages is the most languages a transcription call's detect_language may list.
const maxDetectLanguages = 16

// audioTranscriptions is POST /v1/audio/transcriptions: OpenAI's multipart format, or bobr's JSON with a url
// or data, in; OpenAI's answer in the format the caller asked for out. The body is read up to
// BOBR_MEDIA_MAX_BYTES. A URL a vendor cannot take is fetched by the adapter through MediaInput.Bytes.
func (a *API) audioTranscriptions(w http.ResponseWriter, r *http.Request) {
	body, ok := a.readCallBodyLimit(w, r, FormatOpenAI, core.TypeTranscription, a.mediaMaxBytes())
	if !ok {
		return
	}
	in := callInputFrom(r)
	in.Type = core.TypeTranscription // first, so a refused body leaves a transcription row
	req, model, err := transcribeRequest(r.Header.Get("Content-Type"), body)
	if err != nil {
		a.refuse(w, FormatOpenAI, in, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	req.Media.Fetch = media.Fetcher(a.p.MediaClient, a.mediaMaxBytes(), a.p.MediaFetchOff)
	in.Model = model
	var out *core.TranscribeResponse
	in.Do = func(ctx context.Context, ad core.Adapter, t core.Target) (core.Usage, error) {
		unsupported := &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: vendor " + t.Vendor + " cannot serve transcription"}
		tr, ok := core.AdapterAs[core.Transcriber](ad)
		if !ok {
			return core.Usage{}, unsupported
		}
		resp, err := tr.Transcribe(ctx, t, req)
		if errors.Is(err, core.ErrUnsupported) {
			return core.Usage{}, unsupported
		}
		if resp == nil {
			if err == nil {
				err = errors.New("the adapter returned no answer") // the pipeline makes it server_error "bobr: ..."
			}
			return core.Usage{}, err
		}
		if err == nil {
			out = resp // an empty Text is a valid answer: silence
		}
		return resp.Usage, err
	}
	// adapters: the capture holds the request's text and parameters and the transcript. The audio is left out:
	// a descriptor stands in its place, built after the attempt, so audio fetched through Bytes has its size
	// and hash, and a URL the vendor fetched itself has its host only.
	in.Capture = func() (request, response []byte) {
		request, _ = json.Marshal(struct {
			Model                  string               `json:"model"`
			Language               string               `json:"language,omitempty"`
			Prompt                 string               `json:"prompt,omitempty"`
			ResponseFormat         string               `json:"response_format"`
			TimestampGranularities []string             `json:"timestamp_granularities,omitempty"`
			Diarize                bool                 `json:"diarize,omitempty"`
			Multichannel           bool                 `json:"multichannel,omitempty"`
			DetectLanguage         []string             `json:"detect_language,omitempty"`
			Media                  []core.CapturedMedia `json:"media"`
		}{model, req.Language, req.Prompt, req.ResponseFormat, req.TimestampGranularities, req.Diarize, req.Multichannel,
			req.DetectLanguage, []core.CapturedMedia{core.DescribeMedia("input", req.Media)}})
		response, _ = json.Marshal(out)
		return request, response
	}
	res := a.Call(r.Context(), in)
	setCallHeaders(w, res)
	if res.Err != nil {
		a.writeCallError(w, FormatOpenAI, res)
		return
	}
	switch req.ResponseFormat {
	case core.TranscribeText:
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(out.Text))
	case core.TranscribeVerbose:
		segments := out.Segments
		if segments == nil {
			segments = []core.TranscribeSegment{}
		}
		writeJSON(w, http.StatusOK, struct {
			Task     string                   `json:"task"`
			Language string                   `json:"language"`
			Duration float64                  `json:"duration"`
			Text     string                   `json:"text"`
			Segments []core.TranscribeSegment `json:"segments"`
			Words    []core.TranscribeWord    `json:"words,omitempty"`
			Channels []core.TranscribeChannel `json:"channels,omitempty"`
		}{"transcribe", out.Language, out.Duration, out.Text, segments, out.Words, out.Channels})
	default:
		writeJSON(w, http.StatusOK, struct {
			Text string `json:"text"`
		}{out.Text})
	}
}

// transcribeRequest reads a transcription body by its media type: the request and the model it names. Its
// error names the field and never quotes the body.
func transcribeRequest(contentType string, body []byte) (*core.TranscribeRequest, string, error) {
	mt, _, _ := mime.ParseMediaType(contentType)
	req := &core.TranscribeRequest{}
	var model string
	switch mt {
	case "multipart/form-data":
		form, err := media.ReadForm(body, contentType, "file")
		if err != nil {
			return nil, "", err
		}
		if form.File == nil {
			return nil, "", errors.New("file is required")
		}
		req.Media = *form.File
		first := func(key string) (string, bool) {
			if v := form.Values[key]; len(v) > 0 {
				return v[0], true
			}
			return "", false
		}
		model, _ = first("model")
		req.Language, _ = first("language")
		req.Prompt, _ = first("prompt")
		req.ResponseFormat, _ = first("response_format")
		if v, ok := first("diarize"); ok {
			if req.Diarize, err = strconv.ParseBool(v); err != nil {
				return nil, "", errors.New("diarize must be true or false")
			}
		}
		if v, ok := first("multichannel"); ok {
			if req.Multichannel, err = strconv.ParseBool(v); err != nil {
				return nil, "", errors.New("multichannel must be true or false")
			}
		}
		if v, ok := first("stream"); ok {
			if stream, err := strconv.ParseBool(v); err == nil && stream {
				return nil, "", errors.New("stream is not supported; bobr answers the whole transcription")
			}
		}
		req.TimestampGranularities = slices.Concat(form.Values["timestamp_granularities[]"], form.Values["timestamp_granularities"])
		req.DetectLanguage = slices.Concat(form.Values["detect_language[]"], form.Values["detect_language"])
		if slices.Equal(req.DetectLanguage, []string{"false"}) { // Deepgram's boolean off is no list, as in JSON
			req.DetectLanguage = nil
		}
	case "application/json":
		var top map[string]json.RawMessage
		if json.Unmarshal(body, &top) != nil || top == nil {
			return nil, "", errors.New("the body must be a JSON object")
		}
		var url, data, mimeType, name string
		for _, f := range []struct {
			key string
			dst *string
		}{
			{"url", &url}, {"data", &data}, {"mime", &mimeType}, {"name", &name}, {"model", &model},
			{"language", &req.Language}, {"prompt", &req.Prompt}, {"response_format", &req.ResponseFormat},
		} {
			if raw, ok := embedField(top, f.key); ok && json.Unmarshal(raw, f.dst) != nil {
				return nil, "", errors.New(f.key + " must be a string")
			}
		}
		if raw, ok := embedField(top, "diarize"); ok && json.Unmarshal(raw, &req.Diarize) != nil {
			return nil, "", errors.New("diarize must be true or false")
		}
		if raw, ok := embedField(top, "multichannel"); ok && json.Unmarshal(raw, &req.Multichannel) != nil {
			return nil, "", errors.New("multichannel must be true or false")
		}
		if raw, ok := embedField(top, "timestamp_granularities"); ok && json.Unmarshal(raw, &req.TimestampGranularities) != nil {
			return nil, "", errors.New("timestamp_granularities must be an array of strings")
		}
		if raw, ok := embedField(top, "detect_language"); ok {
			// Deepgram's own boolean form is read as the form reads it: true is the code "true", which Deepgram
			// takes as detecting among every language it knows, and false is no list at all.
			var on bool
			if json.Unmarshal(raw, &on) == nil {
				if on {
					req.DetectLanguage = []string{"true"}
				}
			} else if json.Unmarshal(raw, &req.DetectLanguage) != nil {
				return nil, "", errors.New("detect_language must be an array of strings, or true or false")
			}
		}
		m, err := media.FromJSON(url, data, mimeType, name)
		if err != nil {
			return nil, "", err
		}
		req.Media = m
	default:
		return nil, "", errors.New("Content-Type must be multipart/form-data or application/json")
	}
	switch req.ResponseFormat {
	case "":
		req.ResponseFormat = core.TranscribeJSON
	case core.TranscribeJSON, core.TranscribeText, core.TranscribeVerbose:
	default:
		return nil, "", errors.New("response_format must be json, text or verbose_json")
	}
	for _, g := range req.TimestampGranularities {
		if g != "segment" && g != "word" {
			return nil, "", errors.New("timestamp_granularities may hold only segment and word")
		}
	}
	if len(req.Language) > maxTranscribeLanguage {
		return nil, "", errors.New("language must be at most 32 bytes")
	}
	if len(req.DetectLanguage) > 0 && req.Language != "" {
		return nil, "", errors.New("send language or detect_language, not both")
	}
	if len(req.DetectLanguage) > maxDetectLanguages {
		return nil, "", fmt.Errorf("detect_language may list at most %d languages", maxDetectLanguages)
	}
	for _, l := range req.DetectLanguage {
		if l == "" || len(l) > maxTranscribeLanguage {
			return nil, "", errors.New("each detect_language entry must be 1 to 32 bytes")
		}
	}
	return req, model, nil
}

// audioSpeech is POST /v1/audio/speech: OpenAI's JSON in, the audio bytes out, buffered up to
// BOBR_SPEECH_MAX_BYTES, with their Content-Type.
func (a *API) audioSpeech(w http.ResponseWriter, r *http.Request) {
	body, ok := a.readCallBodyLimit(w, r, FormatOpenAI, core.TypeSpeech, maxSpeechBody)
	if !ok {
		return
	}
	in := callInputFrom(r)
	in.Type = core.TypeSpeech // first, so a refused body leaves a speech row
	req, model, err := speakRequest(body)
	if err != nil {
		a.refuse(w, FormatOpenAI, in, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	req.MaxBytes = a.speechMaxBytes()
	in.Model = model
	var out *core.SpeakResponse
	contentType := func() string {
		if out != nil && out.ContentType != "" {
			return out.ContentType
		}
		return core.AudioContentType(req.ResponseFormat)
	}
	in.Do = func(ctx context.Context, ad core.Adapter, t core.Target) (core.Usage, error) {
		unsupported := &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: vendor " + t.Vendor + " cannot serve speech"}
		sp, ok := core.AdapterAs[core.Speaker](ad)
		if !ok {
			return core.Usage{}, unsupported
		}
		resp, err := sp.Speak(ctx, t, req)
		if errors.Is(err, core.ErrUnsupported) {
			return core.Usage{}, unsupported
		}
		if resp == nil {
			if err == nil {
				err = errors.New("the adapter returned no answer") // the pipeline makes it server_error "bobr: ..."
			}
			return core.Usage{}, err
		}
		switch {
		case err != nil:
			return resp.Usage, err
		case len(resp.Audio) == 0:
			return resp.Usage, &core.VendorError{Kind: core.ErrEmptyOutput, Message: "bobr: the vendor answered no audio"}
		case int64(len(resp.Audio)) > req.MaxBytes:
			// The caller asked for more audio than bobr buffers; the vendor still billed it.
			return resp.Usage, &core.VendorError{Kind: core.ErrBadRequest, Message: fmt.Sprintf("bobr: the audio is larger than %d bytes", req.MaxBytes)}
		}
		out = resp
		return resp.Usage, nil
	}
	// adapters: the capture holds the input text and the parameters, and of the answer its Content-Type, its
	// usage and a descriptor of the audio in place of its bytes.
	in.Capture = func() (request, response []byte) {
		request, _ = json.Marshal(struct {
			Model          string              `json:"model"`
			Input          string              `json:"input"`
			Voice          string              `json:"voice,omitempty"`
			ResponseFormat string              `json:"response_format,omitempty"`
			Speed          float64             `json:"speed,omitempty"`
			Instructions   string              `json:"instructions,omitempty"`
			VoiceSettings  *core.VoiceSettings `json:"voice_settings,omitempty"`
		}{model, req.Input, req.Voice, req.ResponseFormat, req.Speed, req.Instructions, req.VoiceSettings})
		var audio []byte
		var usage core.Usage
		if out != nil {
			audio, usage = out.Audio, out.Usage
		}
		ct := contentType()
		response, _ = json.Marshal(struct {
			ContentType string               `json:"content_type"`
			Usage       core.Usage           `json:"usage"`
			Media       []core.CapturedMedia `json:"media"`
		}{ct, usage, []core.CapturedMedia{core.DescribeMedia("output", core.MediaInput{Data: audio, MIME: ct})}})
		return request, response
	}
	res := a.Call(r.Context(), in)
	setCallHeaders(w, res)
	if res.Err != nil {
		a.writeCallError(w, FormatOpenAI, res)
		return
	}
	w.Header().Set("Content-Type", contentType())
	w.Header().Set("Content-Length", strconv.Itoa(len(out.Audio)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out.Audio)
}

// speakRequest reads an OpenAI speech body: the request and the model it names. Keys bobr does not use are
// ignored. Its error names the field and never quotes the body.
func speakRequest(body []byte) (*core.SpeakRequest, string, error) {
	var top map[string]json.RawMessage
	if json.Unmarshal(body, &top) != nil || top == nil {
		return nil, "", errors.New("the body must be a JSON object")
	}
	req := &core.SpeakRequest{}
	str := func(key string, dst *string) error {
		if raw, ok := embedField(top, key); ok && json.Unmarshal(raw, dst) != nil {
			return errors.New(key + " must be a string")
		}
		return nil
	}
	var model, streamFormat string
	if err := str("model", &model); err != nil {
		return nil, "", err
	}
	if raw, ok := embedField(top, "input"); !ok || json.Unmarshal(raw, &req.Input) != nil || req.Input == "" {
		return nil, "", errors.New("input must be a non-empty string")
	}
	if raw, ok := embedField(top, "voice"); ok {
		badVoice := errors.New("voice must be a string or an object with an id")
		if raw[0] == '{' {
			var v struct {
				ID string `json:"id"`
			}
			if json.Unmarshal(raw, &v) != nil || v.ID == "" {
				return nil, "", badVoice
			}
			req.Voice = v.ID
		} else if json.Unmarshal(raw, &req.Voice) != nil {
			return nil, "", badVoice
		}
	}
	if err := str("response_format", &req.ResponseFormat); err != nil {
		return nil, "", err
	}
	if req.ResponseFormat != "" && !slices.Contains(core.SpeechFormats, req.ResponseFormat) {
		return nil, "", errors.New("response_format must be mp3, opus, aac, flac, wav or pcm")
	}
	if raw, ok := embedField(top, "speed"); ok && (json.Unmarshal(raw, &req.Speed) != nil || req.Speed < 0.25 || req.Speed > 4) {
		return nil, "", errors.New("speed must be from 0.25 to 4")
	}
	if raw, ok := embedField(top, "voice_settings"); ok {
		vs, err := voiceSettings(raw)
		if err != nil {
			return nil, "", err
		}
		req.VoiceSettings = vs
	}
	if err := str("instructions", &req.Instructions); err != nil {
		return nil, "", err
	}
	if err := str("stream_format", &streamFormat); err != nil {
		return nil, "", err
	}
	if _, ok := embedField(top, "stream_format"); ok && streamFormat != "audio" {
		return nil, "", errors.New("stream_format must be audio; bobr answers the whole audio")
	}
	return req, model, nil
}

// voiceSettings reads a speech call's voice_settings: stability, similarity_boost and style from 0 to 1,
// use_speaker_boost a boolean, speed from 0.25 to 4. A key set to null is not set. Another key, a wrong type, a
// value out of range or none set is an error naming the key; it never quotes the caller's key or value. bobr adds
// no defaults: a key left out stays unset.
func voiceSettings(raw json.RawMessage) (*core.VoiceSettings, error) {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil || m == nil {
		return nil, errors.New("voice_settings must be an object with at least one setting")
	}
	for k := range m {
		switch k {
		case "stability", "similarity_boost", "style", "use_speaker_boost", "speed":
		default:
			return nil, errors.New("voice_settings has an unknown key; the keys are stability, similarity_boost, style, use_speaker_boost and speed")
		}
	}
	vs := &core.VoiceSettings{}
	num := func(key string, lo, hi float64, dst **float64) error {
		v, ok := embedField(m, key)
		if !ok {
			return nil
		}
		var f float64
		if json.Unmarshal(v, &f) != nil || f < lo || f > hi {
			return fmt.Errorf("voice_settings.%s must be a number from %g to %g", key, lo, hi)
		}
		*dst = &f
		return nil
	}
	for _, err := range []error{
		num("stability", 0, 1, &vs.Stability), num("similarity_boost", 0, 1, &vs.SimilarityBoost),
		num("style", 0, 1, &vs.Style), num("speed", 0.25, 4, &vs.Speed),
	} {
		if err != nil {
			return nil, err
		}
	}
	if v, ok := embedField(m, "use_speaker_boost"); ok {
		var b bool
		if json.Unmarshal(v, &b) != nil {
			return nil, errors.New("voice_settings.use_speaker_boost must be true or false")
		}
		vs.UseSpeakerBoost = &b
	}
	if *vs == (core.VoiceSettings{}) {
		return nil, errors.New("voice_settings must be an object with at least one setting")
	}
	return vs, nil
}
