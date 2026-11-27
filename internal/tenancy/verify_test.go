// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package tenancy_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/adapter/anthropic"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/outbound"
	"github.com/Ken-Technology/bobr/internal/tenancy"
)

// testVerifier is the verifier on the outbound client with private addresses allowed: every test server
// listens on loopback.
func testVerifier() tenancy.HTTPVerifier {
	return tenancy.HTTPVerifier{Client: outbound.NewClient(false)}
}

// keyVendor is a fake vendor that accepts only acme-1.
func keyVendor(t *testing.T) *fakevendor.Vendor {
	t.Helper()
	v := fakevendor.Start(t)
	v.Keys = []string{"acme-1"}
	return v
}

// recorder is an httptest server that answers every request with status and keeps what it received.
type recorder struct {
	*httptest.Server
	mu   sync.Mutex
	reqs []*http.Request
}

func record(t *testing.T, status int) *recorder {
	t.Helper()
	r := &recorder{}
	r.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		r.reqs = append(r.reqs, req.Clone(context.Background()))
		r.mu.Unlock()
		w.WriteHeader(status)
	}))
	t.Cleanup(r.Close)
	return r
}

func (r *recorder) requests() []*http.Request {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]*http.Request(nil), r.reqs...)
}

func TestHTTPVerifierAcceptsKey(t *testing.T) {
	v := keyVendor(t)
	got, err := testVerifier().Verify(context.Background(), core.VendorSpec{Adapter: "openai", BaseURL: v.URL + "/v1"}, "acme-1")
	if got != "ok" || err != nil {
		t.Fatalf("Verify = %q, %v, want ok", got, err)
	}
	reqs := v.Requests()
	if len(reqs) != 1 {
		t.Fatalf("the vendor got %d requests, want 1: %+v", len(reqs), reqs)
	}
	r := reqs[0]
	if r.Method != http.MethodGet || r.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer acme-1" {
		t.Errorf("request %s %s Authorization %q, want GET /v1/models Bearer acme-1", r.Method, r.Path, r.Header.Get("Authorization"))
	}
	if len(r.Body) != 0 {
		t.Errorf("the request has a body: %q", r.Body)
	}
	if r.Query != "" {
		t.Errorf("the request has a query string %q: the key goes only into its header", r.Query)
	}
}

func TestHTTPVerifierRefusesKey(t *testing.T) {
	v := keyVendor(t)
	got, err := testVerifier().Verify(context.Background(), core.VendorSpec{Adapter: "openai", BaseURL: v.URL + "/v1"}, "wrong-key")
	if !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("Verify = %q, %v, want an error wrapping ErrInvalid", got, err)
	}
	if err.Error() != "refused this key (401)" {
		t.Errorf("error text %q, want %q", err.Error(), "refused this key (401)")
	}
	if strings.Contains(err.Error(), "wrong-key") {
		t.Errorf("the error holds the key: %q", err.Error())
	}
	if got != "" {
		t.Errorf("Verify answered %q with the refusal, want \"\"", got)
	}
}

func TestHTTPVerifierAnthropic(t *testing.T) {
	v := keyVendor(t)
	got, err := testVerifier().Verify(context.Background(), core.VendorSpec{Adapter: "anthropic", BaseURL: v.URL}, "acme-1")
	if got != "ok" || err != nil {
		t.Fatalf("Verify = %q, %v, want ok", got, err)
	}
	reqs := v.Requests()
	if len(reqs) != 1 {
		t.Fatalf("the vendor got %d requests, want 1", len(reqs))
	}
	r := reqs[0]
	if r.Method != http.MethodGet || r.Path != "/v1/models" {
		t.Errorf("request %s %s, want GET /v1/models", r.Method, r.Path)
	}
	if r.Header.Get("x-api-key") != "acme-1" || r.Header.Get("anthropic-version") != anthropic.Version {
		t.Errorf("x-api-key %q anthropic-version %q, want acme-1 and %s", r.Header.Get("x-api-key"), r.Header.Get("anthropic-version"), anthropic.Version)
	}
	if _, ok := r.Header["Authorization"]; ok {
		t.Errorf("the request carries Authorization %q", r.Header.Get("Authorization"))
	}
}

