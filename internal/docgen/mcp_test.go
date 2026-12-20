// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package docgen

import (
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/mcp"
)

// runGenerator runs the registered generator name.
func runGenerator(t *testing.T, name string, in Input) ([]File, error) {
	t.Helper()
	for _, g := range generators {
		if g.Name == name {
			return g.Run(in)
		}
	}
	t.Fatalf("no generator %s", name)
	return nil, nil
}

func TestMCPToolsAreTheServersTools(t *testing.T) {
	files, err := runGenerator(t, "mcp", Input{Root: repoRoot, Schema: schemaFromCatalog()})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0].Path != "reference/mcp-tools.md" {
		t.Fatalf("files %v, want reference/mcp-tools.md", paths(files))
	}
	var got []string
	for _, line := range strings.Split(string(files[0].Content), "\n") {
		if name, ok := strings.CutPrefix(line, "## "); ok {
			got = append(got, name)
		}
	}
	var want []string
	for _, tool := range mcp.New(catalog.All(), "dev").Tools() {
		want = append(want, tool.Name)
	}
	if len(want) == 0 || !slices.Equal(got, want) {
		t.Fatalf("sections %v, want the tools %v", got, want)
	}
	if slices.Contains(got, "vendor_key_set") {
		t.Fatal("vendor_key_set, a CLI-only command, is a section")
	}
	audited, writes := 0, 0
	for _, line := range strings.Split(string(files[0].Content), "\n") {
		if line == "An audited write." {
			audited++
		}
	}
	for _, c := range schemaFromCatalog().Commands {
		if c.MCP && c.Write {
			writes++
		}
	}
	if writes == 0 || audited != writes {
		t.Errorf("%d tools are an audited write on the page, want the %d MCP commands that are a write", audited, writes)
	}
}

func TestMCPToolSection(t *testing.T) {
	tools := []mcp.Tool{
		{Name: "op_set", Title: "bobr op set", Description: "Change an operation. An audited write: note (optional) says why; set dry-run to true to see the change without writing it.",
			InputSchema: map[string]any{"type": "object", "required": []string{"name"}, "properties": map[string]any{
				"name":   map[string]any{"type": "string", "description": "the operation"},
				"note":   map[string]any{"type": "string", "description": catalog.NoteHelp},
				"reason": map[string]any{"type": "string", "description": "the older name of note"},
				"tags":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "a tag | more"},
				"limit":  map[string]any{"type": "integer", "default": 10},
				"model":  map[string]any{"type": "string", "default": "small-1", "description": "<lab>/<model>"},
			}},
			Annotations: mcp.ToolAnnotations{DestructiveHint: true}},
		{Name: "op_show", Title: "bobr op show", Description: "Show an operation", InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
			Annotations: mcp.ToolAnnotations{ReadOnlyHint: true}},
		{Name: "outcome_add", Title: "bobr outcome add", Description: "Record an outcome", InputSchema: map[string]any{"type": "object", "properties": map[string]any{}}},
		{Name: "batch_cancel", Title: "bobr batch cancel", Description: "Cancel a batch job", InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
			Annotations: mcp.ToolAnnotations{DestructiveHint: true}},
	}
	schema := Schema{Commands: []SchemaCommand{
		{Words: []string{"op", "show"}, MCP: true},
		{Words: []string{"op", "set"}, MCP: true, Write: true},
		{Words: []string{"outcome", "add"}, MCP: true},
		{Words: []string{"batch", "cancel"}, MCP: true},
		{Words: []string{"init"}, Usage: "bobr init"},
	}}
	files, err := mcpPage(tools, schema)
	if err != nil {
		t.Fatal(err)
	}
	page := string(files[0].Content)
	set := section(t, page, "## op_set")
	for _, s := range []string{
		"The CLI command `bobr op set`.",
		"Change an operation. An audited write: note (optional) says why; set dry-run to true to see the change without writing it.",
		"\nAn audited write.\n",
		"| `limit` | integer |  | `10` |  |\n| `model` | string |  | `small-1` | \\<lab>/\\<model> |\n| `name` | string | yes |  | the operation |\n" +
			"| `note` | string |  |  | " + catalog.NoteHelp + " |\n| `reason` | string |  |  | the older name of note |\n" +
			"| `tags` | list of string |  |  | a tag \\| more |\n",
	} {
		if !strings.Contains(set, s) {
			t.Errorf("op_set has no %q:\n%s", s, set)
		}
	}
	show := section(t, page, "## op_show")
	if !strings.Contains(show, "The CLI command `bobr op show`.") || !strings.Contains(show, "Read-only.") || strings.Contains(show, "| Argument |") {
		t.Errorf("op_show:\n%s", show)
	}
	if add := section(t, page, "## outcome_add"); !strings.Contains(add, "\nChanges data; not an audited write.\n") || strings.Contains(add, "Read-only.") {
		t.Errorf("outcome_add, neither read-only nor an audited write:\n%s", add)
	}
	// A destructive tool that is not an audited write may delete or replace data, or drop work not done yet.
	if c := section(t, page, "## batch_cancel"); !strings.Contains(c, "\nDeletes or replaces data, or drops work not done yet; not an audited write.\n") ||
		strings.Contains(c, "An audited write.") {
		t.Errorf("batch_cancel, destructive and not an audited write:\n%s", c)
	}
	if strings.Index(page, "## op_set") > strings.Index(page, "## op_show") {
		t.Error("the sections are not in the order of the tools")
	}
	if !strings.HasPrefix(page, "---\ntest: none\n---\n# MCP tools reference\n") || !strings.Contains(page, "(../mcp.md)") {
		t.Errorf("the page does not start with its front matter and title, or does not link ../mcp.md")
	}
}

func TestMCPToolsMustMatchSchema(t *testing.T) {
	s := schemaFromCatalog()
	i := slices.IndexFunc(s.Commands, func(c SchemaCommand) bool { return c.MCP })
	dropped := toolName(s.Commands[i].Words)
	s.Commands = slices.Delete(s.Commands, i, i+1)
	s.Commands = append(s.Commands, SchemaCommand{Words: []string{"no-such", "command"}, MCP: true})
	_, err := runGenerator(t, "mcp", Input{Root: repoRoot, Schema: s})
	if err == nil {
		t.Fatal("the generator ran with a schema that does not match the tools")
	}
	for _, name := range []string{dropped, "no_such_command"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("the error does not name %s: %v", name, err)
		}
	}
}
