// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package cli is the bobr command line: the commands of the catalog, plus the local commands
// (help, init, serve, version and whatever else registers with registerLocal).
package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/Ken-Technology/bobr/internal/catalog"
)

// Env is everything one run of bobr reads and writes.
type Env struct {
	Args    []string // os.Args[1:]
	Getenv  func(string) string
	Stdin   io.Reader
	Stdout  io.Writer
	Stderr  io.Writer
	Version string
}

const (
	ExitOK    = 0 // success, a no_change answer included
	ExitError = 1 // the server answered an error, or could not be reached
	ExitUsage = 2 // unknown command, unknown or missing flag, bad value
)

// Main runs one bobr command and returns its exit code. It never prompts.
func Main(ctx context.Context, env Env) int {
	args := env.Args
	if len(args) == 0 {
		usage(env.Stderr)
		return ExitUsage
	}
	switch args[0] {
	case "-h", "-help", "--help":
		args = []string{"help"}
	}
	if lc, rest, ok := findLocal(args); ok {
		return lc.run(ctx, env, rest)
	}
	cmd, rest, ok := catalog.Find(args)
	if !ok {
		fmt.Fprintf(env.Stderr, "bobr: unknown command %q\n\n", strings.Join(args, " "))
		usage(env.Stderr)
		return ExitUsage
	}
	return runCommand(ctx, env, cmd, rest)
}

// usage lists every command: the local ones, then the catalog's.
func usage(w io.Writer) {
	var b strings.Builder
	b.WriteString("Usage: bobr <command> [arguments] [flags]\n\nCommands:\n")
	printLocalUsage(&b)
	for _, c := range catalog.All() {
		fmt.Fprintf(&b, "  %-24s %s\n", commandLine(c), c.Summary)
	}
	b.WriteString(`
Every command takes --json. Run "bobr <command> --help" for its flags.
The CLI reaches bobr at BOBR_URL (default http://localhost:8080) with the key in
BOBR_KEY; whatever is unset comes from $HOME/.config/bobr/config.json. The saved
key is sent only to the saved URL: with BOBR_URL set to another server, set
BOBR_KEY too.
`)
	fmt.Fprint(w, b.String())
}

// commandLine is a command's words and its positional argument: "vendor add <name>".
func commandLine(c catalog.Command) string {
	s := strings.Join(c.Path, " ")
	for _, a := range c.Args {
		if a.Positional {
			s += " <" + a.Name + ">"
		}
	}
	return s
}

// argValue is a flag of one catalog argument. A list flag appends each value.
type argValue struct {
	kind catalog.ArgKind
	v    any
}

func (a *argValue) String() string {
	if a == nil || a.v == nil {
		return ""
	}
	return fmt.Sprint(a.v)
}

func (a *argValue) Set(s string) error {
	if a.kind == catalog.ArgList {
		list, _ := a.v.([]string)
		a.v = append(list, s)
		return nil
	}
	v, err := catalog.ParseValue(a.kind, s)
	if err != nil {
		return err
	}
	a.v = v
	return nil
}

func (a *argValue) IsBoolFlag() bool { return a.kind == catalog.ArgBool }

