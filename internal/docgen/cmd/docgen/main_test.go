// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/cli"
)

// writeFile writes content to root/name, making its folders.
func writeFile(t *testing.T, root, name, content string) string {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// TestDocgenWritesTheDocsAndSaysWhat runs the command on a root whose go.mod, api/ and internal/ are this
// repo's and whose docs/ is its own, so the repo's docs/ is not touched.
func TestDocgenWritesTheDocsAndSaysWhat(t *testing.T) {
	repo, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	for _, name := range []string{"go.mod", "api", "internal"} {
		if err := os.Symlink(filepath.Join(repo, name), filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, root, "docs/nav.yaml", "sections: [Start, Reference]\npages:\n"+
		"  - {path: index.md, section: Start, title: Home, owner: t}\n"+
		"  - {path: reference/cli.md, section: Reference, title: CLI, owner: t}\n")
	writeFile(t, root, "docs/index.md", "# Home\n\nThe home page.\n")
	var schema bytes.Buffer
	if code := cli.Main(context.Background(), cli.Env{Args: []string{"schema"}, Getenv: func(string) string { return "" },
		Stdout: &schema, Stderr: &schema, Version: "dev"}); code != 0 {
		t.Fatalf("bobr schema exited %d: %s", code, schema.String())
	}
	schemaFile := writeFile(t, t.TempDir(), "schema.json", schema.String())

	var stdout, stderr bytes.Buffer
	if code := docgenMain([]string{"-root", root, "-schema", schemaFile}, &stdout, &stderr); code != 0 || stderr.Len() > 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr.String())
	}
	files := 0 // under docs/reference/; llms.txt and llms-full.txt make two more
	err = filepath.WalkDir(filepath.Join(root, "docs", "reference"), func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files++
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	full, err := os.ReadFile(filepath.Join(root, "docs", "llms-full.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "docs", "llms.txt")); err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("docs: %d files, llms-full.txt %d KB\n", files+2, (len(full)+1023)/1024)
	if files == 0 || stdout.String() != want {
		t.Errorf("stdout %q, want %q", stdout.String(), want)
	}
}

func TestDocgenErrorsSayDocgenOnce(t *testing.T) {
	root := t.TempDir() // no source and no docs/nav.yaml
	schemaFile := writeFile(t, t.TempDir(), "schema.json", `{"commands": [], "exit_codes": []}`)
	for _, c := range []struct {
		args []string
		want string // what stderr starts with
	}{
		{[]string{"-root", root}, "docgen: -schema is required: "},
		{[]string{"-root", root, "-schema", schemaFile}, "docgen: generator cli: the schema lists no command"},
	} {
		var stdout, stderr bytes.Buffer
		code := docgenMain(c.args, &stdout, &stderr)
		if code != 1 || stdout.Len() > 0 || !strings.HasPrefix(stderr.String(), c.want) {
			t.Errorf("%q: exit %d, stdout %q, stderr %q; want exit 1, no stdout and stderr starting %q", c.args, code, stdout.String(), stderr.String(), c.want)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "docs")); err == nil {
		t.Error("the command wrote docs/ after an error")
	}
}
