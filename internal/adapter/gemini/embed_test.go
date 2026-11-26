// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package gemini

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The embedding goldens in testdata (embed_one.json, embed_batch.json) are embedContent and batchEmbedContents
// answers in the shape of Google's public reference (https://ai.google.dev/api/embeddings).

// embedServer is an httptest server that records each request and answers with answer(n, request), n counting
// requests from 0.
type embedServer struct {
	*httptest.Server
	mu   sync.Mutex
	reqs []sent
}

func newEmbedServer(t *testing.T, answer func(n int, r sent) (int, string)) *embedServer {
	t.Helper()
	s := &embedServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, hr *http.Request) {
		b, _ := io.ReadAll(hr.Body)
		r := sent{Method: hr.Method, Path: hr.URL.Path, RawPath: hr.URL.EscapedPath(), Query: hr.URL.RawQuery, Header: hr.Header.Clone(), Body: b}
		s.mu.Lock()
		n := len(s.reqs)
		s.reqs = append(s.reqs, r)
		s.mu.Unlock()
		status, body := answer(n, r)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *embedServer) got() []sent {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]sent(nil), s.reqs...)
}

// fixed answers every request with status and body.
func fixed(status int, body string) func(int, sent) (int, string) {
	return func(int, sent) (int, string) { return status, body }
}

// batchWire is a batchEmbedContents request as the vendor reads it.
type batchWire struct {
	Requests []struct {
		Model   string `json:"model"`
		Content struct {
			Parts []struct {
				Text string `json:"text"`
			} `json:"parts"`
		} `json:"content"`
		OutputDimensionality int `json:"outputDimensionality"`
	} `json:"requests"`
}

// echoBatch answers a batchEmbedContents request with one vector per request, [k] for an input "t<k>".
func echoBatch(t *testing.T) func(int, sent) (int, string) {
	return func(_ int, r sent) (int, string) {
		var in batchWire
		if err := json.Unmarshal(r.Body, &in); err != nil {
			t.Errorf("batch body: %v", err)
		}
		var out []string
		for _, q := range in.Requests {
			k, _ := strconv.Atoi(strings.TrimPrefix(q.Content.Parts[0].Text, "t"))
			out = append(out, fmt.Sprintf(`{"values":[%d]}`, k))
		}
		return 200, `{"embeddings":[` + strings.Join(out, ",") + `]}`
	}
}

func embed(t *testing.T, tg core.Target, req *core.EmbedRequest) (*core.EmbedResponse, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return New(http.DefaultClient).Embed(ctx, tg, req)
}

func embedTarget(server string) core.Target {
	return goldenTarget{VendorModel: "gemini-embedding-001"}.target(server)
}

// inputs is "t0" to "t<n-1>".
func inputs(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = "t" + strconv.Itoa(i)
	}
	return out
}

func TestGeminiEmbedOne(t *testing.T) {
	srv := newEmbedServer(t, fixed(200, golden(t, "embed_one.json")))
	resp, err := embed(t, embedTarget(srv.URL), &core.EmbedRequest{Input: []string{"a"}})
	if err != nil {
		t.Fatal(err)
	}
	r := srv.got()[0]
	if r.Method != http.MethodPost || r.Path != "/v1beta/models/gemini-embedding-001:embedContent" || r.Query != "" {
		t.Errorf("request %s %s?%s", r.Method, r.Path, r.Query)
	}
	if string(r.Body) != `{"content":{"parts":[{"text":"a"}]}}` {
		t.Errorf("body = %s", r.Body)
	}
	if r.Header.Get("x-goog-api-key") != "k" || r.Header.Get("Content-Type") != "application/json" {
		t.Errorf("headers: %v", r.Header)
	}
	want := [][]float32{{0.013168523, -0.008711934, -0.046782676, 0.00069968984}}
	if !reflect.DeepEqual(resp.Vectors, want) {
		t.Errorf("vectors = %v", resp.Vectors)
	}
	if resp.Usage.InputTokens != 1 || !resp.Usage.UnitsCounted {
		t.Errorf("usage = %+v, want 1 counted token", resp.Usage)
	}

	// Dimensions go in outputDimensionality; a "models/" prefix on the vendor model is not doubled.
	tg := embedTarget(srv.URL)
	tg.VendorModel = "models/gemini-embedding-001"
	if _, err := embed(t, tg, &core.EmbedRequest{Input: []string{"hello world"}, Dimensions: 4}); err != nil {
		t.Fatal(err)
	}
	r = srv.got()[1]
	if r.Path != "/v1beta/models/gemini-embedding-001:embedContent" || string(r.Body) != `{"content":{"parts":[{"text":"hello world"}]},"outputDimensionality":4}` {
		t.Errorf("request %s %s", r.Path, r.Body)
	}
}

