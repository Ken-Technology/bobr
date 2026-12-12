// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import "context"

// Transcriber is an adapter that turns audio into text.
type Transcriber interface {
	Transcribe(ctx context.Context, t Target, req *TranscribeRequest) (*TranscribeResponse, error)
}

// Speaker is an adapter that turns text into audio.
type Speaker interface {
	Speak(ctx context.Context, t Target, req *SpeakRequest) (*SpeakResponse, error)
}

// The transcription answer formats a caller may ask for.
const (
	TranscribeJSON    = "json"
	TranscribeText    = "text"
	TranscribeVerbose = "verbose_json"
)

// TranscribeRequest is the canonical transcription request.
type TranscribeRequest struct {
	Media                  MediaInput `json:"media"`
	Language               string     `json:"language,omitempty"`
	Prompt                 string     `json:"prompt,omitempty"`
	ResponseFormat         string     `json:"response_format,omitempty"`         // the caller's format; the route renders the answer
	TimestampGranularities []string   `json:"timestamp_granularities,omitempty"` // "segment", "word"
	Diarize                bool       `json:"diarize,omitempty"`
	Multichannel           bool       `json:"multichannel,omitempty"` // one transcript per audio channel
	// DetectLanguage lists the languages the vendor picks the audio's language from, such as en, es and fr. Empty
	// leaves the vendor's default. A vendor with no such option detects among every language it knows.
	DetectLanguage []string `json:"detect_language,omitempty"`
}

// TranscribeResponse is the canonical transcription answer. An empty Text is a valid answer (silence).
type TranscribeResponse struct {
	Text     string              `json:"text"`
	Language string              `json:"language,omitempty"`
	Duration float64             `json:"duration,omitempty"` // seconds
	Segments []TranscribeSegment `json:"segments,omitempty"`
	Words    []TranscribeWord    `json:"words,omitempty"`
	// Channels is set for a multichannel request, in channel order; Text is their texts joined with "\n".
	Channels []TranscribeChannel `json:"channels,omitempty"`
	Usage    Usage               `json:"usage"`
}

// TranscribeSegment is one segment of a transcript, with its times in seconds.
type TranscribeSegment struct {
	ID      int     `json:"id"`
	Start   float64 `json:"start"`
	End     float64 `json:"end"`
	Text    string  `json:"text"`
	Speaker string  `json:"speaker,omitempty"` // set when the request asked to diarize
	Channel *int    `json:"channel,omitempty"` // set for a multichannel request
}

// TranscribeChannel is the transcript of one audio channel of a multichannel request.
type TranscribeChannel struct {
	Channel  int              `json:"channel"`
	Text     string           `json:"text"`
	Language string           `json:"language,omitempty"`
	Words    []TranscribeWord `json:"words,omitempty"`
}

// TranscribeWord is one word of a transcript, with its times in seconds.
type TranscribeWord struct {
	Word    string  `json:"word"`
	Start   float64 `json:"start"`
	End     float64 `json:"end"`
	Speaker string  `json:"speaker,omitempty"`
}

// SpeechFormats are the audio formats a speech call may ask for; "" means mp3.
var SpeechFormats = []string{"mp3", "opus", "aac", "flac", "wav", "pcm"}

// SpeakRequest is the canonical speech request.
type SpeakRequest struct {
	Input          string  `json:"input"`
	Voice          string  `json:"voice,omitempty"`
	ResponseFormat string  `json:"response_format,omitempty"` // one of SpeechFormats
	Speed          float64 `json:"speed,omitempty"`           // 0 means the vendor's default
	Instructions   string  `json:"instructions,omitempty"`
	// VoiceSettings are the caller's voice settings; an adapter that cannot send them answers unavailable.
	VoiceSettings *VoiceSettings `json:"voice_settings,omitempty"`
	// MaxBytes is the largest answer bobr buffers (BOBR_SPEECH_MAX_BYTES). The route sets it. An adapter
	// reads at most MaxBytes + 1 bytes and answers bad_request, with the usage, when there are more.
	MaxBytes int64 `json:"-"`
}

// VoiceSettings are a speech call's voice settings: each set only when the caller sent it.
type VoiceSettings struct {
	Stability       *float64 `json:"stability,omitempty"`
	SimilarityBoost *float64 `json:"similarity_boost,omitempty"`
	Style           *float64 `json:"style,omitempty"`
	UseSpeakerBoost *bool    `json:"use_speaker_boost,omitempty"`
	Speed           *float64 `json:"speed,omitempty"`
}

// SpeakResponse is the canonical speech answer: the whole audio, buffered.
type SpeakResponse struct {
	Audio       []byte `json:"audio"`
	ContentType string `json:"content_type,omitempty"` // "" means AudioContentType of the request's format
	Usage       Usage  `json:"usage"`
}

// AudioContentType is the Content-Type of a speech format: mp3 and "" audio/mpeg, opus audio/opus,
// aac audio/aac, flac audio/flac, wav audio/wav, pcm audio/pcm, anything else application/octet-stream.
func AudioContentType(format string) string {
	switch format {
	case "", "mp3":
		return "audio/mpeg"
	case "opus":
		return "audio/opus"
	case "aac":
		return "audio/aac"
	case "flac":
		return "audio/flac"
	case "wav":
		return "audio/wav"
	case "pcm":
		return "audio/pcm"
	}
	return "application/octet-stream"
}
