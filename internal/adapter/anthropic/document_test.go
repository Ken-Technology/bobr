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

// TestChatSendsDocumentBlocks: a PDF data URI goes as a base64 document block, its scheme and media type in any
// case, an https URL as a url one; the file name is the block's title and a cache hint its cache_control. Chat
// and ChatStream send the same blocks.
func TestChatSendsDocumentBlocks(t *testing.T) {
	fv := fakevendor.Start(t)
	const pdf = "JVBERi0xLjQK"
	req := &core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{
		{Type: core.PartDocument, DocumentURL: "data:application/pdf;base64," + pdf, Filename: "report.pdf",
			Cache: &core.CacheHint{TTLSeconds: 3600}},
		{Type: core.PartDocument, DocumentURL: "https://files.example/terms.pdf"},
		{Type: core.PartDocument, DocumentURL: "DATA:Application/PDF;name=annex.pdf;BASE64," + pdf},
		{Type: core.PartText, Text: "Compare them."},
	}}}}
	ad := anthropic.New(http.DefaultClient)
	if _, err := ad.Chat(context.Background(), anthTarget(fv), req); err != nil {
		t.Fatal(err)
	}
	st, err := ad.ChatStream(context.Background(), anthTarget(fv), req)
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := st.Next(context.Background()); err != nil {
			break
		}
	}
	_ = st.Close()
	reqs := fv.Requests()
	if len(reqs) != 2 {
		t.Fatalf("the vendor got %d requests, want 2", len(reqs))
	}
	for i, r := range reqs {
		var body struct {
			Messages []map[string]any `json:"messages"`
		}
		if err := json.Unmarshal(r.Body, &body); err != nil || len(body.Messages) != 1 {
			t.Fatalf("request %d: body = %s (%v)", i, r.Body, err)
		}
		anthField(t, body.Messages[0], "content", `[
			{"type": "document", "title": "report.pdf", "cache_control": {"type": "ephemeral", "ttl": "1h"},
			 "source": {"type": "base64", "media_type": "application/pdf", "data": "`+pdf+`"}},
			{"type": "document", "source": {"type": "url", "url": "https://files.example/terms.pdf"}},
			{"type": "document", "source": {"type": "base64", "media_type": "application/pdf", "data": "`+pdf+`"}},
			{"type": "text", "text": "Compare them."}]`)
	}
}

// TestDocumentKeepsCacheHint: a cache hint on a document is kept however few bytes the document takes in the
// body, a URL or a small PDF, since Anthropic counts every page of it at over a thousand tokens.
func TestDocumentKeepsCacheHint(t *testing.T) {
	for name, uri := range map[string]string{
		"a URL":       "https://files.example/terms.pdf",
		"a small PDF": "data:application/pdf;base64," + strings.Repeat("JVBE", 750), // 3,000 bytes of base64
	} {
		t.Run(name, func(t *testing.T) {
			req := &core.Request{Messages: []core.Message{anthUser(
				core.ContentPart{Type: core.PartDocument, DocumentURL: uri, Cache: &core.CacheHint{TTLSeconds: 3600}},
				core.ContentPart{Type: core.PartText, Text: "Summarize it."})}}
			b, err := anthropic.EncodeRequest(req, core.Target{VendorModel: "m"})
			if err != nil {
				t.Fatal(err)
			}
			var body struct {
				Messages []struct {
					Content []map[string]any `json:"content"`
				} `json:"messages"`
			}
			if err := json.Unmarshal(b, &body); err != nil || len(body.Messages) != 1 || len(body.Messages[0].Content) != 2 {
				t.Fatalf("body = %s (%v)", b, err)
			}
			anthField(t, body.Messages[0].Content[0], "cache_control", `{"type": "ephemeral", "ttl": "1h"}`)
		})
	}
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
