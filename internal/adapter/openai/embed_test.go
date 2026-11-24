// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package openai_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/adapter/openai"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
)

func embedVendorErr(t *testing.T, err error) *core.VendorError {
	t.Helper()
	var ve *core.VendorError
	if !errors.As(err, &ve) {
		t.Fatalf("error %v (%T) is not a *core.VendorError", err, err)
	}
	return ve
}

func TestEmbedSendsAndReads(t *testing.T) {
	fv := fakevendor.Start(t)
	fv.Key = "sk-fake-a"
	tg := target(fv)
	tg.VendorModel = "embed-v"
	tg.Headers = map[string]string{core.HeaderHop: "1"}
	resp, err := openai.New(http.DefaultClient).Embed(context.Background(), tg, &core.EmbedRequest{Input: []string{"a", "b", "c"}})
	if err != nil {
		t.Fatal(err)
	}
	// The fake lists the vectors in reverse order; the adapter places them by index.
	if len(resp.Vectors) != 3 || resp.Usage.InputTokens != 12 || resp.Usage.OutputTokens != 0 {
		t.Fatalf("response = %+v", resp)
	}
	for i, v := range resp.Vectors {
		if len(v) != 4 || v[0] != float32(i+1)/2 || v[3] != float32(i+1)/5 {
			t.Fatalf("vector %d = %v", i, v)
		}
	}
	if string(resp.Usage.Raw) != `{"prompt_tokens":12,"total_tokens":12}` {
		t.Fatalf("raw usage = %s", resp.Usage.Raw)
	}

	got := fv.Requests()[0]
	if got.Method != "POST" || got.Path != "/v1/embeddings" || got.Header.Get("Authorization") != "Bearer sk-fake-a" ||
		got.Header.Get("Content-Type") != "application/json" || got.Header.Get("Accept") != "application/json" ||
		got.Header.Get(core.HeaderHop) != "1" {
		t.Fatalf("request = %s %s %v", got.Method, got.Path, got.Header)
	}
	var sent map[string]any
	if err := json.Unmarshal(got.Body, &sent); err != nil {
		t.Fatal(err)
	}
	if sent["model"] != "embed-v" || sent["encoding_format"] != "float" || len(sent) != 3 {
		t.Fatalf("sent = %s", got.Body)
	}
	if in, ok := sent["input"].([]any); !ok || len(in) != 3 || in[0] != "a" {
		t.Fatalf("sent = %s", got.Body)
	}
}

