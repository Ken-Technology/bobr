// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package mistral

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The golden files are recorded from Mistral's public OCR docs (docs.mistral.ai, the OCR capability and the
// POST /v1/ocr API reference). request_*.json: a canonical request and the vendor body it must give.
// answer_*.json: a vendor answer and the canonical answer it must give. error_*.json: a vendor error answer and
// the VendorError it must give. A "body" that is a JSON string is sent as its text, so a test can send HTML.
// error_422_wrapped.json is the validation error shape Mistral's API is reported to send, with the detail list
// inside message; it is not in the docs and has not been recorded from a live call.

// golden reads every testdata file whose name starts with prefix, by name.
func golden(t *testing.T, prefix string) map[string][]byte {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join("testdata", prefix+"*.json"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no testdata/%s*.json: %v", prefix, err)
	}
	out := map[string][]byte{}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		out[strings.TrimSuffix(filepath.Base(p), ".json")] = b
	}
	return out
}

// decodeStrict decodes raw into v and fails on an unknown field, so a typo in a golden file is caught.
func decodeStrict(t *testing.T, raw []byte, v any) {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
}

// sameJSON reports whether a and b hold the same JSON value.
func sameJSON(t *testing.T, a, b []byte) bool {
	t.Helper()
	var x, y any
	if err := json.Unmarshal(a, &x); err != nil {
		t.Fatalf("not JSON: %s: %v", a, err)
	}
	if err := json.Unmarshal(b, &y); err != nil {
		t.Fatalf("not JSON: %s: %v", b, err)
	}
	return reflect.DeepEqual(x, y)
}

// bodyBytes is a golden body to send: the text of a JSON string, else the JSON as written.
func bodyBytes(raw json.RawMessage) []byte {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return []byte(s)
	}
	return raw
}

// seen is what a test server got.
type seen struct {
	mu   sync.Mutex
	reqs []*http.Request
	body [][]byte
}

func (s *seen) add(r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reqs = append(s.reqs, r)
	s.body = append(s.body, b)
}

// at is request i and its body.
func (s *seen) at(i int) (*http.Request, []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reqs[i], s.body[i]
}

func (s *seen) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.reqs)
}

