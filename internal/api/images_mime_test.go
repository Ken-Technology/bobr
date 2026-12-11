// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "testing"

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
