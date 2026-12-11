// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// abArchiveCLIResult is what bobr ab archive import --json prints.
type abArchiveCLIResult struct {
	core.ABArchiveResult
	Lines int64 `json:"lines"`
}

func TestABArchiveImportCLI(t *testing.T) {
	srv := servertest.Start(t)
	dir := t.TempDir()
	// 10,001 assignments make two batches; the last line's readout names the experiment of line 1, in batch one.
	file := filepath.Join(dir, "archive.ndjson")
	body := abArchiveLines("subject/short", 10001) + `{"type":"readout","experiment":"subject/short","at":"2025-03-21T00:00:00Z",` +
		`"payload":{"final":true},"external_id":"ro-final"}` + "\n"
	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) abArchiveCLIResult {
		t.Helper()
		var r abArchiveCLIResult
		if err := json.Unmarshal([]byte(srv.MustCLI(t, append([]string{"ab", "archive", "import", file, "--json"}, args...)...)), &r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	for _, args := range [][]string{{"--dry-run"}, nil} {
		r := run(args...)
		if r.Lines != 10004 || r.Experiments.Inserted != 1 || r.Readouts.Inserted != 2 || r.Assignments.Inserted != 10001 ||
			len(r.UnknownExperiments) != 0 || r.DryRun != (args != nil) {
			t.Fatalf("import %v: %+v", args, r)
		}
	}
	if r := run(); r.Experiments.Unchanged != 1 || r.Readouts.Skipped != 2 || r.Assignments.Skipped != 10001 {
		t.Fatalf("import again: %+v", r)
	}

	ghost := filepath.Join(dir, "ghost.ndjson")
	if err := os.WriteFile(ghost, []byte("\n"+abArchiveGhost), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"--dry-run"}, nil} {
		// The dry run fails on this side (exit 1); the import gets the server's 400 (the API exit code).
		_, stderr, code := srv.CLI(t, append([]string{"ab", "archive", "import", ghost}, args...)...)
		if code == 0 || !strings.Contains(stderr, "line 2: experiment ghost is not archived") {
			t.Fatalf("import %v of an unknown experiment: exit %d, stderr %s", args, code, stderr)
		}
	}
}
