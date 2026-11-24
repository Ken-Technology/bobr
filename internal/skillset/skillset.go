// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package skillset reads the agent skills embedded in the binary (package skills): it lists them, answers
// one skill or one file of it, and installs them into a coding agent's folder. Surfaces task 04 builds it;
// until then each function answers "not built" or nothing.
package skillset

import (
	"errors"

	"github.com/Ken-Technology/bobr/internal/core"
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

// errNotBuilt is what the stubs answer until task 04 builds them.
var errNotBuilt = errors.New("skills are not built yet")

// List returns every embedded skill, sorted by name, each with version as its Version. Stub: nil.
func List(version string) []Summary {
	return nil
}

// Get returns one skill with all its files, or with file set only that file. A skill or file that does
// not exist is an error that wraps core.ErrNotFound. Stub: core.Errorf(core.ErrNotFound, "skills are not built yet").
func Get(name, file, version string) (*Skill, error) {
	return nil, core.Errorf(core.ErrNotFound, "skills are not built yet")
}

// AgentDir returns the folder, relative to a project root (global false) or the home folder (global true),
// where an agent reads skills. An agent not in Agents is an error. Stub: an error "skills are not built yet".
func AgentDir(agent string, global bool) (string, error) {
	return "", errNotBuilt
}

// Install writes every embedded skill into dir (dir/<name>/...) with a .bobr-skill.json stamp
// ({"version", "sha256"}) in each folder. A skill already equal to the embedded one is left alone. With
// check it writes nothing and reports each skill that differs or is missing. Stub: an error "skills are not built yet".
func Install(dir, version string, check bool) (Report, error) {
	return Report{}, errNotBuilt
}
