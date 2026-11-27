// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// bobr model import parses each --tier flag as one route tier, its vendors split at commas, in flag order.
func TestModelImportTiers(t *testing.T) {
	var mu sync.Mutex
	var got []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/admin/v1/catalog/models/acme/swift-1/import" {
			http.NotFound(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		got = body
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"object": {"kind": "model", "name": "swift-1", "version": 1}, "change": {"id": 9}}`)
	}))
	t.Cleanup(srv.Close)

	env := map[string]string{"BOBR_URL": srv.URL, "BOBR_KEY": "bobr_test", "HOME": t.TempDir()}
	out, stderr, code := run(env, "", "model", "import", "swift-1", "acme/swift-1", "--tier", "fake-a", "--tier", "fake-b,fake-c",
		"--reason", "demo")
	if code != 0 || out != "model swift-1 is now version 1 (change 9)\n" {
		t.Fatalf("model import: exit %d, stdout %q, stderr %q", code, out, stderr)
	}
	mu.Lock()
	defer mu.Unlock()
	if string(got) != `{"name":"swift-1","tiers":[["fake-a"],["fake-b","fake-c"]]}` {
		t.Errorf("sent %s, want tier 1 fake-a and tier 2 fake-b and fake-c", got)
	}
}
