// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package web

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func get(t *testing.T, h http.Handler, method, path string) (*http.Response, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
	resp := rec.Result()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func TestServesTheBuiltApp(t *testing.T) {
	h := newHandler(fstest.MapFS{
		"index.html":       {Data: []byte("<title>bobr</title>fallback")},
		"app/index.html":   {Data: []byte("<title>bobr</title>app")},
		"app/theme.js":     {Data: []byte("theme")},
		"app/assets/a.js":  {Data: []byte("console.log(1)")},
		"app/assets/f.css": {Data: []byte("a{}")},
	})

	resp, body := get(t, h, "GET", "/")
	if resp.StatusCode != 200 || body != "<title>bobr</title>app" {
		t.Fatalf("GET /: %d %q", resp.StatusCode, body)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("GET / Content-Type: %q", ct)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-cache" {
		t.Errorf("GET / Cache-Control: %q", cc)
	}
	if got := resp.Header.Get("Content-Security-Policy"); got != csp {
		t.Errorf("CSP: %q", got)
	}

	resp, body = get(t, h, "HEAD", "/")
	if resp.StatusCode != 200 || body != "" || resp.Header.Get("Cache-Control") != "no-cache" {
		t.Errorf("HEAD /: %d %q %q", resp.StatusCode, body, resp.Header.Get("Cache-Control"))
	}

	resp, body = get(t, h, "GET", "/assets/a.js")
	if resp.StatusCode != 200 || body != "console.log(1)" {
		t.Fatalf("GET /assets/a.js: %d %q", resp.StatusCode, body)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
		t.Errorf("asset Cache-Control: %q", cc)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "javascript") {
		t.Errorf("asset Content-Type: %q", ct)
	}

	resp, _ = get(t, h, "GET", "/theme.js")
	if resp.StatusCode != 200 || resp.Header.Get("Cache-Control") != "no-cache" {
		t.Errorf("GET /theme.js: %d %q", resp.StatusCode, resp.Header.Get("Cache-Control"))
	}

	for _, p := range []string{"/assets/", "/assets", "/nope.js", "/index.html/", "/app/index.html", "/../index.html"} {
		resp, _ := get(t, h, "GET", p)
		if resp.StatusCode != 404 {
			t.Errorf("GET %s: %d, want 404", p, resp.StatusCode)
		}
		for _, k := range []string{"Content-Security-Policy", "X-Content-Type-Options", "Referrer-Policy"} {
			if resp.Header.Get(k) == "" {
				t.Errorf("GET %s: no %s", p, k)
			}
		}
	}

	if resp, _ := get(t, h, "POST", "/"); resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("POST /: %d", resp.StatusCode)
	}
}

func TestServesTheFallbackWithoutTheApp(t *testing.T) {
	h := newHandler(fstest.MapFS{"index.html": {Data: []byte("<title>bobr</title>Run make web")}})
	resp, body := get(t, h, "GET", "/")
	if resp.StatusCode != 200 || !strings.Contains(body, "Run make web") {
		t.Fatalf("GET /: %d %q", resp.StatusCode, body)
	}
	if got := resp.Header.Get("Content-Security-Policy"); got != csp {
		t.Errorf("CSP: %q", got)
	}
	if got := resp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options: %q", got)
	}
	if got := resp.Header.Get("Referrer-Policy"); got != "same-origin" {
		t.Errorf("Referrer-Policy: %q", got)
	}
}

func TestHandlerServesTheEmbeddedPage(t *testing.T) {
	resp, body := get(t, Handler(), "GET", "/")
	if resp.StatusCode != 200 || !strings.Contains(body, "<title>bobr</title>") {
		t.Fatalf("GET /: %d %.200q", resp.StatusCode, body)
	}
}
