// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package mistral calls Mistral's OCR API: POST {base_url}/v1/ocr.
//
// The document goes to the vendor as the caller sent it, a URL or a data URI: bobr never fetches it, Mistral
// does. The answer is billed per page.
package mistral

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/Ken-Technology/bobr/internal/adapter/base"
	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	core.RegisterAdapter(core.AdapterInfo{Name: "mistral", Types: []core.OperationType{core.TypeOCR}, Auth: []string{"header"}, KeyHeader: "Authorization"})
}

// maxAnswer is the most of a vendor's answer the adapter reads. A variable so a test can lower it.
var maxAnswer int64 = 100 << 20

// Adapter calls Mistral's OCR API over plain net/http.
type Adapter struct {
	base.Base
	hc *http.Client
}

var (
	_ core.Adapter = (*Adapter)(nil)
	_ core.OCRer   = (*Adapter)(nil)
)

// New returns the adapter. hc is the outbound client; it carries no overall timeout: each call's context holds
// its deadline.
func New(hc *http.Client) *Adapter {
	if hc == nil {
		hc = http.DefaultClient
	}
	return &Adapter{hc: hc}
}

// Name is "mistral".
func (a *Adapter) Name() string { return "mistral" }

// wireDocument is the document of an OCR request, in Mistral's shape.
type wireDocument struct {
	Type         string `json:"type"`
	DocumentURL  string `json:"document_url,omitempty"`
	DocumentName string `json:"document_name,omitempty"`
	ImageURL     string `json:"image_url,omitempty"`
}

// wireRequest is the body of POST /v1/ocr.
type wireRequest struct {
	Model              string       `json:"model"`
	Document           wireDocument `json:"document"`
	Pages              []int        `json:"pages,omitempty"`
	IncludeImageBase64 bool         `json:"include_image_base64,omitempty"`
}

// wireAnswer is the part of a 2xx answer the adapter reads. Other fields are ignored: Mistral adds fields over time.
type wireAnswer struct {
	Model     string          `json:"model"`
	Pages     *[]wirePage     `json:"pages"` // nil: not an OCR answer
	UsageInfo json.RawMessage `json:"usage_info"`
}

// wirePage is one page of an answer.
type wirePage struct {
	Index      int             `json:"index"`
	Markdown   string          `json:"markdown"`
	Images     json.RawMessage `json:"images"`
	Dimensions json.RawMessage `json:"dimensions"`
}

// OCR posts req to t.BaseURL (trailing "/" trimmed) + "/v1/ocr" and reads the pages. Every failure is a
// *core.VendorError.
func (a *Adapter) OCR(ctx context.Context, t core.Target, req *core.OCRRequest) (*core.OCRResponse, error) {
	body, err := encodeRequest(t, req)
	if err != nil {
		return nil, err
	}
	hr, err := newRequest(ctx, t, body)
	if err != nil {
		return nil, err
	}
	resp, err := a.hc.Do(hr)
	if err != nil {
		return nil, transportError(ctx, err, false)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer+1))
	if err != nil {
		return nil, transportError(ctx, err, true)
	}
	if int64(len(raw)) > maxAnswer {
		return nil, &core.VendorError{Kind: core.ErrBadOutput, HTTPStatus: resp.StatusCode, Message: "the vendor's answer is larger than 100 MiB"}
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, classify(resp.StatusCode, resp.Header, raw)
	}
	return decodeAnswer(resp.StatusCode, raw)
}

