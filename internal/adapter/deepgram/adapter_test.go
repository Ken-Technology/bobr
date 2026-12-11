// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package deepgram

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
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// recorded is one request a test server got.
type recorded struct {
	Method, Path, RawQuery string
	Header                 http.Header
	Body                   []byte
}

// recorder is an httptest server that records each request and answers with its status, headers and body.
type recorder struct {
	*httptest.Server
	mu   sync.Mutex
	got  []recorded
	code int
	head map[string]string
	body []byte
}

func newRecorder(t *testing.T, code int, head map[string]string, body []byte) *recorder {
	t.Helper()
	r := &recorder{code: code, head: head, body: body}
	r.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		r.got = append(r.got, recorded{req.Method, req.URL.Path, req.URL.RawQuery, req.Header.Clone(), b})
		r.mu.Unlock()
		for k, v := range r.head {
			w.Header().Set(k, v)
		}
		w.WriteHeader(r.code)
		_, _ = w.Write(r.body)
	}))
	t.Cleanup(r.Close)
	return r
}

// requests returns what the server got so far.
func (r *recorder) requests() []recorded {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.got)
}

// one returns the one request the server got.
func (r *recorder) one(t *testing.T) recorded {
	t.Helper()
	got := r.requests()
	if len(got) != 1 {
		t.Fatalf("the server got %d requests, want 1", len(got))
	}
	return got[0]
}

// none fails the test when the server got a request.
func (r *recorder) none(t *testing.T) {
	t.Helper()
	if n := len(r.requests()); n != 0 {
		t.Fatalf("the server got %d requests, want none", n)
	}
}

// target is vendor fake-dg at url, key k-dg, vendor model model, with the static query.
func target(url, model string, static map[string]string) core.Target {
	return core.Target{Project: "demo", Model: "nova-x", Vendor: "fake-dg", Adapter: "deepgram", BaseURL: url,
		APIKey: "k-dg", VendorModel: model,
		VendorSpec: core.VendorSpec{Adapter: "deepgram", BaseURL: url, Query: static}}
}