func TestHTTPVerifierKeyHeader(t *testing.T) {
	v := keyVendor(t)
	spec := core.VendorSpec{Adapter: "openai", BaseURL: v.URL + "/v1", KeyHeader: "api-key",
		Headers: map[string]string{"X-Org": "o1", "Api-Key": "from-headers"}}
	got, err := testVerifier().Verify(context.Background(), spec, "acme-1")
	if got != "ok" || err != nil {
		t.Fatalf("Verify = %q, %v, want ok", got, err)
	}
	reqs := v.Requests()
	if len(reqs) != 1 {
		t.Fatalf("the vendor got %d requests, want 1", len(reqs))
	}
	h := reqs[0].Header
	if got := h.Values("api-key"); len(got) != 1 || got[0] != "acme-1" {
		t.Errorf("api-key %q, want only acme-1: the key replaces a vendor header of the same name", got)
	}
	if h.Get("X-Org") != "o1" {
		t.Errorf("X-Org %q, want o1", h.Get("X-Org"))
	}
	if _, ok := h["Authorization"]; ok {
		t.Errorf("the request carries Authorization %q", h.Get("Authorization"))
	}
	if reqs[0].Path != "/v1/models" {
		t.Errorf("path %s, want /v1/models", reqs[0].Path)
	}
}

// TestHTTPVerifierAnthropicKeyHeader: an anthropic vendor with key_header sends the key in that header and still
// sends anthropic-version.
func TestHTTPVerifierAnthropicKeyHeader(t *testing.T) {
	srv := record(t, http.StatusOK)
	got, err := testVerifier().Verify(context.Background(), core.VendorSpec{Adapter: "anthropic", BaseURL: srv.URL, KeyHeader: "X-Key"}, "acme-1")
	if got != "ok" || err != nil {
		t.Fatalf("Verify = %q, %v, want ok", got, err)
	}
	reqs := srv.requests()
	if len(reqs) != 1 {
		t.Fatalf("the server got %d requests, want 1", len(reqs))
	}
	r := reqs[0]
	if r.URL.Path != "/v1/models" || r.Header.Get("X-Key") != "acme-1" || r.Header.Get("anthropic-version") != anthropic.Version {
		t.Errorf("path %s X-Key %q anthropic-version %q, want /v1/models, acme-1 and %s",
			r.URL.Path, r.Header.Get("X-Key"), r.Header.Get("anthropic-version"), anthropic.Version)
	}
	if _, ok := r.Header["X-Api-Key"]; ok {
		t.Errorf("the request carries x-api-key %q", r.Header.Get("x-api-key"))
	}
}

// TestHTTPVerifierLongAnswer: a 2xx answer longer than the 64 KB the verifier reads is still ok.
func TestHTTPVerifierLongAnswer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", 200<<10)))
	}))
	t.Cleanup(srv.Close)
	got, err := testVerifier().Verify(context.Background(), core.VendorSpec{Adapter: "openai", BaseURL: srv.URL + "/v1"}, "acme-1")
	if got != "ok" || err != nil {
		t.Errorf("Verify = %q, %v, want ok", got, err)
	}
}