// encodeRequest is the body of POST /v1/ocr, with only the fields that are set. A document type Mistral does
// not take is refused before any request.
func encodeRequest(t core.Target, req *core.OCRRequest) ([]byte, error) {
	in := wireRequest{Model: t.VendorModel, Pages: req.Pages, IncludeImageBase64: req.IncludeImageBase64}
	in.Document.Type = req.Document.Type
	switch req.Document.Type {
	case core.OCRDocumentURL:
		in.Document.DocumentURL, in.Document.DocumentName = req.Document.DocumentURL, req.Document.Name
	case core.OCRImageURL:
		in.Document.ImageURL = req.Document.ImageURL // a string: Mistral takes it bare
	default:
		return nil, &core.VendorError{Kind: core.ErrBadRequest,
			Message: fmt.Sprintf("bobr: mistral takes a document_url or an image_url, got %q", cut(req.Document.Type, 40))}
	}
	body, err := json.Marshal(in)
	if err != nil {
		return nil, &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: the OCR request could not be encoded"}
	}
	return body, nil
}

// newRequest builds the POST of body to t.BaseURL (trailing "/" trimmed) + "/v1/ocr", with the vendor's static
// query sorted by name, then Content-Type, Accept, the vendor key and t.Headers. Its error is a *core.VendorError.
func newRequest(ctx context.Context, t core.Target, body []byte) (*http.Request, error) {
	u := strings.TrimRight(t.BaseURL, "/") + "/v1/ocr"
	if len(t.VendorSpec.Query) > 0 {
		q := url.Values{}
		for k, v := range t.VendorSpec.Query {
			q.Set(k, v)
		}
		u += "?" + q.Encode() // Encode sorts by name
	}
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return nil, &core.VendorError{Kind: core.ErrServer, Message: "bobr: the vendor's base URL is not valid"}
	}
	hr.Header.Set("Content-Type", "application/json")
	hr.Header.Set("Accept", "application/json")
	if t.APIKey != "" {
		if t.KeyHeader != "" {
			hr.Header.Set(t.KeyHeader, t.APIKey)
		} else {
			hr.Header.Set("Authorization", "Bearer "+t.APIKey)
		}
	}
	for k, v := range t.Headers {
		hr.Header.Set(k, v)
	}
	return hr, nil
}

// decodeAnswer reads a 2xx answer: the pages as sent, and the pages billed. A body that is not JSON or has no
// pages array is bad_output.
func decodeAnswer(status int, raw []byte) (*core.OCRResponse, error) {
	var in wireAnswer
	if json.Unmarshal(raw, &in) != nil || in.Pages == nil {
		return nil, &core.VendorError{Kind: core.ErrBadOutput, HTTPStatus: status, Message: "the vendor's answer is not an OCR answer"}
	}
	out := &core.OCRResponse{Model: in.Model, Pages: make([]core.OCRPage, len(*in.Pages))}
	for i, p := range *in.Pages {
		out.Pages[i] = core.OCRPage{Index: p.Index, Markdown: p.Markdown, Images: p.Images, Dimensions: p.Dimensions}
	}
	out.Usage = usage(in.UsageInfo, len(out.Pages))
	return out, nil
}

// maxUsageRaw is the largest usage_info kept in Usage.Raw. A larger one, or one holding \u0000 (which Postgres
// jsonb cannot store), is left out: a row must never fail on what a vendor sent.
const maxUsageRaw = 4 << 10

// usage is the usage of an answer: usage_info.pages_processed pages when it is above 0, else the pages
// returned, counted by bobr. Raw is the usage_info object as sent, when it is at most maxUsageRaw bytes with no
// \u0000; the pages are read from it either way.
func usage(info json.RawMessage, pages int) core.Usage {
	u := core.Usage{UnitKind: core.UnitPage}
	if t := bytes.TrimSpace(info); len(t) > 0 && t[0] == '{' && len(info) <= maxUsageRaw && !bytes.Contains(info, []byte(`\u0000`)) {
		u.Raw = info
	}
	var n struct {
		PagesProcessed float64 `json:"pages_processed"`
	}
	if json.Unmarshal(info, &n) == nil && n.PagesProcessed > 0 {
		u.Units = n.PagesProcessed
		return u
	}
	u.Units, u.UnitsCounted = float64(pages), true
	return u
}
