// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package skillset reads the agent skills embedded in the binary (package skills): it lists them, answers
// one skill or one file of it, and installs them into a coding agent's folder.
package skillset

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/skills"
)

// Summary is one skill as GET /admin/v1/skills lists it.
type Summary struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Version     string `json:"version"`
	SHA256      string `json:"sha256"`
}

// File is one file of a skill. Path is relative to the skill's folder, "/" separated.
type File struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

// Skill is one skill with its files, as GET /admin/v1/skills/{name} answers it.
type Skill struct {
	Summary
	Files []File `json:"files"`
}

// Report is what Install wrote or, with check, found.
type Report struct {
	Dir     string        `json:"dir"`     // the folder the skill folders are in
	Skills  []ReportSkill `json:"skills"`  // one per embedded skill, by name
	Changed int           `json:"changed"` // skills written, or with check, skills that differ or are missing
}

// ReportSkill is one skill's line in a Report.
type ReportSkill struct {
	Name   string   `json:"name"`
	Status string   `json:"status"`          // "written", "unchanged", "differs" or "missing"
	Files  []string `json:"files,omitempty"` // with check: the paths that differ or are missing
}

// Agents are the agent names `bobr skills install --agent` takes, in the order help lists them.
var Agents = []string{"claude", "codex", "cursor", "opencode", "gemini"}

// List returns every embedded skill, sorted by name, each with version as its Version.
func List(version string) []Summary {
	return listFrom(skills.FS, version)
}

// Get returns one skill with all its files, or with file set only that file. A skill or file that does
// not exist is an error that wraps core.ErrNotFound.
func Get(name, file, version string) (*Skill, error) {
	return getFrom(skills.FS, name, file, version)
}

// listFrom lists the skills of fsys.
func listFrom(fsys fs.FS, version string) []Summary {
	out := []Summary{}
	for _, name := range skillNames(fsys) {
		s, err := readSkill(fsys, name, version)
		if err != nil {
			continue
		}
		out = append(out, s.Summary)
	}
	return out
}

// getFrom answers one skill of fsys, or one file of it.
func getFrom(fsys fs.FS, name, file, version string) (*Skill, error) {
	if !slices.Contains(skillNames(fsys), name) {
		return nil, core.Errorf(core.ErrNotFound, "no skill %q", name)
	}
	s, err := readSkill(fsys, name, version)
	if err != nil {
		return nil, err
	}
	if file == "" {
		return s, nil
	}
	for _, f := range s.Files {
		if f.Path == file {
			s.Files = []File{f}
			return s, nil
		}
	}
	return nil, core.Errorf(core.ErrNotFound, "skill %q has no file %q", name, file)
}

// skillNames returns the top-level folders of fsys whose name starts with "bobr" and that hold a
// SKILL.md, sorted by name.
func skillNames(fsys fs.FS) []string {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), "bobr") {
			continue
		}
		if st, err := fs.Stat(fsys, e.Name()+"/SKILL.md"); err != nil || !st.Mode().IsRegular() {
			continue
		}
		names = append(names, e.Name())
	}
	slices.Sort(names)
	return names
}

// readSkill reads the skill in the folder name of fsys: every regular file under it, sorted by path,
// the description from SKILL.md's front matter, and the sha256 over the files.
func readSkill(fsys fs.FS, name, version string) (*Skill, error) {
	var files []File
	err := fs.WalkDir(fsys, name, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		files = append(files, File{Path: strings.TrimPrefix(p, name+"/"), Content: string(data)})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read skill %s: %w", name, err)
	}
	slices.SortFunc(files, func(a, b File) int { return strings.Compare(a.Path, b.Path) })
	s := &Skill{Summary: Summary{Name: name, Version: version, SHA256: filesSHA256(files)}, Files: files}
	for _, f := range files {
		if f.Path == "SKILL.md" {
			s.Description = frontMatterDescription(f.Content)
		}
	}
	return s, nil
}

// filesSHA256 is the hex SHA-256 over files in the order given: each as its path, "\n", its length in
// bytes in decimal, "\n", and its content.
func filesSHA256(files []File) string {
	h := sha256.New()
	for _, f := range files {
		h.Write([]byte(f.Path + "\n" + strconv.Itoa(len(f.Content)) + "\n"))
		h.Write([]byte(f.Content))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// frontMatterDescription returns the description in the YAML front matter of a SKILL.md, or "" when
// there is no front matter or it does not parse.
func frontMatterDescription(content string) string {
	fm, ok := frontMatter(content)
	if !ok {
		return ""
	}
	var v struct {
		Description string `yaml:"description"`
	}
	if err := yaml.Unmarshal([]byte(fm), &v); err != nil {
		return ""
	}
	return strings.TrimSpace(v.Description)
}

// frontMatter returns the text between a first line "---" and the next line "---".
func frontMatter(content string) (string, bool) {
	lines := strings.SplitAfter(content, "\n")
	if len(lines) == 0 || strings.TrimRight(lines[0], "\r\n") != "---" {
		return "", false
	}
	var b bytes.Buffer
	for _, l := range lines[1:] {
		if strings.TrimRight(l, "\r\n") == "---" {
			return b.String(), true
		}
		b.WriteString(l)
	}
	return "", false
}