func TestEmbedDimensionsAndKeyHeader(t *testing.T) {
	fv := fakevendor.Start(t)
	tg := target(fv)
	tg.KeyHeader = "api-key"
	resp, err := openai.New(http.DefaultClient).Embed(context.Background(), tg, &core.EmbedRequest{Input: []string{"one"}, Dimensions: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Vectors) != 1 || len(resp.Vectors[0]) != 2 {
		t.Fatalf("vectors = %v", resp.Vectors)
	}
	got := fv.Requests()[0]
	var sent map[string]any
	if err := json.Unmarshal(got.Body, &sent); err != nil {
		t.Fatal(err)
	}
	// A single text is still sent as an array.
	if sent["dimensions"] != float64(2) || got.Header.Get("api-key") != "sk-fake-a" || got.Header.Get("Authorization") != "" {
		t.Fatalf("sent %s with headers %v", got.Body, got.Header)
	}
	if in, ok := sent["input"].([]any); !ok || len(in) != 1 {
		t.Fatalf("sent = %s", got.Body)
	}
}

// TestEmbedLargeAnswer: 1200 texts of 3072 dimensions, about 39 MB of JSON from the fake and more than Chat's
// 32 MiB cap, are read, so the usage the vendor billed reaches the row.
func TestEmbedLargeAnswer(t *testing.T) {
	fv := fakevendor.Start(t)
	input := make([]string, 1200)
	for i := range input {
		input[i] = "text"
	}
	resp, err := openai.New(http.DefaultClient).Embed(context.Background(), target(fv),
		&core.EmbedRequest{Input: input, Dimensions: 3072})
	if err != nil {
		t.Fatal(err)
	}
	last := resp.Vectors[len(resp.Vectors)-1]
	if len(resp.Vectors) != 1200 || len(last) != 3072 || last[3071] != float32(1200)/3073 || resp.Usage.InputTokens != 12 {
		t.Fatalf("%d vectors, last of %d dimensions, usage %+v", len(resp.Vectors), len(last), resp.Usage)
	}
}

func TestEmbedFailureKinds(t *testing.T) {
	cases := []struct {
		name    string
		reply   fakevendor.Reply
		timeout time.Duration
		kind    core.ErrorKind
		status  int
		usage   int64 // the usage that comes back with the error; -1 means no response
	}{
		{"rate limit", fakevendor.Reply{Status: 429, RetryAfter: "2"}, 0, core.ErrRateLimit, 429, -1},
		{"server", fakevendor.Reply{Status: 500}, 0, core.ErrServer, 500, -1},
		{"bad request", fakevendor.Reply{Status: 400}, 0, core.ErrBadRequest, 400, -1},
		{"context length message", fakevendor.Reply{Status: 400,
			Body: `{"error":{"message":"This model's maximum context length is 8192 tokens","type":"invalid_request_error"}}`},
			0, core.ErrContextLength, 400, -1},
		{"too long", fakevendor.Reply{Status: 400, Body: `{"error":{"message":"Input is Too Long for this model"}}`}, 0, core.ErrContextLength, 400, -1},
		{"too large", fakevendor.Reply{Status: 413}, 0, core.ErrContextLength, 413, -1},
		{"slow", fakevendor.Reply{Delay: 2 * time.Second}, 100 * time.Millisecond, core.ErrTimeout, 0, -1},
		{"not json", fakevendor.Reply{Body: `not json`}, 0, core.ErrBadOutput, 200, -1},
		{"missing index", fakevendor.Reply{Body: `{"data":[{"index":0,"embedding":[0.5]}],"usage":{"prompt_tokens":7,"total_tokens":7}}`},
			0, core.ErrBadOutput, 200, 7},
		{"index twice", fakevendor.Reply{Body: `{"data":[{"index":1,"embedding":[0.5]},{"index":1,"embedding":[0.5]}],"usage":{"prompt_tokens":7}}`},
			0, core.ErrBadOutput, 200, 7},
		{"index outside", fakevendor.Reply{Body: `{"data":[{"index":0,"embedding":[0.5]},{"index":2,"embedding":[0.5]}],"usage":{"prompt_tokens":7}}`},
			0, core.ErrBadOutput, 200, 7},
		{"no vectors", fakevendor.Reply{Body: `{"data":[],"usage":{"prompt_tokens":7,"total_tokens":7}}`}, 0, core.ErrEmptyOutput, 200, 7},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fv := fakevendor.Start(t)
			fv.Script(c.reply)
			ctx := context.Background()
			if c.timeout > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, c.timeout)
				defer cancel()
			}
			resp, err := openai.New(http.DefaultClient).Embed(ctx, target(fv), &core.EmbedRequest{Input: []string{"a", "b"}})
			ve := embedVendorErr(t, err)
			if ve.Kind != c.kind || ve.HTTPStatus != c.status {
				t.Fatalf("error = %+v, want kind %s status %d", ve, c.kind, c.status)
			}
			if c.kind == core.ErrRateLimit && ve.RetryAfter != 2*time.Second {
				t.Fatalf("retry after = %v", ve.RetryAfter)
			}
			switch {
			case c.usage < 0 && resp != nil:
				t.Fatalf("response %+v beside %v", resp, err)
			case c.usage >= 0 && (resp == nil || resp.Usage.InputTokens != c.usage):
				t.Fatalf("response %+v beside %v, want usage %d", resp, err, c.usage)
			}
		})
	}
}

func TestRerankSendsAndReads(t *testing.T) {
	fv := fakevendor.Start(t)
	fv.Key = "sk-fake-a"
	tg := target(fv)
	tg.VendorModel = "rank-v"
	resp, err := openai.New(http.DefaultClient).Rerank(context.Background(), tg,
		&core.RerankRequest{Query: "where", Documents: []string{"aa", "a", "aaa"}, TopN: 2})
	if err != nil {
		t.Fatal(err)
	}
	want := []core.RerankResult{{Index: 2, Score: 0.003}, {Index: 0, Score: 0.002}}
	if len(resp.Results) != 2 || resp.Results[0] != want[0] || resp.Results[1] != want[1] ||
		resp.Usage.InputTokens != 12 || resp.Usage.Units != 1 {
		t.Fatalf("response = %+v", resp)
	}
	got := fv.Requests()[0]
	var sent map[string]any
	if err := json.Unmarshal(got.Body, &sent); err != nil {
		t.Fatal(err)
	}
	if got.Path != "/v1/rerank" || got.Header.Get("Authorization") != "Bearer sk-fake-a" || sent["model"] != "rank-v" ||
		sent["query"] != "where" || sent["top_n"] != float64(2) || len(sent["documents"].([]any)) != 3 {
		t.Fatalf("request %s: %s", got.Path, got.Body)
	}

	// No top_n sends none.
	if _, err := openai.New(http.DefaultClient).Rerank(context.Background(), tg,
		&core.RerankRequest{Query: "where", Documents: []string{"a"}}); err != nil {
		t.Fatal(err)
	}
	sent = nil
	if err := json.Unmarshal(fv.Requests()[1].Body, &sent); err != nil {
		t.Fatal(err)
	}
	if _, ok := sent["top_n"]; ok {
		t.Fatalf("sent = %s", fv.Requests()[1].Body)
	}
}

