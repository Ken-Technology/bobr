// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// embedSetup registers the slice, then model embed-1 (type embedding, on fake-a, 0.1 USD per million tokens)
// and operation docs.embed on it.
func embedSetup(t *testing.T) (*servertest.Server, *fakevendor.Vendor) {
	t.Helper()
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	srv.MustCLI(t, "model", "add", "embed-1", "--tier", "fake-a", "--type", "embedding", "--price-input", "0.1")
	srv.MustCLI(t, "op", "add", "docs.embed", "--group", "support", "--type", "embedding", "--model", "embed-1")
	return srv, fakeA
}

func embedAttempts(t *testing.T, srv *servertest.Server, callID string) []core.CallRow {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/calls/"+callID, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get call %s: %d %s", callID, resp.StatusCode, body)
	}
	var out struct {
		Attempts []core.CallRow `json:"attempts"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	return out.Attempts
}

// embedDecode reads one base64 embedding the way the OpenAI Python client does.
func embedDecode(t *testing.T, s string) []float32 {
	t.Helper()
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(b)%4 != 0 {
		t.Fatalf("embedding %q: %v", s, err)
	}
	v := make([]float32, len(b)/4)
	for i := range v {
		v[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
	}
	return v
}

func TestEmbeddingsEndToEnd(t *testing.T) {
	srv, fakeA := embedSetup(t)
	resp, body := srv.Do(t, "POST", "/v1/embeddings",
		`{"model":"embed-1","input":["first text","second text"],"encoding_format":"base64"}`,
		core.HeaderOperation, "docs.embed")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-a" {
		t.Fatalf("status %d vendor %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
	}
	var out struct {
		Object string `json:"object"`
		Data   []struct {
			Object    string `json:"object"`
			Index     int    `json:"index"`
			Embedding string `json:"embedding"`
		} `json:"data"`
		Model string `json:"model"`
		Usage struct {
			PromptTokens int `json:"prompt_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	if out.Object != "list" || out.Model != "embed-1" || len(out.Data) != 2 || out.Usage.PromptTokens != 12 {
		t.Fatalf("answer %s", body)
	}
	for i, d := range out.Data {
		v := embedDecode(t, d.Embedding)
		// The fake's element j of input i is (i+1)/(j+2), over 4 dimensions.
		if d.Index != i || d.Object != "embedding" || len(v) != 4 || v[0] != float32(i+1)/2 || v[3] != float32(i+1)/5 {
			t.Fatalf("data[%d] = index %d, vector %v", i, d.Index, v)
		}
	}

	var sent map[string]any
	if err := json.Unmarshal(fakeA.Requests()[0].Body, &sent); err != nil {
		t.Fatal(err)
	}
	if fakeA.Requests()[0].Path != "/v1/embeddings" || sent["encoding_format"] != "float" || sent["model"] != "embed-1" {
		t.Fatalf("fake-a got %s %s", fakeA.Requests()[0].Path, fakeA.Requests()[0].Body)
	}

	rows := embedAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
	if len(rows) != 1 {
		t.Fatalf("attempts = %+v", rows)
	}
	if r := rows[0]; r.Type != core.TypeEmbedding || r.Status != "ok" || r.Operation != "docs.embed" ||
		r.Usage.InputTokens != 12 || r.CostSource != core.CostPriceTable || r.CostUSD <= 0 {
		t.Fatalf("row = %+v", r)
	}
}

