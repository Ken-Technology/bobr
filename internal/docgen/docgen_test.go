// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package docgen

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/catalog"
)

// repoRoot is the repo root, from this package's folder.
const repoRoot = "../.."

// schemaFromCatalog is the schema of the catalog commands, as bin/bobr schema lists them: so the MCP check passes.
func schemaFromCatalog() Schema {
	s := Schema{ExitCodes: []SchemaExit{{0, "success"}, {2, "usage error"}}}
	for _, c := range catalog.All() {
		sc := SchemaCommand{Words: c.Path, Summary: c.Summary, Write: c.Write, MCP: !c.CLIOnly}
		for _, a := range c.AllArgs() {
			sc.Args = append(sc.Args, SchemaArg{Name: a.Name, Kind: string(a.Kind), Help: a.Help, Required: a.Required,
				Default: a.Default, Positional: a.Positional, Stdin: a.Stdin})
		}
		s.Commands = append(s.Commands, sc)
	}
	return s
}

// writeTree writes files, by "/" path, under root.
func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for p, content := range files {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// readTree returns every file under root, by "/" path relative to it.
func readTree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		out[filepath.ToSlash(rel)] = string(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func paths(files []File) []string {
	var out []string
	for _, f := range files {
		out = append(out, f.Path)
	}
	return out
}

func fileContent(t *testing.T, files []File, p string) string {
	t.Helper()
	for _, f := range files {
		if f.Path == p {
			return string(f.Content)
		}
	}
	t.Fatalf("no file %s in %v", p, paths(files))
	return ""
}

// emptyDocs is a root whose docs/nav.yaml lists pages that do not exist.
func emptyDocs(t *testing.T) string {
	root := t.TempDir()
	writeTree(t, root, map[string]string{"docs/nav.yaml": "sections: [Reference]\npages:\n  - {path: reference/a.md, section: Reference, title: A, owner: t}\n"})
	return root
}

func TestGenerateRunsEveryGenerator(t *testing.T) {
	var ran []string
	gen := func(name, p string) Generator {
		return Generator{Name: name, Run: func(Input) ([]File, error) {
			ran = append(ran, name)
			return []File{{Path: p, Content: Page(strings.ToUpper(name), "Summary "+name+".", "")}}, nil
		}}
	}
	files, err := generate([]Generator{gen("b", "reference/b.md"), gen("a", "reference/a.md")}, Input{Root: emptyDocs(t)})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"llms-full.txt", "llms.txt", "reference/a.md", "reference/b.md"}; !slices.Equal(paths(files), want) {
		t.Fatalf("files %v, want %v", paths(files), want)
	}
	if !slices.Equal(ran, []string{"a", "b"}) {
		t.Fatalf("generators ran in the order %v, want name order", ran)
	}
	if !strings.Contains(fileContent(t, files, "llms.txt"), "- [A](reference/a.md): Summary a.") {
		t.Fatalf("llms.txt does not list the generated page:\n%s", fileContent(t, files, "llms.txt"))
	}
}

func TestGenerateRefusesTwoFilesOnOnePath(t *testing.T) {
	same := func(name string) Generator {
		return Generator{Name: name, Run: func(Input) ([]File, error) { return []File{{Path: "reference/x.md"}}, nil }}
	}
	_, err := generate([]Generator{same("one"), same("two")}, Input{Root: emptyDocs(t)})
	if err == nil || !strings.Contains(err.Error(), "reference/x.md") {
		t.Fatalf("err = %v, want one naming reference/x.md", err)
	}
	llms := Generator{Name: "z", Run: func(Input) ([]File, error) { return []File{{Path: "llms.txt"}}, nil }}
	if _, err := generate([]Generator{llms}, Input{Root: emptyDocs(t)}); err == nil || !strings.Contains(err.Error(), "llms.txt") {
		t.Fatalf("a generator making llms.txt: err = %v, want one naming llms.txt", err)
	}
}

func TestGenerateFailsWhenAGeneratorFails(t *testing.T) {
	bad := Generator{Name: "bad", Run: func(Input) ([]File, error) { return nil, os.ErrInvalid }}
	if _, err := generate([]Generator{bad}, Input{Root: emptyDocs(t)}); err == nil || !strings.Contains(err.Error(), "bad") {
		t.Fatalf("err = %v, want one naming the generator", err)
	}
}

func TestGenerateIsDeterministic(t *testing.T) {
	in := Input{Root: repoRoot, Schema: schemaFromCatalog()}
	first, err := Generate(in)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Generate(in)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(paths(first), paths(second)) {
		t.Fatalf("paths differ: %v and %v", paths(first), paths(second))
	}
	for i := range first {
		if !bytes.Equal(first[i].Content, second[i].Content) {
			t.Fatalf("%s differs between two runs", first[i].Path)
		}
	}
	for _, want := range []string{"reference/cli.md", "reference/mcp-tools.md", "reference/config.md", "llms.txt", "llms-full.txt"} {
		if !slices.Contains(paths(first), want) {
			t.Errorf("Generate made no %s: %v", want, paths(first))
		}
	}
	abs, _ := filepath.Abs(repoRoot)
	for _, f := range first {
		if bytes.Contains(f.Content, []byte(abs)) {
			t.Errorf("%s holds the absolute path %s", f.Path, abs)
		}
	}
}

func TestWriteReplacesOnlyGeneratedFiles(t *testing.T) {
	docs := t.TempDir()
	writeTree(t, docs, map[string]string{
		"reference/stale.md":     "old",
		"reference/api/stale.md": "old",
		"llms.txt":               "old",
		"llms-full.txt":          "old",
		"concepts/a.md":          "hand-written",
	})
	err := Write(docs, []File{
		{Path: "reference/cli.md", Content: []byte("cli")},
		{Path: "reference/api/health.md", Content: []byte("health")},
		{Path: "llms.txt", Content: []byte("llms")},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := readTree(t, docs)
	want := map[string]string{
		"reference/cli.md":        "cli",
		"reference/api/health.md": "health",
		"llms.txt":                "llms",
		"concepts/a.md":           "hand-written",
	}
	if len(got) != len(want) {
		t.Fatalf("files %v, want %v", got, want)
	}
	for p, c := range want {
		if got[p] != c {
			t.Errorf("%s = %q, want %q", p, got[p], c)
		}
	}
}

func TestWriteRefusesOtherPaths(t *testing.T) {
	for _, p := range []string{"concepts/a.md", "../x.md", "reference/../../x.md", "reference/../concepts/a.md", "reference/", "/reference/x.md", "llms.md", "reference//x.md"} {
		t.Run(p, func(t *testing.T) {
			docs := t.TempDir()
			before := map[string]string{"reference/old.md": "old", "llms.txt": "old", "concepts/a.md": "hand-written"}
			writeTree(t, docs, before)
			err := Write(docs, []File{{Path: "reference/new.md", Content: []byte("new")}, {Path: p, Content: []byte("x")}})
			if err == nil || !strings.Contains(err.Error(), p) {
				t.Fatalf("err = %v, want a refusal naming %q", err, p)
			}
			got := readTree(t, docs)
			if len(got) != len(before) {
				t.Fatalf("the folder changed: %v", got)
			}
			for f, c := range before {
				if got[f] != c {
					t.Fatalf("%s = %q, want it untouched", f, got[f])
				}
			}
		})
	}
}

func TestCell(t *testing.T) {
	for in, want := range map[string]string{
		"a | b":                     `a \| b`,
		"one\ntwo\r\nthree":         "one two three",
		"  lots   of\t spaces  ":    "lots of spaces",
		"<lab>/<model>":             `\<lab>/\<model>`,
		"keep `<name> | x` as code": "keep `<name> \\| x` as code",
		"an `unclosed <span":        "an `unclosed \\<span",
	} {
		if got := Cell(in); got != want {
			t.Errorf("Cell(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPage(t *testing.T) {
	got := string(Page("A title", "The summary.", "## Body\n"))
	want := "---\ntest: none\n---\n# A title\n\nThe summary.\n\nThis page is generated from the code by `make docs`: do not edit it.\n\n## Body\n"
	if got != want {
		t.Fatalf("Page =\n%s\nwant\n%s", got, want)
	}
}

func TestRegisterPanics(t *testing.T) {
	for _, g := range []Generator{{Name: ""}, {Name: "cli"}} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("register(%q) did not panic", g.Name)
				}
			}()
			register(g)
		}()
	}
}
