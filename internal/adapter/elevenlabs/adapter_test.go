// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package elevenlabs

import (
	"context"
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

// sent is one request the stub vendor got.
type sent struct {
	Method, Path, EscapedPath, RawQuery string
	Header                              http.Header
	Body                                []byte
}

// stubVendor is an httptest server that records each request and answers what the test set.
type stubVendor struct {
	*httptest.Server
	mu     sync.Mutex
	got    []sent
	status int               // 0 means 200
	header map[string]string // answer headers
	body   []byte
}

func newStub(t *testing.T, status int, header map[string]string, body []byte) *stubVendor {
	t.Helper()
	s := &stubVendor{status: status, header: header, body: body}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.got = append(s.got, sent{Method: r.Method, Path: r.URL.Path, EscapedPath: r.URL.EscapedPath(), RawQuery: r.URL.RawQuery,
			Header: r.Header.Clone(), Body: b})
		status, header, body := s.status, s.header, s.body
		s.mu.Unlock()
		for k, v := range header {
			w.Header().Set(k, v)
		}
		if status == 0 {
			status = http.StatusOK
		}
		w.WriteHeader(status)
		_, _ = w.Write(body)
	}))
	t.Cleanup(s.Close)
	return s
}

// requests is how many requests the stub got.
func (s *stubVendor) requests() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.got)
}

// last is the last request the stub got.
func (s *stubVendor) last(t *testing.T) sent {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.got) == 0 {
		t.Fatal("the stub vendor got no request")
	}
	return s.got[len(s.got)-1]
}

// target is vendor fake-el at url with key k-el and the given vendor model.
func target(url, vendorModel string) core.Target {
	return core.Target{Project: "demo", Model: "el-voice", Vendor: "fake-el", Adapter: "elevenlabs", BaseURL: url,
		APIKey: "k-el", VendorModel: vendorModel}
}

