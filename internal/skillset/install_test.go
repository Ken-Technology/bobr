// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package skillset

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// installedFiles returns every file under dir, "/" separated, with its content.
func installedFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		data, err := os.ReadFile(p)
		out[filepath.ToSlash(rel)] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// mtimes returns the modification time of every file under dir.
func mtimes(t *testing.T, dir string) map[string]time.Time {
	t.Helper()
	out := map[string]time.Time{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		st, err := os.Stat(p)
		out[p] = st.ModTime()
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// wantEqualToSkills fails unless dir holds exactly the skills of fsys and a stamp in each folder.
func wantEqualToSkills(t *testing.T, dir, version string) {
	t.Helper()
	fsys := testFS()
	want := map[string]string{}
	for _, name := range skillNames(fsys) {
		s, err := readSkill(fsys, name, version)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range s.Files {
			want[name+"/"+f.Path] = f.Content
		}
		want[name+"/"+stampName] = `{"version": "` + version + `", "sha256": "` + s.SHA256 + `"}` + "\n"
	}
	got := installedFiles(t, dir)
	for p, c := range want {
		if got[p] != c {
			t.Errorf("%s = %q, want %q", p, got[p], c)
		}
	}
	for p := range got {
		if _, ok := want[p]; !ok {
			t.Errorf("%s is there, want it gone", p)
		}
	}
}

func statuses(r Report) string {
	var out []string
	for _, s := range r.Skills {
		line := s.Name + " " + s.Status
		if len(s.Files) > 0 {
			line += ": " + strings.Join(s.Files, ", ")
		}
		out = append(out, line)
	}
	return strings.Join(out, "; ")
}

func TestInstallTwiceChangesNothing(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "skills")
	r, err := installFrom(testFS(), dir, "v1", false)
	if err != nil {
		t.Fatal(err)
	}
	if r.Dir != dir || r.Changed != 3 || statuses(r) != "bobr-a written; bobr-b written; bobr-bad written" {
		t.Fatalf("first install: %+v", r)
	}
	wantEqualToSkills(t, dir, "v1")
	st, err := os.Stat(filepath.Join(dir, "bobr-b", "references", "a.md"))
	if err != nil || st.Mode().Perm() != 0o644 {
		t.Fatalf("a file: %v %v, want mode 0644", st, err)
	}
	st, err = os.Stat(filepath.Join(dir, "bobr-b", "references"))
	if err != nil || st.Mode().Perm() != 0o755 {
		t.Fatalf("a folder: %v %v, want mode 0755", st, err)
	}

	before := mtimes(t, dir)
	time.Sleep(10 * time.Millisecond)
	r, err = installFrom(testFS(), dir, "v1", false)
	if err != nil {
		t.Fatal(err)
	}
	if r.Changed != 0 || statuses(r) != "bobr-a unchanged; bobr-b unchanged; bobr-bad unchanged" {
		t.Fatalf("second install: %+v", r)
	}
	after := mtimes(t, dir)
	for p, m := range before {
		if !after[p].Equal(m) {
			t.Errorf("%s was touched: %v, then %v", p, m, after[p])
		}
	}
}

func TestInstallCheck(t *testing.T) {
	dir := t.TempDir()
	if _, err := installFrom(testFS(), dir, "v1", false); err != nil {
		t.Fatal(err)
	}
	check := func(want string, changed int) {
		t.Helper()
		before := installedFiles(t, dir)
		r, err := installFrom(testFS(), dir, "v1", true)
		if err != nil {
			t.Fatal(err)
		}
		if statuses(r) != want || r.Changed != changed {
			t.Fatalf("check: %s (changed %d), want %s (changed %d)", statuses(r), r.Changed, want, changed)
		}
		after := installedFiles(t, dir)
		if len(after) != len(before) {
			t.Fatalf("check wrote: %d files before, %d after", len(before), len(after))
		}
		for p, c := range before {
			if after[p] != c {
				t.Fatalf("check changed %s", p)
			}
		}
	}
	check("bobr-a unchanged; bobr-b unchanged; bobr-bad unchanged", 0)

	if err := os.WriteFile(filepath.Join(dir, "bobr-b", "references", "a.md"), []byte("edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	check("bobr-a unchanged; bobr-b differs: references/a.md; bobr-bad unchanged", 1)

	if err := os.WriteFile(filepath.Join(dir, "bobr-a", "stray.md"), []byte("stray\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	check("bobr-a differs: stray.md; bobr-b differs: references/a.md; bobr-bad unchanged", 2)

	if err := os.Remove(filepath.Join(dir, "bobr-b", "references", "z.md")); err != nil {
		t.Fatal(err)
	}
	check("bobr-a differs: stray.md; bobr-b differs: references/a.md, references/z.md; bobr-bad unchanged", 2)

	if err := os.RemoveAll(filepath.Join(dir, "bobr-bad")); err != nil {
		t.Fatal(err)
	}
	check("bobr-a differs: stray.md; bobr-b differs: references/a.md, references/z.md; bobr-bad missing", 3)

	r, err := installFrom(testFS(), filepath.Join(dir, "nowhere"), "v1", true)
	if err != nil || r.Changed != 3 || statuses(r) != "bobr-a missing; bobr-b missing; bobr-bad missing" {
		t.Fatalf("check of a folder that does not exist: %+v %v", r, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "nowhere")); err == nil {
		t.Fatal("check made the folder")
	}
}

func TestInstallRepairs(t *testing.T) {
	dir := t.TempDir()
	if _, err := installFrom(testFS(), dir, "v1", false); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bobr-a", "SKILL.md"), []byte("edited\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "bobr-b", "old", "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bobr-b", "old", "deep", "stray.md"), []byte("stray\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := installFrom(testFS(), dir, "v1", false)
	if err != nil || statuses(r) != "bobr-a written; bobr-b written; bobr-bad unchanged" || r.Changed != 2 {
		t.Fatalf("repair: %+v %v", r, err)
	}
	wantEqualToSkills(t, dir, "v1")
	if _, err := os.Stat(filepath.Join(dir, "bobr-b", "old")); err == nil {
		t.Error("the stray file's folders are still there")
	}
	if r, _ := installFrom(testFS(), dir, "v1", true); r.Changed != 0 {
		t.Errorf("check after the repair: %+v", r)
	}
}

func TestInstallNewVersionRewritesStamp(t *testing.T) {
	dir := t.TempDir()
	if _, err := installFrom(testFS(), dir, "v1", false); err != nil {
		t.Fatal(err)
	}
	r, err := installFrom(testFS(), dir, "v2", false)
	if err != nil || r.Changed != 3 || statuses(r) != "bobr-a written; bobr-b written; bobr-bad written" {
		t.Fatalf("install of v2: %+v %v", r, err)
	}
	var s stamp
	data, err := os.ReadFile(filepath.Join(dir, "bobr-a", stampName))
	if err != nil || json.Unmarshal(data, &s) != nil || s.Version != "v2" {
		t.Fatalf("stamp after v2: %s %v", data, err)
	}
	wantEqualToSkills(t, dir, "v2")
	if r, err := installFrom(testFS(), dir, "v1", true); err != nil || r.Changed != 0 {
		t.Fatalf("check with the old version: %+v %v, want unchanged", r, err)
	}
}

func TestInstallThroughSymlinkedFolder(t *testing.T) {
	shared, dir := filepath.Join(t.TempDir(), "shared"), t.TempDir()
	if _, err := installFrom(testFS(), shared, "v1", false); err != nil {
		t.Fatal(err)
	}
	for _, name := range skillNames(testFS()) {
		if err := os.Symlink(filepath.Join(shared, name), filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	wantLinks := func() {
		t.Helper()
		for _, name := range skillNames(testFS()) {
			if st, err := os.Lstat(filepath.Join(dir, name)); err != nil || st.Mode()&fs.ModeSymlink == 0 {
				t.Fatalf("%s is no longer a link: %v %v", name, st, err)
			}
		}
	}
	for _, check := range []bool{true, false} {
		r, err := installFrom(testFS(), dir, "v1", check)
		if err != nil || r.Dir != dir || r.Changed != 0 || statuses(r) != "bobr-a unchanged; bobr-b unchanged; bobr-bad unchanged" {
			t.Fatalf("install (check %v) through links to an equal copy: %+v %v", check, r, err)
		}
		wantLinks()
	}

	if err := os.WriteFile(filepath.Join(shared, "bobr-a", "SKILL.md"), []byte("edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r, err := installFrom(testFS(), dir, "v1", true); err != nil || statuses(r) != "bobr-a differs: SKILL.md; bobr-b unchanged; bobr-bad unchanged" {
		t.Fatalf("check after an edit: %+v %v", r, err)
	}
	if r, err := installFrom(testFS(), dir, "v1", false); err != nil || statuses(r) != "bobr-a written; bobr-b unchanged; bobr-bad unchanged" {
		t.Fatalf("install after an edit: %+v %v", r, err)
	}
	wantLinks()
	wantEqualToSkills(t, shared, "v1")
}

func TestInstallRealSkills(t *testing.T) {
	dir := t.TempDir()
	r, err := Install(dir, "v1", false)
	if err != nil || r.Changed == 0 || !slices.ContainsFunc(r.Skills, func(s ReportSkill) bool { return s.Name == "bobr" }) {
		t.Fatalf("Install: %+v %v", r, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "bobr", "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	if r, err := Install(dir, "v1", true); err != nil || r.Changed != 0 {
		t.Fatalf("Install check: %+v %v", r, err)
	}
}

func TestAgentDir(t *testing.T) {
	for _, global := range []bool{false, true} {
		if d, err := AgentDir("claude", global); err != nil || d != filepath.FromSlash(".claude/skills") {
			t.Errorf("AgentDir(claude, %v) = %q, %v", global, d, err)
		}
		for _, a := range Agents {
			d, err := AgentDir(a, global)
			if err != nil || d == "" || filepath.IsAbs(d) || strings.HasPrefix(d, "..") {
				t.Errorf("AgentDir(%s, %v) = %q, %v; want a relative folder", a, global, d, err)
			}
		}
	}
	// opencode reads a project's skills and the person's from different folders.
	if d, err := AgentDir("opencode", false); err != nil || d != filepath.FromSlash(".opencode/skills") {
		t.Errorf("AgentDir(opencode, false) = %q, %v", d, err)
	}
	if d, err := AgentDir("opencode", true); err != nil || d != filepath.FromSlash(".config/opencode/skills") {
		t.Errorf("AgentDir(opencode, true) = %q, %v", d, err)
	}
	if len(agentDirs) != len(Agents) {
		t.Errorf("agentDirs has %d agents, Agents %d", len(agentDirs), len(Agents))
	}
	if _, err := AgentDir("nope", false); err == nil {
		t.Error("AgentDir(nope) has no error")
	}
}
