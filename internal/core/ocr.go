// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"context"
	"encoding/json"
)

// OCRer is an adapter that reads the text of a document or an image.
type OCRer interface {
	OCR(ctx context.Context, t Target, req *OCRRequest) (*OCRResponse, error)
}

// The document types of an OCR request.
const (
	OCRDocumentURL = "document_url"
	OCRImageURL    = "image_url"
)

// MaxOCRPages is the most page indexes a request may name.
const MaxOCRPages = 1000

// OCRRequest is the canonical OCR request. The model is the target's, never a field here.
type OCRRequest struct {
	Document           OCRDocument `json:"document"`
	Pages              []int       `json:"pages,omitempty"` // 0-based page indexes; empty means all
	IncludeImageBase64 bool        `json:"include_image_base64,omitempty"`
}

// OCRDocument is the document an OCR request reads: a URL or a data URI, sent to the vendor as it is.
type OCRDocument struct {
	Type        string `json:"type"`                    // "document_url" | "image_url"
	DocumentURL string `json:"document_url,omitempty"`  // a URL or a data URI
	ImageURL    string `json:"image_url,omitempty"`     // a URL or a data URI
	Name        string `json:"document_name,omitempty"` // "" for none
}

// OCRResponse is the canonical OCR answer.
type OCRResponse struct {
	Model string    `json:"model,omitempty"` // the vendor's model, as answered
	Pages []OCRPage `json:"pages"`
	Usage Usage     `json:"usage"`
}

// OCRPage is one page of an OCR answer.
type OCRPage struct {
	Index      int             `json:"index"`
	Markdown   string          `json:"markdown"`
	Images     json.RawMessage `json:"images,omitempty"`     // the vendor's image objects, as sent
	Dimensions json.RawMessage `json:"dimensions,omitempty"` // the vendor's dimensions object, as sent
}
