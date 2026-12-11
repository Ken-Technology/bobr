// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/base64"
	"encoding/json"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// imageMIME names the media type of each output_format it knows, in any case, and "" for caller text.
func TestImageMIME(t *testing.T) {
	for format, want := range map[string]string{
		"": "image/png", "png": "image/png", "PNG": "image/png", "jpeg": "image/jpeg", "JPEG": "image/jpeg",
		"webp": "image/webp", "gif": "image/gif", "GIF": "image/gif", "jpg": "", "tiff": "", "image/gif": "",
	} {
		if got := imageMIME(format); got != want {
			t.Errorf("imageMIME(%q) = %q, want %q", format, got, want)
		}
	}
}

// The capture describes a base64 image with the media type the vendor named, as a chat answer's data URI does, so a
// JPEG is image/jpeg; an image whose vendor named none gets the type the request asked for.
func TestImageCaptureMediaType(t *testing.T) {
	jpeg := base64.StdEncoding.EncodeToString([]byte("\xff\xd8\xff\xe0jpeg"))
	png := base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\npng"))
	out := &core.ImageResponse{Images: []core.ImageData{{B64JSON: jpeg, MIME: "image/jpeg"}, {B64JSON: png}}}
	for format, want := range map[string][2]string{"": {"image/jpeg", "image/png"}, "webp": {"image/jpeg", "image/webp"}} {
		_, response := imageCapture("img-c", &core.ImageRequest{Prompt: "p", OutputFormat: format}, out, 1)
		var got struct {
			Media []core.CapturedMedia `json:"media"`
		}
		if err := json.Unmarshal(response, &got); err != nil {
			t.Fatal(err)
		}
		if len(got.Media) != 2 || got.Media[0].MIME != want[0] || got.Media[1].MIME != want[1] ||
			got.Media[0].Size != 8 || got.Media[0].Role != "output" {
			t.Errorf("output_format %q: media %+v, want %v", format, got.Media, want)
		}
	}
}
