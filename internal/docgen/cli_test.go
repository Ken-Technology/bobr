// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package docgen

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/doclint"
)

// cliFixture is a schema with a catalog command (a positional, a required flag, a bool flag, a default),
// a CLI-only catalog command and an MCP one with a dash in a word, two local commands (schema, which the
// page names), and two exit codes.
func cliFixture() Schema {
	return Schema{
		Commands: []SchemaCommand{
			{Words: []string{"init"}, Summary: "create the first project", Usage: "bobr init --project <name> [--force] [--json]", Args: []SchemaArg{}},
			{Words: []string{"op", "set"}, Summary: "Change an operation", Write: true, MCP: true, Args: []SchemaArg{
				{Name: "model", Kind: "string", Help: "the model, <lab>/<model>", Required: true},
				{Name: "name", Kind: "string", Help: "the operation", Required: true, Positional: true},
				{Name: "force", Kind: "bool", Help: "replace | overwrite"},
				{Name: "limit", Kind: "int", Help: "the most rows", Default: "10"},
			}},
			{Words: []string{"tenant-key", "set"}, Summary: "Set a tenant key", Args: []SchemaArg{
				{Name: "tenant", Kind: "string", Help: "the tenant", Required: true, Positional: true},
				{Name: "value", Kind: "string", Help: "the key; - reads standard input", Required: true, Positional: true, Stdin: true},
			}},
			{Words: []string{"tenant-key", "mode"}, Summary: "Show the mode", MCP: true, Args: []SchemaArg{}},
			{Words: []string{"schema"}, Summary: "Print every command as JSON", Usage: "bobr schema [--json]", Args: []SchemaArg{}},
		},
		ExitCodes: []SchemaExit{{0, "success"}, {5, "bobr answered a 4xx | other"}},
	}
}

func cliPageText(t *testing.T, s Schema) string {
	t.Helper()
	files, err := cliPage(Input{Schema: s})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0].Path != "reference/cli.md" {
		t.Fatalf("files %v, want reference/cli.md", paths(files))
	}
	return string(files[0].Content)
}

// section returns the text of the section that starts with the line head, up to the next "## " line.
func section(t *testing.T, page, head string) string {
	t.Helper()
	i := strings.Index(page, "\n"+head+"\n")
	if i < 0 {
		t.Fatalf("no section %q in:\n%s", head, page)
	}
	rest := page[i+1+len(head):]
	if j := strings.Index(rest, "\n## "); j >= 0 {
		rest = rest[:j]
	}
	return rest
}

func TestCLIOneSectionPerCommand(t *testing.T) {
	page := cliPageText(t, cliFixture())
	var got []string
	for _, line := range strings.Split(page, "\n") {
		if strings.HasPrefix(line, "## ") {
			got = append(got, line)
		}
	}
	want := []string{"## bobr init", "## bobr op set", "## bobr tenant-key set", "## bobr tenant-key mode", "## bobr schema", "## Exit codes"}
	if !slices.Equal(got, want) {
		t.Fatalf("sections %q, want %q", got, want)
	}

	op := section(t, page, "## bobr op set")
	for _, s := range []string{
		"Change an operation",
		"Usage: `bobr op set <name> --model <string>` `[--force]` `[--limit <int>]`\n",
		"MCP tool: `op_set`. An audited write.",
		"| `<name>` | string | yes |  | the operation |",
		"| `--model` | string | yes |  | the model, \\<lab>/\\<model> |",
		"| `--force` | bool |  |  | replace \\| overwrite |",
		"| `--limit` | int |  | `10` | the most rows |",
	} {
		if !strings.Contains(op, s) {
			t.Errorf("bobr op set has no %q:\n%s", s, op)
		}
	}
	if strings.Index(op, "`<name>`") > strings.Index(op, "`--model`") {
		t.Errorf("the positional argument is not first:\n%s", op)
	}

	local := section(t, page, "## bobr init")
	for _, s := range []string{"create the first project", "Usage: `bobr init --project <name> [--force] [--json]`\n", "CLI only"} {
		if !strings.Contains(local, s) {
			t.Errorf("bobr init has no %q:\n%s", s, local)
		}
	}
	if strings.Contains(local, "| Argument |") || strings.Contains(local, "audited") {
		t.Errorf("a local command has an argument table or a write line:\n%s", local)
	}

	cliOnly := section(t, page, "## bobr tenant-key set")
	if !strings.Contains(cliOnly, "Usage: `bobr tenant-key set <tenant> <value>`\n") || !strings.Contains(cliOnly, "CLI only") ||
		strings.Contains(cliOnly, "MCP tool:") || strings.Contains(cliOnly, "audited") {
		t.Errorf("bobr tenant-key set:\n%s", cliOnly)
	}
	if !strings.Contains(section(t, page, "## bobr tenant-key mode"), "MCP tool: `tenant_key_mode`.") {
		t.Errorf("the tool name of bobr tenant-key mode is not tenant_key_mode")
	}

	exits := section(t, page, "## Exit codes")
	for _, s := range []string{"| Code | Meaning |", "| 0 | success |", "| 5 | bobr answered a 4xx \\| other |"} {
		if !strings.Contains(exits, s) {
			t.Errorf("the exit codes have no %q:\n%s", s, exits)
		}
	}

	if !strings.HasPrefix(page, "---\ntest: none\n---\n# CLI reference\n") || !strings.Contains(page, "(../cli.md)") {
		t.Errorf("the page does not start with its front matter and title, or does not link ../cli.md:\n%s", page[:200])
	}
	fence := regexp.MustCompile("(?m)^\\s*(```|~~~)")
	if fence.MatchString(page) {
		t.Errorf("the page has a fenced block, where the lint would read bobr lines as commands")
	}
}

// TestCLIPagePassesTheLint lints the page made from the fixture, with internal/doclint and the fixture as
// the schema: the usage lines in code spans must read as valid command lines.
func TestCLIPagePassesTheLint(t *testing.T) {
	s := cliFixture()
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"docs/nav.yaml": "sections: [Surfaces, Reference]\npages:\n" +
			"  - {path: cli.md, section: Surfaces, title: CLI, owner: t}\n" +
			"  - {path: reference/cli.md, section: Reference, title: CLI reference, owner: t}\n",
		"docs/reference/cli.md": cliPageText(t, s),
	})
	schema, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	problems, pages, _, err := doclint.Lint(doclint.Options{Root: root, Schema: schema})
	if err != nil {
		t.Fatal(err)
	}
	if pages != 1 || len(problems) > 0 {
		t.Fatalf("%d pages linted, problems: %v", pages, problems)
	}
}

func TestCLINeedsCommands(t *testing.T) {
	if _, err := cliPage(Input{}); err == nil {
		t.Fatal("an empty schema made a CLI page")
	}
}
