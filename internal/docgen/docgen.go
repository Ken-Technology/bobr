// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package docgen writes the reference pages generated from the code, and docs/llms.txt and
// docs/llms-full.txt. Its output is build output: git ignores it and nothing commits it.
package docgen

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// Input is what every generator reads.
type Input struct {
	Root   string // the repo root: generators read source files under it, such as internal/config/config.go
	Schema Schema // what bin/bobr schema printed
}

// Schema is the JSON `bobr schema` prints (internal/cli/help.go: helpDoc).
type Schema struct {
	Commands  []SchemaCommand `json:"commands"`
	ExitCodes []SchemaExit    `json:"exit_codes"`
}

// SchemaCommand is one command of Schema.
type SchemaCommand struct {
	Words   []string    `json:"words"`
	Summary string      `json:"summary"`
	Write   bool        `json:"write"`
	MCP     bool        `json:"mcp"`
	Usage   string      `json:"usage,omitempty"`
	Args    []SchemaArg `json:"args"`
}

// SchemaArg is one argument of a catalog command.
type SchemaArg struct {
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	Help       string `json:"help"`
	Required   bool   `json:"required"`
	Default    string `json:"default"`
	Positional bool   `json:"positional"`
	Stdin      bool   `json:"stdin"`
}

// SchemaExit is one exit code.
type SchemaExit struct {
	Code    int    `json:"code"`
	Meaning string `json:"meaning"`
}

// File is one generated file. Path is relative to the docs folder, with "/" separators:
// "reference/cli.md", "llms.txt".
type File struct {
	Path    string
	Content []byte
}

// Generator makes reference pages. Each file of this package registers its own from init.
type Generator struct {
	Name string // unique, such as "cli"
	Run  func(in Input) ([]File, error)
}

// generators are the registered generators, in the order register saw them.
var generators []Generator

// register adds g. It panics on an empty name or a name already registered.
func register(g Generator) {
	if g.Name == "" {
		panic("docgen: a generator needs a name")
	}
	if slices.ContainsFunc(generators, func(h Generator) bool { return h.Name == g.Name }) {
		panic("docgen: generator registered twice: " + g.Name)
	}
	generators = append(generators, g)
}

// Generate runs every registered generator in name order, then makes llms.txt and llms-full.txt over
// the pages of docs/nav.yaml, reading a generated page from the files the generators returned and any
// other page from Root/docs. It returns every file sorted by Path, and an error when a generator fails,
// two files have one path, or llms-full.txt stays over LLMsFullLimit with its reference pages cut to links.
func Generate(in Input) ([]File, error) {
	return generate(generators, in)
}

// generate is Generate over gens, so tests run generators of their own.
func generate(gens []Generator, in Input) ([]File, error) {
	gens = slices.Clone(gens)
	slices.SortFunc(gens, func(a, b Generator) int { return strings.Compare(a.Name, b.Name) })
	var files []File
	from := map[string]string{} // path -> the generator that made it
	add := func(name string, out []File) error {
		for _, f := range out {
			if other, dup := from[f.Path]; dup {
				return fmt.Errorf("docgen: generators %s and %s both make %s", other, name, f.Path)
			}
			from[f.Path] = name
			files = append(files, f)
		}
		return nil
	}
	for _, g := range gens {
		out, err := g.Run(in)
		if err != nil {
			return nil, fmt.Errorf("docgen: generator %s: %w", g.Name, err)
		}
		if err := add(g.Name, out); err != nil {
			return nil, err
		}
	}
	llms, err := makeLLMs(in.Root, files)
	if err != nil {
		return nil, err
	}
	if err := add("llms", llms); err != nil {
		return nil, err
	}
	slices.SortFunc(files, func(a, b File) int { return strings.Compare(a.Path, b.Path) })
	return files, nil
}

// The files Write may write outside reference/.
const (
	llmsPath     = "llms.txt"
	llmsFullPath = "llms-full.txt"
)

