// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import "testing"

func TestAudioContentType(t *testing.T) {
	want := map[string]string{
		"":     "audio/mpeg",
		"mp3":  "audio/mpeg",
		"opus": "audio/opus",
		"aac":  "audio/aac",
		"flac": "audio/flac",
		"wav":  "audio/wav",
		"pcm":  "audio/pcm",
		"ogg":  "application/octet-stream",
	}
	for format, ct := range want {
		if got := AudioContentType(format); got != ct {
			t.Errorf("AudioContentType(%q) = %q, want %q", format, got, ct)
		}
	}
	for _, f := range SpeechFormats {
		if AudioContentType(f) == "application/octet-stream" {
			t.Errorf("speech format %s has no audio content type", f)
		}
	}
}
