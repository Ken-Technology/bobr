// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"encoding/json"
	"fmt"
	"net/http"
)

func init() {
	addFormat("POST /v1/ocr", format{answer: mistralOCRAnswer, fail: mistralFail})
}

// mistralOCRAnswer writes Mistral's OCR answer: 3 pages for a document_url, 1 for an image_url, or only the
// listed indexes below that count, in the request's order, when the request lists pages. Page i reads
// "# Page <i+1>". Any other document type answers 400.
func mistralOCRAnswer(w http.ResponseWriter, req Request, _ Reply) {
	var in struct {
		Model    string `json:"model"`
		Document struct {
			Type string `json:"type"`
		} `json:"document"`
		Pages []int `json:"pages"`
	}
	_ = json.Unmarshal(req.Body, &in)
	var count int
	switch in.Document.Type {
	case "document_url":
		count = 3
	case "image_url":
		count = 1
	default:
		mistralFail(w, http.StatusBadRequest)
		return
	}
	indexes := in.Pages
	if len(indexes) == 0 {
		indexes = make([]int, count)
		for i := range indexes {
			indexes[i] = i
		}
	}
	type page struct {
		Index      int            `json:"index"`
		Markdown   string         `json:"markdown"`
		Images     []any          `json:"images"`
		Dimensions map[string]int `json:"dimensions"`
	}
	pages := []page{}
	for _, i := range indexes {
		if i >= 0 && i < count {
			pages = append(pages, page{Index: i, Markdown: fmt.Sprintf("# Page %d", i+1), Images: []any{},
				Dimensions: map[string]int{"dpi": 200, "height": 2200, "width": 1700}})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"pages":      pages,
		"model":      in.Model,
		"usage_info": map[string]any{"pages_processed": len(pages), "doc_size_bytes": nil},
	})
}

// mistralFail writes Mistral's error shape: the type is rate_limited for 429, invalid_request_error for another
// 4xx and api_error otherwise.
func mistralFail(w http.ResponseWriter, status int) {
	typ := "api_error"
	switch {
	case status == http.StatusTooManyRequests:
		typ = "rate_limited"
	case status >= 400 && status < 500:
		typ = "invalid_request_error"
	}
	writeJSON(w, status, struct {
		Object  string  `json:"object"`
		Message string  `json:"message"`
		Type    string  `json:"type"`
		Param   *string `json:"param"`
		Code    *string `json:"code"`
	}{"error", http.StatusText(status), typ, nil, nil})
}