func TestHTTPVerifierStatuses(t *testing.T) {
	for _, c := range []struct {
		status  int
		want    string
		refused bool
	}{
		{http.StatusOK, "ok", false},
		{http.StatusNoContent, "ok", false},
		{http.StatusUnauthorized, "", true},
		{http.StatusForbidden, "", true},
		{http.StatusNotFound, "unverified", false},
		{http.StatusTooManyRequests, "unverified", false},
		{http.StatusInternalServerError, "unverified", false},
		{http.StatusServiceUnavailable, "unverified", false},
	} {
		srv := record(t, c.status)
		got, err := testVerifier().Verify(context.Background(), core.VendorSpec{Adapter: "openai", BaseURL: srv.URL + "/v1"}, "acme-1")
		switch {
		case c.refused:
			want := map[int]string{401: "refused this key (401)", 403: "refused this key (403)"}[c.status]
			if !errors.Is(err, core.ErrInvalid) || err.Error() != want || got != "" {
				t.Errorf("status %d: Verify = %q, %v, want the refusal %q", c.status, got, err, want)
			}
		case got != c.want || err != nil:
			t.Errorf("status %d: Verify = %q, %v, want %q", c.status, got, err, c.want)
		}
		if n := len(srv.requests()); n != 1 {
			t.Errorf("status %d: the server got %d requests, want 1", c.status, n)
		}
	}

	// A redirect is not followed: the second handler never hears from the verifier.
	var followed sync.Mutex
	reached := false
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		followed.Lock()
		reached = true
		followed.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(second.Close)
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, second.URL+"/v1/models", http.StatusFound)
	}))
	t.Cleanup(first.Close)
	got, err := testVerifier().Verify(context.Background(), core.VendorSpec{Adapter: "openai", BaseURL: first.URL + "/v1"}, "acme-1")
	if got != "unverified" || err != nil {
		t.Errorf("302: Verify = %q, %v, want unverified", got, err)
	}
	followed.Lock()
	defer followed.Unlock()
	if reached {
		t.Error("the verifier followed the redirect")
	}
}

func TestHTTPVerifierTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(10 * time.Second):
		}
	}))
	t.Cleanup(srv.Close)
	v := testVerifier()
	v.Timeout = 100 * time.Millisecond
	start := time.Now()
	got, err := v.Verify(context.Background(), core.VendorSpec{Adapter: "openai", BaseURL: srv.URL + "/v1"}, "acme-1")
	if got != "unverified" || err != nil {
		t.Errorf("Verify = %q, %v, want unverified", got, err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("Verify took %s, want under 2s", d)
	}
}

func TestHTTPVerifierUnknownAdapter(t *testing.T) {
	srv := record(t, http.StatusOK)
	got, err := testVerifier().Verify(context.Background(), core.VendorSpec{Adapter: "other", BaseURL: srv.URL}, "acme-1")
	if got != "unverified" || err != nil {
		t.Errorf("no key_header: Verify = %q, %v, want unverified", got, err)
	}
	if n := len(srv.requests()); n != 0 {
		t.Fatalf("no key_header: the server got %d requests, want none", n)
	}

	got, err = testVerifier().Verify(context.Background(), core.VendorSpec{Adapter: "other", BaseURL: srv.URL, KeyHeader: "X-Key"}, "acme-1")
	if got != "ok" || err != nil {
		t.Errorf("key_header X-Key: Verify = %q, %v, want ok", got, err)
	}
	reqs := srv.requests()
	if len(reqs) != 1 {
		t.Fatalf("key_header X-Key: the server got %d requests, want 1", len(reqs))
	}
	if r := reqs[0]; r.Method != http.MethodGet || r.URL.Path != "/models" || r.Header.Get("X-Key") != "acme-1" {
		t.Errorf("request %s %s X-Key %q, want GET /models acme-1", r.Method, r.URL.Path, r.Header.Get("X-Key"))
	}
}

func TestHTTPVerifierBaseURLSlash(t *testing.T) {
	srv := record(t, http.StatusOK)
	got, err := testVerifier().Verify(context.Background(), core.VendorSpec{Adapter: "openai", BaseURL: srv.URL + "/v1/"}, "acme-1")
	if got != "ok" || err != nil {
		t.Fatalf("Verify = %q, %v, want ok", got, err)
	}
	reqs := srv.requests()
	if len(reqs) != 1 || reqs[0].URL.Path != "/v1/models" {
		t.Fatalf("requests %v, want one to /v1/models", reqs)
	}
}

