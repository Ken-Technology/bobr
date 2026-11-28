// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

const ocrImage = "data:image/png;base64,iVBORw0KGgo="

// ocrTwoPages is a valid answer of two pages, in order.
const ocrTwoPages = `{"pages":[{"index":0,"markdown":"# A"},{"index":1,"markdown":"# B"}]}`

// ocrReply is a chat answer with text, usage 300 and 50, and a fact the adapter set.
func ocrReply(text string) *core.Response {
	return &core.Response{VendorModel: "small-x-0601", Content: []core.ContentPart{{Type: core.PartText, Text: text}},
		FinishReason: "stop", Usage: core.Usage{InputTokens: 300, OutputTokens: 50, Facts: map[string]string{core.FactQuality: "high"}}}
}

// ocrImageRequest is an OCR request for one image, given as a data URI.
func ocrImageRequest() *core.OCRRequest {
	return &core.OCRRequest{Document: core.OCRDocument{Type: core.OCRImageURL, ImageURL: ocrImage}}
}

// ocrChatRequest is the chat request ocr/v1 sends for a document part and a user text.
func ocrChatRequest(doc core.ContentPart, user string) *core.Request {
	zero := 0.0
	return &core.Request{
		System:         []core.ContentPart{{Type: core.PartText, Text: ocrSystem}},
		Messages:       []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{doc, {Type: core.PartText, Text: user}}}},
		ResponseFormat: &core.ResponseFormat{Type: "json_schema", Name: "ocr_pages", Schema: ocrSchema},
		Temperature:    &zero,
	}
}

// wantBadOutput checks that err is bad_output with a message that starts "bobr: " and holds want, and that
// out keeps the chat usage with no pages and no units.
func wantBadOutput(t *testing.T, out *core.OCRResponse, err error, want string) {
	t.Helper()
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != core.ErrBadOutput || ve.HTTPStatus != 200 ||
		!strings.HasPrefix(ve.Message, "bobr: ") || !strings.Contains(ve.Message, want) {
		t.Fatalf("err %v, want bad_output holding %q", err, want)
	}
	if out == nil {
		t.Fatal("no response with the bad answer: its usage is lost")
	}
	if u := out.Usage; u.InputTokens != 300 || u.OutputTokens != 50 || u.Units != 0 || u.Facts[core.FactBridge] != OCRTemplate {
		t.Fatalf("usage %+v", u)
	}
	if out.Pages != nil {
		t.Fatalf("pages %+v on a bad answer", out.Pages)
	}
}

func TestBridgeOCRImagePart(t *testing.T) {
	answer := ocrReply(ocrTwoPages)
	fake := &chatFake{resp: answer}
	target := core.Target{Vendor: "fake-a", VendorModel: "small-x", Via: core.TypeChat}
	out, err := OCR(context.Background(), fake, target, ocrImageRequest())
	if err != nil {
		t.Fatal(err)
	}

	// The exact chat request: the system text, the image part with its data URI unchanged, the user text, the
	// ocr_pages schema not strict, temperature 0, and no thinking, max tokens, tools, stop or stream.
	want := ocrChatRequest(core.ContentPart{Type: core.PartImage, ImageURL: ocrImage}, "Return every page of this document.")
	if g, w := mustJSON(t, fake.got), mustJSON(t, want); g != w {
		t.Fatalf("chat request:\n got %s\nwant %s", g, w)
	}
	if fake.target.Vendor != "fake-a" || fake.target.VendorModel != "small-x" {
		t.Fatalf("target %+v", fake.target)
	}
	if !strings.HasPrefix(ocrSystem, "You read documents and images and return their text.") {
		t.Fatalf("system text %q", ocrSystem)
	}

	if len(out.Pages) != 2 || out.Pages[0].Index != 0 || out.Pages[0].Markdown != "# A" || out.Pages[1].Index != 1 || out.Pages[1].Markdown != "# B" {
		t.Fatalf("pages %+v", out.Pages)
	}
	if out.Model != "small-x-0601" {
		t.Fatalf("model %q", out.Model)
	}
	u := out.Usage
	if u.InputTokens != 300 || u.OutputTokens != 50 || u.Units != 2 || u.UnitKind != "page" || u.UnitsCounted ||
		u.Facts[core.FactBridge] != "ocr/v1" || u.Facts[core.FactQuality] != "high" || len(u.Facts) != 2 {
		t.Fatalf("usage %+v", u)
	}
	if _, ok := answer.Usage.Facts[core.FactBridge]; ok {
		t.Fatal("the bridge fact was written into the adapter's facts map")
	}

	// Every other part of the chat usage is kept as it is: cache, reasoning and modality tokens, the vendor's
	// cost, its raw usage and UnitsCounted. Only the units, their kind and the bridge fact are set.
	cost := 0.0042
	full := core.Usage{InputTokens: 300, CacheReadTokens: 40, CacheWriteTokens: 30, CacheWriteLongTokens: 20, ReasoningTokens: 15,
		OutputTokens: 50, VendorCostUSD: &cost, Raw: json.RawMessage(`{"prompt_tokens":390}`), AudioInputTokens: 3,
		ImageInputTokens: 258, AudioOutputTokens: 2, ImageOutputTokens: 1, UnitsCounted: true,
		Facts: map[string]string{core.FactQuality: "high"}}
	answer = ocrReply(ocrTwoPages)
	answer.Usage = full
	if out, err = OCR(context.Background(), &chatFake{resp: answer}, target, ocrImageRequest()); err != nil {
		t.Fatal(err)
	}
	kept := full
	kept.Units, kept.UnitKind = 2, core.UnitPage
	kept.Facts = map[string]string{core.FactQuality: "high", core.FactBridge: OCRTemplate}
	if g, w := mustJSON(t, out.Usage), mustJSON(t, kept); g != w {
		t.Fatalf("usage:\n got %s\nwant %s", g, w)
	}
}

