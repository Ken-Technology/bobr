// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/skillset"
)

// `bobr skills install` writes files on the caller's machine and sends no request, so it is a local command.
func init() {
	registerLocal(localCommand{
		path:    []string{"skills", "install"},
		usage:   "skills install [--agent " + strings.Join(skillset.Agents, "|") + "] [--dir <path>] [--global] [--check] [--json]",
		summary: "Install the skills this binary carries into a coding agent's folder",
		run:     runSkillsInstall,
	})
}

func runSkillsInstall(_ context.Context, env Env, args []string) int {
	c, _, _ := findLocal([]string{"skills", "install"})
	fs := flag.NewFlagSet("bobr skills install", flag.ContinueOnError)
	agent := fs.String("agent", "", "the coding agent whose skills folder to install into: "+strings.Join(skillset.Agents, ", ")+" (default claude)")
	dir := fs.String("dir", "", "the project folder; with no --agent, the skills folder itself")
	global := fs.Bool("global", false, "install into the agent's folder in your home folder instead of a project")
	check := fs.Bool("check", false, "write nothing; exit 1 when a skill differs from this binary's or is missing")
	jsonOut := fs.Bool("json", false, "print the report as JSON")
	pos, code, ok := localParse(env, c, fs, args)
	if !ok {
		return code
	}
	if len(pos) > 0 {
		return localUsageError(env, c, fs, fmt.Sprintf("unexpected %q", strings.Join(pos, " ")))
	}
	given := localGiven(fs)
	if *global && given["dir"] {
		return localUsageError(env, c, fs, "--global and --dir cannot go together")
	}
	if given["dir"] && *dir == "" {
		return localUsageError(env, c, fs, "--dir needs a folder")
	}
	if given["agent"] && !slices.Contains(skillset.Agents, *agent) {
		return localUsageError(env, c, fs, fmt.Sprintf("--agent must be one of %s, got %q", strings.Join(skillset.Agents, ", "), *agent))
	}
	folder, err := skillsInstallFolder(env, *agent, *dir, given["dir"], *global)
	if err != nil {
		return fail(env, *jsonOut, ExitError, CodeLocal, err.Error(), "")
	}
	rep, err := skillset.Install(folder, env.Version, *check)
	if err != nil {
		return fail(env, *jsonOut, ExitError, CodeLocal, err.Error(), "")
	}
	if *jsonOut {
		localWriteJSON(env.Stdout, rep)
	} else {
		var b strings.Builder
		for _, s := range rep.Skills {
			if s.Status == "differs" {
				fmt.Fprintf(&b, "%s %s: %s\n", s.Status, s.Name, strings.Join(s.Files, ", "))
			} else {
				fmt.Fprintf(&b, "%s %s\n", s.Status, s.Name)
			}
		}
		fmt.Fprintf(&b, "%d changed in %s\n", rep.Changed, rep.Dir)
		fmt.Fprint(env.Stdout, b.String())
	}
	if *check && rep.Changed > 0 {
		return ExitError
	}
	return ExitOK
}

// skillsInstallFolder is the folder the skill folders go in. With --agent: under --dir, under HOME with
// --global, else under the current folder. Without it: --dir itself, or claude's folder under HOME with
// --global or under the current folder.
func skillsInstallFolder(env Env, agent, dir string, hasDir, global bool) (string, error) {
	if !hasDir && agent == "" {
		agent = "claude"
	}
	if hasDir && agent == "" {
		return dir, nil
	}
	rel, err := skillset.AgentDir(agent, global)
	if err != nil {
		return "", err
	}
	switch {
	case hasDir:
		return filepath.Join(dir, rel), nil
	case global:
		home := env.Getenv("HOME")
		if home == "" {
			return "", fmt.Errorf("HOME is not set, so there is no home folder for --global; set HOME or use --dir")
		}
		return filepath.Join(home, rel), nil
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("cannot read the current folder: %w", err)
	}
	return filepath.Join(cwd, rel), nil
}
