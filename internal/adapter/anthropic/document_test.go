// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package anthropic_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/adapter/anthropic"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

// TestChatSendsDocumentBlocks: a PDF data URI goes as a base64 document block, an https URL as a url one; the
// file name is the block's title and a cache hint its cache_control.
func TestChatSendsDocumentBlocks(t *testing.T) {
	fv := fakevendor.Start(t)
	pdf := strings.Repeat("JVBE", 1100) // over the 4 KiB prefix a breakpoint needs to stay
	req := &core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{
		{Type: core.PartDocument, DocumentURL: "data:application/pdf;base64," + pdf, Filename: "report.pdf",
			Cache: &core.CacheHint{TTLSeconds: 3600}},
		{Type: core.PartDocument, DocumentURL: "https://files.example/terms.pdf"},
		{Type: core.PartText, Text: "Compare them."},
	}}}}
	if _, err := anthropic.New(http.DefaultClient).Chat(context.Background(), anthTarget(fv), req); err != nil {
		t.Fatal(err)
	}
	reqs := fv.Requests()
	if len(reqs) != 1 {
		t.Fatalf("the vendor got %d requests, want 1", len(reqs))
	}
	var body struct {
		Messages []map[string]any `json:"messages"`
	}
	if err := json.Unmarshal(reqs[0].Body, &body); err != nil || len(body.Messages) != 1 {
		t.Fatalf("body = %s (%v)", reqs[0].Body, err)
	}
	anthField(t, body.Messages[0], "content", `[
		{"type": "document", "title": "report.pdf", "cache_control": {"type": "ephemeral", "ttl": "1h"},
		 "source": {"type": "base64", "media_type": "application/pdf", "data": "`+pdf+`"}},
		{"type": "document", "source": {"type": "url", "url": "https://files.example/terms.pdf"}},
		{"type": "text", "text": "Compare them."}]`)
}

// TestChatRefusesOtherDocuments: a document that is neither an https URL nor a base64 PDF data URI is
// bad_request, and nothing is sent.
func TestChatRefusesOtherDocuments(t *testing.T) {
	const notHTTPS = "a document for an Anthropic-format vendor must be an https URL or a base64 PDF data URI"
	const notPDF = "a document data URI for an Anthropic-format vendor must be a base64 PDF (application/pdf)"
	for _, c := range []struct{ name, uri, msg string }{
		{"an http URL", "http://files.example/terms.pdf", notHTTPS},
		{"a gs:// URL", "gs://bucket/terms.pdf", notHTTPS},
		{"no URL", "", notHTTPS},
		{"a data URI that is not base64", "data:application/pdf,%25PDF", notHTTPS},
		{"an image data URI", "data:image/png;base64,iVBORw0K", notPDF},
		{"an empty PDF data URI", "data:application/pdf;base64,", notPDF},
	} {
		t.Run(c.name, func(t *testing.T) {
			fv := fakevendor.Start(t)
			req := &core.Request{Messages: []core.Message{{Role: core.RoleUser,
				Content: []core.ContentPart{{Type: core.PartDocument, DocumentURL: c.uri}}}}}
			resp, err := anthropic.New(http.DefaultClient).Chat(context.Background(), anthTarget(fv), req)
			ve, ok := err.(*core.VendorError)
			if resp != nil || !ok || ve.Kind != core.ErrBadRequest || ve.Message != c.msg {
				t.Errorf("Chat = %v, %v; want bad_request %q", resp, err, c.msg)
			}
			if n := len(fv.Requests()); n != 0 {
				t.Errorf("the vendor got %d requests, want none", n)
			}
		})
	}
}