func TestBridgeOCRSchema(t *testing.T) {
	var schema map[string]any
	if err := json.Unmarshal(ocrSchema, &schema); err != nil {
		t.Fatal(err)
	}
	if at(schema, "type") != "object" || mustJSON(t, at(schema, "required")) != `["pages"]` || at(schema, "additionalProperties") != false {
		t.Fatalf("top %s", ocrSchema)
	}
	item := at(schema, "properties", "pages", "items")
	if at(schema, "properties", "pages", "type") != "array" || at(item, "type") != "object" ||
		mustJSON(t, at(item, "required")) != `["index","markdown"]` || at(item, "additionalProperties") != false ||
		at(item, "properties", "index", "type") != "integer" || at(item, "properties", "markdown", "type") != "string" {
		t.Fatalf("page %s", ocrSchema)
	}
	if strings.Contains(string(ocrSchema), "minimum") {
		t.Fatal("the schema has a minimum: not every vendor takes it")
	}
	if OCRTemplate != "ocr/v1" || ocrSchemaName != "ocr_pages" {
		t.Fatalf("template %q schema %q", OCRTemplate, ocrSchemaName)
	}
}

// at walks v by keys through nested objects; nil when a key is missing.
func at(v any, keys ...string) any {
	for _, k := range keys {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[k]
	}
	return v
}

func TestBridgeOCRDocumentPart(t *testing.T) {
	const doc = "https://docs.example.com/files/report.pdf"
	fake := &chatFake{resp: ocrReply(ocrTwoPages)}
	req := &core.OCRRequest{Document: core.OCRDocument{Type: core.OCRDocumentURL, DocumentURL: doc, Name: "report.pdf"}}
	if _, err := OCR(context.Background(), fake, core.Target{Via: core.TypeChat}, req); err != nil {
		t.Fatal(err)
	}
	want := ocrChatRequest(core.ContentPart{Type: core.PartDocument, DocumentURL: doc, Filename: "report.pdf"}, "Return every page of this document.")
	if g, w := mustJSON(t, fake.got), mustJSON(t, want); g != w {
		t.Fatalf("chat request:\n got %s\nwant %s", g, w)
	}
	if p := fake.got.Messages[0].Content[0]; p.ImageURL != "" {
		t.Fatalf("document part %+v has an image URL", p)
	}

	// Without a name, the part has no filename.
	req.Document.Name = ""
	if _, err := OCR(context.Background(), fake, core.Target{Via: core.TypeChat}, req); err != nil {
		t.Fatal(err)
	}
	if p := fake.got.Messages[0].Content[0]; p.Type != core.PartDocument || p.DocumentURL != doc || p.Filename != "" {
		t.Fatalf("document part %+v", p)
	}

	// A document of another type, or with no URL, is bad_request and reaches no vendor.
	for _, d := range []core.OCRDocument{
		{Type: "file_id", DocumentURL: doc},
		{Type: core.OCRDocumentURL},
		{Type: core.OCRImageURL, DocumentURL: doc},
	} {
		fake := &chatFake{resp: ocrReply(ocrTwoPages)}
		out, err := OCR(context.Background(), fake, core.Target{Via: core.TypeChat}, &core.OCRRequest{Document: d})
		var ve *core.VendorError
		if out != nil || !errors.As(err, &ve) || ve.Kind != core.ErrBadRequest ||
			ve.Message != "bobr: the document type must be document_url or image_url" {
			t.Fatalf("%+v: %v, %v", d, out, err)
		}
		if fake.got != nil {
			t.Fatalf("%+v reached the chat adapter", d)
		}
	}
}

