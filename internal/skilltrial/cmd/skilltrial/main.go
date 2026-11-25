// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Command skilltrial runs a coding agent on a skill's trial against a fresh demo stack and checks on the
// server what it did (make skill-trial SKILL=<name> AGENT="<command>"). It exits 0 when every check
// passed, 1 when one failed, and 2 when the trial could not run.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/Ken-Technology/bobr/internal/skillset"
	"github.com/Ken-Technology/bobr/internal/skilltrial"
)

func main() {
	fs := flag.NewFlagSet("skilltrial", flag.ContinueOnError)
	skill := fs.String("skill", "", "the skill: its trial is <root>/skills/trials/<skill>.md (required)")
	agent := fs.String("agent", "", `the agent command, like "claude -p", "codex exec" or "opencode run" (required)`)
	preset := fs.String("preset", "", "the bobr skills install preset, one of "+strings.Join(skillset.Agents, ", ")+
		" (default: the agent command's first word when it is one, else claude)")
	timeout := fs.Duration("timeout", skilltrial.DefaultTimeout, "how long the agent may run")
	out := fs.String("out", "", "a new folder for the logs, the project and result.json (default $TMPDIR/bobr-trial-<skill>-<unix seconds>, /tmp when TMPDIR is unset)")
	root := fs.String("root", ".", "the repo root, which holds bin/bobr and bin/fakevendor")
	if err := fs.Parse(os.Args[1:]); err != nil {
		os.Exit(2)
	}
	switch {
	case fs.NArg() > 0:
		usage(fs, fmt.Sprintf("unexpected %q", strings.Join(fs.Args(), " ")))
	case *skill == "":
		usage(fs, "-skill is required")
	case *agent == "":
		usage(fs, "-agent is required")
	}
	// Ctrl-C stops the agent and the stack the trial started, and then the trial.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	res, err := skilltrial.Run(ctx, skilltrial.Options{
		Skill: *skill, Agent: *agent, Preset: *preset, Timeout: *timeout, Out: *out, Root: *root,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "skill-trial: %v\n", err)
		os.Exit(2)
	}
	stop()
	if !res.OK {
		os.Exit(1)
	}
}

func usage(fs *flag.FlagSet, msg string) {
	fmt.Fprintf(os.Stderr, "skill-trial: %s\n", msg)
	fs.Usage()
	os.Exit(2)
}
