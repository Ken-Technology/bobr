// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/Ken-Technology/bobr/internal/adapter/base"
	"github.com/Ken-Technology/bobr/internal/core"
)

// imageMaxAnswer is the most of an image answer the adapter reads: base64 images are large. A var, so a test
// can lower it.
var imageMaxAnswer = 100 << 20

var _ core.Imager = (*Adapter)(nil)

func init() {
	core.AddAdapterType("openai", core.TypeImage)
}

// imageRequest is the body of POST /images/generations, and of POST /images/edits in its JSON form (with images
// and an optional mask). It holds only the fields the caller set: gpt-image-1 refuses response_format, dall-e-3
// refuses background, and a host that takes no aspect_ratio, resolution or frames is never sent one the caller
// did not ask for.
type imageRequest struct {
	Model          string `json:"model"`
	Prompt         string `json:"prompt"`
	N              int    `json:"n,omitempty"`
	Size           string `json:"size,omitempty"`
	Quality        string `json:"quality,omitempty"`
	ResponseFormat string `json:"response_format,omitempty"`
	Background     string `json:"background,omitempty"`
	OutputFormat   string `json:"output_format,omitempty"`
	// AspectRatio and Resolution are xAI's image fields; FrameCount and FrameDurationMs shape OpenAI's animated GIF.
	AspectRatio     string       `json:"aspect_ratio,omitempty"`
	Resolution      string       `json:"resolution,omitempty"`
	FrameCount      int          `json:"frame_count,omitempty"`
	FrameDurationMs int          `json:"frame_duration_ms,omitempty"`
	Images          []imageInput `json:"images,omitempty"`
	Mask            *imageInput  `json:"mask,omitempty"`
}

// imageInput is one reference image or the mask of an edit body: the caller's URL or data URI, as sent.
type imageInput struct {
	ImageURL string `json:"image_url"`
}

// imageAnswer is the part of an image answer bobr reads. Other fields are ignored. created, size and quality
// are read with imageLenient: a copying host's wrong type there must not turn a paid answer into bad_output.
type imageAnswer struct {
	Created json.RawMessage `json:"created"`
	Data    *[]imageDatum   `json:"data"` // nil: not an image answer
	Size    json.RawMessage `json:"size"`
	Quality json.RawMessage `json:"quality"`
	Usage   json.RawMessage `json:"usage"`
}

// imageLenient is raw decoded as a T, or T's zero value when raw is missing or not a T.
func imageLenient[T any](raw json.RawMessage) T {
	var v, zero T
	if json.Unmarshal(raw, &v) != nil {
		return zero
	}
	return v
}

// imageDatum is one image of an answer.
type imageDatum struct {
	URL           string `json:"url"`
	B64JSON       string `json:"b64_json"`
	RevisedPrompt string `json:"revised_prompt"`
}

// imageUsage is the usage object of a gpt-image answer. dall-e answers have none.
type imageUsage struct {
	InputTokens  int64 `json:"input_tokens"`
	OutputTokens int64 `json:"output_tokens"`
	InputDetails struct {
		ImageTokens int64 `json:"image_tokens"`
	} `json:"input_tokens_details"`
	OutputDetails *struct {
		ImageTokens int64 `json:"image_tokens"`
	} `json:"output_tokens_details"`
}

// Image posts to t.BaseURL (trailing "/" trimmed) + "/images/generations", the image API of OpenAI and of every
// host that copies it; an edit (a request with reference images) posts the JSON edit body, images and mask as
// {"image_url": ...} objects, to "/images/edits" instead. Every failure is a *core.VendorError. A 200 answer with
// no image comes back as the response, which carries the usage, together with an empty_output error. A 400 that
// names an image field the call set which not every host takes is unavailable (imageClassify). An image the
// vendor answers by URL is passed on as that URL, never fetched; a reference image goes as the caller sent it. A
// dialect with image_options provider_options moves the output options under providerOptions.<maker>
// (imageProviderOptions), and a privacy claim's body merges into an object the body already holds (withClaimDeep).
// A dialect with image_api chat serves the call through Chat Completions instead (imageChat).
func (a *Adapter) Image(ctx context.Context, t core.Target, req *core.ImageRequest) (*core.ImageResponse, error) {
	if t.Dialect.ImageAPI == core.DialectChat {
		return a.imageChat(ctx, t, req)
	}
	wire := imageRequest{
		Model: t.VendorModel, Prompt: req.Prompt, N: max(0, req.N), Size: req.Size, Quality: req.Quality,
		ResponseFormat: req.ResponseFormat, Background: req.Background, OutputFormat: req.OutputFormat,
		AspectRatio: req.AspectRatio, Resolution: req.Resolution, FrameCount: req.FrameCount, FrameDurationMs: req.FrameDurationMs,
	}
	path := "/images/generations"
	if len(req.Images) > 0 {
		path = "/images/edits"
		wire.Images = make([]imageInput, len(req.Images))
		for i, m := range req.Images {
			wire.Images[i] = imageInput{ImageURL: m.URL}
		}
		if req.Mask != nil {
			wire.Mask = &imageInput{ImageURL: req.Mask.URL}
		}
	} else if req.Mask != nil {
		return nil, &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: a mask needs reference images"}
	}
	options, err := imageProviderOptions(t, &wire)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(wire)
	if err == nil {
		// bobr's own options cannot conflict: wire no longer holds them.
		body, err = base.WithClaimBodyDeep(body, options)
	}
	if err != nil {
		return nil, &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: the request could not be encoded"}
	}
	if body, err = withClaimDeep(body, t); err != nil { // a "request" privacy claim's fields
		return nil, err
	}
	status, h, raw, err := a.imagePost(ctx, t, path, body)
	if err != nil {
		return nil, err
	}
	if status < 200 || status > 299 {
		return nil, imageClassify(status, h, raw, req)
	}
	return imageDecode(status, raw, req)
}

