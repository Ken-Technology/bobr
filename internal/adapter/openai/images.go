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
	// OutputCompression, Moderation, Style and User are the optional fields (imageOptionals): sent when the caller
	// set them, left out where the host refuses one.
	OutputCompression *int   `json:"output_compression,omitempty"`
	Moderation        string `json:"moderation,omitempty"`
	Style             string `json:"style,omitempty"`
	User              string `json:"user,omitempty"`
	// AspectRatio and Resolution are xAI's image fields; FrameCount and FrameDurationMs shape OpenAI's animated GIF.
	AspectRatio     string       `json:"aspect_ratio,omitempty"`
	Resolution      string       `json:"resolution,omitempty"`
	FrameCount      int          `json:"frame_count,omitempty"`
	FrameDurationMs int          `json:"frame_duration_ms,omitempty"`
	Image           *imageInput  `json:"image,omitempty"`
	Images          []imageInput `json:"images,omitempty"`
	Mask            *imageInput  `json:"mask,omitempty"`
}

// imageInput is one reference image or the mask of an edit body: the caller's URL or data URI, as sent, as
// {"image_url": ...}, or as {"url": ...} on a dialect with image_inputs url (imageInputOf), which takes no mask.
type imageInput struct {
	url   string
	byURL bool
}

func (m imageInput) MarshalJSON() ([]byte, error) {
	if m.byURL {
		return json.Marshal(struct {
			URL string `json:"url"`
		}{m.url})
	}
	return json.Marshal(struct {
		ImageURL string `json:"image_url"`
	}{m.url})
}

