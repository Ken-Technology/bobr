// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptfile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeTree writes files (slash paths relative to dir) with their contents, making folders as needed.
func writeTree(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for p, data := range files {
		full := filepath.Join(dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestReadDir(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"support/reply-system.prompt.md": "---\nname: support/reply-system\n---\nHi {{name}}\n",
		"support/tone.txt":               "Be kind.\n",
		"billing/x.prompt.md":            "X",
		"notes.md":                       "not a prompt",
		"support/tone.vars":              "name=Ana\n",
		".git/config.txt":                "hidden folder",
		".hidden/a.txt":                  "hidden folder",
		"support/.draft.txt":             "hidden file",
	})
	got, err := ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []Entry{
		{Path: "billing/x.prompt.md", Name: "billing/x", Data: []byte("X")},
		{Path: "support/reply-system.prompt.md", Name: "support/reply-system", Data: []byte("---\nname: support/reply-system\n---\nHi {{name}}\n")},
		{Path: "support/tone.txt", Name: "support/tone", Data: []byte("Be kind.\n")},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d entries, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i].Path != want[i].Path || got[i].Name != want[i].Name || string(got[i].Data) != string(want[i].Data) {
			t.Errorf("entry %d: got %s %s %q, want %s %s %q", i, got[i].Path, got[i].Name, got[i].Data, want[i].Path, want[i].Name, want[i].Data)
		}
	}

	if _, err := ReadDir(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("a folder that does not exist reads with no error")
	}
}

func TestReadDirRefuses(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{"a/b.txt": "one", "a/b.prompt.md": "two"})
	_, err := ReadDir(dir)
	if err == nil || err.Error() != "a/b.prompt.md and a/b.txt both give the name a/b" {
		t.Fatalf("two files with one name: %v", err)
	}

	dir = t.TempDir()
	writeTree(t, dir, map[string]string{"Upper/x.txt": "x"})
	_, err = ReadDir(dir)
	if err == nil || err.Error() != "Upper/x.txt gives the name Upper/x, which is not a valid prompt name" {
		t.Fatalf("a bad name: %v", err)
	}

	// A symbolic link to a file outside the folder is never followed out.
	outside := t.TempDir()
	writeTree(t, outside, map[string]string{"secret.txt": "outside the folder"})
	dir = t.TempDir()
	writeTree(t, dir, map[string]string{"a/ok.txt": "inside"})
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(dir, "a", "leak.txt")); err != nil {
		t.Fatal(err)
	}
	got, err := ReadDir(dir)
	if err == nil {
		for _, e := range got {
			if strings.Contains(string(e.Data), "outside") {
				t.Fatalf("read a file outside the folder through a link: %+v", e)
			}
		}
	} else if !strings.Contains(err.Error(), "a/leak.txt") {
		t.Fatalf("the refusal does not name the link: %v", err)
	}
	// A folder link to outside is not walked into.
	dir = t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dir, "linked")); err != nil {
		t.Fatal(err)
	}
	got, err = ReadDir(dir)
	if err == nil {
		for _, e := range got {
			if strings.Contains(string(e.Data), "outside") {
				t.Fatalf("read a file outside the folder through a folder link: %+v", e)
			}
		}
	}
}

func TestWriteFile(t *testing.T) {
	dir := t.TempDir()
	path, err := WriteFile(dir, "support/reply-system", []byte("hello\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(dir, "support", "reply-system.prompt.md")
	if path != want {
		t.Fatalf("path %s, want %s", path, want)
	}
	if b, err := os.ReadFile(want); err != nil || string(b) != "hello\n" {
		t.Fatalf("read back: %q %v", b, err)
	}
	if info, err := os.Stat(want); err != nil || info.Mode().Perm() != 0o644 {
		t.Fatalf("file mode: %v %v", info, err)
	}

	// Names that would leave the folder are refused before anything is written.
	parent := t.TempDir()
	dir = filepath.Join(parent, "d")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"../x", "a/../../x", "/abs", "a//b", "", "Upper"} {
		if _, err := WriteFile(dir, name, []byte("x")); err == nil {
			t.Errorf("WriteFile(%q) wrote", name)
		}
	}
	for _, d := range []string{parent, dir} {
		entries, _ := os.ReadDir(d)
		if d == parent && len(entries) != 1 || d == dir && len(entries) != 0 {
			t.Fatalf("%s holds %d entries after refused writes", d, len(entries))
		}
	}

	// A folder in dir that is a symbolic link to outside it is not written through.
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dir, "out")); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteFile(dir, "out/x", []byte("x")); err == nil {
		t.Fatal("wrote through a folder link to outside")
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("a file was written outside the folder: %v", entries)
	}
}
