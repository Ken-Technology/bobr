// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/Ken-Technology/bobr/internal/adapter/bridge"
	"github.com/Ken-Technology/bobr/internal/core"
)

// maxOCRDocumentName is the longest document_name an OCR request may give, in bytes.
const maxOCRDocumentName = 255

// ocr is POST /v1/ocr: Mistral's OCR format in and out, so Mistral's own client works against bobr. The
// document goes to the vendor as the caller sent it, a URL or a data URI: the route fetches nothing.
func (a *API) ocr(w http.ResponseWriter, r *http.Request) {
	body, ok := a.readCallBodyLimit(w, r, FormatOpenAI, core.TypeOCR, a.mediaMaxBytes()) // a data URI can be large
	if !ok {
		return
	}
	in := callInputFrom(r)
	in.Type = core.TypeOCR // first, so a refused body leaves an ocr row
	req, model, err := ocrRequest(body)
	if err != nil {
		a.refuse(w, FormatOpenAI, in, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	var out *core.OCRResponse
	var won core.Target
	in.Model = model
	in.Do = func(ctx context.Context, ad core.Adapter, t core.Target) (core.Usage, error) {
		var resp *core.OCRResponse
		var err error
		if t.Via == core.TypeChat {
			resp, err = bridge.OCR(ctx, ad, t, req)
		} else if o, ok := core.AdapterAs[core.OCRer](ad); ok {
			resp, err = o.OCR(ctx, t, req)
		} else {
			err = core.ErrUnsupported
		}
		if errors.Is(err, core.ErrUnsupported) {
			return core.Usage{}, &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: vendor " + t.Vendor + " cannot serve ocr"}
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
		if len(resp.Pages) == 0 {
			return resp.Usage, &core.VendorError{Kind: core.ErrEmptyOutput, Message: "bobr: the vendor answered no pages"}
		}
		out, won = resp, t
		return resp.Usage, nil
	}
	// adapters: the capture holds the request's parameters and the pages' markdown. The document and each page
	// image are left out of their place, and a descriptor in media stands for each.
	in.Capture = func() (request, response []byte) {
		return ocrCapture(model, req, out, ocrModel(out, won))
	}
	res := a.Call(r.Context(), in)
	setCallHeaders(w, res)
	if res.Err != nil {
		a.writeCallError(w, FormatOpenAI, res)
		return
	}
	answer := ocrResponse{Pages: make([]ocrPage, len(out.Pages)), Model: ocrModel(out, won)}
	for i, p := range out.Pages {
		answer.Pages[i] = ocrPage{Index: p.Index, Markdown: p.Markdown, Images: rawOr(p.Images, "[]"), Dimensions: rawOr(p.Dimensions, "null")}
	}
	answer.UsageInfo.PagesProcessed = len(out.Pages)
	if out.Usage.UnitKind == core.UnitPage && out.Usage.Units > 0 {
		answer.UsageInfo.PagesProcessed = int(out.Usage.Units)
	}
	writeJSON(w, http.StatusOK, answer)
}

// ocrResponse is the 200 body of POST /v1/ocr, in Mistral's shape (OCRCallResponse in api/openapi.yaml).
type ocrResponse struct {
	Pages     []ocrPage    `json:"pages"`
	Model     string       `json:"model"`
	UsageInfo ocrUsageInfo `json:"usage_info"`
}

type ocrPage struct {
	Index      int             `json:"index"`
	Markdown   string          `json:"markdown"`
	Images     json.RawMessage `json:"images"`
	Dimensions json.RawMessage `json:"dimensions"`
}

type ocrUsageInfo struct {
	PagesProcessed int `json:"pages_processed"`
}

// ocrModel is the model an OCR answer names: the vendor's, as it answered, else the target's vendor model.
func ocrModel(out *core.OCRResponse, won core.Target) string {
	if out != nil && out.Model != "" {
		return out.Model
	}
	return won.VendorModel
}

// rawOr is raw when it holds a JSON value other than null, else def.
func rawOr(raw json.RawMessage, def string) json.RawMessage {
	if t := bytes.TrimSpace(raw); len(t) > 0 && !bytes.Equal(t, []byte("null")) && json.Valid(t) {
		return t
	}
	return json.RawMessage(def)
}

// ocrCapture is the capture of an OCR call: the request's parameters with a descriptor for the document, and
// the answer's pages without their images, with a descriptor for each page image that came as base64.
func ocrCapture(model string, req *core.OCRRequest, out *core.OCRResponse, answered string) (request, response []byte) {
	type document struct {
		Type string `json:"type"`
		Name string `json:"document_name,omitempty"`
	}
	src := req.Document.DocumentURL
	if req.Document.Type == core.OCRImageURL {
		src = req.Document.ImageURL
	}
	request, _ = json.Marshal(struct {
		Model              string               `json:"model"`
		Document           document             `json:"document"`
		Pages              []int                `json:"pages,omitempty"`
		IncludeImageBase64 bool                 `json:"include_image_base64,omitempty"`
		Media              []core.CapturedMedia `json:"media,omitempty"`
	}{model, document{req.Document.Type, req.Document.Name}, req.Pages, req.IncludeImageBase64,
		[]core.CapturedMedia{core.DescribeMedia("input", core.MediaInput{URL: src})}})

	type page struct {
		Index      int             `json:"index"`
		Markdown   string          `json:"markdown"`
		Dimensions json.RawMessage `json:"dimensions,omitempty"`
	}
	var pages []page
	var media []core.CapturedMedia
	var usage core.Usage
	if out != nil {
		usage = out.Usage
		usage.Raw = nil // the vendor's own object stays on the row
		pages = make([]page, len(out.Pages))
		for i, p := range out.Pages {
			pages[i] = page{Index: p.Index, Markdown: p.Markdown}
			if d := rawOr(p.Dimensions, "null"); string(d) != "null" {
				pages[i].Dimensions = d
			}
			media = append(media, ocrPageMedia(p.Images)...)
		}
	}
	response, _ = json.Marshal(struct {
		Model string               `json:"model"`
		Pages []page               `json:"pages"`
		Usage core.Usage           `json:"usage"`
		Media []core.CapturedMedia `json:"media,omitempty"`
	}{answered, pages, usage, media})
	return request, response
}

// ocrPageMedia is a descriptor for each image object of a page that holds an image_base64 string: a data URI
// is described as one, anything else as standard base64 bytes (with no size or hash when it does not decode).
func ocrPageMedia(images json.RawMessage) []core.CapturedMedia {
	var objs []map[string]json.RawMessage
	if json.Unmarshal(images, &objs) != nil {
		return nil
	}
	var media []core.CapturedMedia
	for _, obj := range objs {
		var s string
		if raw, ok := embedField(obj, "image_base64"); !ok || json.Unmarshal(raw, &s) != nil || s == "" {
			continue
		}
		if isDataURI(s) {
			media = append(media, core.DescribeMedia("output", core.MediaInput{URL: s}))
			continue
		}
		var m core.MediaInput
		if data, err := base64.StdEncoding.DecodeString(s); err == nil {
			m.Data = data // broken base64 gets no size or hash: they would be of a partial decode
		}
		media = append(media, core.DescribeMedia("output", m))
	}
	return media
}

// isDataURI reports whether s starts with data:, in any case.
func isDataURI(s string) bool {
	return len(s) >= 5 && strings.EqualFold(s[:5], "data:")
}

// ocrSource reports whether s is a document an OCR request may name: an http or https URL with a host, or a
// data URI whose part before its first comma ends with ;base64.
func ocrSource(s string) bool {
	if isDataURI(s) {
		meta, _, found := strings.Cut(s[5:], ",")
		return found && strings.HasSuffix(strings.ToLower(meta), ";base64")
	}
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// ocrRequest reads a Mistral OCR body: the request and the model it names. Fields it does not know are ignored.
// Its error names the field and never quotes the body.
func ocrRequest(body []byte) (*core.OCRRequest, string, error) {
	var top map[string]json.RawMessage
	if json.Unmarshal(body, &top) != nil || top == nil {
		return nil, "", errors.New("the body must be a JSON object")
	}
	var model string
	if raw, ok := embedField(top, "model"); ok && json.Unmarshal(raw, &model) != nil {
		return nil, "", errors.New("model must be a string")
	}
	var doc map[string]json.RawMessage
	if raw, ok := embedField(top, "document"); !ok || json.Unmarshal(raw, &doc) != nil || doc == nil {
		return nil, "", errors.New("document must be an object")
	}
	req := &core.OCRRequest{}
	d := &req.Document
	if raw, ok := embedField(doc, "type"); !ok || json.Unmarshal(raw, &d.Type) != nil ||
		d.Type != core.OCRDocumentURL && d.Type != core.OCRImageURL {
		return nil, "", errors.New("document.type must be document_url or image_url")
	}
	src, ok := embedField(doc, d.Type)
	var s string
	if ok && d.Type == core.OCRImageURL && src[0] == '{' { // Mistral's client sends {"url": ...} or the bare string
		var obj map[string]json.RawMessage
		if json.Unmarshal(src, &obj) == nil {
			src, ok = embedField(obj, "url")
		}
	}
	if !ok || json.Unmarshal(src, &s) != nil || !ocrSource(s) {
		return nil, "", errors.New("document." + d.Type + " must be an http or https URL or a base64 data URI")
	}
	if d.Type == core.OCRDocumentURL {
		d.DocumentURL = s
	} else {
		d.ImageURL = s
	}
	if raw, ok := embedField(doc, "document_name"); ok && (json.Unmarshal(raw, &d.Name) != nil || len(d.Name) > maxOCRDocumentName) {
		return nil, "", errors.New("document.document_name must be a string of at most 255 bytes")
	}
	if raw, ok := embedField(top, "pages"); ok {
		var pages []*int // a null item stays nil, so it is refused
		if json.Unmarshal(raw, &pages) != nil {
			return nil, "", errors.New("pages must be an array of distinct page indexes, each 0 or more")
		}
		if len(pages) > core.MaxOCRPages {
			return nil, "", errors.New("pages may hold at most 1000 indexes")
		}
		seen := make(map[int]bool, len(pages))
		for _, p := range pages {
			if p == nil || *p < 0 || seen[*p] {
				return nil, "", errors.New("pages must be an array of distinct page indexes, each 0 or more")
			}
			seen[*p] = true
			req.Pages = append(req.Pages, *p)
		}
	}
	if raw, ok := embedField(top, "include_image_base64"); ok && json.Unmarshal(raw, &req.IncludeImageBase64) != nil {
		return nil, "", errors.New("include_image_base64 must be true or false")
	}
	if _, bbox := embedField(top, "bbox_annotation_format"); bbox {
		return nil, "", errors.New("bbox_annotation_format and document_annotation_format are not supported")
	}
	if _, docs := embedField(top, "document_annotation_format"); docs {
		return nil, "", errors.New("bbox_annotation_format and document_annotation_format are not supported")
	}
	return req, model, nil
}
