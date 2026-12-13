// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import "context"

// Imager is an adapter that makes images from a prompt.
type Imager interface {
	Image(ctx context.Context, t Target, req *ImageRequest) (*ImageResponse, error)
}

// MaxImages is the most images one call may ask for.
const MaxImages = 10

// MaxImageInputs is the most reference images one edit may send.
const MaxImageInputs = 16

// ImageRequest is the canonical image request. The model is the target's, never a field here.
type ImageRequest struct {
	Prompt         string `json:"prompt"`
	N              int    `json:"n,omitempty"`    // 0: the vendor's default
	Size           string `json:"size,omitempty"` // "1024x1024", ...
	Quality        string `json:"quality,omitempty"`
	ResponseFormat string `json:"response_format,omitempty"` // "url" | "b64_json"
	Background     string `json:"background,omitempty"`
	OutputFormat   string `json:"output_format,omitempty"`
	// OutputCompression is the JPEG or WebP compression, 0 to 100; nil for the vendor's default (OpenAI's is 100).
	// A pointer, since 0 is a value. Like the other output options it changes the image's bytes, never its price.
	OutputCompression *int `json:"output_compression,omitempty"`
	// Moderation, Style and User are OpenAI's moderation level, legacy style and end-user id, "" for none.
	Moderation string `json:"moderation,omitempty"`
	Style      string `json:"style,omitempty"`
	User       string `json:"user,omitempty"`
	// AspectRatio is "W:H" (both 1 to 9999), Resolution a vendor's size class such as "1k" or "2K". "" for none.
	AspectRatio string `json:"aspect_ratio,omitempty"`
	Resolution  string `json:"resolution,omitempty"`
	// FrameCount and FrameDurationMs shape an animated GIF (OutputFormat "gif"); 0 for the vendor's default.
	FrameCount      int `json:"frame_count,omitempty"`
	FrameDurationMs int `json:"frame_duration_ms,omitempty"`
	// Images are the reference images of an edit, each the caller's image_url (an http(s) URL or a base64 data
	// URI) in URL. bobr never fetches them or changes them: they go to the vendor as sent. Empty for a generation.
	Images []MediaInput `json:"images,omitempty"`
	Mask   *MediaInput  `json:"mask,omitempty"` // the edit's mask, as Images; nil for none
}

// ImageResponse is the canonical image answer.
type ImageResponse struct {
	Created int64       `json:"created,omitempty"` // Unix seconds, as the vendor answered; 0 for none
	Images  []ImageData `json:"images"`
	Usage   Usage       `json:"usage"`
}

// ImageData is one image of an answer: a URL or base64 bytes, as the vendor gave it.
type ImageData struct {
	URL           string `json:"url,omitempty"`
	B64JSON       string `json:"b64_json,omitempty"`
	RevisedPrompt string `json:"revised_prompt,omitempty"`
	// MIME is the media type of B64JSON when the vendor named it, such as image/jpeg in a chat answer's data URI,
	// and "" when it did not. The capture records it; the caller's answer never holds it.
	MIME string `json:"-"`
}

// ImageFacts is the facts of an image call for Usage.Facts: "size" and "quality", each set only when it is
// 1 to MaxFactLen characters with no control characters. nil when neither is set. Adapters call it with
// the values the vendor answered, else the ones the request asked for.
func ImageFacts(size, quality string) map[string]string {
	var f map[string]string
	for _, kv := range [...]struct{ key, value string }{{FactSize, size}, {FactQuality, quality}} {
		if factText(kv.value, 1) {
			if f == nil {
				f = map[string]string{}
			}
			f[kv.key] = kv.value
		}
	}
	return f
}