// golden reads a file from testdata.
func golden(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// sameJSON reports whether a and b hold the same JSON, whatever the spacing.
func sameJSON(t *testing.T, a, b []byte) bool {
	t.Helper()
	var ca, cb bytes.Buffer
	if err := json.Compact(&ca, a); err != nil {
		t.Fatalf("%v: %s", err, a)
	}
	if err := json.Compact(&cb, b); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	return bytes.Equal(ca.Bytes(), cb.Bytes())
}

// vendorError returns err as a *core.VendorError, failing the test when it is not one.
func vendorError(t *testing.T, err error) *core.VendorError {
	t.Helper()
	var ve *core.VendorError
	if !errors.As(err, &ve) {
		t.Fatalf("err = %v (%T), want a *core.VendorError", err, err)
	}
	return ve
}

// call runs one transcription or one speech call against a target and returns its error.
type call struct {
	name string
	do   func(ctx context.Context, a *Adapter, tg core.Target) error
}

var bothCalls = []call{
	{"transcribe", func(ctx context.Context, a *Adapter, tg core.Target) error {
		_, err := a.Transcribe(ctx, tg, &core.TranscribeRequest{Media: core.MediaInput{URL: "https://example.com/call.mp3"}})
		return err
	}},
	{"speak", func(ctx context.Context, a *Adapter, tg core.Target) error {
		_, err := a.Speak(ctx, tg, &core.SpeakRequest{Input: "Hi", Voice: "aura-2-thalia-en", MaxBytes: 1 << 20})
		return err
	}},
}

func TestErrorClasses(t *testing.T) {
	long := `{"err_code":"X","err_msg":"` + strings.Repeat("é", 200) + `"}` // 400 bytes of message
	for _, c := range []struct {
		name       string
		status     int
		body       []byte
		retryAfter string
		kind       core.ErrorKind
		msg        string
		wait       time.Duration
	}{
		{"402", 402, golden(t, "error_402_billing.json"), "", core.ErrBilling, "Project does not have enough credits for an ASR request and does not have an overage agreement.", 0},
		{"429", 429, golden(t, "error_429_rate_limit.json"), "2", core.ErrRateLimit, "Too many requests. Please try again later.", 2 * time.Second},
		{"429 over an hour", 429, golden(t, "error_429_rate_limit.json"), "7200", core.ErrRateLimit, "Too many requests. Please try again later.", time.Hour},
		{"429 bad retry-after", 429, golden(t, "error_429_rate_limit.json"), "soon", core.ErrRateLimit, "Too many requests. Please try again later.", 0},
		{"500", 500, golden(t, "error_500_server_error.json"), "", core.ErrServer, "An internal server error occurred.", 0},
		{"503", 503, nil, "", core.ErrServer, "Service Unavailable", 0},
		{"504", 504, golden(t, "error_504_timeout.json"), "", core.ErrTimeout, "The request timed out.", 0},
		{"408", 408, []byte("request timeout"), "", core.ErrTimeout, "Request Timeout", 0},
		{"401", 401, golden(t, "error_401_auth.json"), "", core.ErrAuth, "Invalid credentials.", 0},
		{"403", 403, golden(t, "error_403_auth.json"), "", core.ErrAuth, "Project does not have access to the requested model.", 0},
		{"404", 404, golden(t, "error_404_unavailable.json"), "", core.ErrUnavailable, "No such model/language/tier combination found.", 0},
		{"400", 400, golden(t, "error_400_bad_request.json"), "", core.ErrBadRequest, "Bad Request: failed to process audio: corrupt or unsupported data", 0},
		{"400 category", 400, golden(t, "error_400_category.json"), "", core.ErrBadRequest, "Failed to deserialize query parameters: unknown variant for encoding", 0},
		{"413", 413, nil, "", core.ErrBadRequest, "Request Entity Too Large", 0},
		{"a long message", 400, []byte(long), "", core.ErrBadRequest, strings.Repeat("é", 150), 0},
		{"a redirect", 302, nil, "", core.ErrServer, "Found", 0},
	} {
		for _, cl := range bothCalls {
			t.Run(c.name+" "+cl.name, func(t *testing.T) {
				head := map[string]string{"Content-Type": "application/json"}
				if c.retryAfter != "" {
					head["Retry-After"] = c.retryAfter
				}
				srv := newRecorder(t, c.status, head, c.body)
				ve := vendorError(t, cl.do(context.Background(), New(srv.Client()), target(srv.URL, "nova-3", nil)))
				if ve.Kind != c.kind || ve.HTTPStatus != c.status || ve.Message != c.msg || ve.RetryAfter != c.wait {
					t.Fatalf("got %+v, want kind %s, status %d, message %q, retry after %v", ve, c.kind, c.status, c.msg, c.wait)
				}
			})
		}
	}

	// Retry-After as an HTTP date.
	srv := newRecorder(t, 429, map[string]string{"Retry-After": time.Now().Add(90 * time.Second).UTC().Format(http.TimeFormat)}, nil)
	ve := vendorError(t, bothCalls[0].do(context.Background(), New(srv.Client()), target(srv.URL, "nova-3", nil)))
	if ve.Kind != core.ErrRateLimit || ve.RetryAfter < 80*time.Second || ve.RetryAfter > 90*time.Second {
		t.Fatalf("an HTTP date: %+v", ve)
	}

	// Transport errors, for both calls: a closed connection, an expired deadline, a cancelled call.
	closer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_ = conn.Close()
		}
	}))
	defer closer.Close()
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body) // the server sees the client go only once the body is read
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer slow.Close()
	for _, cl := range bothCalls {
		ve := vendorError(t, cl.do(context.Background(), New(closer.Client()), target(closer.URL, "nova-3", nil)))
		if ve.Kind != core.ErrServer || ve.Message != "connection failed" {
			t.Fatalf("%s, closed connection: %+v", cl.name, ve)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		ve = vendorError(t, cl.do(ctx, New(slow.Client()), target(slow.URL, "nova-3", nil)))
		cancel()
		if ve.Kind != core.ErrTimeout {
			t.Fatalf("%s, expired deadline: %+v", cl.name, ve)
		}
		ctx, cancel = context.WithCancel(context.Background())
		time.AfterFunc(50*time.Millisecond, cancel)
		ve = vendorError(t, cl.do(ctx, New(slow.Client()), target(slow.URL, "nova-3", nil)))
		if ve.Kind != core.ErrCanceled {
			t.Fatalf("%s, cancelled: %+v", cl.name, ve)
		}
	}
}

func TestRegistered(t *testing.T) {
	info, ok := core.LookupAdapter("deepgram")
	if !ok {
		t.Fatal("adapter deepgram is not registered")
	}
	if !slices.Equal(info.Types, []core.OperationType{core.TypeTranscription, core.TypeSpeech, core.TypeRealtime}) ||
		!slices.Equal(info.Auth, []string{core.AuthHeader}) || info.KeyHeader != "Authorization" || info.Dialects {
		t.Fatalf("info = %+v", info)
	}
	a := New(nil)
	if a.Name() != "deepgram" {
		t.Fatalf("Name = %q", a.Name())
	}
	if _, err := a.Chat(context.Background(), core.Target{}, &core.Request{}); !errors.Is(err, core.ErrUnsupported) {
		t.Fatalf("Chat: %v", err)
	}
	if _, err := a.Embed(context.Background(), core.Target{}, &core.EmbedRequest{}); !errors.Is(err, core.ErrUnsupported) {
		t.Fatalf("Embed: %v", err)
	}
	var ad core.Adapter = a
	if _, ok := core.AdapterAs[core.Transcriber](ad); !ok {
		t.Fatal("the adapter is not a core.Transcriber")
	}
	if _, ok := core.AdapterAs[core.Speaker](ad); !ok {
		t.Fatal("the adapter is not a core.Speaker")
	}
}
