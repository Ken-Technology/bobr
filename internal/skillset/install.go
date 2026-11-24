// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package skillset

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/skills"
)

// stampName is the file Install writes last in each skill folder: the version and sha256 it installed.
const stampName = ".bobr-skill.json"

// agentDirs are the folders each agent reads skills from: for a project (relative to its root) and for
// the person (relative to the home folder).
var agentDirs = map[string][2]string{
	"claude": {".claude/skills", ".claude/skills"},
	// https://learn.chatgpt.com/docs/build-skills (moved from https://developers.openai.com/codex/skills):
	// $REPO_ROOT/.agents/skills and $HOME/.agents/skills.
	"codex": {".agents/skills", ".agents/skills"},
	// https://cursor.com/docs/skills: .cursor/skills/ and ~/.cursor/skills/.
	"cursor": {".cursor/skills", ".cursor/skills"},
	// https://opencode.ai/docs/skills: .opencode/skills and ~/.config/opencode/skills.
	"opencode": {".opencode/skills", ".config/opencode/skills"},
	// https://github.com/google-gemini/gemini-cli/blob/main/docs/cli/skills.md: .gemini/skills/ and ~/.gemini/skills/.
	"gemini": {".gemini/skills", ".gemini/skills"},
}

// AgentDir returns the folder, relative to a project root (global false) or the home folder (global true),
// where an agent reads skills. An agent not in Agents is an error.
func AgentDir(agent string, global bool) (string, error) {
	d, ok := agentDirs[agent]
	if !ok || !slices.Contains(Agents, agent) {
		return "", fmt.Errorf("unknown agent %q: one of %s", agent, strings.Join(Agents, ", "))
	}
	if global {
		return filepath.FromSlash(d[1]), nil
	}
	return filepath.FromSlash(d[0]), nil
}

// Install writes every embedded skill into dir (dir/<name>/...) with a .bobr-skill.json stamp
// ({"version", "sha256"}) in each folder. A skill already equal to the embedded one is left alone. With
// check it writes nothing and reports each skill that differs or is missing.
func Install(dir, version string, check bool) (Report, error) {
	return installFrom(skills.FS, dir, version, check)
}

// stamp is the content of a .bobr-skill.json.
type stamp struct {
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
}

// installFrom is Install with the skills of fsys.
func installFrom(fsys fs.FS, dir, version string, check bool) (Report, error) {
	rep := Report{Dir: dir, Skills: []ReportSkill{}}
	for _, name := range skillNames(fsys) {
		s, err := readSkill(fsys, name, version)
		if err != nil {
			return rep, err
		}
		folder := filepath.Join(dir, name)
		rs := ReportSkill{Name: name}
		st, err := os.Stat(folder)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			rs.Status = "missing"
		case err != nil:
			return rep, err
		case !st.IsDir():
			return rep, fmt.Errorf("%s is not a folder", folder)
		default:
			// A skill folder may be a link to a shared copy: compare and write the copy, and keep the link.
			if real, err := filepath.EvalSymlinks(folder); err == nil {
				folder = real
			}
		}
		var diff, extra []string
		if rs.Status == "" {
			if diff, extra, err = compareFolder(folder, s.Files); err != nil {
				return rep, err
			}
		}
		if check {
			switch {
			case rs.Status == "missing":
			case len(diff) > 0:
				rs.Status, rs.Files = "differs", diff
			default:
				rs.Status = "unchanged"
			}
			if rs.Status != "unchanged" {
				rep.Changed++
			}
			rep.Skills = append(rep.Skills, rs)
			continue
		}
		if rs.Status == "" && len(diff) == 0 && readStamp(folder) == (stamp{Version: version, SHA256: s.SHA256}) {
			rs.Status = "unchanged"
			rep.Skills = append(rep.Skills, rs)
			continue
		}
		if err := writeSkill(folder, s, extra); err != nil {
			return rep, err
		}
		rs.Status = "written"
		rep.Changed++
		rep.Skills = append(rep.Skills, rs)
	}
	return rep, nil
}

// compareFolder compares the files under folder (the stamp left out) with files. diff holds every path
// that is changed, missing or extra, sorted; extra holds the extra ones, as paths under folder.
func compareFolder(folder string, files []File) (diff, extra []string, err error) {
	want := map[string]string{}
	for _, f := range files {
		want[f.Path] = f.Content
	}
	seen := map[string]bool{}
	err = filepath.WalkDir(folder, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(folder, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == stampName {
			return nil
		}
		content, ok := want[rel]
		if !ok || !d.Type().IsRegular() {
			diff, extra = append(diff, rel), append(extra, rel)
			return nil
		}
		seen[rel] = true
		got, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if !bytes.Equal(got, []byte(content)) {
			diff = append(diff, rel)
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	for _, f := range files {
		if !seen[f.Path] && !slices.Contains(extra, f.Path) {
			diff = append(diff, f.Path)
		}
	}
	slices.Sort(diff)
	return diff, extra, nil
}

// readStamp reads folder's stamp; a missing or unreadable one is the zero stamp.
func readStamp(folder string) stamp {
	var s stamp
	data, err := os.ReadFile(filepath.Join(folder, stampName))
	if err != nil || json.Unmarshal(data, &s) != nil {
		return stamp{}
	}
	return s
}

// writeSkill makes folder hold exactly the skill's files: it removes the extra paths (and the folders
// that leaves empty), writes every file, and writes the stamp last.
func writeSkill(folder string, s *Skill, extra []string) error {
	for _, rel := range extra {
		if err := os.Remove(filepath.Join(folder, filepath.FromSlash(rel))); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	if len(extra) > 0 {
		if err := removeEmptyFolders(folder); err != nil {
			return err
		}
	}
	for _, f := range s.Files {
		if err := writeFile(filepath.Join(folder, filepath.FromSlash(f.Path)), []byte(f.Content)); err != nil {
			return err
		}
	}
	v, _ := json.Marshal(s.Version)
	h, _ := json.Marshal(s.SHA256)
	return writeFile(filepath.Join(folder, stampName), fmt.Appendf(nil, "{\"version\": %s, \"sha256\": %s}\n", v, h))
}

// removeEmptyFolders removes every empty folder under root, deepest first; root stays.
func removeEmptyFolders(root string) error {
	var dirs []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && p != root {
			dirs = append(dirs, p)
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, d := range slices.Backward(dirs) {
		if entries, err := os.ReadDir(d); err == nil && len(entries) == 0 {
			if err := os.Remove(d); err != nil {
				return err
			}
		}
	}
	return nil
}

// writeFile writes data to path through a temporary file in the same folder, renamed over it: mode
// 0644, and the folders it needs made with 0755.
func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".bobr-skill-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // gone after the rename; removes it after a failure
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