// TestEmbeddingsFloatEndToEnd: one string input and no encoding_format answer the vector as numbers, and
// dimensions reaches the vendor.
func TestEmbeddingsFloatEndToEnd(t *testing.T) {
	srv, fakeA := embedSetup(t)
	resp, body := srv.Do(t, "POST", "/v1/embeddings", `{"model":"embed-1","input":"only text","dimensions":2,"user":"u-1"}`,
		core.HeaderOperation, "docs.embed")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	var out struct {
		Data []struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
		Usage struct {
			PromptTokens int `json:"prompt_tokens"`
			TotalTokens  int `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	if len(out.Data) != 1 || out.Data[0].Index != 0 || len(out.Data[0].Embedding) != 2 ||
		out.Data[0].Embedding[0] != 0.5 || out.Usage.PromptTokens != 12 || out.Usage.TotalTokens != 12 {
		t.Fatalf("answer %s", body)
	}
	var sent map[string]any
	if err := json.Unmarshal(fakeA.Requests()[0].Body, &sent); err != nil {
		t.Fatal(err)
	}
	if sent["dimensions"] != float64(2) || len(sent["input"].([]any)) != 1 {
		t.Fatalf("fake-a got %s", fakeA.Requests()[0].Body)
	}
}

// embedRerankSetup registers the slice, then model rank-1 (type rerank, on fake-a, 0.002 USD per request)
// and operation docs.rank on it.
func embedRerankSetup(t *testing.T) (*servertest.Server, *fakevendor.Vendor) {
	t.Helper()
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/model/rank-1",
		`{"spec":{"types":["rerank"],"price":{"per_unit":0.002,"unit_kind":"request"},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"rank-1"}]}]}}`,
		"X-Bobr-Reason", "test")
	if resp.StatusCode >= 300 {
		t.Fatalf("put model rank-1: %d %s", resp.StatusCode, body)
	}
	srv.MustCLI(t, "op", "add", "docs.rank", "--group", "support", "--type", "rerank", "--model", "rank-1")
	return srv, fakeA
}

type embedRerankAnswer struct {
	Results []core.RerankResult `json:"results"`
	Usage   map[string]any      `json:"usage"`
}

func TestRerankEndToEnd(t *testing.T) {
	srv, fakeA := embedRerankSetup(t)
	call := func(body string) (*http.Response, embedRerankAnswer, core.CallRow) {
		t.Helper()
		resp, raw := srv.Do(t, "POST", "/v1/rerank", body, core.HeaderOperation, "docs.rank")
		if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-a" || resp.Header.Get(core.HeaderModel) != "rank-1" {
			t.Fatalf("status %d vendor %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), raw)
		}
		var out embedRerankAnswer
		if err := json.Unmarshal(raw, &out); err != nil || out.Results == nil {
			t.Fatalf("%v: %s", err, raw)
		}
		if _, ok := out.Usage["raw"]; ok {
			t.Fatalf("usage.raw answered: %s", raw)
		}
		rows := embedAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
		if len(rows) != 1 {
			t.Fatalf("attempts = %+v", rows)
		}
		return resp, out, rows[0]
	}

	// The fake scores by length: "aaa" then "aa", cut to top_n 2.
	resp, out, row := call(`{"query":"where is my order","documents":["aa","a","aaa"],"top_n":2}`)
	if len(out.Results) != 2 || out.Results[0] != (core.RerankResult{Index: 2, Score: 0.003}) ||
		out.Results[1] != (core.RerankResult{Index: 0, Score: 0.002}) || out.Usage["units"] != float64(1) {
		t.Fatalf("answer %+v", out)
	}
	if resp.Header.Get(core.HeaderCost) != "0.002" {
		t.Fatalf("%s = %q", core.HeaderCost, resp.Header.Get(core.HeaderCost))
	}
	if row.Type != core.TypeRerank || row.Status != "ok" || row.Operation != "docs.rank" || row.Usage.Units != 1 ||
		row.Usage.InputTokens != 12 || row.CostUSD != 0.002 || row.CostSource != core.CostPriceTable {
		t.Fatalf("row = %+v", row)
	}
	var sent map[string]any
	if err := json.Unmarshal(fakeA.Requests()[0].Body, &sent); err != nil {
		t.Fatal(err)
	}
	if fakeA.Requests()[0].Path != "/v1/rerank" || sent["model"] != "rank-1" || sent["top_n"] != float64(2) {
		t.Fatalf("fake-a got %s %s", fakeA.Requests()[0].Path, fakeA.Requests()[0].Body)
	}

	// A vendor that reports no search units bills the call as one unit.
	fakeA.Script(fakevendor.Reply{Body: `{"results":[{"index":0,"relevance_score":0.9}],"usage":{"total_tokens":8}}`})
	_, out, row = call(`{"query":"where is my order","documents":["aa","a","aaa"]}`)
	if len(out.Results) != 1 || row.Usage.Units != 1 || row.Usage.InputTokens != 8 || row.CostUSD != 0.002 {
		t.Fatalf("answer %+v, row %+v", out, row)
	}

	// A vendor that ignores top_n is cut to it by bobr.
	fakeA.Script(fakevendor.Reply{Body: `{"results":[{"index":1,"relevance_score":0.9},{"index":0,"relevance_score":0.5}]}`})
	_, out, _ = call(`{"query":"where is my order","documents":["aa","a"],"top_n":1}`)
	if len(out.Results) != 1 || out.Results[0].Index != 1 {
		t.Fatalf("answer %+v", out)
	}

	// A 200 bobr cannot serve fails the call, and its row is still priced: the vendor billed it.
	fakeA.Script(fakevendor.Reply{Body: `{"results":[{"index":7,"relevance_score":0.5}]}`})
	resp, raw := srv.Do(t, "POST", "/v1/rerank", `{"query":"where is my order","documents":["aa","a"]}`,
		core.HeaderOperation, "docs.rank")
	var e struct {
		Error struct {
			Code string `json:"code"`
			Kind string `json:"kind"`
		} `json:"error"`
	}
	if resp.StatusCode != http.StatusBadGateway || json.Unmarshal(raw, &e) != nil || e.Error.Code != "vendor_error" ||
		e.Error.Kind != "bad_output" {
		t.Fatalf("status %d: %s", resp.StatusCode, raw)
	}
	rows := embedAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
	if len(rows) != 1 || rows[0].Status != "error" || rows[0].ErrorKind != core.ErrBadOutput || rows[0].Usage.Units != 1 ||
		rows[0].CostUSD != 0.002 || rows[0].CostSource != core.CostPriceTable {
		t.Fatalf("attempts = %+v", rows)
	}
}

// TestEmbeddingVendorErrorEndToEnd: a 200 whose vectors bobr cannot place fails the call in OpenAI's format, and
// its row is still priced with the tokens the vendor billed.
func TestEmbeddingVendorErrorEndToEnd(t *testing.T) {
	srv, fakeA := embedSetup(t)
	fakeA.Script(fakevendor.Reply{Body: `{"data":[{"index":0,"embedding":[0.5]}],"usage":{"prompt_tokens":7,"total_tokens":7}}`})
	resp, body := srv.Do(t, "POST", "/v1/embeddings", `{"model":"embed-1","input":["first text","second text"]}`,
		core.HeaderOperation, "docs.embed")
	var e struct {
		Error struct {
			Message string `json:"message"`
			Type    string `json:"type"`
			Code    string `json:"code"`
		} `json:"error"`
	}
	if resp.StatusCode != http.StatusBadGateway || json.Unmarshal(body, &e) != nil || e.Error.Code != "bad_output" ||
		e.Error.Type != "server_error" || e.Error.Message == "" || resp.Header.Get(core.HeaderCallID) == "" ||
		resp.Header.Get(core.HeaderShouldRetry) != "false" || resp.Header.Get(core.HeaderVendor) != "fake-a" {
		t.Fatalf("status %d headers %v: %s", resp.StatusCode, resp.Header, body)
	}
	rows := embedAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
	if len(rows) != 1 || rows[0].Status != "error" || rows[0].ErrorKind != core.ErrBadOutput || rows[0].Type != core.TypeEmbedding ||
		rows[0].Usage.InputTokens != 7 || rows[0].CostUSD <= 0 || rows[0].CostSource != core.CostPriceTable {
		t.Fatalf("attempts = %+v", rows)
	}
}

// TestEmbeddingWrongTypeEndToEnd: a chat operation on the embeddings route is refused by the resolver.
func TestEmbeddingWrongTypeEndToEnd(t *testing.T) {
	srv, fakeA := embedSetup(t)
	resp, body := srv.Do(t, "POST", "/v1/embeddings", `{"input":"a text"}`, core.HeaderOperation, "support.reply")
	var e struct {
		Error struct {
			Message string `json:"message"`
			Type    string `json:"type"`
			Code    string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &e); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	callID := resp.Header.Get(core.HeaderCallID)
	if resp.StatusCode != http.StatusBadRequest || callID == "" || e.Error.Code != "invalid" || e.Error.Type != "invalid_request_error" ||
		e.Error.Message != "operation support.reply is a chat operation, not embedding" {
		t.Fatalf("status %d call id %q: %s", resp.StatusCode, callID, body)
	}
	if n := len(fakeA.Requests()); n != 0 {
		t.Fatalf("fake-a got %d requests", n)
	}
	rows := embedAttempts(t, srv, callID)
	if len(rows) != 1 || rows[0].Status != "refused" || rows[0].ErrorKind != core.ErrBadRequest {
		t.Fatalf("attempts = %+v", rows)
	}
}

// TestEmbeddingInputValidation: a body bobr refuses answers 400 in OpenAI's format, leaves one refused row of
// type embedding and sends nothing to the vendor.
func TestEmbeddingInputValidation(t *testing.T) {
	srv, fakeA := embedSetup(t)
	cases := []struct{ body, message string }{
		{`{"model":"embed-1","input":[1,2]}`, "send input as text"},
		{`{"model":"embed-1","input":[[1,2]]}`, "send input as text"},
		{`{"model":"embed-1","input":[]}`, "input must be a string or an array of strings"},
		{`{"model":"embed-1","input":""}`, "input must be a string or an array of strings"},
		{`{"model":"embed-1","input":{"a":1}}`, "input must be a string or an array of strings"},
		{`{"model":"embed-1","input":["a",""]}`, "input must be a string or an array of strings"},
		{`{"model":"embed-1"}`, "input must be a string or an array of strings"},
		{`{"model":"embed-1","input":"a","encoding_format":"hex"}`, "encoding_format must be float or base64"},
		{`{"model":"embed-1","input":"a","dimensions":0}`, "dimensions must be an integer from 1 to 65536"},
		{`{"model":"embed-1","input":"a","dimensions":1.5}`, "dimensions must be an integer from 1 to 65536"},
		{`{"model":7,"input":"a"}`, "model must be a string"},
		{`["a"]`, "the body must be a JSON object"},
	}
	for _, c := range cases {
		resp, body := srv.Do(t, "POST", "/v1/embeddings", c.body, core.HeaderOperation, "docs.embed")
		var e struct {
			Error struct {
				Message string `json:"message"`
				Code    string `json:"code"`
			} `json:"error"`
		}
		_ = json.Unmarshal(body, &e)
		callID := resp.Header.Get(core.HeaderCallID)
		if resp.StatusCode != http.StatusBadRequest || callID == "" || e.Error.Code != "invalid" || e.Error.Message != c.message ||
			resp.Header.Get(core.HeaderShouldRetry) != "false" {
			t.Fatalf("%s: status %d call id %q: %s", c.body, resp.StatusCode, callID, body)
		}
		rows := embedAttempts(t, srv, callID)
		if len(rows) != 1 || rows[0].Status != "refused" || rows[0].Type != core.TypeEmbedding {
			t.Fatalf("%s: attempts = %+v", c.body, rows)
		}
	}
	// 2048 texts are taken (the fake answers them); 2049 are not.
	texts := make([]string, 2049)
	for i := range texts {
		texts[i] = "t"
	}
	b, _ := json.Marshal(map[string]any{"input": texts})
	if resp, body := srv.Do(t, "POST", "/v1/embeddings", string(b), core.HeaderOperation, "docs.embed"); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("2049 texts: %d %s", resp.StatusCode, body)
	}
	if n := len(fakeA.Requests()); n != 0 {
		t.Fatalf("fake-a got %d requests", n)
	}
	b, _ = json.Marshal(map[string]any{"input": texts[:2048]})
	if resp, body := srv.Do(t, "POST", "/v1/embeddings", string(b), core.HeaderOperation, "docs.embed"); resp.StatusCode != http.StatusOK {
		t.Fatalf("2048 texts: %d %s", resp.StatusCode, body)
	}
}

// TestRerankValidation: a body bobr refuses answers 400 invalid in the admin format and leaves a refused row of type rerank.
func TestRerankValidation(t *testing.T) {
	srv, fakeA := embedRerankSetup(t)
	cases := []struct{ body, message string }{
		{`{"documents":["a"]}`, "query must be a non-empty string"},
		{`{"query":"","documents":["a"]}`, "query must be a non-empty string"},
		{`{"query":"q"}`, "documents must be a non-empty array of strings"},
		{`{"query":"q","documents":[]}`, "documents must be a non-empty array of strings"},
		{`{"query":"q","documents":["a",1]}`, "documents must be a non-empty array of strings"},
		{`{"query":"q","documents":["a",null]}`, "documents must be a non-empty array of strings"},
		{`{"query":"q","documents":["a"],"top_n":-1}`, "top_n must be an integer of at least 0"},
		{`{"query":"q","documents":["a"],"model":false}`, "model must be a string"},
		{`"q"`, "the body must be a JSON object"},
	}
	for _, c := range cases {
		resp, body := srv.Do(t, "POST", "/v1/rerank", c.body, core.HeaderOperation, "docs.rank")
		var e struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.Unmarshal(body, &e)
		callID := resp.Header.Get(core.HeaderCallID)
		if resp.StatusCode != http.StatusBadRequest || callID == "" || e.Error.Code != "invalid" || e.Error.Message != c.message {
			t.Fatalf("%s: status %d call id %q: %s", c.body, resp.StatusCode, callID, body)
		}
		rows := embedAttempts(t, srv, callID)
		if len(rows) != 1 || rows[0].Status != "refused" || rows[0].Type != core.TypeRerank {
			t.Fatalf("%s: attempts = %+v", c.body, rows)
		}
	}
	if n := len(fakeA.Requests()); n != 0 {
		t.Fatalf("fake-a got %d requests", n)
	}
}

// TestRerankVendorErrorEndToEnd: a vendor that rate limits answers 429 vendor_error with the kind and Retry-After.
func TestRerankVendorErrorEndToEnd(t *testing.T) {
	srv, fakeA := embedRerankSetup(t)
	fakeA.SetDefault(fakevendor.Reply{Status: 429, RetryAfter: "2"})
	resp, body := srv.Do(t, "POST", "/v1/rerank", `{"query":"q","documents":["a","b"]}`, core.HeaderOperation, "docs.rank")
	var e struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Kind    string `json:"kind"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &e); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	if resp.StatusCode != http.StatusTooManyRequests || e.Error.Code != "vendor_error" || e.Error.Kind != "rate_limit" ||
		e.Error.Message == "" || resp.Header.Get("Retry-After") != "2" || resp.Header.Get(core.HeaderShouldRetry) != "false" ||
		resp.Header.Get(core.HeaderVendor) != "fake-a" {
		t.Fatalf("status %d headers %v: %s", resp.StatusCode, resp.Header, body)
	}
	rows := embedAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
	if len(rows) != 1 || rows[0].Status != "error" || rows[0].ErrorKind != core.ErrRateLimit || rows[0].Type != core.TypeRerank {
		t.Fatalf("attempts = %+v", rows)
	}
}

