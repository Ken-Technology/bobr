// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package openai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/adapter/base"
	"github.com/Ken-Technology/bobr/internal/core"
)

// imageChatAnswer is the part of a chat answer with image output that bobr reads.
type imageChatAnswer struct {
	Created json.RawMessage `json:"created"`
	Choices *[]struct {
		FinishReason string `json:"finish_reason"`
		Message      struct {
			Images []struct {
				ImageURL struct {
					URL string `json:"url"`
				} `json:"image_url"`
			} `json:"images"`
		} `json:"message"`
	} `json:"choices"` // nil: not a chat answer
	Usage json.RawMessage `json:"usage"`
}

// imageChat serves an image call through Chat Completions with image output, for a target whose dialect says
// image_api chat: the prompt and each reference image as one user message, modalities image and text, and the
// aspect ratio and resolution in image_config (top_level) or providerOptions.<maker>.imageConfig (provider_options).
// The images come back in choices[].message.images. What chat cannot carry is refused before any request, but for
// output_compression, moderation and style, which chat has no field for and bobr drops, as it always did. user is
// chat's own field, sent where the host takes it (imagePostOptional).
func (a *Adapter) imageChat(ctx context.Context, t core.Target, req *core.ImageRequest) (*core.ImageResponse, error) {
	if field := imageChatRefused(req); field != "" {
		return nil, &core.VendorError{Kind: core.ErrUnavailable, NotSent: true,
			Message: "bobr: vendor " + t.Vendor + " serves images through chat, which takes no " + field}
	}
	content := make([]map[string]any, 0, 1+len(req.Images))
	content = append(content, map[string]any{"type": "text", "text": req.Prompt})
	for _, m := range req.Images {
		content = append(content, map[string]any{"type": "image_url", "image_url": map[string]any{"url": m.URL}})
	}
	out := map[string]any{"model": t.VendorModel, "modalities": []string{"image", "text"},
		"messages": []any{map[string]any{"role": "user", "content": content}}}
	if err := imageChatConfig(out, t, req); err != nil {
		return nil, err
	}
	writeCostField(out, t.Dialect)
	if req.User != "" {
		out["user"] = req.User
	}
	user := imageOptional{"user", []string{"user"}, func() bool { return out["user"] != nil }, func() { delete(out, "user") }}
	status, h, raw, err := a.imagePostOptional(ctx, t, "/chat/completions", []imageOptional{user}, func() ([]byte, error) {
		body, err := json.Marshal(out)
		if err != nil {
			return nil, &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: the request could not be encoded"}
		}
		return withClaimDeep(body, t) // a "request" privacy claim's fields
	})
	if err != nil {
		return nil, err
	}
	if status < 200 || status > 299 {
		return nil, classify(status, h, raw)
	}
	return imageChatDecode(status, raw, t)
}

// imageChatRefused names the first field req sets that an image call through chat cannot carry, "" for none.
func imageChatRefused(req *core.ImageRequest) string {
	for _, f := range [...]struct {
		name string
		set  bool
	}{
		{"mask", req.Mask != nil},
		{"n above 1", req.N > 1},
		{"size", req.Size != ""},
		{"quality", req.Quality != ""},
		{"background", req.Background != ""},
		{"output_format", req.OutputFormat != ""},
		{"frame_count", req.FrameCount != 0},
		{"frame_duration_ms", req.FrameDurationMs != 0},
		{"response_format url", req.ResponseFormat == "url"},
	} {
		if f.set {
			return f.name
		}
	}
	return ""
}

// imageChatConfig writes the aspect ratio and resolution, each only when set, as image_config: {aspect_ratio,
// image_size} (top_level, OpenRouter's form), or as providerOptions.<maker>.imageConfig: {aspectRatio, imageSize}
// (provider_options, where an AI-SDK gateway reads a maker's options). It writes nothing when neither is set. A
// provider_options model that names no maker is unavailable, not sent.
func imageChatConfig(out map[string]any, t core.Target, req *core.ImageRequest) error {
	if req.AspectRatio == "" && req.Resolution == "" {
		return nil
	}
	nested := t.Dialect.ImageOptions == core.DialectProviderOptions
	ratio, size := "aspect_ratio", "image_size"
	if nested {
		ratio, size = "aspectRatio", "imageSize"
	}
	c := map[string]any{}
	if req.AspectRatio != "" {
		c[ratio] = req.AspectRatio
	}
	if req.Resolution != "" {
		c[size] = req.Resolution
	}
	if !nested {
		out["image_config"] = c
		return nil
	}
	maker, ok := providerOptionsMaker(t.VendorModel)
	if !ok {
		return noMakerError(t)
	}
	out["providerOptions"] = map[string]any{maker: map[string]any{"imageConfig": c}}
	return nil
}