// server starts a test server that records each request and answers status with body and headers.
func server(t *testing.T, status int, body []byte, headers map[string]string) (*httptest.Server, *seen) {
	t.Helper()
	got := &seen{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.add(r)
		for k, v := range headers {
			w.Header().Set(k, v)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv, got
}

const okAnswer = `{"pages":[{"index":0,"markdown":"# Page 1","images":[],"dimensions":{"dpi":200,"height":2200,"width":1700}}],` +
	`"model":"mistral-ocr-2505-completion","usage_info":{"pages_processed":1,"doc_size_bytes":null}}`

func target(baseURL string) core.Target {
	return core.Target{Vendor: "mistral-a", Adapter: "mistral", BaseURL: baseURL, APIKey: "k", VendorModel: "mistral-ocr-latest"}
}

func docRequest() *core.OCRRequest {
	return &core.OCRRequest{Document: core.OCRDocument{Type: core.OCRDocumentURL, DocumentURL: "https://example.com/deck.pdf"}}
}

func vendorError(t *testing.T, err error) *core.VendorError {
	t.Helper()
	var ve *core.VendorError
	if !errors.As(err, &ve) {
		t.Fatalf("error %v (%T), want a *core.VendorError", err, err)
	}
	return ve
}

func TestOCRGoldenRequests(t *testing.T) {
	for name, raw := range golden(t, "request_") {
		t.Run(name, func(t *testing.T) {
			var c struct {
				Request     core.OCRRequest `json:"request"`
				VendorModel string          `json:"vendor_model"`
				Body        json.RawMessage `json:"body"`
			}
			decodeStrict(t, raw, &c)
			srv, got := server(t, http.StatusOK, []byte(okAnswer), nil)
			tg := target(srv.URL + "/") // a trailing slash is trimmed
			tg.VendorModel = c.VendorModel
			if _, err := New(srv.Client()).OCR(context.Background(), tg, &c.Request); err != nil {
				t.Fatal(err)
			}
			if got.count() != 1 {
				t.Fatalf("the server got %d requests", got.count())
			}
			r, body := got.at(0)
			if r.Method != http.MethodPost || r.URL.Path != "/v1/ocr" || r.URL.RawQuery != "" {
				t.Errorf("request %s %s?%s, want POST /v1/ocr", r.Method, r.URL.Path, r.URL.RawQuery)
			}
			for k, want := range map[string]string{"Authorization": "Bearer k", "Content-Type": "application/json", "Accept": "application/json"} {
				if v := r.Header.Get(k); v != want {
					t.Errorf("%s = %q, want %q", k, v, want)
				}
			}
			if !sameJSON(t, body, c.Body) {
				t.Errorf("body\n%s\nwant\n%s", body, c.Body)
			}
		})
	}
}

func TestOCRGoldenAnswers(t *testing.T) {
	for name, raw := range golden(t, "answer_") {
		t.Run(name, func(t *testing.T) {
			var c struct {
				Status int             `json:"status"`
				Body   json.RawMessage `json:"body"`
				Answer json.RawMessage `json:"answer"`
			}
			decodeStrict(t, raw, &c)
			var want core.OCRResponse
			decodeStrict(t, c.Answer, &want)
			srv, _ := server(t, c.Status, bodyBytes(c.Body), nil)
			out, err := New(srv.Client()).OCR(context.Background(), target(srv.URL), docRequest())
			if err != nil {
				t.Fatal(err)
			}
			gotJSON, _ := json.Marshal(out)
			wantJSON, _ := json.Marshal(want)
			if !sameJSON(t, gotJSON, wantJSON) {
				t.Errorf("answer\n%s\nwant\n%s", gotJSON, wantJSON)
			}
			if out.Usage.UnitKind != core.UnitPage || out.Usage.InputTokens != 0 || out.Usage.OutputTokens != 0 || out.Usage.Facts != nil {
				t.Errorf("usage %+v: want pages, no tokens and no facts", out.Usage)
			}
		})
	}
}

func TestOCRGoldenErrors(t *testing.T) {
	for name, raw := range golden(t, "error_") {
		t.Run(name, func(t *testing.T) {
			var c struct {
				Status       int               `json:"status"`
				Headers      map[string]string `json:"headers"`
				Body         json.RawMessage   `json:"body"`
				Kind         core.ErrorKind    `json:"kind"`
				RetryAfterMS int64             `json:"retry_after_ms"`
				Message      string            `json:"message"`
			}
			decodeStrict(t, raw, &c)
			srv, _ := server(t, c.Status, bodyBytes(c.Body), c.Headers)
			out, err := New(srv.Client()).OCR(context.Background(), target(srv.URL), docRequest())
			if out != nil {
				t.Errorf("answer %+v beside the error", out)
			}
			ve := vendorError(t, err)
			want := core.VendorError{Kind: c.Kind, HTTPStatus: c.Status, RetryAfter: time.Duration(c.RetryAfterMS) * time.Millisecond, Message: c.Message}
			if *ve != want {
				t.Errorf("error %+v, want %+v", *ve, want)
			}
		})
	}
}

func TestOCRErrorMessageCut(t *testing.T) {
	long := strings.Repeat("é", 400)
	srv, _ := server(t, http.StatusBadRequest, []byte(`{"message":"`+long+`"}`), map[string]string{"Retry-After": "86400"})
	_, err := New(srv.Client()).OCR(context.Background(), target(srv.URL), docRequest())
	ve := vendorError(t, err)
	if ve.Message != strings.Repeat("é", 300) || ve.RetryAfter != time.Hour {
		t.Errorf("message of %d runes, retry after %v: want 300 runes and one hour", len([]rune(ve.Message)), ve.RetryAfter)
	}
}

func TestOCRKeyHeaderAndQuery(t *testing.T) {
	srv, got := server(t, http.StatusOK, []byte(okAnswer), nil)
	tg := target(srv.URL)
	tg.KeyHeader = "X-Api-Key"
	tg.VendorSpec.Query = map[string]string{"b": "2", "a": "1"}
	tg.Headers = map[string]string{"X-Extra": "1"}
	if _, err := New(srv.Client()).OCR(context.Background(), tg, docRequest()); err != nil {
		t.Fatal(err)
	}
	r, _ := got.at(0)
	if r.Header.Get("X-Api-Key") != "k" || r.Header.Values("Authorization") != nil || r.Header.Get("X-Extra") != "1" {
		t.Errorf("headers %v", r.Header)
	}
	if r.URL.Path != "/v1/ocr" || r.URL.RawQuery != "a=1&b=2" {
		t.Errorf("url %s?%s, want /v1/ocr?a=1&b=2", r.URL.Path, r.URL.RawQuery)
	}

	// No key, no key header.
	tg = target(srv.URL)
	tg.APIKey = ""
	if _, err := New(srv.Client()).OCR(context.Background(), tg, docRequest()); err != nil {
		t.Fatal(err)
	}
	if r, _ := got.at(1); r.Header.Values("Authorization") != nil {
		t.Errorf("a target with no key sent Authorization %q", r.Header.Get("Authorization"))
	}
}

func TestOCRRefusesOtherTypes(t *testing.T) {
	srv, got := server(t, http.StatusOK, []byte(okAnswer), nil)
	req := docRequest()
	req.Document.Type = "file_id"
	_, err := New(srv.Client()).OCR(context.Background(), target(srv.URL), req)
	ve := vendorError(t, err)
	if ve.Kind != core.ErrBadRequest || ve.Message != `bobr: mistral takes a document_url or an image_url, got "file_id"` {
		t.Errorf("error %+v", *ve)
	}
	req.Document.Type = strings.Repeat("x", 50)
	_, err = New(srv.Client()).OCR(context.Background(), target(srv.URL), req)
	if ve := vendorError(t, err); !strings.HasSuffix(ve.Message, `got "`+strings.Repeat("x", 40)+`"`) {
		t.Errorf("message %q: want the type cut to 40 runes", ve.Message)
	}
	if n := got.count(); n != 0 {
		t.Errorf("the server got %d requests", n)
	}
}

func TestOCRAnswerTooLarge(t *testing.T) {
	old := maxAnswer
	maxAnswer = 64
	t.Cleanup(func() { maxAnswer = old })
	srv, _ := server(t, http.StatusOK, []byte(`{"pages":[],"model":"`+strings.Repeat("m", 100-23)+`"}`), nil)
	_, err := New(srv.Client()).OCR(context.Background(), target(srv.URL), docRequest())
	ve := vendorError(t, err)
	if ve.Kind != core.ErrBadOutput || ve.HTTPStatus != http.StatusOK || ve.Message != "the vendor's answer is larger than 100 MiB" {
		t.Errorf("error %+v", *ve)
	}
}

func TestOCRNotJSON(t *testing.T) {
	for _, body := range []string{`<html>`, `{"model":"m"}`, `{"pages":null}`, `{"pages":{}}`, `[]`} {
		srv, _ := server(t, http.StatusOK, []byte(body), nil)
		_, err := New(srv.Client()).OCR(context.Background(), target(srv.URL), docRequest())
		ve := vendorError(t, err)
		if ve.Kind != core.ErrBadOutput || ve.HTTPStatus != http.StatusOK || ve.Message != "the vendor's answer is not an OCR answer" {
			t.Errorf("%s: error %+v", body, *ve)
		}
	}
}

func TestOCRTransportErrors(t *testing.T) {
	srv, _ := server(t, http.StatusOK, []byte(okAnswer), nil)
	url := srv.URL
	srv.Close()
	_, err := New(http.DefaultClient).OCR(context.Background(), target(url), docRequest())
	if ve := vendorError(t, err); ve.Kind != core.ErrServer || ve.Message != "connection failed" {
		t.Errorf("closed server: %+v", *ve)
	}

	srv, _ = server(t, http.StatusOK, []byte(okAnswer), nil)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	_, err = New(srv.Client()).OCR(ctx, target(srv.URL), docRequest())
	if ve := vendorError(t, err); ve.Kind != core.ErrTimeout || ve.Message != "timed out" {
		t.Errorf("past deadline: %+v", *ve)
	}

	ctx, cancel = context.WithCancel(context.Background())
	cancel()
	_, err = New(srv.Client()).OCR(ctx, target(srv.URL), docRequest())
	if ve := vendorError(t, err); ve.Kind != core.ErrCanceled || ve.Message != "canceled" {
		t.Errorf("canceled: %+v", *ve)
	}

	_, err = New(srv.Client()).OCR(context.Background(), target("http://[::1"), docRequest())
	if ve := vendorError(t, err); ve.Kind != core.ErrServer || ve.Message != "bobr: the vendor's base URL is not valid" {
		t.Errorf("bad base URL: %+v", *ve)
	}
}

func TestOCRRegistered(t *testing.T) {
	if !core.KnownAdapter("mistral") {
		t.Fatal("mistral is not a known adapter")
	}
	if got := core.ServedTypes(core.VendorSpec{Adapter: "mistral"}); !slices.Equal(got, []core.OperationType{core.TypeOCR}) {
		t.Errorf("served types %v, want [ocr]", got)
	}
	info, _ := core.LookupAdapter("mistral")
	if info.KeyHeader != "Authorization" || !slices.Equal(info.Auth, []string{core.AuthHeader}) {
		t.Errorf("info %+v", info)
	}
	ad := New(http.DefaultClient)
	if ad.Name() != "mistral" {
		t.Errorf("name %q", ad.Name())
	}
	if _, ok := core.AdapterAs[core.OCRer](ad); !ok {
		t.Error("the adapter is not an OCRer")
	}
	if _, err := ad.Chat(context.Background(), core.Target{}, &core.Request{}); !errors.Is(err, core.ErrUnsupported) {
		t.Errorf("Chat answered %v, want ErrUnsupported", err)
	}
}

func TestOCRUsageRawCapped(t *testing.T) {
	pad := strings.Repeat("x", 5<<10)
	for name, info := range map[string]string{
		"over 4 KiB":   `{"pages_processed":4,"pad":"` + pad + `"}`,
		"with \\u0000": `{"pages_processed":4,"note":"a\u0000b"}`,
	} {
		t.Run(name, func(t *testing.T) {
			srv, _ := server(t, http.StatusOK, []byte(`{"pages":[{"index":0,"markdown":"m"}],"usage_info":`+info+`}`), nil)
			out, err := New(srv.Client()).OCR(context.Background(), target(srv.URL), docRequest())
			if err != nil {
				t.Fatal(err)
			}
			if out.Usage.Raw != nil || out.Usage.Units != 4 || out.Usage.UnitsCounted {
				t.Errorf("usage units %v, counted %v, raw of %d bytes: want 4 pages as billed and no raw", out.Usage.Units, out.Usage.UnitsCounted, len(out.Usage.Raw))
			}
		})
	}
}

func TestOCRRetryAfterDate(t *testing.T) {
	at := time.Now().Add(30 * time.Second).UTC().Format(http.TimeFormat)
	srv, _ := server(t, http.StatusTooManyRequests, []byte(`{"message":"slow down"}`), map[string]string{"Retry-After": at})
	_, err := New(srv.Client()).OCR(context.Background(), target(srv.URL), docRequest())
	ve := vendorError(t, err)
	if ve.Kind != core.ErrRateLimit || ve.RetryAfter <= 25*time.Second || ve.RetryAfter > 30*time.Second {
		t.Errorf("error %+v: want rate_limit, retry after about 30s", *ve)
	}
}

func TestOCRAnswerCutShort(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Length", strconv.Itoa(len(okAnswer)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(okAnswer[:len(okAnswer)/2])) // the server then closes the connection: the body ends early
	}))
	t.Cleanup(srv.Close)
	out, err := New(srv.Client()).OCR(context.Background(), target(srv.URL), docRequest())
	if out != nil {
		t.Errorf("answer %+v beside the error", out)
	}
	if ve := vendorError(t, err); ve.Kind != core.ErrServer || ve.Message != "the answer ended early" {
		t.Errorf("error %+v", *ve)
	}
}
