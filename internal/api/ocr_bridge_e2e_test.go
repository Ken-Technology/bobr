// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/route"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// bridgeOCRImage is a tiny image, sent as a data URI.
const bridgeOCRImage = "data:image/png;base64,iVBORw0KGgo="

// bridgeOCRBody is an OCR request for bridgeOCRImage.
const bridgeOCRBody = `{"model":"any","document":{"type":"image_url","image_url":"` + bridgeOCRImage + `"}}`

// bridgeOCRAnswer is a chat model's pages JSON: two pages.
const bridgeOCRAnswer = `{"pages":[{"index":0,"markdown":"# A"},{"index":1,"markdown":"# B"}]}`

// bridgeOCRSetup registers model ocr-chat (type ocr, json_schema, 1 USD per million input and 2 per million
// output tokens) on the route vendors, and operation doc.chat on ocr-chat in the slice's group support.
func bridgeOCRSetup(t *testing.T, srv *servertest.Server, vendors string) {
	t.Helper()
	put(t, srv, "model", "ocr-chat", `{"types":["ocr"],"capabilities":{"json_schema":true},"price":{"input":1,"output":2},
		"route":[{"vendors":`+vendors+`}]}`)
	srv.MustCLI(t, "op", "add", "doc.chat", "--group", "support", "--type", "ocr", "--model", "ocr-chat")
}

// bridgeOCRCall is the 200 body of POST /v1/ocr, the fields these tests read.
type bridgeOCRCall struct {
	Model string `json:"model"`
	Pages []struct {
		Index      int             `json:"index"`
		Markdown   string          `json:"markdown"`
		Images     json.RawMessage `json:"images"`
		Dimensions json.RawMessage `json:"dimensions"`
	} `json:"pages"`
	UsageInfo struct {
		PagesProcessed int `json:"pages_processed"`
	} `json:"usage_info"`
}

