// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package openai_test

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"github.com/Ken-Technology/bobr/internal/adapter/openai"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// TestChatSendsDocumentFileParts: a PDF data URI goes as a file part's file_data, named by the part's file name or
// document.pdf. A data URI with another case or parameters goes as data:application/pdf;base64,<data>.
func TestChatSendsDocumentFileParts(t *testing.T) {
	fv := fakevendor.Start(t)
	const pdf = "data:application/pdf;base64,JVBERi0xLjQK"
	req := &core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{
		{Type: core.PartDocument, DocumentURL: pdf, Filename: "report.pdf"},
		{Type: core.PartDocument, DocumentURL: "DATA:Application/PDF;name=a.pdf;BASE64,JVBERi0xLjQK"},
		{Type: core.PartText, Text: "Compare them."},
	}}}}
	if _, err := openai.New(http.DefaultClient).Chat(context.Background(), target(fv), req); err != nil {
		t.Fatal(err)
	}
	reqs := fv.Requests()
	if len(reqs) != 1 {
		t.Fatalf("the vendor got %d requests, want 1", len(reqs))
	}
	var body struct {
		Messages []struct {
			Content any `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(reqs[0].Body, &body); err != nil || len(body.Messages) != 1 {
		t.Fatalf("body = %s (%v)", reqs[0].Body, err)
	}
	var want any
	if err := json.Unmarshal([]byte(`[
		{"type": "file", "file": {"file_data": "`+pdf+`", "filename": "report.pdf"}},
		{"type": "file", "file": {"file_data": "`+pdf+`", "filename": "document.pdf"}},
		{"type": "text", "text": "Compare them."}]`), &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(body.Messages[0].Content, want) {
		got, _ := json.Marshal(body.Messages[0].Content)
		t.Errorf("content = %s", got)
	}
}

// TestChatRefusesDocumentURL: a document URL, a data URI that is not a base64 PDF, or another format's native
// document block, is bad_request before any request, on Chat and on ChatStream.
func TestChatRefusesDocumentURL(t *testing.T) {
	const notPDF = "bobr: a document data URI for an OpenAI-format vendor must be a base64 PDF (application/pdf)"
	for _, c := range []struct{ name, uri, msg string }{
		{"an https URL", "https://files.example/terms.pdf",
			"bobr: a document URL cannot be sent to an OpenAI-format vendor: send the PDF as a base64 data URI"},
		{"no URL", "", "bobr: a document part with no URL cannot be sent to an OpenAI-format vendor"},
		{"an Anthropic document block", "",
			"bobr: a document in another vendor's format cannot be sent to an OpenAI-format vendor"},
		{"an image data URI", "data:image/png;base64,iVBORw0K", notPDF},
		{"a data URI that is not base64", "data:application/pdf,%25PDF", notPDF},
	} {
		t.Run(c.name, func(t *testing.T) {
			fv := fakevendor.Start(t)
			part := core.ContentPart{Type: core.PartDocument, DocumentURL: c.uri}
			if c.name == "an Anthropic document block" { // as /v1/messages decodes one: the block, no URL
				part.Raw = json.RawMessage(`{"type":"document","source":{"type":"base64","media_type":"application/pdf","data":"JVBERi0xLjQK"}}`)
			}
			req := &core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{part}}}}
			ad := openai.New(http.DefaultClient)
			resp, err := ad.Chat(context.Background(), target(fv), req)
			if ve, ok := err.(*core.VendorError); resp != nil || !ok || ve.Kind != core.ErrBadRequest || ve.Message != c.msg {
				t.Errorf("Chat = %v, %v; want bad_request %q", resp, err, c.msg)
			}
			st, err := ad.ChatStream(context.Background(), target(fv), req)
			if ve, ok := err.(*core.VendorError); st != nil || !ok || ve.Kind != core.ErrBadRequest || ve.Message != c.msg {
				t.Errorf("ChatStream = %v, %v; want bad_request %q", st, err, c.msg)
			}
			if n := len(fv.Requests()); n != 0 {
				t.Errorf("the vendor got %d requests, want none", n)
			}
		})
	}
}
