// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/cli"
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

// The CLI applies the server's rules for one body to the whole file, so a dry run fails where the import would: an
// experiment name or external_id on two lines, and a line naming an experiment by the name an earlier batch renames it
// from. Line 10001 starts the second batch, which each run refuses before sending it.
func TestABArchiveImportCLIWholeFile(t *testing.T) {
	srv := servertest.Start(t)
	dir := t.TempDir()
	experiment := func(name, id string) string {
		return fmt.Sprintf(`{"type":"experiment","name":%q,"arms":[{"name":"control","control":true}],`+
			`"origin_at":"2025-03-01T00:00:00Z","external_id":%q}`+"\n", name, id)
	}
	// Line 1 of the files of subject/new-r and subject/new-e renames these by external_id.
	if status, v := abArchivePost(t, srv, "", experiment("subject/old-r", "exp-subject/new-r")+
		experiment("subject/old-e", "exp-subject/new-e")); status != http.StatusOK {
		t.Fatalf("import: %d %v", status, v)
	}
	for _, c := range []struct{ name, last, want string }{
		{"subject/a", experiment("subject/a", "exp-other"), "line 10001: experiment subject/a is on line 1 too"},
		{"subject/b", experiment("subject/other", "exp-subject/b"), `line 10001: external_id "exp-subject/b" is on line 1 too`},
		{"subject/new-r", `{"type":"readout","experiment":"subject/old-r","at":"2025-03-21T00:00:00Z","payload":{},"external_id":"ro-old"}` + "\n",
			"line 10001: line 1 renames experiment subject/old-r to subject/new-r, but this line still names subject/old-r"},
		{"subject/new-e", experiment("subject/old-e", "exp-again"),
			"line 10001: line 1 renames experiment subject/old-e to subject/new-e, but this line still names subject/old-e"},
	} {
		file := filepath.Join(dir, strings.ReplaceAll(c.name, "/", "-")+".ndjson")
		if err := os.WriteFile(file, []byte(abArchiveLines(c.name, 9998)+c.last), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{{"--dry-run"}, nil} {
			_, stderr, code := srv.CLI(t, append([]string{"ab", "archive", "import", file}, args...)...)
			if code != cli.ExitError || !strings.Contains(stderr, "error: "+c.want+"\n") ||
				strings.Contains(stderr, "earlier batches were imported") != (args == nil) {
				t.Fatalf("import %s %v: exit %d, stderr %s", c.name, args, code, stderr)
			}
		}
	}
}
