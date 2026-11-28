// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// An OCR call runs through the wired mistral adapter to the fake vendor's mistral format: the document reaches
// the vendor unchanged, and the row is billed per page from the price table.
func TestMistralOCREndToEnd(t *testing.T) {
	fv := fakevendor.Start(t)
	fv.Key = "k-mi"
	srv := servertest.Start(t)
	for _, w := range [][2]string{
		{"/admin/v1/objects/vendor/fake-mi", `{"spec":{"adapter":"mistral","base_url":"` + fv.URL + `","key_ref":"fake-mi"}}`},
		{"/admin/v1/secrets/fake-mi", `{"value":"k-mi"}`},
		{"/admin/v1/objects/model/ocr-x", `{"spec":{"types":["ocr"],"price":{"per_unit":0.001,"unit_kind":"page"},` +
			`"route":[{"vendors":[{"vendor":"fake-mi","vendor_model":"mistral-ocr-latest"}]}]}}`},
		{"/admin/v1/objects/group/support", `{"spec":{}}`},
		{"/admin/v1/objects/operation/doc.read", `{"spec":{"group":"support","type":"ocr","settings":{"model":"ocr-x"}}}`},
	} {
		if resp, body := srv.Do(t, "PUT", w[0], w[1], core.HeaderReason, "test"); resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
			t.Fatalf("PUT %s: %d %s", w[0], resp.StatusCode, body)
		}
	}
	// call makes one OCR call and checks the fake got exactly one request for it: no retry, nothing left over.
	call := func(body string) (*http.Response, []byte) {
		t.Helper()
		seen := len(fv.Requests())
		resp, out := srv.Do(t, "POST", "/v1/ocr", body, core.HeaderOperation, "doc.read")
		if n := len(fv.Requests()) - seen; n != 1 {
			t.Fatalf("the fake got %d requests for one call, want 1", n)
		}
		return resp, out
	}
	// sent is the document the fake got in its last request, after checking the request's path and key.
	sent := func(field string) string {
		t.Helper()
		reqs := fv.Requests()
		last := reqs[len(reqs)-1]
		if last.Method != "POST" || last.Path != "/v1/ocr" || last.Header.Get("Authorization") != "Bearer k-mi" {
			t.Fatalf("the fake got %s %s with Authorization %q", last.Method, last.Path, last.Header.Get("Authorization"))
		}
		var body struct {
			Model    string            `json:"model"`
			Document map[string]string `json:"document"`
		}
		if err := json.Unmarshal(last.Body, &body); err != nil {
			t.Fatalf("the fake got %s: %v", last.Body, err)
		}
		if body.Model != "mistral-ocr-latest" {
			t.Errorf("the fake got model %q", body.Model)
		}
		return body.Document[field]
	}
	type answer struct {
		Pages []struct {
			Index    int    `json:"index"`
			Markdown string `json:"markdown"`
		} `json:"pages"`
		Model     string `json:"model"`
		UsageInfo struct {
			PagesProcessed int `json:"pages_processed"`
		} `json:"usage_info"`
	}

	t.Run("document_url", func(t *testing.T) {
		resp, body := call(`{"model":"any","document":{"type":"document_url","document_url":"https://example.com/deck.pdf"}}`)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("ocr: %d %s", resp.StatusCode, body)
		}
		var out answer
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatal(err)
		}
		if len(out.Pages) != 3 || out.Pages[0].Markdown != "# Page 1" || out.Model != "mistral-ocr-latest" || out.UsageInfo.PagesProcessed != 3 {
			t.Fatalf("answer %s", body)
		}
		if v := resp.Header.Get(core.HeaderVendor); v != "fake-mi" {
			t.Errorf("%s = %q, want fake-mi", core.HeaderVendor, v)
		}
		if got := sent("document_url"); got != "https://example.com/deck.pdf" {
			t.Errorf("the fake got document_url %q", got)
		}
		row := mistralRow(t, srv, resp)
		if row.Type != core.TypeOCR || row.Status != "ok" || row.Vendor != "fake-mi" || row.Usage.Units != 3 ||
			row.Usage.UnitKind != core.UnitPage || row.Usage.UnitsCounted || row.CostUSD != 0.003 || row.CostSource != core.CostPriceTable {
			t.Fatalf("row %+v", row)
		}
	})

	t.Run("image_url", func(t *testing.T) {
		const dataURI = "data:image/png;base64,iVBORw0KGgo="
		resp, body := call(`{"model":"any","document":{"type":"image_url","image_url":"` + dataURI + `"}}`)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("ocr: %d %s", resp.StatusCode, body)
		}
		var out answer
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatal(err)
		}
		if len(out.Pages) != 1 || out.Pages[0].Markdown != "# Page 1" {
			t.Fatalf("answer %s", body)
		}
		if got := sent("image_url"); got != dataURI {
			t.Errorf("the fake got image_url %q, want the data URI unchanged", got)
		}
		if row := mistralRow(t, srv, resp); row.Usage.Units != 1 || row.CostUSD != 0.001 {
			t.Fatalf("row %+v", row)
		}
	})

	t.Run("vendor 503", func(t *testing.T) {
		fv.Script(fakevendor.Reply{Status: http.StatusServiceUnavailable})
		resp, body := call(`{"model":"any","document":{"type":"document_url","document_url":"https://example.com/deck.pdf"}}`)
		if resp.StatusCode == http.StatusOK {
			t.Fatalf("ocr: %d %s, want an error", resp.StatusCode, body)
		}
		row := mistralRow(t, srv, resp)
		if row.Status != "error" || row.ErrorKind != core.ErrServer || row.HTTPStatus != http.StatusServiceUnavailable {
			t.Fatalf("row %+v", row)
		}
	})
}

// mistralRow is the first row of the call resp answered, once the ledger has written it.
func mistralRow(t *testing.T, srv *servertest.Server, resp *http.Response) core.CallRow {
	t.Helper()
	id := resp.Header.Get(core.HeaderCallID)
	if id == "" {
		t.Fatal("no call id header")
	}
	srv.Settle(t)
	rows, _, err := srv.Store.ListCalls(context.Background(), srv.Project, core.CallFilter{CallID: id})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.ID == id {
			return r
		}
	}
	t.Fatalf("no row %s among %+v", id, rows)
	return core.CallRow{}
}