func TestBridgeOCRPagesAsked(t *testing.T) {
	if got := ocrUserText([]int{0, 2, 5}); got != "Return only these pages, counted from 0: 0, 2, 5." {
		t.Fatalf("user text %q", got)
	}
	req := ocrImageRequest()
	req.Pages = []int{0, 2}

	fake := &chatFake{resp: ocrReply(`{"pages":[{"index":0,"markdown":"a"},{"index":1,"markdown":"b"}]}`)}
	out, err := OCR(context.Background(), fake, core.Target{Via: core.TypeChat}, req)
	if text := fake.got.Messages[0].Content[1].Text; text != "Return only these pages, counted from 0: 0, 2." {
		t.Fatalf("user text %q", text)
	}
	wantBadOutput(t, out, err, "page index 1 was not asked for")

	fake = &chatFake{resp: ocrReply(`{"pages":[{"index":2,"markdown":"c"},{"index":0,"markdown":"a"}]}`)}
	out, err = OCR(context.Background(), fake, core.Target{Via: core.TypeChat}, req)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Pages) != 2 || out.Pages[0].Index != 0 || out.Pages[1].Index != 2 || out.Usage.Units != 2 {
		t.Fatalf("pages %+v usage %+v", out.Pages, out.Usage)
	}
}

func TestBridgeOCRSortsPages(t *testing.T) {
	// include_image_base64 is ignored: the chat request is the one without it, and no page has images.
	fake := &chatFake{resp: ocrReply(`{"pages":[{"index":2,"markdown":"c"},{"index":0,"markdown":"a"},{"index":1,"markdown":""}]}`)}
	req := ocrImageRequest()
	req.IncludeImageBase64 = true
	out, err := OCR(context.Background(), fake, core.Target{Via: core.TypeChat}, req)
	if err != nil {
		t.Fatal(err)
	}
	want := ocrChatRequest(core.ContentPart{Type: core.PartImage, ImageURL: ocrImage}, "Return every page of this document.")
	if g, w := mustJSON(t, fake.got), mustJSON(t, want); g != w {
		t.Fatalf("chat request with include_image_base64:\n got %s\nwant %s", g, w)
	}
	wantPages := []core.OCRPage{
		{Index: 0, Markdown: "a", Images: json.RawMessage("[]")},
		{Index: 1, Markdown: "", Images: json.RawMessage("[]")},
		{Index: 2, Markdown: "c", Images: json.RawMessage("[]")},
	}
	if g, w := mustJSON(t, out.Pages), mustJSON(t, wantPages); g != w {
		t.Fatalf("pages:\n got %s\nwant %s", g, w)
	}
	for _, p := range out.Pages {
		if string(p.Images) != "[]" || p.Dimensions != nil {
			t.Fatalf("page %d images %q dimensions %q", p.Index, p.Images, p.Dimensions)
		}
	}
	if out.Model != "small-x-0601" || out.Usage.Units != 3 {
		t.Fatalf("model %q units %v", out.Model, out.Usage.Units)
	}
}

