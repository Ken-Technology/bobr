// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptfile

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The suffixes of the files a folder of prompts holds.
const (
	SuffixPrompt = ".prompt.md"
	SuffixText   = ".txt"
)

// Entry is one prompt file found in a folder.
type Entry struct {
	Path string // relative to the folder, with "/" separators
	Name string // Path without ".prompt.md" or ".txt"
	Data []byte
}

// NameOf returns p without its ".prompt.md" or ".txt" suffix, and false when p has neither.
func NameOf(p string) (string, bool) {
	for _, s := range []string{SuffixPrompt, SuffixText} {
		if name, ok := strings.CutSuffix(p, s); ok {
			return name, true
		}
	}
	return "", false
}

// ReadDir returns every *.prompt.md and *.txt file under dir, sorted by name, skipping files and folders
// whose name starts with ".". It reads through os.OpenRoot(dir), so nothing outside dir is read: a link
// that leads out is an error naming it, and a link to a folder is not walked into. Two files with one
// name, or a name core.ValidObjectName refuses, is an error naming the files.
func ReadDir(dir string) ([]Entry, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	fsys := root.FS()
	var out []Entry
	byName := map[string]string{} // name -> path
	err = fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p != "." && strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		name, ok := NameOf(p)
		if !ok {
			return nil
		}
		if !core.ValidObjectName(core.KindPrompt, name) {
			return fmt.Errorf("%s gives the name %s, which is not a valid prompt name", p, name)
		}
		if other, ok := byName[name]; ok {
			return fmt.Errorf("%s and %s both give the name %s", other, p, name)
		}
		byName[name] = p
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			return fmt.Errorf("%s: cannot read it inside %s: %w", p, dir, err)
		}
		out = append(out, Entry{Path: p, Name: name, Data: data})
		return nil
	})
	if err != nil {
		return nil, err
	}
	// WalkDir walks in lexical order of paths; a name sorts the same way once its suffix is cut, except
	// when one name is a prefix of another, so sort by name.
	slices.SortFunc(out, func(a, b Entry) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// WriteFile writes data to <dir>/<name>.prompt.md through os.OpenRoot(dir), making folders as needed
// (0o755, files 0o644), and returns the path written. A name core.ValidObjectName(core.KindPrompt, ...)
// refuses is an error, and nothing is written; so is a path that a link would lead outside dir.
func WriteFile(dir, name string, data []byte) (string, error) {
	if !core.ValidObjectName(core.KindPrompt, name) {
		return "", fmt.Errorf("%q is not a valid prompt name, so no file is written for it", name)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	rel := name + SuffixPrompt
	if d := path.Dir(rel); d != "." {
		if err := root.MkdirAll(d, 0o755); err != nil {
			return "", err
		}
	}
	if err := root.WriteFile(rel, data, 0o644); err != nil {
		return "", err
	}
	return filepath.Join(dir, filepath.FromSlash(rel)), nil
}
