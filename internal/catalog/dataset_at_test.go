// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

func TestDatasetAddAtCLI(t *testing.T) {
	srv := servertest.Start(t)
	for _, args := range [][]string{
		{"vendor", "add", "fake-a", "--adapter", "openai", "--base-url", "http://127.0.0.1:9901/v1"},
		{"model", "add", "small-1", "--tier", "fake-a", "--price-input", "1", "--price-output", "2"},
		{"group", "add", "support"},
		{"op", "add", "support.reply", "--group", "support", "--model", "small-1"},
		{"dataset", "create", "gold", "--op", "support.reply", "--reason", "test"},
	} {
		srv.MustCLI(t, args...)
	}
	file := filepath.Join(t.TempDir(), "cases.jsonl")
	line := `{"id":"c01","input":{"messages":[{"role":"user","content":[{"type":"text","text":"hello"}]}]}}`
	if err := os.WriteFile(file, []byte(line+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, errOut, code := srv.CLI(t, "dataset", "add", "gold", "--file", file, "--at", "soon", "--reason", "test"); code == 0 ||
		!strings.Contains(errOut, "RFC 3339") {
		t.Fatalf("bad --at: %d %q", code, errOut)
	}
	if _, errOut, code := srv.CLI(t, "dataset", "add", "gold", "--from-calls", "--since", "7d", "--at", "2025-03-01T10:00:00Z", "--reason", "test"); code == 0 ||
		!strings.Contains(errOut, "--at goes with --file") {
		t.Fatalf("--at with --from-calls: %d %q", code, errOut)
	}
	srv.MustCLI(t, "dataset", "add", "gold", "--file", file, "--at", "2025-03-01T10:00:00Z", "--reason", "test")
	if out := srv.MustCLI(t, "dataset", "show", "gold", "--json"); !strings.Contains(out, "2025-03-01T10:00:00Z") {
		t.Fatalf("dataset show %s, want created at 2025-03-01T10:00:00Z", out)
	}
}

func TestCommentAddAtCLI(t *testing.T) {
	srv := cmtServer(t)
	if _, errOut, code := srv.CLI(t, "comment", "add", "--session", "sess-42", "--text", "x", "--at", "soon"); code == 0 ||
		!strings.Contains(errOut, "RFC 3339") {
		t.Fatalf("bad --at: %d %q", code, errOut)
	}
	srv.MustCLI(t, "comment", "add", "--session", "sess-42", "--text", "asked twice", "--at", "2025-03-01T10:00:00Z", "--author", "alice")
	if out := srv.MustCLI(t, "comment", "list", "--session", "sess-42"); out != "2025-03-01T10:00:00Z alice: asked twice\n" {
		t.Fatalf("comment list: %q, want alice's comment at 2025-03-01T10:00:00Z", out)
	}
}
