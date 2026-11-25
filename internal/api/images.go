// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// maxImageBody is the largest image request body: JSON text.
const maxImageBody = 1 << 20

// maxImageField is the longest size, quality, background or output_format an image request may give, in bytes.
const maxImageField = 32

// imageGenerations is POST /v1/images/generations: OpenAI's format in and out. An image the vendor answers by URL
// is passed on as that URL, never fetched.
func (a *API) imageGenerations(w http.ResponseWriter, r *http.Request) {
	body, ok := a.readCallBodyLimit(w, r, FormatOpenAI, core.TypeImage, maxImageBody)
	if !ok {
		return
	}
	in := callInputFrom(r)
	in.Type = core.TypeImage // first, so a refused body leaves an image row
	req, model, err := imageRequest(body)
	if err != nil {
		a.refuse(w, FormatOpenAI, in, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	var out *core.ImageResponse
	in.Model = model
	in.Do = func(ctx context.Context, ad core.Adapter, t core.Target) (core.Usage, error) {
		var resp *core.ImageResponse
		var err error
		if im, ok := core.AdapterAs[core.Imager](ad); ok {
			resp, err = im.Image(ctx, t, req)
		} else {
			err = core.ErrUnsupported
		}
		if errors.Is(err, core.ErrUnsupported) {
			return core.Usage{}, &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: vendor " + t.Vendor + " cannot serve image"}
		}
		if resp == nil {
			if err == nil {
				err = errors.New("the adapter returned no answer") // the pipeline makes it server_error "bobr: ..."
			}
			return core.Usage{}, err
		}
		if err != nil {
			return resp.Usage, err
		}
		if len(resp.Images) == 0 {
			return resp.Usage, &core.VendorError{Kind: core.ErrEmptyOutput, Message: "bobr: the vendor answered no images"}
		}
		for i, im := range resp.Images {
			if im.URL == "" && im.B64JSON == "" {
				return resp.Usage, &core.VendorError{Kind: core.ErrBadOutput,
					Message: "bobr: image " + strconv.Itoa(i+1) + " has no url and no b64_json"}
			}
		}
		out = resp
		return resp.Usage, nil
	}
	var created int64 // the answer's created, set once the call has answered
	createdAt := func() int64 {
		if created == 0 {
			created = out.Created
			if created == 0 {
				created = a.p.Clock.Now().Unix()
			}
		}
		return created
	}
	// adapters: the capture holds the prompt and the parameters, and of the answer a descriptor for each image in
	// place of its bytes or URL.
	in.Capture = func() (request, response []byte) {
		return imageCapture(model, req, out, createdAt())
	}
	res := a.Call(r.Context(), in)
	setCallHeaders(w, res)
	if res.Err != nil {
		a.writeCallError(w, FormatOpenAI, res)
		return
	}
	writeJSON(w, http.StatusOK, imageResponse{Created: createdAt(), Data: out.Images, Usage: imageTokens(out.Usage)})
}

// imageResponse is the 200 body of POST /v1/images/generations, in OpenAI's shape (ImageCallResponse in
// api/openapi.yaml).
type imageResponse struct {
	Created int64            `json:"created"`
	Data    []core.ImageData `json:"data"`
	Usage   *imageUsage      `json:"usage,omitempty"`
}

type imageUsage struct {
	InputTokens  int64 `json:"input_tokens"`
	OutputTokens int64 `json:"output_tokens"`
	TotalTokens  int64 `json:"total_tokens"`
}

// imageTokens is the usage object of an image answer, counted as the vendor counts: input_tokens includes the cache
// reads and writes bobr keeps apart, and output_tokens the reasoning tokens, as the chat answer's usage does. nil
// when the vendor reported no tokens.
func imageTokens(u core.Usage) *imageUsage {
	in := u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens + u.CacheWriteLongTokens
	out := u.OutputTokens + u.ReasoningTokens
	if in <= 0 && out <= 0 {
		return nil
	}
	return &imageUsage{InputTokens: in, OutputTokens: out, TotalTokens: in + out}
}

// imageMIME is the media type of the images a request asks for: image/png when it names no output_format, and
// image/png, image/jpeg or image/webp when it names one of those, in any case. Any other value is caller text,
// so it gives "" (unknown).
func imageMIME(format string) string {
	switch strings.ToLower(format) {
	case "", "png":
		return "image/png"
	case "jpeg", "webp":
		return "image/" + strings.ToLower(format)
	}
	return ""
}

// imageCapture is the capture of an image call: the request with its prompt, and the answer with a descriptor
// for each image. A base64 image is described from its decoded bytes; a URL by its host only.
func imageCapture(model string, req *core.ImageRequest, out *core.ImageResponse, created int64) (request, response []byte) {
	request, _ = json.Marshal(struct {
		Model string `json:"model,omitempty"`
		*core.ImageRequest
	}{model, req})
	mime := imageMIME(req.OutputFormat)
	var revised []string
	var media []core.CapturedMedia
	var usage core.Usage
	if out != nil {
		usage = out.Usage
		usage.Raw = nil // the vendor's own object stays on the row
		for _, im := range out.Images {
			if im.RevisedPrompt != "" {
				revised = append(revised, im.RevisedPrompt)
			}
			if im.B64JSON != "" {
				m := core.MediaInput{MIME: mime}
				if data, err := base64.StdEncoding.DecodeString(im.B64JSON); err == nil {
					m.Data = data // broken base64 gets no size or hash: they would be of a partial decode
				}
				media = append(media, core.DescribeMedia("output", m))
			} else {
				media = append(media, core.DescribeMedia("output", core.MediaInput{URL: im.URL}))
			}
		}
	}
	response, _ = json.Marshal(struct {
		Created        int64                `json:"created"`
		RevisedPrompts []string             `json:"revised_prompts,omitempty"`
		Usage          core.Usage           `json:"usage"`
		Media          []core.CapturedMedia `json:"media,omitempty"`
	}{created, revised, usage, media})
	return request, response
}

// imageRequest reads an OpenAI image generation body: the request and the model it names. Fields it does not
// know (user, style, moderation, output_compression and any other) are ignored. Its error names the field and
// never quotes the body.
func imageRequest(body []byte) (*core.ImageRequest, string, error) {
	var top map[string]json.RawMessage
	if json.Unmarshal(body, &top) != nil || top == nil {
		return nil, "", errors.New("the body must be a JSON object")
	}
	var model string
	if raw, ok := embedField(top, "model"); ok && json.Unmarshal(raw, &model) != nil {
		return nil, "", errors.New("model must be a string")
	}
	req := &core.ImageRequest{}
	if raw, ok := embedField(top, "prompt"); !ok || json.Unmarshal(raw, &req.Prompt) != nil || req.Prompt == "" {
		return nil, "", errors.New("prompt must be a non-empty string")
	}
	if raw, ok := embedField(top, "n"); ok && (json.Unmarshal(raw, &req.N) != nil || req.N < 1 || req.N > core.MaxImages) {
		return nil, "", errors.New("n must be from 1 to 10")
	}
	for _, f := range []struct {
		name string
		dst  *string
	}{{"size", &req.Size}, {"quality", &req.Quality}, {"background", &req.Background}, {"output_format", &req.OutputFormat}} {
		if raw, ok := embedField(top, f.name); ok && (json.Unmarshal(raw, f.dst) != nil || len(*f.dst) > maxImageField) {
			return nil, "", errors.New(f.name + " must be a string of at most 32 bytes")
		}
	}
	if raw, ok := embedField(top, "response_format"); ok &&
		(json.Unmarshal(raw, &req.ResponseFormat) != nil || req.ResponseFormat != "url" && req.ResponseFormat != "b64_json") {
		return nil, "", errors.New("response_format must be url or b64_json")
	}
	var stream bool
	var partial int
	if raw, ok := embedField(top, "stream"); ok && json.Unmarshal(raw, &stream) == nil && stream {
		return nil, "", errors.New("stream is not supported; bobr answers the whole image")
	}
	if raw, ok := embedField(top, "partial_images"); ok && json.Unmarshal(raw, &partial) == nil && partial > 0 {
		return nil, "", errors.New("stream is not supported; bobr answers the whole image")
	}
	return req, model, nil
}