// imagePost posts body to path (imageNewRequest) and reads the answer: its status, headers and at most
// imageMaxAnswer bytes. A request that got no whole answer, or an answer larger than that, is a *core.VendorError.
func (a *Adapter) imagePost(ctx context.Context, t core.Target, path string, body []byte) (int, http.Header, []byte, error) {
	hr, err := imageNewRequest(ctx, t, path, body)
	if err != nil {
		return 0, nil, nil, err
	}
	resp, err := a.hc.Do(hr)
	if err != nil {
		return 0, nil, nil, transportError(ctx, err, false)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, int64(imageMaxAnswer)+1))
	if err != nil {
		return 0, nil, nil, transportError(ctx, err, true)
	}
	if len(raw) > imageMaxAnswer {
		return 0, nil, nil, &core.VendorError{Kind: core.ErrBadOutput, HTTPStatus: resp.StatusCode, Message: "the vendor's answer is larger than 100 MiB"}
	}
	return resp.StatusCode, resp.Header, raw, nil
}

// imageProviderOptions moves wire's output_format, frame_count and frame_duration_ms into providerOptions.<maker>,
// in camelCase as outputFormat, frameCount and frameDurationMs, when t's dialect sets image_options
// provider_options: an AI-SDK gateway reads a model maker's own options there and drops them at the top level. It
// returns the body fields to add (nil when the dialect is top_level or none of the three is set). A model that
// names no maker is unavailable, not sent, so the route tries its next vendor.
func imageProviderOptions(t core.Target, wire *imageRequest) (map[string]json.RawMessage, error) {
	if t.Dialect.ImageOptions != core.DialectProviderOptions || (wire.OutputFormat == "" && wire.FrameCount <= 0 && wire.FrameDurationMs <= 0) {
		return nil, nil
	}
	maker, ok := providerOptionsMaker(t.VendorModel)
	if !ok {
		return nil, noMakerError(t)
	}
	o := map[string]any{}
	if wire.OutputFormat != "" {
		o["outputFormat"] = wire.OutputFormat
	}
	if wire.FrameCount > 0 {
		o["frameCount"] = wire.FrameCount
	}
	if wire.FrameDurationMs > 0 {
		o["frameDurationMs"] = wire.FrameDurationMs
	}
	raw, err := json.Marshal(map[string]any{maker: o})
	if err != nil {
		return nil, &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: the request could not be encoded"}
	}
	wire.OutputFormat, wire.FrameCount, wire.FrameDurationMs = "", 0, 0
	return map[string]json.RawMessage{"providerOptions": raw}, nil
}

// noMakerError is the error of a call that needs providerOptions.<maker> on a model that names no maker:
// unavailable, not sent, so the route tries its next vendor.
func noMakerError(t core.Target) *core.VendorError {
	return &core.VendorError{Kind: core.ErrUnavailable, NotSent: true, Message: "bobr: vendor " + t.Vendor +
		" sends image options under providerOptions.<maker>, and model " + t.VendorModel + " names no maker"}
}

// providerOptionsMaker is the key of a model maker's options under providerOptions: the vendor model before its
// first "/", such as openai for openai/gpt-image-2. ok is false when the model names none.
func providerOptionsMaker(vendorModel string) (maker string, ok bool) {
	maker, _, ok = strings.Cut(vendorModel, "/")
	return maker, ok && maker != ""
}

// imageNewRequest builds the POST of body to t.BaseURL (trailing "/" trimmed) + path ("/images/generations",
// "/images/edits", or "/chat/completions" for image_api chat), with the headers newRequest sends: Content-Type and
// Accept application/json, the vendor key and t.Headers. Its error is a *core.VendorError.
func imageNewRequest(ctx context.Context, t core.Target, path string, body []byte) (*http.Request, error) {
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(t.BaseURL, "/")+path, bytes.NewReader(body))
	if err != nil {
		return nil, &core.VendorError{Kind: core.ErrServer, Message: "bobr: the vendor's base URL is not valid"}
	}
	hr.Header.Set("Content-Type", "application/json")
	hr.Header.Set("Accept", "application/json")
	setVendorHeaders(hr.Header, t)
	return hr, nil
}

