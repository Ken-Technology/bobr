// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// mistralAnswer is the part of an OCR answer or error the tests read.
type mistralAnswer struct {
	Pages []struct {
		Index      int             `json:"index"`
		Markdown   string          `json:"markdown"`
		Images     json.RawMessage `json:"images"`
		Dimensions json.RawMessage `json:"dimensions"`
	} `json:"pages"`
	Model     string `json:"model"`
	UsageInfo struct {
		PagesProcessed int             `json:"pages_processed"`
		DocSizeBytes   json.RawMessage `json:"doc_size_bytes"`
	} `json:"usage_info"`
	Object string `json:"object"`
	Type   string `json:"type"`
}

// mistralPost sends body to the fake's POST /v1/ocr with Authorization: Bearer key and reads the answer.
func mistralPost(t *testing.T, v *Vendor, key, body string) (int, mistralAnswer) {
	t.Helper()
	req, _ := http.NewRequest("POST", v.URL+"/v1/ocr", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out mistralAnswer
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("%d %s: %v", resp.StatusCode, raw, err)
	}
	return resp.StatusCode, out
}

// indexes is the page indexes of an answer, in order.
func (a mistralAnswer) indexes() []int {
	out := []int{}
	for _, p := range a.Pages {
		out = append(out, p.Index)
	}
	return out
}

func TestMistralOCRDocument(t *testing.T) {
	v := Start(t)
	v.Key = "k-mi"
	status, out := mistralPost(t, v, "k-mi",
		`{"model":"mistral-ocr-latest","document":{"type":"document_url","document_url":"https://example.com/deck.pdf"}}`)
	if status != http.StatusOK || len(out.Pages) != 3 || out.Model != "mistral-ocr-latest" || out.UsageInfo.PagesProcessed != 3 ||
		string(out.UsageInfo.DocSizeBytes) != "null" {
		t.Fatalf("%d %+v", status, out)
	}
	for i, p := range out.Pages {
		if p.Index != i || p.Markdown != "# Page "+string(rune('1'+i)) || string(p.Images) != "[]" ||
			string(p.Dimensions) != `{"dpi":200,"height":2200,"width":1700}` {
			t.Errorf("page %d: %+v", i, p)
		}
	}
	reqs := v.Requests()
	if len(reqs) != 1 || reqs[0].Method != "POST" || reqs[0].Path != "/v1/ocr" || reqs[0].Pattern != "POST /v1/ocr" {
		t.Fatalf("requests %+v", reqs)
	}
}

func TestMistralOCRImageAndPages(t *testing.T) {
	v := Start(t)
	v.Key = "k-mi"
	status, out := mistralPost(t, v, "k-mi", `{"model":"m","document":{"type":"image_url","image_url":"data:image/png;base64,iVBORw0KGgo="}}`)
	if status != http.StatusOK || len(out.Pages) != 1 || out.Pages[0].Markdown != "# Page 1" || out.UsageInfo.PagesProcessed != 1 {
		t.Fatalf("image: %d %+v", status, out)
	}
	status, out = mistralPost(t, v, "k-mi", `{"model":"m","document":{"type":"document_url","document_url":"https://example.com/a.pdf"},"pages":[2,0,7]}`)
	if got := out.indexes(); status != http.StatusOK || len(got) != 2 || got[0] != 2 || got[1] != 0 || out.UsageInfo.PagesProcessed != 2 ||
		out.Pages[0].Markdown != "# Page 3" {
		t.Fatalf("pages [2,0,7]: %d %+v", status, out)
	}
}

func TestMistralOCRKeyAndErrors(t *testing.T) {
	v := Start(t)
	v.Key = "k-mi"
	doc := `{"model":"m","document":{"type":"document_url","document_url":"https://example.com/a.pdf"}}`
	if status, _ := mistralPost(t, v, "k-mi", doc); status != http.StatusOK {
		t.Fatalf("Bearer k-mi: %d", status)
	}
	if status, out := mistralPost(t, v, "other", doc); status != http.StatusUnauthorized || out.Object != "error" || out.Type != "invalid_request_error" {
		t.Fatalf("Bearer other: %d %+v", status, out)
	}

	resp, err := http.Post(v.URL+"/_fake/script", "application/json", strings.NewReader(`[{"status":429}]`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("script: %d", resp.StatusCode)
	}
	if status, out := mistralPost(t, v, "k-mi", doc); status != http.StatusTooManyRequests || out.Object != "error" || out.Type != "rate_limited" {
		t.Fatalf("scripted 429: %d %+v", status, out)
	}

	status, out := mistralPost(t, v, "k-mi", `{"model":"m","document":{"type":"file_id","file_id":"f-1"}}`)
	if status != http.StatusBadRequest || out.Object != "error" || out.Type != "invalid_request_error" {
		t.Fatalf("file_id: %d %+v", status, out)
	}
}

func TestMistralFailShape(t *testing.T) {
	for status, typ := range map[int]string{429: "rate_limited", 400: "invalid_request_error", 404: "invalid_request_error", 500: "api_error", 503: "api_error"} {
		rec := httptest.NewRecorder()
		mistralFail(rec, status)
		var got map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		want := map[string]any{"object": "error", "message": http.StatusText(status), "type": typ, "param": nil, "code": nil}
		if rec.Code != status || len(got) != len(want) {
			t.Errorf("%d: %d %v", status, rec.Code, got)
		}
		for k, w := range want {
			if got[k] != w {
				t.Errorf("%d: %s = %v, want %v", status, k, got[k], w)
			}
		}
	}
}
