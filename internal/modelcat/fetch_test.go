// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/outbound"
)

// fetchService is a service with the outbound client and no store, for fetches.
func fetchService(t *testing.T, cfg config.Config) *Service {
	t.Helper()
	s, _ := newTestService(t)
	s.client = outbound.NewClient(false)
	s.cfg = cfg
	return s
}

func TestFetchRefusesOtherHostRedirect(t *testing.T) {
	s := fetchService(t, config.Config{})
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"other":true}`)) }))
	t.Cleanup(other.Close)
	var hops atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/away":
			http.Redirect(w, r, other.URL+"/x", http.StatusFound)
		case "/here":
			http.Redirect(w, r, "/final", http.StatusFound)
		case "/loop":
			hops.Add(1)
			http.Redirect(w, r, "/loop", http.StatusFound)
		case "/final":
			w.Write([]byte(`{"ok":true}`))
		}
	}))
	t.Cleanup(srv.Close)
	ctx := context.Background()

	_, _, err := s.fetchPublic(ctx, srv.URL+"/away?token=secret", core.SourceState{})
	if err == nil || !strings.Contains(err.Error(), "another host") || strings.Contains(err.Error(), "secret") {
		t.Fatalf("a redirect to another host: %v, want refused, with no query in the text", err)
	}
	body, _, err := s.fetchPublic(ctx, srv.URL+"/here", core.SourceState{})
	if err != nil || string(body) != `{"ok":true}` {
		t.Fatalf("a redirect to the same host: %q %v, want followed", body, err)
	}
	if _, _, err := s.fetchPublic(ctx, srv.URL+"/loop", core.SourceState{}); err == nil || hops.Load() != 4 {
		t.Fatalf("a redirect loop: %v after %d requests, want refused on the fourth redirect", err, hops.Load())
	}
}

func TestFetchCapsBody(t *testing.T) {
	s := fetchService(t, config.Config{})
	size := maxListingBody
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(strings.Repeat("x", size)))
	}))
	t.Cleanup(srv.Close)
	tg := core.Target{Vendor: "v", Adapter: "openai", BaseURL: srv.URL}
	if body, err := s.fetchListing(context.Background(), tg, "/models", nil, ""); err != nil || len(body) != maxListingBody {
		t.Fatalf("a body at the cap: %d bytes, %v", len(body), err)
	}
	size = maxListingBody + 1
	_, err := s.fetchListing(context.Background(), tg, "/models", nil, "")
	if err == nil || !strings.Contains(err.Error(), "the answer is larger than 5242880 bytes") {
		t.Fatalf("a body one byte over the cap: %v", err)
	}
}

func TestFetchConditional(t *testing.T) {
	s := fetchService(t, config.Config{})
	var got []http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Header.Clone())
		if r.Header.Get("If-None-Match") == `"v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		w.Header().Set("Last-Modified", "Fri, 20 Nov 2026 09:00:00 GMT")
		w.Write([]byte("abc"))
	}))
	t.Cleanup(srv.Close)
	body, res, err := s.fetchPublic(context.Background(), srv.URL, core.SourceState{})
	if err != nil || string(body) != "abc" || res.NotModified || res.ETag != `"v1"` ||
		res.SHA256 != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Fatalf("first fetch: %q %+v %v", body, res, err)
	}
	if got[0].Get("If-None-Match") != "" {
		t.Errorf("first fetch sent If-None-Match %q", got[0].Get("If-None-Match"))
	}
	body, res2, err := s.fetchPublic(context.Background(), srv.URL, core.SourceState{ETag: res.ETag, LastModified: res.LastModified})
	if err != nil || body != nil || !res2.NotModified || res2.ETag != `"v1"` {
		t.Fatalf("second fetch: %q %+v %v, want not modified", body, res2, err)
	}
	if got[1].Get("If-None-Match") != `"v1"` || got[1].Get("If-Modified-Since") != "Fri, 20 Nov 2026 09:00:00 GMT" {
		t.Errorf("second fetch sent %v", got[1])
	}
}

func TestFetchPublicOffline(t *testing.T) {
	s := fetchService(t, config.Config{CatalogOffline: true})
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	t.Cleanup(srv.Close)
	_, _, err := s.fetchPublic(context.Background(), srv.URL, core.SourceState{})
	if !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), "BOBR_CATALOG_OFFLINE") || hits.Load() != 0 {
		t.Fatalf("offline: %v and %d requests, want refused before any request", err, hits.Load())
	}
}

func TestFetchErrorStatus(t *testing.T) {
	s := fetchService(t, config.Config{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "the body says sk-secret", http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	_, _, err := s.fetchPublic(context.Background(), srv.URL+"/api.json?k=1", core.SourceState{})
	if err == nil || err.Error() != "GET "+srv.URL+"/api.json: HTTP 500" {
		t.Fatalf("an HTTP 500: %v", err)
	}
}

// TestFetchListingSendsOnlyHeaderKeys: a vendor whose secret is not a header key (a Vertex service account, say)
// or that is on a platform is refused before any request, so the secret is never sent as x-api-key.
func TestFetchListingSendsOnlyHeaderKeys(t *testing.T) {
	rec := newRecorder(t, func(int, *http.Request) (int, string) { return http.StatusOK, `{"data":[]}` })
	const saKey = `{"type":"service_account","private_key":"-----BEGIN PRIVATE KEY-----\nMII\n-----END PRIVATE KEY-----\n"}`
	for _, tc := range []struct {
		name string
		spec core.VendorSpec
	}{
		{"vertex service account", core.VendorSpec{Adapter: "anthropic", Platform: "vertex", Region: "us-east5", Auth: core.AuthGoogleServiceAccount}},
		{"vertex header key", core.VendorSpec{Adapter: "anthropic", Platform: "vertex", Region: "us-east5", Project: "p1"}},
		{"service account, no platform", core.VendorSpec{Adapter: "anthropic", Auth: core.AuthGoogleServiceAccount}},
	} {
		tc.spec.BaseURL, tc.spec.Catalog = rec.srv.URL, &core.VendorCatalog{Provider: "anthropic", Prices: "catalog"}
		tg := core.Target{Vendor: "fake-va", Adapter: "anthropic", BaseURL: rec.srv.URL, APIKey: saKey, VendorSpec: tc.spec}
		for _, ln := range []string{"anthropic", "openai"} {
			_, err := listers[ln](fetchService(t, config.Config{})).List(context.Background(), tg)
			if err == nil || !strings.HasSuffix(err.Error(), "bobr lists only vendors whose key goes in a header") || strings.Contains(err.Error(), "PRIVATE") {
				t.Errorf("%s, lister %s: %v", tc.name, ln, err)
			}
		}
	}
	if n := len(rec.requests()); n != 0 {
		t.Fatalf("the vendor got %d requests, want none", n)
	}
}