// runCommand parses a catalog command's arguments, makes its API call and prints the answer.
func runCommand(ctx context.Context, env Env, cmd catalog.Command, args []string) int {
	fs := flag.NewFlagSet("bobr "+strings.Join(cmd.Path, " "), flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var positional *catalog.Arg
	all := cmd.AllArgs()
	for i, a := range all {
		if a.Positional {
			positional = &all[i]
			continue
		}
		fs.Var(&argValue{kind: a.Kind}, a.Name, a.Help)
	}
	jsonOut := fs.Bool("json", false, "print the answer as JSON")

	v := catalog.Values{}
	if positional != nil && len(args) > 0 && (!strings.HasPrefix(args[0], "-") || args[0] == "-") {
		v[positional.Name] = args[0]
		args = args[1:]
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			commandHelp(env.Stdout, cmd)
			return ExitOK
		}
		return usageError(env, cmd, err)
	}
	if fs.NArg() > 0 {
		return usageError(env, cmd, fmt.Errorf("unexpected %q", strings.Join(fs.Args(), " ")))
	}
	fs.Visit(func(f *flag.Flag) {
		if f.Name != "json" {
			v[f.Name] = f.Value.(*argValue).v
		}
	})
	for _, a := range all {
		if a.Stdin && v.String(a.Name) == "-" {
			b, err := io.ReadAll(env.Stdin)
			if err != nil {
				fmt.Fprintf(env.Stderr, "error: read --%s from standard input: %v\n", a.Name, err)
				return ExitError
			}
			v[a.Name] = strings.TrimSpace(string(b))
		}
		if a.File && v.Has(a.Name) {
			path := v.String(a.Name)
			var b []byte
			var err error
			if path == "-" {
				b, err = io.ReadAll(env.Stdin)
			} else {
				b, err = os.ReadFile(path)
			}
			if err != nil {
				fmt.Fprintf(env.Stderr, "error: read %s: %v\n", path, err)
				return ExitError
			}
			v[a.Name] = string(b)
		}
	}
	req, err := cmd.Prepare(v)
	if err != nil {
		return usageError(env, cmd, err)
	}

	c, err := connection(env.Getenv)
	if err != nil {
		fmt.Fprintf(env.Stderr, "error: %v\n", err)
		return ExitError
	}
	status, body, err := send(ctx, c, req)
	if err != nil {
		fmt.Fprintf(env.Stderr, "error: cannot reach bobr at %s: %v\n", c.url, err)
		return ExitError
	}
	if status >= 400 {
		return answerError(env, *jsonOut, status, body)
	}
	if *jsonOut || cmd.Print == nil {
		printJSON(env.Stdout, body)
		return ExitOK
	}
	if err := cmd.Print(env.Stdout, body); err != nil {
		fmt.Fprintf(env.Stderr, "error: cannot read the answer: %v\n", err)
		return ExitError
	}
	return ExitOK
}

// answerError prints an error answer: its body on stdout under --json, else one line on stderr.
func answerError(env Env, jsonOut bool, status int, body []byte) int {
	if jsonOut {
		printJSON(env.Stdout, body)
		return ExitError
	}
	var e struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &e) == nil && e.Error.Code != "" {
		fmt.Fprintf(env.Stderr, "error: %s: %s\n", e.Error.Code, e.Error.Message)
	} else {
		text := strings.TrimSpace(string(body))
		if len(text) > 200 {
			text = text[:200] + "..."
		}
		fmt.Fprintf(env.Stderr, "error: HTTP %d: %s\n", status, text)
	}
	return ExitError
}

// printJSON prints a body as indented JSON; an empty body prints {}.
func printJSON(w io.Writer, body []byte) {
	if len(bytes.TrimSpace(body)) == 0 {
		fmt.Fprintln(w, "{}")
		return
	}
	var out bytes.Buffer
	if err := json.Indent(&out, bytes.TrimSpace(body), "", "  "); err != nil {
		fmt.Fprintln(w, strings.TrimSpace(string(body)))
		return
	}
	fmt.Fprintln(w, out.String())
}

func usageError(env Env, cmd catalog.Command, err error) int {
	fmt.Fprintf(env.Stderr, "bobr %s: %v\n\n", strings.Join(cmd.Path, " "), err)
	commandHelp(env.Stderr, cmd)
	return ExitUsage
}

// commandHelp prints a command's summary and flags.
func commandHelp(w io.Writer, cmd catalog.Command) {
	var b strings.Builder
	fmt.Fprintf(&b, "Usage: bobr %s [flags]\n\n%s\n\n", commandLine(cmd), cmd.Summary)
	for _, a := range cmd.AllArgs() {
		name := "--" + a.Name
		switch {
		case a.Positional:
			name = "<" + a.Name + ">"
		case a.Kind == catalog.ArgList:
			name += " value (repeatable)"
		case a.Kind != catalog.ArgBool:
			name += " " + string(a.Kind)
		}
		help := a.Help
		if a.Required {
			help += " (required)"
		}
		if a.Default != "" {
			help += " (default " + a.Default + ")"
		}
		fmt.Fprintf(&b, "  %-28s %s\n", name, help)
	}
	fmt.Fprintf(&b, "  %-28s %s\n", "--json", "print the answer as JSON")
	fmt.Fprint(w, b.String())
}

// runVersion is `bobr version`.
func runVersion(_ context.Context, env Env, args []string) int {
	fs := flag.NewFlagSet("bobr version", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	jsonOut := fs.Bool("json", false, "print the version as JSON")
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		fmt.Fprintln(env.Stderr, "Usage: bobr version [--json]")
		if errors.Is(err, flag.ErrHelp) {
			return ExitOK
		}
		return ExitUsage
	}
	if *jsonOut {
		b, _ := json.Marshal(map[string]string{"version": env.Version})
		printJSON(env.Stdout, b)
		return ExitOK
	}
	fmt.Fprintf(env.Stdout, "bobr %s\n", env.Version)
	return ExitOK
}
