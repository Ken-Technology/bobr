// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

func TestAuditWriteSet(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	file := filepath.Join(t.TempDir(), "writes.json")
	if err := os.WriteFile(file, []byte(`{"title":"Add two groups","writes":[
		{"kind":"group","name":"billing","spec":{}},{"kind":"group","name":"sales","spec":{}},
		{"kind":"group","name":"support","patch":{}}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	dry := srv.MustCLI(t, "audit", "write-set", file, "--dry-run", "--reason", "plan")
	if !strings.Contains(dry, "would create group billing\n") || strings.Contains(dry, "change set 0") ||
		!strings.Contains(dry, "unchanged: group support\n") ||
		!strings.HasSuffix(dry, "dry run: change set \"Add two groups\" would hold 2 changes; nothing was written\n") {
		t.Fatalf("dry run printed %q", dry)
	}
	out := srv.MustCLI(t, "audit", "write-set", file, "--reason", "split support")
	m := regexp.MustCompile(`^change set (\d+): Add two groups \(2 changes\)\n`).FindStringSubmatch(out)
	if m == nil || !strings.Contains(out, "created group billing (change ") || !strings.Contains(out, "created group sales (change ") ||
		!strings.HasSuffix(out, "unchanged: group support\n") {
		t.Fatalf("write-set printed %q", out)
	}
	show := srv.MustCLI(t, "audit", "set", m[1])
	head := regexp.MustCompile(`^change set ` + m[1] + `: Add two groups \(2 changes\) by admin, \d{4}-\d\d-\d\d \d\d:\d\d\nsplit support\n`)
	if !head.MatchString(show) || !strings.Contains(show, "created group billing (change ") ||
		!strings.Contains(show, "created group sales (change ") {
		t.Fatalf("audit set printed %q", show)
	}

	// The same file again changes nothing: no set.
	if again := srv.MustCLI(t, "audit", "write-set", file, "--reason", "again"); again != "no changes\nunchanged: group billing, group sales, group support\n" {
		t.Fatalf("write-set again printed %q", again)
	}
	// One change: a plain change, no set line.
	one := filepath.Join(t.TempDir(), "one.json")
	if err := os.WriteFile(one, []byte(`{"writes":[{"kind":"group","name":"billing","delete":true}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := srv.MustCLI(t, "audit", "write-set", one, "--reason", "drop billing"); !strings.HasPrefix(got, "deleted group billing (change ") {
		t.Fatalf("write-set of one change printed %q", got)
	}

	// Refusals exit non-zero and write nothing; a bad id never reaches the server.
	if _, errOut, code := srv.CLI(t, "audit", "write-set", file+".missing", "--reason", "x"); code == 0 {
		t.Fatalf("write-set of a missing file exited 0: %s", errOut)
	}
	bad := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(bad, []byte(`[1, 2]`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, errOut, code := srv.CLI(t, "audit", "write-set", bad, "--reason", "x"); code == 0 || !strings.Contains(errOut, "the file must be a JSON object with writes") {
		t.Fatalf("write-set of a JSON array: exit %d, %s", code, errOut)
	}
	if _, errOut, code := srv.CLI(t, "audit", "set", "abc"); code == 0 || !strings.Contains(errOut, "the change set id must be a positive number") {
		t.Fatalf("audit set abc: exit %d, %s", code, errOut)
	}
	if _, errOut, code := srv.CLI(t, "audit", "set", "999999"); code == 0 || !strings.Contains(errOut, "change set 999999 does not exist") {
		t.Fatalf("audit set 999999: exit %d, %s", code, errOut)
	}
}