// imageChatDecode reads a 2xx chat answer with image output: one canonical image for each usable entry of every
// choice's message.images, in order. An answer with no image comes back as the response, which carries the usage
// the vendor billed, together with a refused error when a choice was filtered, else an empty_output one.
func imageChatDecode(status int, raw []byte, t core.Target) (*core.ImageResponse, error) {
	var answer imageChatAnswer
	if err := json.Unmarshal(raw, &answer); err != nil || answer.Choices == nil {
		return nil, &core.VendorError{Kind: core.ErrBadOutput, HTTPStatus: status, Message: "the vendor's answer is not a chat completion"}
	}
	out := &core.ImageResponse{Created: max(0, imageLenient[int64](answer.Created)), Images: []core.ImageData{}}
	filtered := false
	for _, c := range *answer.Choices {
		filtered = filtered || c.FinishReason == "content_filter"
		for _, m := range c.Message.Images {
			if d, ok := imageChatData(m.ImageURL.URL); ok {
				out.Images = append(out.Images, d)
			}
		}
	}
	out.Usage = imageChatUsage(answer.Usage, len(out.Images), raw, t)
	switch {
	case len(out.Images) > 0:
		return out, nil
	case filtered:
		return out, &core.VendorError{Kind: core.ErrRefused, HTTPStatus: status, Message: "the vendor's content filter blocked the image"}
	}
	return out, &core.VendorError{Kind: core.ErrEmptyOutput, HTTPStatus: status, Message: "the vendor answered no image"}
}

// imageChatTypes are the media types bobr passes on as an image from a chat answer's data URI, as
// http.DetectContentType names them.
var imageChatTypes = []string{"image/png", "image/jpeg", "image/webp", "image/gif"}

// imageChatData is one entry of message.images as an image: a base64 data URI labeled image/* (in any case) whose
// bytes are an imageChatTypes type, as B64JSON with the type the bytes show as MIME, or an http or https URL as URL.
// The label only says the host meant an image: hosts mislabel one (image/jpg for a JPEG), and a label can hide
// another type, so the type comes from the bytes. ok is false for any other entry, a data URI whose bytes are another
// type included: it is no image bobr can pass on.
func imageChatData(s string) (d core.ImageData, ok bool) {
	if label, data, isData := base.SplitDataURI(s); isData {
		if !strings.HasPrefix(label, "image/") {
			return d, false
		}
		raw, err := base64.StdEncoding.DecodeString(data)
		if err != nil {
			if raw, err = base64.RawStdEncoding.DecodeString(data); err != nil {
				return d, false
			}
			data = base64.StdEncoding.EncodeToString(raw) // b64_json is padded, as the caller decodes it
		}
		mime := http.DetectContentType(raw)
		if !slices.Contains(imageChatTypes, mime) {
			return d, false
		}
		return core.ImageData{B64JSON: data, MIME: mime}, true
	}
	if u, err := url.Parse(s); err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" {
		return core.ImageData{URL: s}, true
	}
	return d, false
}

// imageChatUsage is chat's usage (decodeUsage) as an image call's: one unit per image, the image tokens of
// completion_tokens_details (at most the output tokens), and the host's cost when the dialect reads one. No facts:
// no size or quality was sent.
func imageChatUsage(usage json.RawMessage, images int, raw []byte, t core.Target) core.Usage {
	u := decodeUsage(usage)
	u.Units, u.UnitKind = float64(images), core.UnitImage
	var wire struct {
		Details struct {
			ImageTokens int64 `json:"image_tokens"`
		} `json:"completion_tokens_details"`
	}
	if present(usage) && json.Unmarshal(usage, &wire) == nil {
		u.ImageOutputTokens = min(max(0, wire.Details.ImageTokens), u.OutputTokens)
	}
	if t.Dialect.CostField == core.DialectOpenRouter {
		u.VendorCostUSD = vendorCost(raw)
	}
	return u
}