// golden reads a file of testdata.
func golden(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// vendorError asserts err is a *core.VendorError of kind and returns it.
func vendorError(t *testing.T, err error, kind core.ErrorKind) *core.VendorError {
	t.Helper()
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Kind != kind {
		t.Fatalf("error = %v, want kind %s", err, kind)
	}
	return ve
}

// TestErrorClasses runs one recorded ElevenLabs error answer per error class through both calls.
func TestErrorClasses(t *testing.T) {
	cases := []struct {
		name, file string
		status     int
		header     map[string]string
		kind       core.ErrorKind
		message    string
		retry      time.Duration
	}{
		{"quota", "error_billing.json", 401, nil, core.ErrBilling, "This request exceeds your quota of 10000.", 0},
		{"voice not found", "error_voice_not_found.json", 404, nil, core.ErrBadRequest, "A voice with the voice_id v-123 was not found.", 0},
		{"rate limit", "error_rate_limit.json", 429, map[string]string{"Retry-After": "2"}, core.ErrRateLimit, "Too many concurrent requests.", 2 * time.Second},
		{"server", "error_server.json", 500, nil, core.ErrServer, "An internal server error occurred.", 0},
		{"gateway timeout", "error_timeout.txt", 504, nil, core.ErrTimeout, "Gateway Timeout", 0},
		{"request timeout", "error_timeout.txt", 408, nil, core.ErrTimeout, "Request Timeout", 0},
		{"invalid key", "error_auth.json", 401, nil, core.ErrAuth, "Invalid API key", 0},
		{"forbidden", "error_forbidden.json", 403, nil, core.ErrAuth, "The API key you used is missing the permission", 0},
		{"not found", "error_not_found.json", 404, nil, core.ErrUnavailable, "Not Found", 0},
		{"validation", "error_validation.json", 422, nil, core.ErrBadRequest, "field required", 0},
	}
	for _, c := range cases {
		stub := newStub(t, c.status, c.header, golden(t, c.file))
		a := New(stub.Client())
		_, speakErr := a.Speak(context.Background(), target(stub.URL, "eleven_flash_v2_5"), &core.SpeakRequest{Input: "Hi", Voice: "v-123", MaxBytes: 1 << 20})
		_, sttErr := a.Transcribe(context.Background(), target(stub.URL, "scribe_v1"), &core.TranscribeRequest{Media: core.MediaInput{Data: []byte("RIFF")}})
		for call, err := range map[string]error{"speak": speakErr, "transcribe": sttErr} {
			var ve *core.VendorError
			if !errors.As(err, &ve) || ve.Kind != c.kind || ve.HTTPStatus != c.status || ve.RetryAfter != c.retry ||
				!strings.HasPrefix(ve.Message, c.message) {
				t.Errorf("%s, %s: error = %v (retry after %v), want %s %q", c.name, call, err, ve.RetryAfter, c.kind, c.message)
			}
		}
	}

	// The second msg of a 422 list is not read; a message is cut to 300 bytes on a character boundary.
	if ve := classify(422, http.Header{}, golden(t, "error_validation.json")); ve.Message != "field required" {
		t.Errorf("422 message = %q", ve.Message)
	}
	long := `{"detail": {"status": "x", "message": "` + strings.Repeat("é", 200) + `"}}`
	if ve := classify(400, http.Header{}, []byte(long)); len(ve.Message) != 300 || ve.Message != strings.Repeat("é", 150) {
		t.Errorf("long message: %d bytes", len(ve.Message))
	}
	// quota_exceeded is billing whatever the status.
	if ve := classify(429, http.Header{}, golden(t, "error_billing.json")); ve.Kind != core.ErrBilling {
		t.Errorf("quota with 429 = %s", ve.Kind)
	}
	// Retry-After as an HTTP date, and a wait above one hour cut to one hour.
	at := time.Now().Add(30 * time.Second).UTC().Format(http.TimeFormat)
	if ve := classify(429, http.Header{"Retry-After": {at}}, nil); ve.RetryAfter <= 20*time.Second || ve.RetryAfter > 30*time.Second {
		t.Errorf("date Retry-After = %v", ve.RetryAfter)
	}
	if ve := classify(429, http.Header{"Retry-After": {"7200"}}, nil); ve.RetryAfter != time.Hour {
		t.Errorf("long Retry-After = %v", ve.RetryAfter)
	}

	// A connection closed before any answer is server_error.
	closed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_ = conn.Close()
		}
	}))
	defer closed.Close()
	a := New(closed.Client())
	_, err := a.Speak(context.Background(), target(closed.URL, "eleven_flash_v2_5"), &core.SpeakRequest{Input: "Hi", Voice: "v-123", MaxBytes: 1 << 20})
	vendorError(t, err, core.ErrServer)
	_, err = a.Transcribe(context.Background(), target(closed.URL, "scribe_v1"), &core.TranscribeRequest{Media: core.MediaInput{Data: []byte("RIFF")}})
	vendorError(t, err, core.ErrServer)

	// A context whose deadline passed is timeout; a cancelled one is canceled.
	slow := newStub(t, 200, nil, []byte("{}"))
	expired, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	a = New(slow.Client())
	_, err = a.Speak(expired, target(slow.URL, "eleven_flash_v2_5"), &core.SpeakRequest{Input: "Hi", Voice: "v-123", MaxBytes: 1 << 20})
	vendorError(t, err, core.ErrTimeout)
	_, err = a.Transcribe(expired, target(slow.URL, "scribe_v1"), &core.TranscribeRequest{Media: core.MediaInput{Data: []byte("RIFF")}})
	vendorError(t, err, core.ErrTimeout)
	canceled, stop := context.WithCancel(context.Background())
	stop()
	_, err = a.Speak(canceled, target(slow.URL, "eleven_flash_v2_5"), &core.SpeakRequest{Input: "Hi", Voice: "v-123", MaxBytes: 1 << 20})
	vendorError(t, err, core.ErrCanceled)
}

func TestRegistered(t *testing.T) {
	info, ok := core.LookupAdapter("elevenlabs")
	if !ok {
		t.Fatal("elevenlabs is not registered")
	}
	if !slices.Equal(info.Types, []core.OperationType{core.TypeTranscription, core.TypeSpeech}) ||
		!slices.Equal(info.Auth, []string{core.AuthHeader}) || info.KeyHeader != "xi-api-key" {
		t.Fatalf("info = %+v", info)
	}
	a := New(nil)
	if a.Name() != "elevenlabs" {
		t.Fatalf("name = %q", a.Name())
	}
	if _, err := a.Chat(context.Background(), core.Target{}, &core.Request{}); !errors.Is(err, core.ErrUnsupported) {
		t.Fatalf("chat error = %v", err)
	}
	if _, err := a.Embed(context.Background(), core.Target{}, &core.EmbedRequest{}); !errors.Is(err, core.ErrUnsupported) {
		t.Fatalf("embed error = %v", err)
	}
	// A vendor spec may name the adapter, with header auth and a key_header.
	spec := `{"adapter":"elevenlabs","base_url":"https://api.elevenlabs.io","auth":"header","key_header":"X-Key"}`
	if _, err := core.DecodeSpec(core.KindVendor, []byte(spec)); err != nil {
		t.Fatalf("vendor spec: %v", err)
	}
}
