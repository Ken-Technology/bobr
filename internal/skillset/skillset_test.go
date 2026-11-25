// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package skillset

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/skills"
)

// testFS holds two skills, bobr-b and bobr-a, given out of order, and a folder that is not a skill.
func testFS() fstest.MapFS {
	return fstest.MapFS{
		"bobr-b/SKILL.md":             {Data: []byte("---\nname: bobr-b\ndescription: The second skill.\n---\n# B\n")},
		"bobr-b/references/z.md":      {Data: []byte("zeta\n")},
		"bobr-b/references/a.md":      {Data: []byte("alpha\n")},
		"bobr-a/SKILL.md":             {Data: []byte("---\nname: bobr-a\ndescription: >\n  The first\n  skill.\n---\n# A\n")},
		"bobr-bad/SKILL.md":           {Data: []byte("---\nname: [unclosed\n---\n")},
		"other/SKILL.md":              {Data: []byte("---\nname: other\ndescription: not a bobr skill\n---\n")},
		"bobr-nofile/references/x.md": {Data: []byte("no SKILL.md here\n")},
	}
}

func TestListReadsFrontMatter(t *testing.T) {
	got := listFrom(testFS(), "v9")
	if len(got) != 3 {
		t.Fatalf("List = %+v, want bobr-a, bobr-b and bobr-bad", got)
	}
	want := []Summary{
		{Name: "bobr-a", Description: "The first skill.", Version: "v9"},
		{Name: "bobr-b", Description: "The second skill.", Version: "v9"},
		{Name: "bobr-bad", Description: "", Version: "v9"}, // listed; the lint refuses its front matter
	}
	for i, w := range want {
		g := got[i]
		if g.Name != w.Name || g.Description != w.Description || g.Version != w.Version || len(g.SHA256) != 64 {
			t.Errorf("List[%d] = %+v, want %+v and a sha256", i, g, w)
		}
	}
}

func TestSHA256Formula(t *testing.T) {
	fsys := fstest.MapFS{
		"bobr-x/b.md":     {Data: []byte("bee\n")},
		"bobr-x/SKILL.md": {Data: []byte("---\nname: bobr-x\ndescription: x\n---\n")},
		"bobr-x/a/c.md":   {Data: []byte("sea")},
	}
	h := sha256.New()
	for _, p := range []string{"SKILL.md", "a/c.md", "b.md"} { // byte order of the paths
		data := fsys["bobr-x/"+p].Data
		h.Write([]byte(p + "\n" + strconv.Itoa(len(data)) + "\n"))
		h.Write(data)
	}
	want := hex.EncodeToString(h.Sum(nil))
	got := listFrom(fsys, "v1")
	if len(got) != 1 || got[0].SHA256 != want {
		t.Fatalf("sha256 = %+v, want %s", got, want)
	}
	s, err := getFrom(fsys, "bobr-x", "b.md", "v1")
	if err != nil || s.SHA256 != want {
		t.Fatalf("Get with a file: %+v %v, want the skill's sha256 %s", s, err, want)
	}
}

func TestGetAllAndOneFile(t *testing.T) {
	fsys := testFS()
	s, err := getFrom(fsys, "bobr-b", "", "v2")
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, f := range s.Files {
		paths = append(paths, f.Path)
	}
	if strings.Join(paths, ",") != "SKILL.md,references/a.md,references/z.md" || s.Name != "bobr-b" || s.Version != "v2" {
		t.Fatalf("Get bobr-b = %+v, files %v", s.Summary, paths)
	}
	s, err = getFrom(fsys, "bobr-b", "references/z.md", "v2")
	if err != nil || len(s.Files) != 1 || s.Files[0] != (File{Path: "references/z.md", Content: "zeta\n"}) {
		t.Fatalf("Get one file = %+v, %v", s, err)
	}
	for _, c := range []struct{ name, file, msg string }{
		{"bobr-nope", "", `"bobr-nope"`},
		{"other", "", `"other"`},
		{"../bobr-a", "", `"../bobr-a"`},
		{"bobr-b", "nope.md", `"nope.md"`},
	} {
		s, err := getFrom(fsys, c.name, c.file, "v2")
		if s != nil || !errors.Is(err, core.ErrNotFound) || !strings.Contains(err.Error(), c.msg) {
			t.Errorf("Get(%q, %q) = %v, %v; want a not found error naming %s", c.name, c.file, s, err, c.msg)
		}
	}
}

func TestRealBobrSkill(t *testing.T) {
	for _, s := range List("v1") {
		if s.Name == "bobr" {
			if s.Description == "" || s.Version != "v1" {
				t.Fatalf("bobr = %+v, want a description and version v1", s)
			}
			got, err := Get("bobr", "SKILL.md", "v1")
			if err != nil || got.SHA256 != s.SHA256 || len(got.Files) != 1 {
				t.Fatalf("Get(bobr, SKILL.md) = %+v, %v", got, err)
			}
			return
		}
	}
	t.Fatalf("List has no bobr skill: %+v", List("v1"))
}

func TestEmbedHasTheBobrSkill(t *testing.T) {
	data, err := fs.ReadFile(skills.FS, "bobr/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(data), "---") {
		t.Errorf("bobr/SKILL.md starts with %q, want front matter", data[:min(len(data), 20)])
	}
}