// imageInputOf is url as t's dialect sends an edit's image.
func imageInputOf(t core.Target, url string) imageInput {
	return imageInput{url: url, byURL: t.Dialect.ImageInputs == core.DialectURL}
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
// {"image_url": ...} objects, to "/images/edits" instead. A dialect with image_inputs url sends the references as
// {"url": ...} objects, one as image and several as images, and refuses a mask before sending: unavailable, not
// sent, declined mask, so the route tries its next vendor. Every failure is a *core.VendorError. A 200 answer with
// no image comes back as the response, which carries the usage, together with an empty_output error. A 400 that
// names an image field the call set which not every host takes is unavailable (imageClassify). An image the
// vendor answers by URL is passed on as that URL, never fetched; a reference image goes as the caller sent it. A
// dialect with image_options provider_options moves the output options under providerOptions.<maker>
// (imageProviderOptions), and a privacy claim's body merges into an object the body already holds (withClaimDeep).
// output_compression, moderation, style and user go only where the host takes them (imagePostOptional); on a
// provider_options dialect and a model that names no maker, the first three are left out, as before bobr passed
// them on. A dialect with image_api chat serves the call through Chat Completions instead (imageChat).
func (a *Adapter) Image(ctx context.Context, t core.Target, req *core.ImageRequest) (*core.ImageResponse, error) {
	if t.Dialect.ImageAPI == core.DialectChat {
		return a.imageChat(ctx, t, req)
	}
	wire := imageRequest{
		Model: t.VendorModel, Prompt: req.Prompt, N: max(0, req.N), Size: req.Size, Quality: req.Quality,
		ResponseFormat: req.ResponseFormat, Background: req.Background, OutputFormat: req.OutputFormat,
		OutputCompression: req.OutputCompression, Moderation: req.Moderation, User: req.User,
		AspectRatio: req.AspectRatio, Resolution: req.Resolution, FrameCount: req.FrameCount, FrameDurationMs: req.FrameDurationMs,
	}
	path := "/images/generations"
	switch {
	case len(req.Images) > 0:
		if req.Mask != nil && t.Dialect.ImageInputs == core.DialectURL { // xAI's edits document no mask
			return nil, &core.VendorError{Kind: core.ErrUnavailable, NotSent: true, Declined: "mask",
				Message: "bobr: vendor " + t.Vendor + " takes no mask on an image edit"}
		}
		path = "/images/edits" // with no style: OpenAI's edits endpoint takes none
		wire.Images = make([]imageInput, len(req.Images))
		for i, m := range req.Images {
			wire.Images[i] = imageInputOf(t, m.URL)
		}
		if t.Dialect.ImageInputs == core.DialectURL && len(wire.Images) == 1 {
			wire.Image, wire.Images = &wire.Images[0], nil // xAI's form: one reference is image
		}
		if req.Mask != nil {
			mask := imageInputOf(t, req.Mask.URL)
			wire.Mask = &mask
		}
	case req.Mask != nil:
		return nil, &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: a mask needs reference images"}
	default:
		wire.Style = req.Style
	}
	if _, ok := providerOptionsMaker(t.VendorModel); !ok && t.Dialect.ImageOptions == core.DialectProviderOptions {
		wire.OutputCompression, wire.Moderation, wire.Style = nil, "", "" // imageProviderOptions would refuse them
	}
	status, h, raw, err := a.imagePostOptional(ctx, t, path, imageOptionals(&wire, t), func() ([]byte, error) {
		return imageBody(t, wire)
	})
	if err != nil {
		return nil, err
	}
	if status < 200 || status > 299 {
		return nil, imageClassify(status, h, raw, req)
	}
	return imageDecode(status, raw, req)
}

// imageBody is the body of an image call made of wire, a copy: its output options moved under
// providerOptions.<maker> when t's dialect says so (imageProviderOptions), and a request privacy claim's fields
// merged in (withClaimDeep).
func imageBody(t core.Target, wire imageRequest) ([]byte, error) {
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
	return withClaimDeep(body, t) // a "request" privacy claim's fields
}

// imageOptional is one optional field of an image body: output_compression, moderation, style or user. bobr
// dropped them all until it passed them on, so where a host or a claim does not let one through, the call goes
// without it as it did then, never failing for it. name is its OpenAI name; path is where the body holds it: name,
// or on a provider_options dialect providerOptions.<maker>.outputCompression, .moderation or .style.
type imageOptional struct {
	name  string
	path  []string
	held  func() bool // whether the body still holds it
	clear func()      // leaves it out of the next body built
}

// imageOptionals are wire's optional fields, at the path t's dialect sends each at.
func imageOptionals(wire *imageRequest, t core.Target) []imageOptional {
	compression, moderation, style := []string{"output_compression"}, []string{"moderation"}, []string{"style"}
	if maker, ok := providerOptionsMaker(t.VendorModel); ok && t.Dialect.ImageOptions == core.DialectProviderOptions {
		compression = []string{"providerOptions", maker, "outputCompression"}
		moderation = []string{"providerOptions", maker, "moderation"}
		style = []string{"providerOptions", maker, "style"}
	}
	return []imageOptional{
		{"output_compression", compression, func() bool { return wire.OutputCompression != nil }, func() { wire.OutputCompression = nil }},
		{"moderation", moderation, func() bool { return wire.Moderation != "" }, func() { wire.Moderation = "" }},
		{"style", style, func() bool { return wire.Style != "" }, func() { wire.Style = "" }},
		{"user", []string{"user"}, func() bool { return wire.User != "" }, func() { wire.User = "" }},
	}
}

// imagePostOptional posts the body build makes to path (imagePost) and gives back the answer, with the optional
// fields left out where they cannot go. First, one a request privacy claim sets is left out: the claim's value is
// sent, never the caller's, and the call is not refused for it. Then, when the host answers 400 or 422 naming an
// optional field the body still holds (imageRefusesOptional), it posts once more without every optional field the
// body holds, the body bobr sent before it passed them on, and gives back that answer. So a host or a model that
// does not take one, such as style on a GPT image model, serves the call as it did then, in whatever form it
// refuses the field. A claim's value is never left out: it is merged into each body built (withClaimDeep).
func (a *Adapter) imagePostOptional(ctx context.Context, t core.Target, path string, opts []imageOptional,
	build func() ([]byte, error)) (int, http.Header, []byte, error) {
	for _, o := range opts {
		if o.held() && claimSets(t.ExtraBody, o.path) {
			o.clear()
		}
	}
	body, err := build()
	if err != nil {
		return 0, nil, nil, err
	}
	status, h, raw, err := a.imagePost(ctx, t, path, body)
	if err != nil || !imageRefusesOptional(status, raw, opts) {
		return status, h, raw, err
	}
	for _, o := range opts {
		o.clear()
	}
	if body, err = build(); err != nil {
		return 0, nil, nil, err
	}
	return a.imagePost(ctx, t, path, body)
}

// imageRefusesOptional reports whether an answer may refuse an optional field of opts the body still holds: its
// status is 400 or 422 and its body names the field, by its OpenAI name or the last element of its path, as a
// whole word in any case. It reads the body as text, whatever its error format: OpenAI's error.param or
// error.message, a string error, a top-level message, or a validator's detail[].loc.
func imageRefusesOptional(status int, raw []byte, opts []imageOptional) bool {
	if status != http.StatusBadRequest && status != http.StatusUnprocessableEntity {
		return false
	}
	text := strings.ToLower(string(raw))
	for _, o := range opts {
		if o.held() && (namesWord(text, strings.ToLower(o.name)) || namesWord(text, strings.ToLower(o.path[len(o.path)-1]))) {
			return true
		}
	}
	return false
}

// claimSets reports whether a privacy claim's body fields hold a value at path: path[0] at the top level, each
// further element a key of the object above it.
func claimSets(extra map[string]json.RawMessage, path []string) bool {
	raw, ok := extra[path[0]]
	for _, k := range path[1:] {
		var obj map[string]json.RawMessage
		if !ok || json.Unmarshal(raw, &obj) != nil {
			return false
		}
		raw, ok = obj[k]
	}
	return ok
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

// imageProviderOptions moves wire's output_format, output_compression, moderation, style, frame_count and
// frame_duration_ms into providerOptions.<maker>, in camelCase as outputFormat, outputCompression, moderation,
// style, frameCount and frameDurationMs, when t's dialect sets image_options provider_options: an AI-SDK gateway
// reads a model maker's own options there and drops them at the top level. It returns the body fields to add (nil
// when the dialect is top_level or none of the six is set). A model that names no maker is unavailable, not sent,
// so the route tries its next vendor; Image has already left out the optional fields (imageOptional) on such a
// model, as before bobr passed them on, so only the others refuse the call.
func imageProviderOptions(t core.Target, wire *imageRequest) (map[string]json.RawMessage, error) {
	if t.Dialect.ImageOptions != core.DialectProviderOptions || (wire.OutputFormat == "" && wire.OutputCompression == nil &&
		wire.Moderation == "" && wire.Style == "" && wire.FrameCount <= 0 && wire.FrameDurationMs <= 0) {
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
	if wire.OutputCompression != nil {
		o["outputCompression"] = *wire.OutputCompression
	}
	if wire.Moderation != "" {
		o["moderation"] = wire.Moderation
	}
	if wire.Style != "" {
		o["style"] = wire.Style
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
	wire.OutputFormat, wire.OutputCompression, wire.Moderation, wire.Style = "", nil, "", ""
	wire.FrameCount, wire.FrameDurationMs = 0, 0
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
