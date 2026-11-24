// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

func TestWebApp(t *testing.T) {
	srv := servertest.Start(t)

	resp, body := srv.Do(t, "GET", "/", "", "Authorization", "")
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") ||
		!strings.Contains(string(body), "<title>bobr</title>") {
		t.Fatalf("GET /: %d %q %.200s", resp.StatusCode, resp.Header.Get("Content-Type"), body)
	}
	if csp := resp.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'self'") || !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Fatalf("CSP: %q", csp)
	}
	if resp, body := srv.Do(t, "GET", "/admin/v1/nope", "", "Authorization", ""); resp.StatusCode != 404 ||
		!strings.Contains(string(body), `"not_found"`) {
		t.Fatalf("API 404: %d %s", resp.StatusCode, body)
	}
	if resp, body := srv.Do(t, "POST", "/", "", "Authorization", ""); resp.StatusCode != 404 || !strings.Contains(string(body), `"error"`) {
		t.Fatalf("POST /: %d %s", resp.StatusCode, body)
	}
	if resp, _ := srv.Do(t, "GET", "/nope.js", "", "Authorization", ""); resp.StatusCode != 404 {
		t.Fatalf("missing file: %d", resp.StatusCode)
	}
}