// Write replaces the generated files under docsDir: it removes docsDir/reference and the two llms
// files, then writes files (folders 0755, files 0644). It refuses, before removing anything, a File
// whose Path is not under "reference/" and is not "llms.txt" or "llms-full.txt", or that holds "..".
func Write(docsDir string, files []File) error {
	for _, f := range files {
		if err := checkPath(f.Path); err != nil {
			return err
		}
	}
	if err := os.RemoveAll(filepath.Join(docsDir, "reference")); err != nil {
		return err
	}
	for _, p := range []string{llmsPath, llmsFullPath} {
		if err := os.Remove(filepath.Join(docsDir, p)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	for _, f := range files {
		p := filepath.Join(docsDir, filepath.FromSlash(f.Path))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, f.Content, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// checkPath refuses a generated file's path that Write must not write.
func checkPath(p string) error {
	ok := p == llmsPath || p == llmsFullPath ||
		(strings.HasPrefix(p, "reference/") && len(p) > len("reference/") && path.Clean(p) == p)
	if !ok || strings.Contains(p, "..") || strings.Contains(p, `\`) {
		return fmt.Errorf("docgen: refusing to write %q: a generated file is under reference/, or is llms.txt or llms-full.txt", p)
	}
	return nil
}

// Page returns a generated page: the front matter docs/README.md requires with test: none, the
// "# title" line, the summary paragraph, a line saying the page is generated by make docs and must
// not be edited, and body.
func Page(title, summary, body string) []byte {
	var b strings.Builder
	b.WriteString("---\ntest: none\n---\n")
	b.WriteString("# " + title + "\n\n")
	b.WriteString(strings.TrimSpace(summary) + "\n\n")
	b.WriteString("This page is generated from the code by `make docs`: do not edit it.\n")
	if body = strings.TrimSpace(body); body != "" {
		b.WriteString("\n" + body + "\n")
	}
	return []byte(b.String())
}

// Cell makes s safe in a Markdown table cell: "|" escaped, line breaks and runs of spaces made one space.
// A "<" outside code spans is escaped too, so a placeholder such as <model> is not read as an HTML tag.
func Cell(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	return strings.ReplaceAll(text(s), "|", `\|`)
}

// text escapes each "<" of s outside its code spans, so a renderer shows <name> instead of reading it as
// an HTML tag.
func text(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		switch s[i] {
		case '<':
			b.WriteString(`\<`)
			i++
		case '`':
			n := 0
			for i+n < len(s) && s[i+n] == '`' {
				n++
			}
			end := closingRun(s, i+n, n)
			if end < 0 {
				b.WriteString(s[i : i+n])
				i += n
				continue
			}
			b.WriteString(s[i : end+n])
			i = end + n
		default:
			b.WriteByte(s[i])
			i++
		}
	}
	return b.String()
}

// closingRun returns the index in s, from i, of the next run of exactly n backticks, or -1.
func closingRun(s string, i, n int) int {
	for i < len(s) {
		j := strings.IndexByte(s[i:], '`')
		if j < 0 {
			return -1
		}
		j += i
		m := 0
		for j+m < len(s) && s[j+m] == '`' {
			m++
		}
		if m == n {
			return j
		}
		i = j + m
	}
	return -1
}

// code writes s as a code span.
func code(s string) string {
	if strings.Contains(s, "`") {
		return "`` " + s + " ``"
	}
	return "`" + s + "`"
}

// table writes a Markdown table: head, then rows, each cell already made with Cell or code.
func table(head []string, rows [][]string) string {
	var b strings.Builder
	b.WriteString("| " + strings.Join(head, " | ") + " |\n")
	b.WriteString("|" + strings.Repeat(" -- |", len(head)) + "\n")
	for _, r := range rows {
		b.WriteString("| " + strings.Join(r, " | ") + " |\n")
	}
	return b.String()
}
