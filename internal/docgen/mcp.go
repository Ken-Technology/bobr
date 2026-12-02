// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package docgen

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/mcp"
)

func init() {
	register(Generator{Name: "mcp", Run: func(in Input) ([]File, error) {
		return mcpPage(mcp.New(catalog.All(), "dev").Tools(), in.Schema)
	}})
}

// mcpPage writes reference/mcp-tools.md: one section per tool, in the order tools/list has them. It fails when
// the tools and the schema's MCP commands are not the same names: the docgen command and bin/bobr would then
// be built from different catalogs, and the page would be wrong.
func mcpPage(tools []mcp.Tool, schema Schema) ([]File, error) {
	if err := sameTools(tools, schema); err != nil {
		return nil, err
	}
	// An audited write is a command the catalog marks Write. A destructive command that is not one (a saved view's
	// delete, a batch job's cancel) carries MCP's destructive hint too, so the hint alone cannot say which tools are
	// audited.
	audited := map[string]bool{}
	for _, c := range schema.Commands {
		if c.MCP && c.Write {
			audited[toolName(c.Words)] = true
		}
	}
	var b strings.Builder
	b.WriteString("To connect a coding agent to these tools, see [the MCP page](../mcp.md).\n")
	for _, t := range tools {
		b.WriteString("\n## " + t.Name + "\n\n")
		b.WriteString("The CLI command " + code(t.Title) + ".\n\n")
		if t.Description != "" {
			b.WriteString(text(oneLine(t.Description)) + "\n\n")
		}
		switch {
		case audited[t.Name]:
			b.WriteString("An audited write.\n")
		case t.Annotations.DestructiveHint:
			b.WriteString("Deletes or replaces data, or drops work not done yet; not an audited write.\n")
		case t.Annotations.ReadOnlyHint:
			b.WriteString("Read-only.\n")
		default:
			b.WriteString("Changes data; not an audited write.\n")
		}
		if rows := toolArgs(t.InputSchema); len(rows) > 0 {
			b.WriteString("\n" + table([]string{"Argument", "Type", "Required", "Default", "Description"}, rows))
		}
	}
	page := Page("MCP tools reference",
		"Every tool the bobr MCP server lists, with its arguments: one per command of the catalog that is not CLI only, named as tools/list names it.",
		b.String())
	return []File{{Path: "reference/mcp-tools.md", Content: page}}, nil
}

// sameTools checks that the tools are exactly the schema's commands with mcp true, named by catalog.ToolName.
func sameTools(tools []mcp.Tool, schema Schema) error {
	have := map[string]bool{}
	for _, t := range tools {
		have[t.Name] = true
	}
	want := map[string]bool{}
	for _, c := range schema.Commands {
		if c.MCP {
			want[toolName(c.Words)] = true
		}
	}
	var onlyTools, onlySchema []string
	for n := range have {
		if !want[n] {
			onlyTools = append(onlyTools, n)
		}
	}
	for n := range want {
		if !have[n] {
			onlySchema = append(onlySchema, n)
		}
	}
	if len(onlyTools) == 0 && len(onlySchema) == 0 {
		return nil
	}
	slices.Sort(onlyTools)
	slices.Sort(onlySchema)
	var parts []string
	if len(onlyTools) > 0 {
		parts = append(parts, "tools the MCP server has and bin/bobr schema does not: "+strings.Join(onlyTools, ", "))
	}
	if len(onlySchema) > 0 {
		parts = append(parts, "MCP commands bin/bobr schema has and the MCP server does not: "+strings.Join(onlySchema, ", "))
	}
	return fmt.Errorf("the catalog this command was built with and bin/bobr disagree (rebuild bin/bobr): %s", strings.Join(parts, "; "))
}

// toolArgs is the rows of a tool's inputSchema properties, sorted by name.
func toolArgs(schema map[string]any) [][]string {
	props, _ := schema["properties"].(map[string]any)
	required := map[string]bool{}
	switch r := schema["required"].(type) {
	case []string:
		for _, n := range r {
			required[n] = true
		}
	case []any:
		for _, n := range r {
			if s, ok := n.(string); ok {
				required[s] = true
			}
		}
	}
	var rows [][]string
	for _, name := range slices.Sorted(maps.Keys(props)) {
		p, _ := props[name].(map[string]any)
		desc, _ := p["description"].(string)
		def := ""
		if d, ok := p["default"]; ok {
			def = defaultText(d)
		}
		rows = append(rows, []string{code(name), propType(p), yes(required[name]), codeOrEmpty(def), Cell(desc)})
	}
	return rows
}

// propType is a property's JSON schema type, an array written "list of <item type>".
func propType(p map[string]any) string {
	t, _ := p["type"].(string)
	if t == "array" {
		item := "string"
		if items, ok := p["items"].(map[string]any); ok {
			if it, ok := items["type"].(string); ok {
				item = it
			}
		}
		return "list of " + item
	}
	return t
}

// defaultText writes a default value: a string as it is, anything else as JSON.
func defaultText(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}