func TestGeminiEmbedBatch(t *testing.T) {
	srv := newEmbedServer(t, fixed(200, golden(t, "embed_batch.json")))
	tg := embedTarget(srv.URL)
	tg.VendorModel = "models/gemini-embedding-001"
	resp, err := embed(t, tg, &core.EmbedRequest{Input: []string{"first text", "second text"}, Dimensions: 8})
	if err != nil {
		t.Fatal(err)
	}
	r := srv.got()[0]
	if r.Path != "/v1beta/models/gemini-embedding-001:batchEmbedContents" || r.Header.Get("x-goog-api-key") != "k" {
		t.Errorf("request %s, headers %v", r.Path, r.Header)
	}
	want := `{"requests":[` +
		`{"model":"models/gemini-embedding-001","content":{"parts":[{"text":"first text"}]},"outputDimensionality":8},` +
		`{"model":"models/gemini-embedding-001","content":{"parts":[{"text":"second text"}]},"outputDimensionality":8}]}`
	if string(r.Body) != want {
		t.Errorf("body:\n got  %s\n want %s", r.Body, want)
	}
	wantVectors := [][]float32{{0.013168523, -0.008711934, -0.046782676, 0.00069968984}, {-0.0207543, 0.0151112, 0.0022478, -0.0389921}}
	if !reflect.DeepEqual(resp.Vectors, wantVectors) {
		t.Errorf("vectors = %v", resp.Vectors)
	}
	// "first text" and "second text" are 10 and 11 bytes: 3 tokens each.
	if resp.Usage.InputTokens != 6 || !resp.Usage.UnitsCounted {
		t.Errorf("usage = %+v", resp.Usage)
	}
}

func TestGeminiEmbedSplits(t *testing.T) {
	srv := newEmbedServer(t, echoBatch(t))
	resp, err := embed(t, embedTarget(srv.URL), &core.EmbedRequest{Input: inputs(150)})
	if err != nil {
		t.Fatal(err)
	}
	reqs := srv.got()
	if len(reqs) != 2 {
		t.Fatalf("%d requests, want 2", len(reqs))
	}
	for i, n := range []int{100, 50} {
		var in batchWire
		_ = json.Unmarshal(reqs[i].Body, &in)
		if reqs[i].Path != "/v1beta/models/gemini-embedding-001:batchEmbedContents" || len(in.Requests) != n {
			t.Errorf("request %d: %s with %d inputs, want %d", i, reqs[i].Path, len(in.Requests), n)
		}
	}
	if len(resp.Vectors) != 150 {
		t.Fatalf("%d vectors", len(resp.Vectors))
	}
	for i, v := range resp.Vectors {
		if len(v) != 1 || v[0] != float32(i) {
			t.Fatalf("vector %d = %v", i, v)
		}
	}
	if resp.Usage.InputTokens != 150 || !resp.Usage.UnitsCounted {
		t.Errorf("usage = %+v", resp.Usage)
	}
}

