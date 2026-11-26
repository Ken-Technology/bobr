// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/eval/subscription"
)

// bobr runner check proves, for each command-line AI tool an eval can use as a runner: candidate, that it
// is installed and runs on a subscription, not an API key. It starts the tools on this machine, so it is a
// local command and never an MCP tool. It spends nothing: claude's check stops at the stream's init event.
func init() {
	registerLocal(localCommand{
		path:  []string{"runner", "check"},
		usage: "runner check [claude|codex|opencode] [--json]",
		summary: "Check that claude, codex or opencode on this machine runs on a subscription, not an API key, for runner: eval " +
			"candidates; exits 0 when every installed runner checked has its proof, 1 when a named runner is not installed or a " +
			"proof fails, 2 for an unknown runner",
		run: runRunnerCheck,
	})
}

// runnerCheckLine is one runner's line of bobr runner check --json.
type runnerCheckLine struct {
	Runner       string `json:"runner"`
	Installed    bool   `json:"installed"`
	Version      string `json:"version"`
	Tested       bool   `json:"tested"`
	Subscription bool   `json:"subscription"`
	Detail       string `json:"detail"`
}

func runRunnerCheck(ctx context.Context, env Env, args []string) int {
	c, _, _ := findLocal([]string{"runner", "check"})
	fs := flag.NewFlagSet("bobr runner check", flag.ContinueOnError)
	jsonOut := fs.Bool("json", false, "print the result as JSON")
	pos, code, ok := localParse(env, c, fs, args)
	if !ok {
		return code
	}
	names := subscription.Names()
	if len(pos) > 0 {
		names = nil
		for _, n := range pos {
			if !slices.Contains(subscription.Names(), n) {
				return localUsageError(env, c, fs, fmt.Sprintf("unknown runner %q; want claude, codex or opencode", n))
			}
			if !slices.Contains(names, n) {
				names = append(names, n)
			}
		}
	}
	getenv := env.Getenv
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	exit := ExitOK
	lines := make([]runnerCheckLine, 0, len(names))
	for _, name := range names {
		l := runnerCheckLine{Runner: name}
		r, err := subscription.New(name, getenv)
		if err != nil {
			l.Detail = err.Error()
			if len(pos) > 0 || !errors.Is(err, subscription.ErrNotInstalled) {
				exit = ExitError
			}
			lines = append(lines, l)
			continue
		}
		l.Installed = true
		p, err := r.Check(ctx)
		l.Version, l.Tested, l.Subscription, l.Detail = p.Version, p.Tested, p.Subscription, p.Detail
		if err != nil {
			exit = ExitError
			if l.Detail == "" {
				l.Detail = err.Error()
			}
		}
		lines = append(lines, l)
	}
	if *jsonOut {
		writeJSONValue(env.Stdout, map[string]any{"runners": lines})
		return exit
	}
	var b strings.Builder
	for _, l := range lines {
		switch {
		case !l.Installed:
			fmt.Fprintf(&b, "%s: not installed\n", l.Runner)
		default:
			head := l.Runner
			if l.Version != "" {
				head += " " + l.Version
			}
			yes := "no"
			if l.Subscription {
				yes = "yes"
			}
			fmt.Fprintf(&b, "%s: subscription: %s (%s)", head, yes, l.Detail)
			if l.Version != "" && !l.Tested {
				b.WriteString(" (untested version)")
			}
			b.WriteString("\n")
		}
	}
	b.WriteString(runnerNext(lines) + "\n")
	fmt.Fprint(env.Stdout, b.String())
	return exit
}

// runnerNext is the last line: how to use the first runner that passed, else how to fix the first that did not.
func runnerNext(lines []runnerCheckLine) string {
	for _, l := range lines {
		if l.Subscription {
			return "next: bobr eval run --suite <suite> --candidate runner:" + l.Runner + "/<model>"
		}
	}
	for _, l := range lines {
		if l.Installed {
			return "next: sign in to " + l.Runner + " with its own login command, then bobr runner check " + l.Runner
		}
	}
	return "next: install claude, codex or opencode and sign in with its own login command, then bobr runner check"
}
