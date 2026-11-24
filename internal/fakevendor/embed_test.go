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

func embedPostTo(t *testing.T, v *Vendor, path, body string) (int, []byte) {
	t.Helper()
	resp, err := http.Post(v.URL+path, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, b
}

type embedAnswerBody struct {
	Object string `json:"object"`
	Data   []struct {
		Object    string    `json:"object"`
		Index     int       `json:"index"`
		Embedding []float32 `json:"embedding"`
	} `json:"data"`
	Model string `json:"model"`
	Usage struct {
		PromptTokens int `json:"prompt_tokens"`
		TotalTokens  int `json:"total_tokens"`
	} `json:"usage"`
}

func TestEmbeddingsVectors(t *testing.T) {
	v := Start(t)
	status, body := embedPostTo(t, v, "/v1/embeddings", `{"model":"e-1","input":["a","b","c"]}`)
	if status != http.StatusOK {
		t.Fatalf("status %d: %s", status, body)
	}
	var out embedAnswerBody
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	if out.Object != "list" || out.Model != "e-1" || len(out.Data) != 3 || out.Usage.PromptTokens != 12 || out.Usage.TotalTokens != 12 {
		t.Fatalf("answer = %s", body)
	}
	for k, d := range out.Data {
		i := 2 - k // listed in reverse index order
		if d.Object != "embedding" || d.Index != i || len(d.Embedding) != 4 {
			t.Fatalf("data[%d] = %+v", k, d)
		}
		for j, x := range d.Embedding {
			if want := float32(i+1) / float32(j+2); x != want {
				t.Fatalf("data[%d].embedding[%d] = %v, want %v", k, j, x, want)
			}
		}
	}
}

func TestEmbeddingsStringInputAndDimensions(t *testing.T) {
	v := Start(t)
	v.Script(Reply{Usage: &Usage{Prompt: 3}})
	status, body := embedPostTo(t, v, "/v1/embeddings", `{"model":"e-1","input":"one","dimensions":2}`)
	var out embedAnswerBody
	if err := json.Unmarshal(body, &out); err != nil || status != http.StatusOK {
		t.Fatalf("status %d, %v: %s", status, err, body)
	}
	if len(out.Data) != 1 || out.Data[0].Index != 0 || len(out.Data[0].Embedding) != 2 ||
		out.Data[0].Embedding[0] != 0.5 || out.Usage.PromptTokens != 3 {
		t.Fatalf("answer = %s", body)
	}
}

func TestRerankOrderAndTopN(t *testing.T) {
	v := Start(t)
	status, body := embedPostTo(t, v, "/v1/rerank", `{"model":"r-1","query":"q","documents":["aa","a","aaa"],"top_n":2}`)
	if status != http.StatusOK {
		t.Fatalf("status %d: %s", status, body)
	}
	var out struct {
		Results []struct {
			Index          int     `json:"index"`
			RelevanceScore float64 `json:"relevance_score"`
		} `json:"results"`
		Usage struct {
			TotalTokens int `json:"total_tokens"`
		} `json:"usage"`
		Meta struct {
			BilledUnits struct {
				SearchUnits float64 `json:"search_units"`
			} `json:"billed_units"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	if len(out.Results) != 2 || out.Results[0].Index != 2 || out.Results[1].Index != 0 ||
		out.Results[0].RelevanceScore != 0.003 || out.Results[1].RelevanceScore != 0.002 ||
		out.Usage.TotalTokens != 12 || out.Meta.BilledUnits.SearchUnits != 1 {
		t.Fatalf("answer = %s", body)
	}

	// Ties keep the lower index first, and no top_n returns every document.
	_, body = embedPostTo(t, v, "/v1/rerank", `{"model":"r-1","query":"q","documents":["b","a"]}`)
	if err := json.Unmarshal(body, &out); err != nil || len(out.Results) != 2 || out.Results[0].Index != 0 {
		t.Fatalf("%v: %s", err, body)
	}
}

func TestEmbedFail(t *testing.T) {
	for _, path := range []string{"/v1/embeddings", "/v1/rerank"} {
		rec := httptest.NewRecorder()
		formats[path].fail(rec, http.StatusTooManyRequests)
		var e struct {
			Error struct {
				Message string  `json:"message"`
				Type    string  `json:"type"`
				Param   *string `json:"param"`
				Code    *string `json:"code"`
			} `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &e); err != nil {
			t.Fatalf("%s: %v: %s", path, err, rec.Body)
		}
		if rec.Code != http.StatusTooManyRequests || e.Error.Message != "fake vendor error 429" || e.Error.Type != "fake_error" ||
			!strings.Contains(rec.Body.String(), `"param":null`) || !strings.Contains(rec.Body.String(), `"code":null`) {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}

	// A scripted status goes through fail, and a vendor with a key refuses a request without it.
	v := Start(t)
	v.Script(Reply{Status: http.StatusInternalServerError})
	if status, body := embedPostTo(t, v, "/v1/rerank", `{"query":"q","documents":["a"]}`); status != 500 ||
		!strings.Contains(string(body), "fake vendor error 500") {
		t.Fatalf("status %d: %s", status, body)
	}
	keyed := Start(t)
	keyed.Key = "sk-test"
	if status, _ := embedPostTo(t, keyed, "/v1/embeddings", `{"input":"a"}`); status != http.StatusUnauthorized {
		t.Fatalf("no key: status %d", status)
	}
}
