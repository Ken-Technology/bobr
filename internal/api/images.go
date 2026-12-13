// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/media"
)

// maxImageBody is the largest image generation body: JSON text. An edit body, which can carry its reference images
// as data URIs, may be as large as the media limit (mediaMaxBytes).
const maxImageBody = 1 << 20

// maxImageField is the longest size, quality, background, output_format, moderation, style or resolution an image
// request may give, in bytes.
const maxImageField = 32

// maxImageUser is the longest user (the caller's end-user id) an image request may give, in bytes.
const maxImageUser = 256

// imageGenerations is POST /v1/images/generations: OpenAI's format in and out. An image the vendor answers by URL
// is passed on as that URL, never fetched.
func (a *API) imageGenerations(w http.ResponseWriter, r *http.Request) { a.imageCall(w, r, false) }

// imageEdits is POST /v1/images/edits: OpenAI's JSON edit body (images as image_url, an optional mask) in, the
// generation answer out. The reference images go to the vendor as sent; bobr never fetches them. An edit is an
// image call like a generation: priced, routed, budgeted and captured the same way.
func (a *API) imageEdits(w http.ResponseWriter, r *http.Request) { a.imageCall(w, r, true) }

// imageCall serves both image routes; edit is true for POST /v1/images/edits.
func (a *API) imageCall(w http.ResponseWriter, r *http.Request, edit bool) {
	limit := int64(maxImageBody)
	if edit {
		limit = a.mediaMaxBytes() // reference images can come as data URIs
		// A multipart edit (OpenAI's older form) is refused before its body, which may be large, is read.
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type"))), "multipart/") {
			in := callInputFrom(r)
			in.Type = core.TypeImage
			a.refuse(w, FormatOpenAI, in, http.StatusBadRequest, "invalid", "send a JSON body: images as image_url")
			return
		}
	}
	body, ok := a.readCallBodyLimit(w, r, FormatOpenAI, core.TypeImage, limit)
	if !ok {
		return
	}
	in := callInputFrom(r)
	in.Type = core.TypeImage // first, so a refused body leaves an image row
	req, model, err := imageRequest(body, edit)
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

// imageResponse is the 200 body of POST /v1/images/generations and POST /v1/images/edits, in OpenAI's shape
// (ImageCallResponse in api/openapi.yaml).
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
// image/png, image/jpeg, image/webp or image/gif when it names one of those, in any case. Any other value is
// caller text, so it gives "" (unknown).
func imageMIME(format string) string {
	switch strings.ToLower(format) {
	case "", "png":
		return "image/png"
	case "jpeg", "webp", "gif":
		return "image/" + strings.ToLower(format)
	}
	return ""
}