// TestEmbeddingOnAnthropicVendorEndToEnd: an embedding model routed to a vendor on anthropic-any (the anthropic
// adapter, registered for embedding too so the write check lets the model in) fails with an error row and sends
// nothing: bad_request "bobr: vendor fake-b cannot serve embedding".
func TestEmbeddingOnAnthropicVendorEndToEnd(t *testing.T) {
	srv := servertest.Start(t, func(p *api.Parts) { p.Adapters["anthropic-any"] = p.Adapters["anthropic"] })
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	anthropicAny(t, srv)
	srv.MustCLI(t, "model", "add", "embed-2", "--tier", "fake-b", "--type", "embedding")
	srv.MustCLI(t, "op", "add", "docs.embed2", "--group", "support", "--type", "embedding", "--model", "embed-2")
	resp, body := srv.Do(t, "POST", "/v1/embeddings", `{"input":"a text"}`, core.HeaderOperation, "docs.embed2")
	if resp.StatusCode < 400 || resp.Header.Get(core.HeaderCallID) == "" {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	rows := embedAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
	if len(rows) != 1 || rows[0].Status != "error" || rows[0].Vendor != "fake-b" {
		t.Fatalf("attempts = %+v", rows)
	}
	t.Logf("answer %d, row %s %q: %s", resp.StatusCode, rows[0].ErrorKind, rows[0].ErrorMessage, body)
}

// The adapter anthropic-any is registered for embedding and rerank as well as chat, so a model of those types can
// be written on vendor fake-b (the write check refuses them on anthropic) and the call path's own refusal tested.
func init() {
	core.RegisterAdapter(core.AdapterInfo{Name: "anthropic-any",
		Types: []core.OperationType{core.TypeChat, core.TypeEmbedding, core.TypeRerank}})
}

// anthropicAny moves vendor fake-b of the slice to adapter anthropic-any.
func anthropicAny(t *testing.T, srv *servertest.Server) {
	t.Helper()
	put(t, srv, "vendor", "fake-b", `{"adapter":"anthropic-any","base_url":"http://127.0.0.1:9","key_ref":"fake-b"}`)
}

// embedUnsupported is an adapter whose format has neither embeddings nor rerank, as Anthropic's.
type embedUnsupported struct{ core.Adapter }

func (embedUnsupported) Embed(context.Context, core.Target, *core.EmbedRequest) (*core.EmbedResponse, error) {
	return nil, core.ErrUnsupported
}

func (embedUnsupported) Rerank(context.Context, core.Target, *core.RerankRequest) (*core.RerankResponse, error) {
	return nil, core.ErrUnsupported
}

// TestEmbeddingUnsupportedAdapterEndToEnd: an adapter that answers core.ErrUnsupported fails the attempt as
// bad_request, on both routes.
func TestEmbeddingUnsupportedAdapterEndToEnd(t *testing.T) {
	srv := servertest.Start(t, func(p *api.Parts) { p.Adapters["anthropic-any"] = embedUnsupported{} })
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	anthropicAny(t, srv)
	srv.MustCLI(t, "model", "add", "embed-2", "--tier", "fake-b", "--type", "embedding")
	srv.MustCLI(t, "op", "add", "docs.embed2", "--group", "support", "--type", "embedding", "--model", "embed-2")
	srv.MustCLI(t, "model", "add", "rank-2", "--tier", "fake-b", "--type", "rerank")
	srv.MustCLI(t, "op", "add", "docs.rank2", "--group", "support", "--type", "rerank", "--model", "rank-2")
	for _, c := range []struct{ path, body, op, want string }{
		{"/v1/embeddings", `{"input":"a text"}`, "docs.embed2",
			`{"error":{"message":"vendor fake-b: bad_request: bobr: vendor fake-b cannot serve embedding","type":"invalid_request_error","param":null,"code":"bad_request"}}`},
		{"/v1/rerank", `{"query":"q","documents":["a"]}`, "docs.rank2",
			`{"error":{"code":"vendor_error","message":"vendor fake-b: bad_request: bobr: vendor fake-b cannot serve rerank","kind":"bad_request"}}`},
	} {
		resp, body := srv.Do(t, "POST", c.path, c.body, core.HeaderOperation, c.op)
		if resp.StatusCode != http.StatusBadRequest || string(body) != c.want+"\n" {
			t.Fatalf("%s: status %d: %s", c.path, resp.StatusCode, body)
		}
		rows := embedAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
		if len(rows) != 1 || rows[0].Status != "error" || rows[0].ErrorKind != core.ErrBadRequest {
			t.Fatalf("%s: attempts = %+v", c.path, rows)
		}
	}
}

// TestCohereRerankEndToEnd: POST /v2/rerank reads the body as /v1/rerank does, ignores Cohere's other fields,
// and answers in Cohere's v2 shape with the call id as id. Errors use the admin format.
func TestCohereRerankEndToEnd(t *testing.T) {
	srv, _ := embedRerankSetup(t)
	body := `{"model":"rank-1","query":"where is my order","documents":["aa","a","aaa"],"top_n":2,"max_tokens_per_doc":512}`
	resp, raw := srv.Do(t, "POST", "/v2/rerank", body, core.HeaderOperation, "docs.rank")
	callID := resp.Header.Get(core.HeaderCallID)
	if resp.StatusCode != http.StatusOK || callID == "" || resp.Header.Get(core.HeaderVendor) != "fake-a" ||
		resp.Header.Get(core.HeaderModel) != "rank-1" || resp.Header.Get(core.HeaderCost) != "0.002" {
		t.Fatalf("status %d headers %v: %s", resp.StatusCode, resp.Header, raw)
	}
	want := `{"id":"` + callID + `","results":[{"index":2,"relevance_score":0.003},{"index":0,"relevance_score":0.002}],` +
		`"meta":{"billed_units":{"search_units":1}}}`
	if !sameJSON(t, decode(t, raw), want) {
		t.Fatalf("answer %s, want %s", raw, want)
	}
	rows := embedAttempts(t, srv, callID)
	if len(rows) != 1 || rows[0].Status != "ok" || rows[0].Type != core.TypeRerank || rows[0].Operation != "docs.rank" {
		t.Fatalf("attempts = %+v", rows)
	}

	// The same body on /v1/rerank still answers bobr's own shape.
	resp, raw = srv.Do(t, "POST", "/v1/rerank", body, core.HeaderOperation, "docs.rank")
	var out embedRerankAnswer
	if resp.StatusCode != http.StatusOK || json.Unmarshal(raw, &out) != nil || len(out.Results) != 2 ||
		out.Results[0] != (core.RerankResult{Index: 2, Score: 0.003}) || out.Usage["units"] != float64(1) {
		t.Fatalf("/v1/rerank: status %d: %s", resp.StatusCode, raw)
	}

	// A body with no query answers 400 invalid in the admin format, and leaves a refused rerank row.
	resp, raw = srv.Do(t, "POST", "/v2/rerank", `{"documents":["a"],"return_documents":true}`, core.HeaderOperation, "docs.rank")
	wantError(t, resp, raw, http.StatusBadRequest, "invalid", "query must be a non-empty string")
	if rows := embedAttempts(t, srv, resp.Header.Get(core.HeaderCallID)); len(rows) != 1 || rows[0].Status != "refused" ||
		rows[0].Type != core.TypeRerank {
		t.Fatalf("refused attempts = %+v", rows)
	}

	// Without a key it answers 401.
	resp, raw = srv.Do(t, "POST", "/v2/rerank", body, core.HeaderOperation, "docs.rank", "Authorization", "")
	wantError(t, resp, raw, http.StatusUnauthorized, "unauthorized", "missing API key")
}

// rerankNoUnits is an adapter whose rerank answer reports no search units.
type rerankNoUnits struct{ core.Adapter }

func (rerankNoUnits) Rerank(context.Context, core.Target, *core.RerankRequest) (*core.RerankResponse, error) {
	return &core.RerankResponse{Results: []core.RerankResult{{Index: 0, Score: 0.5}}}, nil
}

// TestCohereRerankNoUnits: an answer with no search units has an empty meta.
func TestCohereRerankNoUnits(t *testing.T) {
	srv := servertest.Start(t, func(p *api.Parts) { p.Adapters["anthropic-any"] = rerankNoUnits{} })
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	anthropicAny(t, srv)
	srv.MustCLI(t, "model", "add", "rank-2", "--tier", "fake-b", "--type", "rerank")
	srv.MustCLI(t, "op", "add", "docs.rank2", "--group", "support", "--type", "rerank", "--model", "rank-2")
	resp, raw := srv.Do(t, "POST", "/v2/rerank", `{"query":"q","documents":["a"]}`, core.HeaderOperation, "docs.rank2")
	want := `{"id":"` + resp.Header.Get(core.HeaderCallID) + `","results":[{"index":0,"relevance_score":0.5}],"meta":{}}`
	if resp.StatusCode != http.StatusOK || !sameJSON(t, decode(t, raw), want) {
		t.Fatalf("status %d: %s, want %s", resp.StatusCode, raw, want)
	}
}

// TestEmbeddingDimensionsFailOver: a vendor whose vectors are not of the dimensions asked for fails its attempt
// as bad_output, and the call moves to the next vendor.
func TestEmbeddingDimensionsFailOver(t *testing.T) {
	srv, fakeA := embedSetup(t)
	fakeC := fakevendor.Start(t)
	srv.MustCLI(t, "vendor", "add", "fake-c", "--adapter", "openai", "--base-url", fakeC.URL+"/v1")
	srv.MustCLI(t, "vendor", "key", "set", "fake-c", "--value", "sk-fake-c")
	fakeC.Key = "sk-fake-c"
	put(t, srv, "model", "embed-2", `{"types":["embedding"],"price":{"input":0.1},
		"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"embed-2"}]},{"vendors":[{"vendor":"fake-c","vendor_model":"embed-2"}]}]}`)
	srv.MustCLI(t, "op", "add", "docs.embed2", "--group", "support", "--type", "embedding", "--model", "embed-2")
	fakeA.Script(fakevendor.Reply{Body: `{"object":"list","data":[{"object":"embedding","index":0,"embedding":[0.1,0.2,0.3]}],` +
		`"model":"embed-2","usage":{"prompt_tokens":3,"total_tokens":3}}`})

	resp, body := srv.Do(t, "POST", "/v1/embeddings", `{"input":"a text","dimensions":2}`, core.HeaderOperation, "docs.embed2")
	var out struct {
		Data []struct {
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &out) != nil || len(out.Data) != 1 || len(out.Data[0].Embedding) != 2 ||
		resp.Header.Get(core.HeaderVendor) != "fake-c" || resp.Header.Get(core.HeaderFellBack) != "true" {
		t.Fatalf("status %d headers %v: %s", resp.StatusCode, resp.Header, body)
	}
	rows := embedAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
	slices.SortFunc(rows, func(x, y core.CallRow) int { return x.Attempt - y.Attempt })
	if len(rows) != 2 {
		t.Fatalf("attempts = %+v", rows)
	}
	if r := rows[0]; r.Vendor != "fake-a" || r.Status != "error" || r.ErrorKind != core.ErrBadOutput ||
		r.ErrorMessage != "bobr: vendor fake-a returned vectors of 3 numbers, asked for 2" || r.Usage.InputTokens != 3 {
		t.Fatalf("attempt 1 = %+v", r)
	}
	if r := rows[1]; r.Vendor != "fake-c" || r.Status != "ok" {
		t.Fatalf("attempt 2 = %+v", r)
	}
}

// TestEmbeddingVectorsOfDifferentLengths: vectors of different lengths fail the attempt as bad_output, with no
// dimensions asked for.
func TestEmbeddingVectorsOfDifferentLengths(t *testing.T) {
	srv, fakeA := embedSetup(t)
	fakeA.Script(fakevendor.Reply{Body: `{"object":"list","data":[{"object":"embedding","index":0,"embedding":[0.1,0.2,0.3]},` +
		`{"object":"embedding","index":1,"embedding":[0.1,0.2,0.3,0.4]}],"usage":{"prompt_tokens":7,"total_tokens":7}}`})
	resp, body := srv.Do(t, "POST", "/v1/embeddings", `{"model":"embed-1","input":["first text","second text"]}`,
		core.HeaderOperation, "docs.embed")
	var e struct {
		Error struct {
			Message string `json:"message"`
			Code    string `json:"code"`
		} `json:"error"`
	}
	const msg = "bobr: vendor fake-a returned vectors of different lengths"
	if resp.StatusCode != http.StatusBadGateway || json.Unmarshal(body, &e) != nil || e.Error.Code != "bad_output" ||
		!strings.HasSuffix(e.Error.Message, msg) {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	rows := embedAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
	if len(rows) != 1 || rows[0].Vendor != "fake-a" || rows[0].Status != "error" || rows[0].ErrorKind != core.ErrBadOutput ||
		rows[0].ErrorMessage != msg {
		t.Fatalf("attempts = %+v", rows)
	}
}
