// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Ken-Technology/bobr/internal/adapter/base"
	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

func init() {
	core.RegisterAdapter(core.AdapterInfo{Name: "ocrstub", Types: []core.OperationType{core.TypeOCR}})
	core.RegisterAdapter(core.AdapterInfo{Name: "ocrnone", Types: []core.OperationType{core.TypeOCR}})
}

// ocrStub is a test OCR adapter: it records each request and answers what the test set.
type ocrStub struct {
	base.Base
	mu     sync.Mutex
	got    []core.OCRRequest
	answer func(t core.Target) (*core.OCRResponse, error)
}

func (*ocrStub) Name() string { return "ocrstub" }

func (s *ocrStub) OCR(_ context.Context, t core.Target, req *core.OCRRequest) (*core.OCRResponse, error) {
	s.mu.Lock()
	s.got = append(s.got, *req)
	answer := s.answer
	s.mu.Unlock()
	return answer(t)
}

// set sets the answer and forgets the requests seen so far.
func (s *ocrStub) set(answer func(t core.Target) (*core.OCRResponse, error)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.got, s.answer = nil, answer
}

// reset forgets the requests seen so far.
func (s *ocrStub) reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.got = nil
}

func (s *ocrStub) requests() []core.OCRRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.got)
}

// ocrNone is an adapter registered for ocr that serves none of it.
type ocrNone struct{ base.Base }

func (ocrNone) Name() string { return "ocrnone" }

// mediaCapture is the stored capture of a call: its request and its answer, as JSON text.
func mediaCapture(t *testing.T, srv *servertest.Server, callID string) (request, response string) {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/calls/"+callID+"/capture", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("capture %s: %d %s", callID, resp.StatusCode, body)
	}
	var c struct {
		Request  string `json:"request"`
		Response string `json:"response"`
	}
	if err := json.Unmarshal(body, &c); err != nil {
		t.Fatal(err)
	}
	return c.Request, c.Response
}

// mediaList reads the media list of a captured request or answer.
func mediaList(t *testing.T, captured string) []core.CapturedMedia {
	t.Helper()
	var v struct {
		Media []core.CapturedMedia `json:"media"`
	}
	if err := json.Unmarshal([]byte(captured), &v); err != nil {
		t.Fatalf("captured %s: %v", captured, err)
	}
	return v.Media
}

func ocrPages(n int) []core.OCRPage {
	pages := make([]core.OCRPage, n)
	for i := range pages {
		pages[i] = core.OCRPage{Index: i, Markdown: "# Page " + string(rune('A'+i))}
	}
	return pages
}