// imageClassify is classify, with two more rules for a bad_request. error.code moderation_blocked, what gpt-image-1
// answers to a prompt its safety system blocks, is refused. And a 400 that names an image field req sets which not
// every host takes (imageDeclined) is unavailable, declined: this host does not take the field, so the route tries
// its next vendor, which may.
func imageClassify(status int, h http.Header, body []byte, req *core.ImageRequest) *core.VendorError {
	ve := classify(status, h, body)
	var e struct {
		Error struct {
			Message json.RawMessage `json:"message"`
			Param   json.RawMessage `json:"param"`
			Code    json.RawMessage `json:"code"`
		} `json:"error"`
	}
	if ve.Kind != core.ErrBadRequest || json.Unmarshal(body, &e) != nil {
		return ve
	}
	code := imageLenient[string](e.Error.Code)
	switch {
	case code == "moderation_blocked":
		ve.Kind = core.ErrRefused
	case status == http.StatusBadRequest:
		if f := imageDeclined(req, imageLenient[string](e.Error.Param), code, imageLenient[string](e.Error.Message)); f != "" {
			ve.Kind, ve.Declined = core.ErrUnavailable, f
		}
	}
	return ve
}

// imageDeclined names the field req sets that a 400 answer says the host does not take, "" for none: the answer's
// error.param is the field, or its error.code is unknown_parameter or unsupported_parameter and its message names
// the field as a whole word. The fields are those not every host takes: aspect_ratio, resolution, frame_count,
// frame_duration_ms, and output_format when it asks for a GIF.
func imageDeclined(req *core.ImageRequest, param, code, msg string) string {
	unknown := code == "unknown_parameter" || code == "unsupported_parameter"
	for _, f := range [...]struct {
		name string
		set  bool
	}{
		{"aspect_ratio", req.AspectRatio != ""},
		{"resolution", req.Resolution != ""},
		{"frame_count", req.FrameCount > 0},
		{"frame_duration_ms", req.FrameDurationMs > 0},
		{"output_format", strings.EqualFold(req.OutputFormat, "gif")},
	} {
		if f.set && (param == f.name || unknown && namesWord(msg, f.name)) {
			return f.name
		}
	}
	return ""
}

// namesWord reports whether s holds word with no letter, digit or '_' right before or after it, so
// "Unknown parameter: 'resolution'" names resolution and "output_resolution" does not.
func namesWord(s, word string) bool {
	inWord := func(i int) bool {
		if i < 0 || i >= len(s) {
			return false
		}
		b := s[i]
		return b == '_' || '0' <= b && b <= '9' || 'a' <= b && b <= 'z' || 'A' <= b && b <= 'Z'
	}
	for i := 0; i < len(s); {
		j := strings.Index(s[i:], word)
		if j < 0 {
			return false
		}
		j += i
		if !inWord(j-1) && !inWord(j+len(word)) {
			return true
		}
		i = j + 1
	}
	return false
}

// imageDecode reads a 2xx image answer: one canonical image for each data element, as the vendor gave it.
func imageDecode(status int, raw []byte, req *core.ImageRequest) (*core.ImageResponse, error) {
	var answer imageAnswer
	if err := json.Unmarshal(raw, &answer); err != nil || answer.Data == nil {
		return nil, &core.VendorError{Kind: core.ErrBadOutput, HTTPStatus: status, Message: "the vendor's answer is not an image answer"}
	}
	data := *answer.Data
	out := &core.ImageResponse{Created: max(0, imageLenient[int64](answer.Created)), Images: make([]core.ImageData, 0, len(data))}
	for _, d := range data {
		out.Images = append(out.Images, core.ImageData{URL: d.URL, B64JSON: d.B64JSON, RevisedPrompt: d.RevisedPrompt})
	}
	out.Usage = imageUsageOf(&answer, req)
	if len(out.Images) == 0 {
		return out, &core.VendorError{Kind: core.ErrEmptyOutput, HTTPStatus: status, Message: "the vendor answered no image"}
	}
	return out, nil
}

// imageUsageOf is the usage of an answer: one unit per image, the size and quality facts (the answer's, else the
// request's), and the tokens when the answer reports them. Each count is at least 0, and a modality's count at
// most its total. Facts never come from the prompt.
func imageUsageOf(answer *imageAnswer, req *core.ImageRequest) core.Usage {
	size, quality := imageLenient[string](answer.Size), imageLenient[string](answer.Quality)
	if size == "" {
		size = req.Size
	}
	if quality == "" {
		quality = req.Quality
	}
	u := core.Usage{Units: float64(len(*answer.Data)), UnitKind: core.UnitImage, Facts: core.ImageFacts(size, quality)}
	var wire imageUsage
	if !present(answer.Usage) || json.Unmarshal(answer.Usage, &wire) != nil {
		return u
	}
	u.InputTokens = max(0, wire.InputTokens)
	u.ImageInputTokens = min(max(0, wire.InputDetails.ImageTokens), u.InputTokens)
	u.OutputTokens = max(0, wire.OutputTokens)
	u.ImageOutputTokens = u.OutputTokens // image models answer only image tokens
	if wire.OutputDetails != nil {
		u.ImageOutputTokens = min(max(0, wire.OutputDetails.ImageTokens), u.OutputTokens)
	}
	u.Raw = keepRaw(answer.Usage)
	return u
}