func TestGeminiEmbedBadAnswer(t *testing.T) {
	for _, c := range []struct {
		name   string
		inputs []string
		body   string
		tokens int64
		msg    string
	}{
		{"one vector for two inputs", []string{"a", "b"}, `{"embeddings":[{"values":[1,2]}]}`, 2,
			"the vendor's answer does not hold one vector for each of the 2 inputs"},
		{"an empty vector", []string{"a", "b"}, `{"embeddings":[{"values":[1,2]},{"values":[]}]}`, 2,
			"the vendor's answer does not hold one vector for each of the 2 inputs"},
		{"no embedding", []string{"abcdefgh"}, `{"embedding":{}}`, 2,
			"the vendor's answer does not hold one vector for each of the 1 inputs"},
		{"not JSON", []string{"a"}, `<html>`, 1, "the vendor's answer is not a JSON embeddings answer"},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := newEmbedServer(t, fixed(200, c.body))
			resp, err := embed(t, embedTarget(srv.URL), &core.EmbedRequest{Input: c.inputs})
			if ve := wantKind(t, err, core.ErrBadOutput); ve.Message != c.msg || ve.HTTPStatus != 200 {
				t.Errorf("error = %+v", ve)
			}
			if resp == nil || resp.Vectors != nil || resp.Usage.InputTokens != c.tokens || !resp.Usage.UnitsCounted {
				t.Errorf("response = %+v, want usage of %d counted tokens and no vectors", resp, c.tokens)
			}
		})
	}

	// An answer over maxAnswer cannot be read, but the vendor billed it.
	old := maxAnswer
	maxAnswer = 16
	srv := newEmbedServer(t, fixed(200, golden(t, "embed_one.json")))
	resp, err := embed(t, embedTarget(srv.URL), &core.EmbedRequest{Input: []string{"abcde"}})
	maxAnswer = old
	if ve := wantKind(t, err, core.ErrBadOutput); ve.Message != "the vendor's answer is larger than 32 MiB" {
		t.Errorf("message = %q", ve.Message)
	}
	if resp == nil || resp.Usage.InputTokens != 2 || !resp.Usage.UnitsCounted {
		t.Errorf("response = %+v", resp)
	}

	// The second batch's bad answer keeps the usage of both batches and drops every vector.
	srv = newEmbedServer(t, func(n int, r sent) (int, string) {
		if n == 1 {
			return 200, `{"embeddings":[]}`
		}
		return echoBatch(t)(n, r)
	})
	resp, err = embed(t, embedTarget(srv.URL), &core.EmbedRequest{Input: inputs(101)})
	wantKind(t, err, core.ErrBadOutput)
	if resp == nil || resp.Vectors != nil || resp.Usage.InputTokens != 101 {
		t.Errorf("response = %+v", resp)
	}
}

func TestGeminiEmbedLaterBatchFails(t *testing.T) {
	srv := newEmbedServer(t, func(n int, r sent) (int, string) {
		if n == 1 {
			return 429, `{"error":{"code":429,"message":"quota","status":"RESOURCE_EXHAUSTED"}}`
		}
		return echoBatch(t)(n, r)
	})
	resp, err := embed(t, embedTarget(srv.URL), &core.EmbedRequest{Input: inputs(150)})
	if ve := wantKind(t, err, core.ErrRateLimit); ve.HTTPStatus != 429 {
		t.Errorf("HTTP %d", ve.HTTPStatus)
	}
	if resp == nil || resp.Vectors != nil || resp.Usage.InputTokens != 100 || !resp.Usage.UnitsCounted {
		t.Errorf("response = %+v, want the usage of the first 100 inputs", resp)
	}
	if n := len(srv.got()); n != 2 {
		t.Errorf("%d requests, want 2", n)
	}

	// A failure in the first batch has no usage to report.
	srv = newEmbedServer(t, fixed(404, `{"error":{"code":404,"message":"models/x is not found","status":"NOT_FOUND"}}`))
	resp, err = embed(t, embedTarget(srv.URL), &core.EmbedRequest{Input: inputs(2)})
	wantKind(t, err, core.ErrUnavailable)
	if resp != nil {
		t.Errorf("response = %+v, want none", resp)
	}
}