// imageCapture is the capture of an image call: the request with its prompt and, in place of each reference image
// and the mask of an edit, an input descriptor (images first, then the mask); and the answer with a descriptor for
// each image. A base64 image is described from its decoded bytes, with the media type the vendor named (a chat
// answer's data URI) or else the one the request asked for (imageMIME); a URL by its host only.
func imageCapture(model string, req *core.ImageRequest, out *core.ImageResponse, created int64) (request, response []byte) {
	c := *req
	c.Images, c.Mask = nil, nil
	var inputs []core.CapturedMedia
	for _, m := range req.Images {
		inputs = append(inputs, core.DescribeMedia("input", m))
	}
	if req.Mask != nil {
		inputs = append(inputs, core.DescribeMedia("input", *req.Mask))
	}
	request, _ = json.Marshal(struct {
		Model string `json:"model,omitempty"`
		*core.ImageRequest
		Media []core.CapturedMedia `json:"media,omitempty"`
	}{model, &c, inputs})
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
				m := core.MediaInput{MIME: cmp.Or(im.MIME, mime)} // the type the vendor named, else the one asked for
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

// imageRequest reads an OpenAI image body: the request and the model it names. Fields it does not know are
// ignored, and so is an edit's style, which OpenAI's edit body does not have. output_compression must be a whole
// number from 0 to 100, user a string of at most maxImageUser bytes, aspect_ratio W:H, and frame_count and
// frame_duration_ms need output_format gif: bobr checks only their shape, each vendor its own ranges. An edit body
// (edit true) must also carry images, 1 to 16 {"image_url": ...} objects, and may carry a mask; a generation body
// may carry neither, so a reference image sent to the wrong route is refused, never dropped. Its error names the
// field and never quotes the body.
func imageRequest(body []byte, edit bool) (*core.ImageRequest, string, error) {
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
	}{{"size", &req.Size}, {"quality", &req.Quality}, {"background", &req.Background}, {"output_format", &req.OutputFormat},
		{"moderation", &req.Moderation}, {"style", &req.Style}} {
		if f.name == "style" && edit {
			continue // OpenAI's edit body has no style: an edit ignores it as any field it does not know
		}
		if raw, ok := embedField(top, f.name); ok && (json.Unmarshal(raw, f.dst) != nil || len(*f.dst) > maxImageField) {
			return nil, "", errors.New(f.name + " must be a string of at most 32 bytes")
		}
	}
	if raw, ok := embedField(top, "user"); ok && (json.Unmarshal(raw, &req.User) != nil || len(req.User) > maxImageUser) {
		return nil, "", errors.New("user must be a string of at most " + strconv.Itoa(maxImageUser) + " bytes")
	}
	if raw, ok := embedField(top, "output_compression"); ok {
		var c int
		if json.Unmarshal(raw, &c) != nil || c < 0 || c > 100 {
			return nil, "", errors.New("output_compression must be a whole number from 0 to 100")
		}
		req.OutputCompression = &c
	}
	if raw, ok := embedField(top, "aspect_ratio"); ok && (json.Unmarshal(raw, &req.AspectRatio) != nil || !aspectRatio(req.AspectRatio)) {
		return nil, "", errors.New("aspect_ratio must be W:H, two whole numbers from 1 to 9999")
	}
	if raw, ok := embedField(top, "resolution"); ok && (json.Unmarshal(raw, &req.Resolution) != nil || len(req.Resolution) > maxImageField) {
		return nil, "", errors.New("resolution must be a string of at most 32 bytes")
	}
	if raw, ok := embedField(top, "frame_count"); ok && (json.Unmarshal(raw, &req.FrameCount) != nil || req.FrameCount < 2 || req.FrameCount > 100) {
		return nil, "", errors.New("frame_count must be from 2 to 100")
	}
	if raw, ok := embedField(top, "frame_duration_ms"); ok &&
		(json.Unmarshal(raw, &req.FrameDurationMs) != nil || req.FrameDurationMs < 1 || req.FrameDurationMs > 60000) {
		return nil, "", errors.New("frame_duration_ms must be from 1 to 60000")
	}
	if (req.FrameCount > 0 || req.FrameDurationMs > 0) && !strings.EqualFold(req.OutputFormat, "gif") {
		return nil, "", errors.New("frame_count and frame_duration_ms need output_format gif")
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
	rawImages, hasImages := embedField(top, "images")
	rawMask, hasMask := embedField(top, "mask")
	if !edit {
		if hasImages || hasMask {
			return nil, "", errors.New("images and mask go to /v1/images/edits")
		}
		return req, model, nil
	}
	var items []json.RawMessage
	if !hasImages || json.Unmarshal(rawImages, &items) != nil || len(items) == 0 || len(items) > core.MaxImageInputs {
		return nil, "", errors.New(`images must be an array of 1 to ` + strconv.Itoa(core.MaxImageInputs) + ` {"image_url": ...} objects`)
	}
	req.Images = make([]core.MediaInput, len(items))
	for i, item := range items {
		m, err := imageInput(item, "images["+strconv.Itoa(i)+"]")
		if err != nil {
			return nil, "", err
		}
		req.Images[i] = m
	}
	if hasMask {
		m, err := imageInput(rawMask, "mask")
		if err != nil {
			return nil, "", err
		}
		req.Mask = &m
	}
	return req, model, nil
}

// aspectRatio reports whether s is W:H, each side 1 to 9999 written with no sign, space or leading zero.
func aspectRatio(s string) bool {
	w, h, ok := strings.Cut(s, ":")
	side := func(v string) bool {
		n, err := strconv.Atoi(v)
		return err == nil && n >= 1 && n <= 9999 && strconv.Itoa(n) == v
	}
	return ok && side(w) && side(h)
}

// imageInput reads one {"image_url": "..."} object of an edit: an absolute http(s) URL with a host and no user
// info, or a base64 data URI of an image/* type that decodes to at least one byte. The string is kept as sent, in
// URL. Any other key (file_id and the rest) is refused. Its error names the field, never the value.
func imageInput(raw json.RawMessage, field string) (core.MediaInput, error) {
	shape := errors.New(field + ` must be {"image_url": "<http(s) URL or data URI>"}`)
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil || len(obj) != 1 {
		return core.MediaInput{}, shape
	}
	var s string
	if v, ok := obj["image_url"]; !ok || json.Unmarshal(v, &s) != nil {
		return core.MediaInput{}, shape
	}
	bad := errors.New(field + ".image_url must be an http(s) URL or a base64 data URI of an image")
	if data, mime, isData, err := media.DataURI(s); isData {
		if err != nil || len(data) == 0 || !strings.HasPrefix(mime, "image/") {
			return core.MediaInput{}, bad
		}
		return core.MediaInput{URL: s}, nil
	}
	u, err := url.Parse(s)
	if err != nil || u.User != nil || u.Hostname() == "" || !strings.EqualFold(u.Scheme, "https") && !strings.EqualFold(u.Scheme, "http") {
		return core.MediaInput{}, bad
	}
	return core.MediaInput{URL: s}, nil
}
