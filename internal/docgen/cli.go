// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package docgen

import (
	"fmt"
	"strings"

	"github.com/Ken-Technology/bobr/internal/catalog"
)

func init() {
	register(Generator{Name: "cli", Run: cliPage})
}

// cliPage writes reference/cli.md: one section per command of the schema, in its order, then the exit codes.
func cliPage(in Input) ([]File, error) {
	if len(in.Schema.Commands) == 0 {
		return nil, fmt.Errorf("the schema lists no command")
	}
	var b strings.Builder
	b.WriteString("For the output contract every command keeps (JSON on stdout, dry runs, no prompts), see [the CLI page](../cli.md).\n")
	for _, c := range in.Schema.Commands {
		name := "bobr " + strings.Join(c.Words, " ")
		b.WriteString("\n## " + name + "\n\n")
		if c.Summary != "" {
			b.WriteString(text(oneLine(c.Summary)) + "\n\n")
		}
		if c.Usage != "" {
			b.WriteString("Usage: " + code(c.Usage) + "\n\n")
		} else {
			b.WriteString("Usage: " + catalogUsage(c) + "\n\n")
		}
		facts := "CLI only: not an MCP tool."
		if c.MCP {
			facts = "MCP tool: " + code(toolName(c.Words)) + "."
		}
		if c.Write {
			facts += " An audited write."
		}
		b.WriteString(facts + "\n")
		if len(c.Args) > 0 {
			b.WriteString("\n" + cliArgs(c.Args))
		}
	}
	b.WriteString("\n## Exit codes\n\n")
	var rows [][]string
	for _, e := range in.Schema.ExitCodes {
		rows = append(rows, []string{fmt.Sprint(e.Code), Cell(e.Meaning)})
	}
	b.WriteString(table([]string{"Code", "Meaning"}, rows))
	page := Page("CLI reference",
		"Every `bobr` command, with its arguments, and the exit codes: what `bobr schema` prints, as a page.",
		b.String())
	return []File{{Path: "reference/cli.md", Content: page}}, nil
}

// toolName is the MCP tool name of the command with these words, as the MCP server names it.
func toolName(words []string) string {
	return catalog.ToolName(catalog.Command{Path: words})
}

// catalogUsage builds a catalog command's usage line from its arguments: "bobr <words> <positional>...",
// the required flags, then each other flag as [--flag <kind>], or [--flag] for a bool. The command, its
// positional words and its required flags are one code span, and each optional flag is a span of its own:
// the lint checks a code span that starts with "bobr " as a command line, where a bracketed flag would
// count as one more positional word.
func catalogUsage(c SchemaCommand) string {
	head := []string{"bobr"}
	head = append(head, c.Words...)
	var optional []string
	for _, a := range positionalFirst(c.Args) {
		switch {
		case a.Positional && a.Required:
			head = append(head, "<"+a.Name+">")
		case a.Positional:
			head = append(head, "[<"+a.Name+">]") // positional words come right after the command's words
		case a.Kind == string(catalog.ArgBool) && a.Required:
			head = append(head, "--"+a.Name)
		case a.Kind == string(catalog.ArgBool):
			optional = append(optional, "[--"+a.Name+"]")
		case a.Required:
			head = append(head, "--"+a.Name, "<"+a.Kind+">")
		default:
			optional = append(optional, "[--"+a.Name+" <"+a.Kind+">]")
		}
	}
	spans := []string{code(strings.Join(head, " "))}
	for _, o := range optional {
		spans = append(spans, code(o))
	}
	return strings.Join(spans, " ")
}

// cliArgs is the table of a catalog command's arguments, positional ones first.
func cliArgs(args []SchemaArg) string {
	var rows [][]string
	for _, a := range positionalFirst(args) {
		name := "--" + a.Name
		if a.Positional {
			name = "<" + a.Name + ">"
		}
		rows = append(rows, []string{code(name), a.Kind, yes(a.Required), codeOrEmpty(a.Default), Cell(a.Help)})
	}
	return table([]string{"Argument", "Type", "Required", "Default", "Description"}, rows)
}

// positionalFirst returns args with the positional ones first, each group in its order.
func positionalFirst(args []SchemaArg) []SchemaArg {
	var pos, flags []SchemaArg
	for _, a := range args {
		if a.Positional {
			pos = append(pos, a)
		} else {
			flags = append(flags, a)
		}
	}
	return append(pos, flags...)
}

// yes is "yes" for true and "" for false: a Required cell.
func yes(b bool) string {
	if b {
		return "yes"
	}
	return ""
}

// codeOrEmpty is s as a table cell's code span, or "" for "".
func codeOrEmpty(s string) string {
	if s == "" {
		return ""
	}
	return strings.ReplaceAll(code(oneLine(s)), "|", `\|`)
}

// oneLine joins the lines and runs of spaces of s into one line.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