// Every error class is classified as Chat's is.
func TestGeminiEmbedErrors(t *testing.T) {
	for name, b := range goldenFiles(t, "error") {
		t.Run(name, func(t *testing.T) {
			var g struct {
				Status int             `json:"status"`
				Body   json.RawMessage `json:"body"`
				Kind   core.ErrorKind  `json:"kind"`
			}
			if err := json.Unmarshal(b, &g); err != nil {
				t.Fatal(err)
			}
			srv := newEmbedServer(t, fixed(g.Status, string(rawBody(g.Body))))
			resp, err := embed(t, embedTarget(srv.URL), &core.EmbedRequest{Input: []string{"a"}})
			if ve := wantKind(t, err, g.Kind); ve.HTTPStatus != g.Status || resp != nil {
				t.Errorf("HTTP %d, response %+v", ve.HTTPStatus, resp)
			}
		})
	}

	srv := newEmbedServer(t, fixed(200, `{}`))
	resp, err := embed(t, embedTarget(srv.URL), &core.EmbedRequest{})
	if ve := wantKind(t, err, core.ErrBadRequest); ve.Message != "embeddings need at least one input" || resp != nil {
		t.Errorf("no input: %+v, %+v", ve, resp)
	}
	if n := len(srv.got()); n != 0 {
		t.Errorf("%d requests, want none", n)
	}
	srv.Close()
	_, err = embed(t, embedTarget(srv.URL), &core.EmbedRequest{Input: []string{"a"}})
	if ve := wantKind(t, err, core.ErrServer); ve.Message != "connection failed" {
		t.Errorf("message = %q", ve.Message)
	}
}

func TestGeminiEmbedReportedUsage(t *testing.T) {
	srv := newEmbedServer(t, fixed(200, `{"embedding":{"values":[0.5,0.25]},"usageMetadata":{"promptTokenCount":9}}`))
	resp, err := embed(t, embedTarget(srv.URL), &core.EmbedRequest{Input: []string{"hello there, world"}})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Usage.InputTokens != 9 || resp.Usage.UnitsCounted {
		t.Errorf("usage = %+v, want 9 reported tokens", resp.Usage)
	}

	// A batch with usage and a batch without: the reported count, plus the counted one, which is an estimate.
	srv = newEmbedServer(t, func(n int, r sent) (int, string) {
		_, body := echoBatch(t)(n, r)
		if n == 0 {
			body = strings.TrimSuffix(body, "}") + `,"usageMetadata":{"promptTokenCount":500}}`
		}
		return 200, body
	})
	resp, err = embed(t, embedTarget(srv.URL), &core.EmbedRequest{Input: inputs(101)})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Usage.InputTokens != 501 || !resp.Usage.UnitsCounted {
		t.Errorf("usage = %+v, want 500 reported and 1 counted", resp.Usage)
	}
}

func TestGeminiEmbedVertex(t *testing.T) {
	srv := newEmbedServer(t, fixed(200, golden(t, "embed_one.json")))
	tg := goldenTarget{VendorModel: "gemini-embedding-001", Platform: "vertex", Region: "us-central1", Project: "p1"}.target(srv.URL)
	resp, err := embed(t, tg, &core.EmbedRequest{Input: []string{"a"}})
	if ve := wantKind(t, err, core.ErrUnavailable); ve.Message != "gemini: embeddings on platform vertex are not served yet" || resp != nil {
		t.Errorf("error %+v, response %+v", ve, resp)
	}
	if n := len(srv.got()); n != 0 {
		t.Errorf("the vendor got %d requests, want none", n)
	}
}

func TestGeminiAdapterTypes(t *testing.T) {
	got := core.ServedTypes(core.VendorSpec{Adapter: "gemini"})
	if !slices.Contains(got, core.TypeChat) || !slices.Contains(got, core.TypeEmbedding) {
		t.Errorf("served types = %v, want chat and embedding", got)
	}
}