// TestHTTPVerifierBadBaseURL: a base URL Go cannot build a request from is "unverified", not an error.
func TestHTTPVerifierBadBaseURL(t *testing.T) {
	got, err := testVerifier().Verify(context.Background(), core.VendorSpec{Adapter: "openai", BaseURL: "http://[::1"}, "acme-1")
	if got != "unverified" || err != nil {
		t.Errorf("Verify = %q, %v, want unverified", got, err)
	}
}

// TestHTTPVerifierNilClient: a verifier built with no client uses the outbound client with private addresses
// denied, so a loopback vendor is never reached.
func TestHTTPVerifierNilClient(t *testing.T) {
	srv := record(t, http.StatusOK)
	got, err := tenancy.HTTPVerifier{}.Verify(context.Background(), core.VendorSpec{Adapter: "openai", BaseURL: srv.URL + "/v1"}, "acme-1")
	if got != "unverified" || err != nil {
		t.Errorf("Verify = %q, %v, want unverified", got, err)
	}
	if n := len(srv.requests()); n != 0 {
		t.Errorf("the loopback server got %d requests, want none", n)
	}
}

// TestHTTPVerifierNilClientShared: every verifier built with no client checks on one shared client, so a check
// does not leave a new connection pool behind. A verifier given a client keeps its own.
func TestHTTPVerifierNilClientShared(t *testing.T) {
	a, b := tenancy.VerifyClient(tenancy.HTTPVerifier{}), tenancy.VerifyClient(tenancy.HTTPVerifier{Timeout: time.Second})
	if a == nil || a != b {
		t.Errorf("two verifiers with no client check on %p and %p, want one shared client", a, b)
	}
	own := outbound.NewClient(false)
	if got := tenancy.VerifyClient(tenancy.HTTPVerifier{Client: own}); got != own {
		t.Errorf("a verifier given a client checks on %p, want its own %p", got, own)
	}
}

func TestUnverifiedStillAnswersUnverified(t *testing.T) {
	srv := record(t, http.StatusOK)
	got, err := tenancy.Unverified{}.Verify(context.Background(), core.VendorSpec{Adapter: "openai", BaseURL: srv.URL + "/v1"}, "acme-1")
	if got != "unverified" || err != nil {
		t.Errorf("Verify = %q, %v, want unverified", got, err)
	}
	if n := len(srv.requests()); n != 0 {
		t.Errorf("the server got %d requests, want none", n)
	}
}

// TestHTTPVerifierSendsOnlyHeaderKeys: a vendor whose secret is not a header key (a Vertex service account, say)
// or that is on a platform is "unverified" with no request, so a tenant's service-account key is never sent as
// x-api-key.
func TestHTTPVerifierSendsOnlyHeaderKeys(t *testing.T) {
	srv := record(t, http.StatusOK)
	const saKey = `{"type":"service_account","private_key":"-----BEGIN PRIVATE KEY-----\nMII\n-----END PRIVATE KEY-----\n"}`
	for _, spec := range []core.VendorSpec{
		{Adapter: "anthropic", BaseURL: srv.URL, Platform: "vertex", Region: "us-east5", Auth: core.AuthGoogleServiceAccount},
		{Adapter: "anthropic", BaseURL: srv.URL, Platform: "vertex", Region: "us-east5", Project: "p1"},
		{Adapter: "anthropic", BaseURL: srv.URL, Auth: core.AuthGoogleServiceAccount},
		{Adapter: "anthropic", BaseURL: srv.URL, Auth: core.AuthGoogleServiceAccount, KeyHeader: "X-Key"},
	} {
		got, err := testVerifier().Verify(context.Background(), spec, saKey)
		if got != "unverified" || err != nil {
			t.Errorf("%+v: Verify = %q, %v, want unverified", spec, got, err)
		}
	}
	if n := len(srv.requests()); n != 0 {
		t.Fatalf("the vendor got %d requests, want none", n)
	}
}
