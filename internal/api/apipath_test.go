// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "testing"

func TestIsAPIPath(t *testing.T) {
	for path, want := range map[string]bool{
		"/healthz": true, "/mcp": true, "/admin/v1/me": true, "/admin/": true, "/admin": true,
		"/auth/login": true, "/v1/chat/completions": true, "/v1": true, "/v2/rerank": true,
		"/": false, "/index.html": false, "/assets/index-1.js": false, "/favicon.svg": false,
		"/administrator": false, "/v1beta": false, "/healthz/x": false,
	} {
		if got := isAPIPath(path); got != want {
			t.Errorf("isAPIPath(%q) = %v, want %v", path, got, want)
		}
	}
}
