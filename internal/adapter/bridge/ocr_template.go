// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package bridge

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// OCRTemplate names the template below. Change the wording only by adding ocr/v2:
// the version is recorded in each call's facts, so a row says which wording produced it.
const OCRTemplate = "ocr/v1"

// ocrSchemaName is the name of the answer's JSON schema, as the chat request sends it.
const ocrSchemaName = "ocr_pages"

// ocrMaxPages bounds an answer: a bridged answer with more pages is bad_output. It is the most pages a
// request may name.
const ocrMaxPages = core.MaxOCRPages

// ocrSystem is the system text of ocr/v1.
const ocrSystem = "You read documents and images and return their text. " +
	"Return the text of each page as Markdown, in reading order. " +
	"Keep headings, lists and tables; write tables as Markdown tables. " +
	"Write only the text you see: no commentary, no summary, no description of pictures. " +
	"Answer only with JSON that matches the schema: one entry per page, index counted from 0."

// ocrSchema is the JSON schema of the answer: pages, each with an index and its markdown, and no other keys.
// It has no minimum on the index: not every vendor takes one, and readOCRPages checks the index itself.
var ocrSchema = json.RawMessage(`{"type":"object","properties":{"pages":{"type":"array","items":{"type":"object","properties":{"index":{"type":"integer"},"markdown":{"type":"string"}},"required":["index","markdown"],"additionalProperties":false}}},"required":["pages"],"additionalProperties":false}`)

// ocrUserText is the text part after the document. pages is the request's page list, empty for all.
func ocrUserText(pages []int) string {
	if len(pages) == 0 {
		return "Return every page of this document."
	}
	idx := make([]string, len(pages))
	for i, p := range pages {
		idx[i] = strconv.Itoa(p)
	}
	return "Return only these pages, counted from 0: " + strings.Join(idx, ", ") + "."
}

// ocrRequest builds the chat request of ocr/v1 for req to t: the system text, then one user message with the
// document or image part and the text that asks for the pages. The part carries the caller's URL or data URI
// unchanged: bobr fetches nothing, and the chat adapter decides whether its vendor takes the part. Max tokens
// stays 0 (the adapter's default), the temperature is 0 unless the model takes none, and the request has no
// thinking level, tools or stop sequences.
func ocrRequest(t core.Target, req *core.OCRRequest) (*core.Request, error) {
	var doc core.ContentPart
	switch d := req.Document; {
	case d.Type == core.OCRDocumentURL && d.DocumentURL != "":
		doc = core.ContentPart{Type: core.PartDocument, DocumentURL: d.DocumentURL, Filename: d.Name}
	case d.Type == core.OCRImageURL && d.ImageURL != "":
		doc = core.ContentPart{Type: core.PartImage, ImageURL: d.ImageURL}
	default: // the handler refuses these first; this is a backstop
		return nil, &core.VendorError{Kind: core.ErrBadRequest, Message: "bobr: the document type must be document_url or image_url"}
	}
	return &core.Request{
		System:         []core.ContentPart{{Type: core.PartText, Text: ocrSystem}},
		Messages:       []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{doc, {Type: core.PartText, Text: ocrUserText(req.Pages)}}}},
		ResponseFormat: &core.ResponseFormat{Type: "json_schema", Name: ocrSchemaName, Schema: ocrSchema}, // not strict: bobr checks every answer
		Temperature:    temperature(t),
	}, nil
}