// Acceptance step 19: OCR through a chat model.
func TestBridgeOCREndToEnd(t *testing.T) {
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	bridgeOCRSetup(t, srv, `[{"vendor":"fake-a","vendor_model":"small-x","via":"chat"}]`)

	fakeA.Script(fakevendor.Reply{Text: bridgeOCRAnswer, Usage: &fakevendor.Usage{Prompt: 300, Completion: 50}})
	resp, body := srv.Do(t, "POST", "/v1/ocr", bridgeOCRBody, core.HeaderOperation, "doc.chat")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-a" {
		t.Fatalf("%d vendor %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
	}
	var out bridgeOCRCall
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	if len(out.Pages) != 2 || out.Pages[0].Index != 0 || out.Pages[0].Markdown != "# A" || out.Pages[1].Index != 1 || out.Pages[1].Markdown != "# B" {
		t.Fatalf("pages %s", body)
	}
	if string(out.Pages[0].Images) != "[]" || string(out.Pages[0].Dimensions) != "null" || out.Model != "small-x" || out.UsageInfo.PagesProcessed != 2 {
		t.Fatalf("answer %s", body)
	}

	// The fake got one chat request for small-x: the ocr_pages schema, temperature 0, no thinking field, and the
	// image as an image_url part with the data URI unchanged.
	got := fakeA.Requests()
	if len(got) != 1 || got[0].Path != "/v1/chat/completions" {
		t.Fatalf("fake-a got %+v", got)
	}
	var sent struct {
		Model          string         `json:"model"`
		ResponseFormat map[string]any `json:"response_format"`
		Temperature    *float64       `json:"temperature"`
		Messages       []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(got[0].Body, &sent); err != nil {
		t.Fatal(err)
	}
	if sent.Model != "small-x" || at(sent.ResponseFormat, "type") != "json_schema" ||
		at(sent.ResponseFormat, "json_schema", "name") != "ocr_pages" || at(sent.ResponseFormat, "json_schema", "strict") != false ||
		sent.Temperature == nil || *sent.Temperature != 0 {
		t.Fatalf("fake-a body %s", got[0].Body)
	}
	if strings.Contains(string(got[0].Body), "reasoning_effort") || strings.Contains(string(got[0].Body), "max_tokens") {
		t.Fatalf("a thinking or max tokens field was sent: %s", got[0].Body)
	}
	var user []map[string]any
	for _, m := range sent.Messages {
		if m.Role == "user" {
			if err := json.Unmarshal(m.Content, &user); err != nil {
				t.Fatalf("user content %s: %v", m.Content, err)
			}
		}
	}
	if len(user) != 2 || user[0]["type"] != "image_url" || at(user[0], "image_url", "url") != bridgeOCRImage ||
		user[1]["type"] != "text" || user[1]["text"] != "Return every page of this document." {
		t.Fatalf("user content %+v", user)
	}

	// The row: an ocr call billed by the chat tokens at the model's price (300 x 1 + 50 x 2 per million), with
	// the pages as its units and the bridge fact.
	srv.Settle(t)
	rows := embedAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
	if len(rows) != 1 {
		t.Fatalf("rows %+v", rows)
	}
	if r := rows[0]; r.Type != core.TypeOCR || r.Status != "ok" || r.Vendor != "fake-a" || r.VendorModel != "small-x" ||
		r.Usage.Units != 2 || r.Usage.UnitKind != core.UnitPage || r.Usage.Facts[core.FactBridge] != "ocr/v1" ||
		r.Usage.InputTokens != 300 || r.Usage.OutputTokens != 50 || r.Usage.UnitsCounted ||
		r.CostUSD != 0.0004 || r.CostSource != core.CostPriceTable {
		t.Fatalf("row %+v", r)
	}
}

func TestBridgeOCRBadAnswerFallsBack(t *testing.T) {
	// The route engine with a pick that always draws the first vendor not yet tried, so fake-a goes first.
	srv := servertest.Start(t, func(p *api.Parts) { p.Router = &route.Engine{Gate: p.Gate, Rand: func() float64 { return 0 }} })
	fakeA, fakeC := fakevendor.Start(t), fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	srv.MustCLI(t, "vendor", "add", "fake-c", "--adapter", "openai", "--base-url", fakeC.URL+"/v1")
	srv.MustCLI(t, "vendor", "key", "set", "fake-c", "--value", "sk-fake-c")
	fakeC.Key = "sk-fake-c"
	bridgeOCRSetup(t, srv, `[{"vendor":"fake-a","vendor_model":"small-x","via":"chat"},{"vendor":"fake-c","vendor_model":"small-y","via":"chat"}]`)

	fakeA.Script(fakevendor.Reply{Text: "not json", Usage: &fakevendor.Usage{Prompt: 300, Completion: 50}})
	fakeC.Script(fakevendor.Reply{Text: bridgeOCRAnswer, Usage: &fakevendor.Usage{Prompt: 300, Completion: 50}})
	resp, body := srv.Do(t, "POST", "/v1/ocr", bridgeOCRBody, core.HeaderOperation, "doc.chat")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-c" || resp.Header.Get(core.HeaderFellBack) != "true" {
		t.Fatalf("%d vendor %q fell back %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), resp.Header.Get(core.HeaderFellBack), body)
	}
	var out bridgeOCRCall
	if err := json.Unmarshal(body, &out); err != nil || len(out.Pages) != 2 || out.Pages[1].Markdown != "# B" {
		t.Fatalf("%v: %s", err, body)
	}
	if len(fakeA.Requests()) != 1 || len(fakeC.Requests()) != 1 {
		t.Fatalf("fake-a got %d requests, fake-c %d", len(fakeA.Requests()), len(fakeC.Requests()))
	}

	// The refused attempt's row keeps the tokens fake-a billed, and no pages.
	srv.Settle(t)
	rows := embedAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
	if len(rows) != 2 {
		t.Fatalf("rows %+v", rows)
	}
	if r := rows[0]; r.Vendor != "fake-a" || r.Status != "error" || r.ErrorKind != core.ErrBadOutput ||
		r.Usage.InputTokens != 300 || r.Usage.OutputTokens != 50 || r.Usage.Units != 0 || r.Usage.Facts[core.FactBridge] != "ocr/v1" ||
		r.CostUSD != 0.0004 || !strings.HasPrefix(r.ErrorMessage, "bobr: the model's answer is not the pages JSON") {
		t.Fatalf("fake-a row %+v", r)
	}
	if r := rows[1]; r.Vendor != "fake-c" || r.Status != "ok" || !r.FellBack || r.Usage.Units != 2 ||
		r.Usage.InputTokens != 300 || r.Usage.Facts[core.FactBridge] != "ocr/v1" || r.CostUSD != 0.0004 {
		t.Fatalf("fake-c row %+v", r)
	}
}