func TestRerankVendorShapes(t *testing.T) {
	cases := []struct {
		name    string
		body    string
		results []core.RerankResult
		tokens  int64
		units   float64
	}{
		{"cohere", `{"id":"x","results":[{"index":1,"relevance_score":0.8},{"index":0,"relevance_score":0.1}],
			"meta":{"api_version":{"version":"2"},"billed_units":{"search_units":2}}}`,
			[]core.RerankResult{{Index: 1, Score: 0.8}, {Index: 0, Score: 0.1}}, 0, 2},
		{"cohere tokens", `{"results":[{"index":0,"relevance_score":0.5}],"meta":{"tokens":{"input_tokens":30}}}`,
			[]core.RerankResult{{Index: 0, Score: 0.5}}, 30, 1},
		{"cohere billed tokens", `{"results":[{"index":0,"relevance_score":0.5}],
			"meta":{"billed_units":{"input_tokens":20,"search_units":1},"tokens":{"input_tokens":30}}}`,
			[]core.RerankResult{{Index: 0, Score: 0.5}}, 20, 1},
		{"together", `{"object":"rerank","model":"m","results":[{"index":0,"relevance_score":0.9}],"usage":{"total_tokens":8}}`,
			[]core.RerankResult{{Index: 0, Score: 0.9}}, 8, 1},
		{"data", `{"data":[{"index":1,"relevance_score":0.7}],"usage":{"total_tokens":5}}`,
			[]core.RerankResult{{Index: 1, Score: 0.7}}, 5, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fv := fakevendor.Start(t)
			fv.Script(fakevendor.Reply{Body: c.body})
			resp, err := openai.New(http.DefaultClient).Rerank(context.Background(), target(fv),
				&core.RerankRequest{Query: "q", Documents: []string{"a", "b"}})
			if err != nil {
				t.Fatal(err)
			}
			if len(resp.Results) != len(c.results) || resp.Usage.InputTokens != c.tokens || resp.Usage.Units != c.units {
				t.Fatalf("response = %+v", resp)
			}
			for i := range c.results {
				if resp.Results[i] != c.results[i] {
					t.Fatalf("results = %+v", resp.Results)
				}
			}
		})
	}
}

func TestRerankFailureKinds(t *testing.T) {
	cases := []struct {
		name   string
		reply  fakevendor.Reply
		kind   core.ErrorKind
		status int
		units  float64 // the units that come back with the error; 0 means no response
	}{
		{"rate limit", fakevendor.Reply{Status: 429, RetryAfter: "2"}, core.ErrRateLimit, 429, 0},
		{"server", fakevendor.Reply{Status: 502}, core.ErrServer, 502, 0},
		// Only Embed turns a 413 into context_length.
		{"too large", fakevendor.Reply{Status: 413}, core.ErrBadRequest, 413, 0},
		{"not json", fakevendor.Reply{Body: `[`}, core.ErrBadOutput, 200, 0},
		{"index outside", fakevendor.Reply{Body: `{"results":[{"index":7,"relevance_score":0.5}]}`}, core.ErrBadOutput, 200, 1},
		{"negative index", fakevendor.Reply{Body: `{"results":[{"index":-1,"relevance_score":0.5}],"meta":{"billed_units":{"search_units":3}}}`},
			core.ErrBadOutput, 200, 3},
		{"no results", fakevendor.Reply{Body: `{"results":[],"usage":{"total_tokens":4}}`}, core.ErrEmptyOutput, 200, 1},
		{"index twice", fakevendor.Reply{Body: `{"results":[{"index":1,"relevance_score":0.5},{"index":1,"relevance_score":0.4}]}`},
			core.ErrBadOutput, 200, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fv := fakevendor.Start(t)
			fv.Script(c.reply)
			resp, err := openai.New(http.DefaultClient).Rerank(context.Background(), target(fv),
				&core.RerankRequest{Query: "q", Documents: []string{"a", "b"}})
			ve := embedVendorErr(t, err)
			if ve.Kind != c.kind || ve.HTTPStatus != c.status {
				t.Fatalf("error = %+v, want kind %s status %d", ve, c.kind, c.status)
			}
			switch {
			case c.units == 0 && resp != nil:
				t.Fatalf("response %+v beside %v", resp, err)
			case c.units != 0 && (resp == nil || resp.Usage.Units != c.units):
				t.Fatalf("response %+v beside %v, want units %v", resp, err, c.units)
			}
		})
	}
}

// TestEmbedNoAnswer: a vendor that is not listening is server_error "connection failed", with no address in it.
func TestEmbedNoAnswer(t *testing.T) {
	tg := core.Target{Vendor: "gone", BaseURL: "http://127.0.0.1:9/v1", VendorModel: "m"}
	_, err := openai.New(http.DefaultClient).Embed(context.Background(), tg, &core.EmbedRequest{Input: []string{"a"}})
	if ve := embedVendorErr(t, err); ve.Kind != core.ErrServer || ve.Message != "connection failed" {
		t.Fatalf("error = %+v", ve)
	}
	_, err = openai.New(http.DefaultClient).Rerank(context.Background(), tg, &core.RerankRequest{Query: "q", Documents: []string{"a"}})
	if ve := embedVendorErr(t, err); ve.Kind != core.ErrServer || ve.Message != "connection failed" {
		t.Fatalf("error = %+v", ve)
	}
}