func TestOCRRoute(t *testing.T) {
	stub := &ocrStub{}
	srv := servertest.Start(t, func(p *api.Parts) {
		p.Adapters["ocrstub"] = stub
		p.Adapters["ocrnone"] = ocrNone{}
		p.MediaMaxBytes = 1 << 20
	})
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	for _, v := range []struct{ name, adapter string }{{"stub-o", "ocrstub"}, {"none-o", "ocrnone"}} {
		srv.MustCLI(t, "vendor", "add", v.name, "--adapter", v.adapter, "--base-url", "http://127.0.0.1:9")
		srv.MustCLI(t, "vendor", "key", "set", v.name, "--value", "k")
	}
	srv.MustCLI(t, "model", "add", "ocr-s", "--type", "ocr", "--tier", "stub-o=ocr-v1")
	srv.MustCLI(t, "price", "set", "ocr-s", "--per-unit", "0.001", "--unit-kind", "page")
	srv.MustCLI(t, "model", "add", "ocr-none", "--type", "ocr", "--tier", "none-o")
	srv.MustCLI(t, "group", "add", "docs")
	srv.MustCLI(t, "op", "add", "doc.read", "--group", "docs", "--type", "ocr", "--model", "ocr-s")

	// The document's URL answers, so a fetch would be seen.
	var fetched atomic.Int32
	docs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fetched.Add(1)
		_, _ = w.Write([]byte("%PDF-1.7"))
	}))
	defer docs.Close()
	docURL := docs.URL + "/files/report.pdf?sig=s3cret"

	call := func(body string) (*http.Response, []byte) {
		t.Helper()
		return srv.Do(t, "POST", "/v1/ocr", body, core.HeaderOperation, "doc.read")
	}

	t.Run("document_url", func(t *testing.T) {
		stub.set(func(core.Target) (*core.OCRResponse, error) {
			pages := ocrPages(3)
			pages[1].Images = json.RawMessage(`[{"id":"img-0","top_left_x":1}]`)
			pages[2].Dimensions = json.RawMessage(`{"dpi":200,"height":10,"width":8}`)
			return &core.OCRResponse{Model: "ocr-v1-2511", Pages: pages, Usage: core.Usage{Units: 3, UnitKind: core.UnitPage}}, nil
		})
		resp, body := call(`{"model":"ocr-s","document":{"type":"document_url","document_url":"` + docURL +
			`","document_name":"report.pdf"},"pages":[0,2],"include_image_base64":true,"id":"ignored"}`)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("ocr: %d %s", resp.StatusCode, body)
		}
		got := stub.requests()
		want := core.OCRRequest{Document: core.OCRDocument{Type: "document_url", DocumentURL: docURL, Name: "report.pdf"},
			Pages: []int{0, 2}, IncludeImageBase64: true}
		if len(got) != 1 || !ocrSameJSON(got[0], want) {
			t.Fatalf("the stub got %+v, want %+v", got, want)
		}
		var out struct {
			Pages []struct {
				Index      int             `json:"index"`
				Markdown   string          `json:"markdown"`
				Images     json.RawMessage `json:"images"`
				Dimensions json.RawMessage `json:"dimensions"`
			} `json:"pages"`
			Model     string `json:"model"`
			UsageInfo struct {
				PagesProcessed int `json:"pages_processed"`
			} `json:"usage_info"`
		}
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatal(err)
		}
		if len(out.Pages) != 3 || out.Model != "ocr-v1-2511" || out.UsageInfo.PagesProcessed != 3 {
			t.Fatalf("answer %s", body)
		}
		if string(out.Pages[0].Images) != "[]" || string(out.Pages[0].Dimensions) != "null" ||
			string(out.Pages[1].Images) != `[{"id":"img-0","top_left_x":1}]` || string(out.Pages[2].Dimensions) != `{"dpi":200,"height":10,"width":8}` ||
			out.Pages[2].Markdown != "# Page C" || out.Pages[2].Index != 2 {
			t.Fatalf("pages %s", body)
		}
		if resp.Header.Get(core.HeaderVendor) != "stub-o" || resp.Header.Get(core.HeaderModel) != "ocr-s" || resp.Header.Get(core.HeaderCost) != "0.003" {
			t.Errorf("headers %v", resp.Header)
		}
		row := oneRow(t, srv, resp)
		if row.Type != core.TypeOCR || row.Usage.Units != 3 || row.Usage.UnitKind != core.UnitPage || row.CostUSD != 0.003 || !row.HasCapture {
			t.Fatalf("row %+v", row)
		}
		req, answer := mediaCapture(t, srv, row.ID)
		if m := mediaList(t, req); len(m) != 1 || m[0] != (core.CapturedMedia{Role: "input", Host: "127.0.0.1"}) {
			t.Errorf("request media %+v", m)
		}
		if strings.Contains(req, "report.pdf?") || strings.Contains(req, "s3cret") || strings.Contains(req, "/files/") {
			t.Errorf("the captured request holds the document URL: %s", req)
		}
		for _, md := range []string{"# Page A", "# Page B", "# Page C"} {
			if !strings.Contains(answer, md) {
				t.Errorf("the captured answer has no %q: %s", md, answer)
			}
		}
		if strings.Contains(answer, "img-0") || mediaList(t, answer) != nil {
			t.Errorf("the captured answer holds page images: %s", answer)
		}
		if n := fetched.Load(); n != 0 {
			t.Errorf("the route fetched the document %d times", n)
		}
	})

	t.Run("image_url", func(t *testing.T) {
		png := []byte("\x89PNG\r\n\x1a\nimage bytes")
		dataURI := "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
		pageImage := []byte("\xff\xd8\xffpage image")
		stub.set(func(core.Target) (*core.OCRResponse, error) {
			pages := ocrPages(1)
			pages[0].Images = json.RawMessage(`[{"id":"img-0","image_base64":"data:image/jpeg;base64,` + base64.StdEncoding.EncodeToString(pageImage) +
				`"},{"id":"img-1","image_base64":"` + base64.StdEncoding.EncodeToString(png) + `"},{"id":"img-2","image_base64":null},` +
				`{"id":"img-3","image_base64":"` + base64.StdEncoding.EncodeToString([]byte("abcdef")) + `!"}]`)
			return &core.OCRResponse{Pages: pages}, nil
		})
		for _, c := range []struct {
			name, image, want string
		}{
			{"a data URI", `"` + dataURI + `"`, dataURI},
			{"an object with a url", `{"url":"https://example.com/a.png","detail":"auto"}`, "https://example.com/a.png"},
		} {
			stub.reset()
			resp, body := call(`{"model":"ocr-s","document":{"type":"image_url","image_url":` + c.image + `}}`)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("%s: %d %s", c.name, resp.StatusCode, body)
			}
			got := stub.requests()
			if len(got) != 1 || got[0].Document.Type != core.OCRImageURL || got[0].Document.ImageURL != c.want || got[0].Document.DocumentURL != "" {
				t.Fatalf("%s: the stub got %+v", c.name, got)
			}
			// No pages processed in the usage: the page count, and the target's vendor model when the vendor names none.
			if v := decode(t, body); at(v, "model") != "ocr-v1" || at(v, "usage_info", "pages_processed") != float64(1) {
				t.Errorf("%s: answer %s", c.name, body)
			}
			row := oneRow(t, srv, resp)
			req, answer := mediaCapture(t, srv, row.ID)
			if c.image[0] == '"' {
				want := core.CapturedMedia{Role: "input", MIME: "image/png", Size: int64(len(png)), SHA256: sha256Hex(png)}
				if m := mediaList(t, req); len(m) != 1 || m[0] != want {
					t.Errorf("%s: request media %+v, want %+v", c.name, m, want)
				}
			} else if m := mediaList(t, req); len(m) != 1 || m[0] != (core.CapturedMedia{Role: "input", Host: "example.com"}) {
				t.Errorf("%s: request media %+v", c.name, m)
			}
			wantOut := []core.CapturedMedia{
				{Role: "output", MIME: "image/jpeg", Size: int64(len(pageImage)), SHA256: sha256Hex(pageImage)},
				{Role: "output", Size: int64(len(png)), SHA256: sha256Hex(png)},
				{Role: "output"}, // broken base64: no size or hash of a partial decode
			}
			if m := mediaList(t, answer); !slices.Equal(m, wantOut) {
				t.Errorf("%s: answer media %+v, want %+v", c.name, m, wantOut)
			}
			for _, captured := range []string{req, answer} {
				if strings.Contains(captured, "base64,") || strings.Contains(captured, base64.StdEncoding.EncodeToString(png)) {
					t.Errorf("%s: the capture holds media bytes: %s", c.name, captured)
				}
			}
		}
	})

	t.Run("a key bound to a tenant", func(t *testing.T) {
		stub.set(func(core.Target) (*core.OCRResponse, error) { return &core.OCRResponse{Pages: ocrPages(1)}, nil })
		acme := tbNewKey(t, srv, acmeKeyBody)
		resp, body := srv.Do(t, "POST", "/v1/ocr", `{"document":{"type":"document_url","document_url":"https://example.com/a.pdf"}}`,
			rolesAs(acme, core.HeaderOperation, "doc.read")...)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("ocr as a bound key: %d %s", resp.StatusCode, body)
		}
		if row := oneRow(t, srv, resp); row.Tenant != "acme" {
			t.Errorf("row %+v", row)
		}
	})

	t.Run("no pages", func(t *testing.T) {
		stub.set(func(core.Target) (*core.OCRResponse, error) {
			return &core.OCRResponse{Pages: []core.OCRPage{}, Usage: core.Usage{Units: 1, UnitKind: core.UnitPage}}, nil
		})
		resp, body := call(`{"document":{"type":"document_url","document_url":"https://example.com/a.pdf"}}`)
		wantOpenAIError(t, resp, body, http.StatusBadGateway, "empty_output", "")
		if !strings.Contains(string(body), "the vendor answered no pages") {
			t.Errorf("message %s", body)
		}
		if row := oneRow(t, srv, resp); row.Status != "error" || row.ErrorKind != core.ErrEmptyOutput || row.CostUSD != 0.001 || row.HasCapture {
			t.Errorf("row %+v", row)
		}
	})

	t.Run("refused bodies", func(t *testing.T) {
		stub.set(func(core.Target) (*core.OCRResponse, error) { return &core.OCRResponse{Pages: ocrPages(1)}, nil })
		const doc = `"document":{"type":"document_url","document_url":"https://example.com/a.pdf"}`
		for _, c := range []struct{ body, msg string }{
			{`[1]`, "the body must be a JSON object"},
			{`{"model":7,` + doc + `}`, "model must be a string"},
			{`{"document":"https://example.com/a.pdf"}`, "document must be an object"},
			{`{"document":{"type":"file","document_url":"https://example.com/a.pdf"}}`, "document.type must be document_url or image_url"},
			{`{"document":{"type":"document_url","document_url":"ftp://x"}}`, "document.document_url must be an http or https URL or a base64 data URI"},
			{`{"document":{"type":"document_url"}}`, "document.document_url must be an http or https URL or a base64 data URI"},
			{`{"document":{"type":"document_url","document_url":"data:application/pdf,plain"}}`,
				"document.document_url must be an http or https URL or a base64 data URI"},
			{`{"document":{"type":"image_url","image_url":{"url":"file:///etc/passwd"}}}`,
				"document.image_url must be an http or https URL or a base64 data URI"},
			{`{"document":{"type":"document_url","document_url":"https://example.com/a.pdf","document_name":"` + strings.Repeat("n", 256) + `"}}`,
				"document.document_name must be a string of at most 255 bytes"},
			{`{` + doc + `,"pages":[1,1]}`, "pages must be an array of distinct page indexes, each 0 or more"},
			{`{` + doc + `,"pages":[-1]}`, "pages must be an array of distinct page indexes, each 0 or more"},
			{`{` + doc + `,"pages":[null]}`, "pages must be an array of distinct page indexes, each 0 or more"},
			{`{` + doc + `,"pages":[` + strings.Repeat("0,", 1000) + `0]}`, "pages may hold at most 1000 indexes"},
			{`{` + doc + `,"include_image_base64":"yes"}`, "include_image_base64 must be true or false"},
			{`{` + doc + `,"document_annotation_format":{"type":"json_schema"}}`,
				"bbox_annotation_format and document_annotation_format are not supported"},
			{`{` + doc + `,"bbox_annotation_format":{"type":"json_schema"}}`,
				"bbox_annotation_format and document_annotation_format are not supported"},
		} {
			resp, body := call(c.body)
			wantOpenAIError(t, resp, body, http.StatusBadRequest, "invalid", c.msg)
			if row := oneRow(t, srv, resp); row.Status != "refused" || row.Type != core.TypeOCR {
				t.Errorf("%s: row %+v", c.body, row)
			}
		}
		if n := len(stub.requests()); n != 0 {
			t.Errorf("the stub was called %d times for refused bodies", n)
		}
		// Ignored fields and an empty pages array are fine.
		resp, body := call(`{` + doc + `,"pages":[],"image_limit":3,"image_min_size":0,"bbox_annotation_format":null}`)
		if resp.StatusCode != http.StatusOK {
			t.Errorf("ignored fields: %d %s", resp.StatusCode, body)
		}
	})

	t.Run("a body over the media limit", func(t *testing.T) {
		big := `{"document":{"type":"document_url","document_url":"data:application/pdf;base64,` + strings.Repeat("A", 2<<20) + `"}}`
		resp, body := call(big)
		wantOpenAIError(t, resp, body, http.StatusRequestEntityTooLarge, "invalid", "the body is larger than 1 MiB")
		if row := oneRow(t, srv, resp); row.Status != "refused" || row.Type != core.TypeOCR {
			t.Errorf("row %+v", row)
		}
	})

	t.Run("an adapter that serves no ocr", func(t *testing.T) {
		resp, body := srv.Do(t, "POST", "/v1/ocr", `{"model":"ocr-none","document":{"type":"document_url","document_url":"https://example.com/a.pdf"}}`)
		wantOpenAIError(t, resp, body, http.StatusBadRequest, "bad_request", "")
		if !strings.Contains(string(body), "cannot serve ocr") {
			t.Errorf("message %s", body)
		}
	})

	// OCR through chat sends a document_url as a document part, which the openai adapter refuses until it maps
	// one (cutover task B14). ocr_bridge_e2e_test.go covers a bridged call that answers.
	t.Run("via chat, a document to an OpenAI-format vendor", func(t *testing.T) {
		resp, body := srv.Do(t, "PUT", "/admin/v1/objects/model/ocr-chat", `{"spec":{"types":["ocr"],"capabilities":{"json_schema":true},
			"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-x","via":"chat"}]}]}}`, core.HeaderReason, "test")
		if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
			t.Fatalf("model ocr-chat: %d %s", resp.StatusCode, body)
		}
		resp, body = srv.Do(t, "POST", "/v1/ocr", `{"model":"ocr-chat","document":{"type":"document_url","document_url":"https://example.com/a.pdf"}}`)
		wantOpenAIError(t, resp, body, http.StatusBadRequest, "bad_request", "")
		if !strings.Contains(string(body), "a document part cannot be sent to an OpenAI-format vendor") {
			t.Errorf("message %s", body)
		}
		if row := oneRow(t, srv, resp); row.Vendor != "fake-a" || row.VendorModel != "small-x" || row.ErrorKind != core.ErrBadRequest {
			t.Errorf("row %+v", row)
		}
	})
}

// ocrSameJSON reports whether a and b marshal to the same JSON.
func ocrSameJSON(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}