func TestBridgeOCRBadAnswer(t *testing.T) {
	var many strings.Builder
	many.WriteString(`{"pages":[`)
	for i := range 1001 {
		if i > 0 {
			many.WriteString(",")
		}
		fmt.Fprintf(&many, `{"index":%d,"markdown":"p"}`, i)
	}
	many.WriteString(`]}`)

	cases := []struct {
		name, text, finish, want string // want "" means the answer passes
	}{
		{"not json", "not json", "", "the model's answer is not the pages JSON: "},
		{"fenced", "```json\n" + ocrTwoPages + "\n```", "", ""},
		{"no text", "  \n ", "", "the model's answer has no text"},
		{"unknown key", `{"pages":[{"index":0,"markdown":"a"}],"page":1}`, "", `the model's answer is not the pages JSON: json: unknown field "page"`},
		{"data after", ocrTwoPages + ` {"pages":[]}`, "", "the model's answer has data after its JSON"},
		{"no pages", `{"pages":[]}`, "", "the model's answer has no pages"},
		{"null pages", `{"pages":null}`, "", "the model's answer has no pages"},
		{"no index", `{"pages":[{"index":0,"markdown":"a"},{"markdown":"b"}]}`, "", "page 1 has no index"},
		{"no markdown", `{"pages":[{"index":0}]}`, "", "page 0 has no markdown"},
		{"index -1", `{"pages":[{"index":-1,"markdown":"a"}]}`, "", "page index -1 is below 0"},
		{"index twice", `{"pages":[{"index":3,"markdown":"a"},{"index":3,"markdown":"b"}]}`, "", "page index 3 appears twice"},
		{"index not an integer", `{"pages":[{"index":1.5,"markdown":"a"}]}`, "", "the model's answer is not the pages JSON: "},
		{"1001 pages", many.String(), "", "the model's answer has more than 1000 pages"},
		{"cut", ocrTwoPages, "length", "the model's answer was cut at its token limit; ask for fewer pages per call"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			answer := ocrReply(c.text)
			if c.finish != "" {
				answer.FinishReason = c.finish
			}
			out, err := OCR(context.Background(), &chatFake{resp: answer}, core.Target{Via: core.TypeChat}, ocrImageRequest())
			if c.want == "" {
				if err != nil || len(out.Pages) != 2 || out.Usage.Units != 2 {
					t.Fatalf("%v: %+v", err, out)
				}
				return
			}
			wantBadOutput(t, out, err, c.want)
		})
	}
}

func TestBridgeOCRChatErrorPassesThrough(t *testing.T) {
	limited := &core.VendorError{Kind: core.ErrRateLimit, HTTPStatus: 429, Message: "slow down"}
	resp := &core.Response{Usage: core.Usage{InputTokens: 10}}
	out, err := OCR(context.Background(), &chatFake{resp: resp, err: limited}, core.Target{Via: core.TypeChat}, ocrImageRequest())
	var ve *core.VendorError
	if err != limited || !errors.As(err, &ve) || ve.Kind != core.ErrRateLimit {
		t.Fatalf("err %v, want the adapter's own", err)
	}
	if out == nil || out.Usage.InputTokens != 10 || out.Usage.OutputTokens != 0 || out.Usage.Units != 0 ||
		out.Usage.Facts[core.FactBridge] != OCRTemplate || out.Pages != nil {
		t.Fatalf("response %+v", out)
	}

	// No response from the adapter gives none.
	out, err = OCR(context.Background(), &chatFake{err: limited}, core.Target{Via: core.TypeChat}, ocrImageRequest())
	if out != nil || err != limited {
		t.Fatalf("%+v, %v", out, err)
	}

	// ErrUnsupported comes back as it is, for the handler to map.
	out, err = OCR(context.Background(), &chatFake{err: core.ErrUnsupported}, core.Target{Via: core.TypeChat}, ocrImageRequest())
	if out != nil || !errors.Is(err, core.ErrUnsupported) {
		t.Fatalf("%+v, %v", out, err)
	}

	// No answer and no error is an error, never a panic.
	out, err = OCR(context.Background(), &chatFake{}, core.Target{Via: core.TypeChat}, ocrImageRequest())
	if out != nil || err == nil {
		t.Fatalf("%+v, %v", out, err)
	}
}

// TestBridgeNoTemperature: on a target whose model takes no temperature, the eval/v1 and ocr/v1 requests carry
// none; every other field stays as it is.
func TestBridgeNoTemperature(t *testing.T) {
	target := core.Target{Vendor: "fake-a", VendorModel: "small-x", Via: core.TypeChat, NoTemperature: true}

	fake := &chatFake{resp: ocrReply(ocrTwoPages)}
	if _, err := OCR(context.Background(), fake, target, ocrImageRequest()); err != nil {
		t.Fatal(err)
	}
	want := ocrChatRequest(core.ContentPart{Type: core.PartImage, ImageURL: ocrImage}, "Return every page of this document.")
	want.Temperature = nil
	if g, w := mustJSON(t, fake.got), mustJSON(t, want); g != w {
		t.Fatalf("ocr chat request:\n got %s\nwant %s", g, w)
	}

	ev := &chatFake{resp: reply(evalAnswer)}
	if _, err := Evaluate(context.Background(), ev, target, evalRequest()); err != nil {
		t.Fatal(err)
	}
	if ev.got.Temperature != nil || ev.got.ResponseFormat == nil || ev.got.ResponseFormat.Type != "json_schema" {
		t.Fatalf("eval chat request %+v", ev.got)
	}
}
