// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog_test

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

const (
	eiKitFile = "../../examples/evals/kit-results.json"
	eiKitMap  = "../../examples/evals/kit-map.yaml"
)

// eiImportKit imports the kit example with bobr eval import --json and answers the run.
func eiImportKit(t *testing.T, srv *servertest.Server) core.EvalRun {
	t.Helper()
	var ans struct {
		Runs    []core.EvalRun `json:"runs"`
		Results int            `json:"results"`
		Scores  int            `json:"scores"`
	}
	dsDecode(t, srv.MustCLI(t, "eval", "import", "--format", "json", "--file", eiKitFile, "--map", eiKitMap, "--json"), &ans)
	if len(ans.Runs) != 1 || ans.Results != 8 || ans.Scores != 16 || ans.Runs[0].Kind != core.RunKindImport {
		t.Fatalf("eval import --json: %+v", ans)
	}
	return ans.Runs[0]
}

func TestEvalImportCommand(t *testing.T) {
	srv := servertest.Start(t)
	eiImportKit(t, srv)
	out := srv.MustCLI(t, "eval", "import", "--format", "json", "--file", eiKitFile, "--map", eiKitMap)
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) != 3 || lines[0] != "imported 1 runs, 8 results, 16 scores" || !strings.HasSuffix(lines[1], "  small-1  8 results") ||
		!strings.HasPrefix(lines[2], "next: bobr eval show ") || !core.ValidID(strings.TrimPrefix(lines[2], "next: bobr eval show ")) {
		t.Fatalf("eval import printed:\n%s", out)
	}
	if _, errOut, code := srv.CLI(t, "eval", "import", "--format", "json", "--file", eiKitFile); code != 5 || !strings.Contains(errOut, "mapping") {
		t.Fatalf("eval import with no map: exit %d, %s", code, errOut)
	}
}

func TestEvalImportOriginCommand(t *testing.T) {
	srv := servertest.Start(t)
	args := []string{"eval", "import", "--format", "json", "--file", eiKitFile, "--map", eiKitMap,
		"--at", "2025-03-01T10:00:00Z", "--by", "alice", "--external-id", "kit-1"}
	var ans struct {
		Runs    []core.EvalRun `json:"runs"`
		Skipped []string       `json:"skipped"`
	}
	dsDecode(t, srv.MustCLI(t, append(args, "--json")...), &ans)
	if len(ans.Runs) != 1 || ans.Runs[0].ExternalID != "kit-1" || ans.Runs[0].CreatedBy != "alice" ||
		ans.Runs[0].CreatedAt.Format("2006-01-02T15:04:05Z07:00") != "2025-03-01T10:00:00Z" || len(ans.Skipped) != 0 {
		t.Fatalf("eval import --at --by --external-id: %+v", ans)
	}
	out := srv.MustCLI(t, args...)
	if out != "imported 0 runs, 0 results, 0 scores\nskipped 1 runs imported before: kit-1\n" {
		t.Fatalf("eval import again printed:\n%s", out)
	}
	if _, errOut, code := srv.CLI(t, "eval", "import", "--format", "json", "--file", eiKitFile, "--map", eiKitMap, "--at", "yesterday"); code == 0 ||
		!strings.Contains(errOut, "RFC 3339") {
		t.Fatalf("eval import --at yesterday: exit %d, %s", code, errOut)
	}
}

func TestEvalExportCommand(t *testing.T) {
	srv := servertest.Start(t)
	run := eiImportKit(t, srv)
	out := srv.MustCLI(t, "eval", "export", run.ID)
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) != 1+8 {
		t.Fatalf("eval export printed %d lines, want 9:\n%s", len(lines), out)
	}
	for i, line := range lines {
		var l struct {
			Type string          `json:"type"`
			Run  *core.EvalRun   `json:"run"`
			Res  json.RawMessage `json:"result"`
		}
		if err := json.Unmarshal([]byte(line), &l); err != nil {
			t.Fatalf("line %d is not one JSON object: %v: %s", i+1, err, line)
		}
		if (i == 0) != (l.Type == "run") || (i == 0 && l.Run.ID != run.ID) || (i > 0 && (l.Type != "result" || len(l.Res) == 0)) {
			t.Fatalf("line %d: %s", i+1, line)
		}
	}
	var all []json.RawMessage
	dsDecode(t, srv.MustCLI(t, "eval", "export", run.ID, "--json"), &all)
	if len(all) != 9 {
		t.Fatalf("eval export --json printed %d elements, want 9", len(all))
	}

	// What eval export prints is the file --format bobr reads.
	file := t.TempDir() + "/run.ndjson"
	if err := os.WriteFile(file, []byte(out), 0o600); err != nil {
		t.Fatal(err)
	}
	var ans struct {
		Runs    []core.EvalRun `json:"runs"`
		Results int            `json:"results"`
	}
	dsDecode(t, srv.MustCLI(t, "eval", "import", "--format", "bobr", "--file", file, "--json"), &ans)
	if len(ans.Runs) != 1 || ans.Results != 8 || ans.Runs[0].Candidates[0].Raw != "small-1" {
		t.Fatalf("eval import --format bobr: %+v", ans)
	}
}

func TestLabelImportIsCLIOnly(t *testing.T) {
	var tools []string
	for _, c := range catalog.All() {
		if !c.CLIOnly {
			tools = append(tools, catalog.ToolName(c))
		}
	}
	for _, want := range []string{"eval_import", "eval_export"} {
		if !slices.Contains(tools, want) {
			t.Errorf("the MCP tools have no %s", want)
		}
	}
	if slices.Contains(tools, "label_import") {
		t.Error("label_import is an MCP tool; labels come only from people")
	}
	for _, words := range [][]string{{"eval", "import"}, {"eval", "export"}, {"label", "import"}} {
		c, _, _ := catalog.Find(words)
		if c.Write {
			t.Errorf("bobr %s is a Write command; its route is not an audited registry write", strings.Join(words, " "))
		}
	}
}
