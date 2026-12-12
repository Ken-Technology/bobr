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
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/core"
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
	ExitError = 1 // a local or internal error
	ExitUsage = 2 // unknown command, unknown or missing flag, bad value
)

// Main runs one bobr command and returns its exit code. It never prompts.
func Main(ctx context.Context, env Env) int {
	args := env.Args
	asJSON := jsonWanted(args)
	if len(args) == 0 {
		usage(env.Stderr)
		return ExitUsage
	}
	switch args[0] {
	case "-h", "-help", "--help":
		args = []string{"help"}
		if asJSON {
			args = append(args, "--json")
		}
	}
	if lc, rest, ok := findLocal(args); ok {
		return lc.run(ctx, env, rest)
	}
	cmd, rest, ok := catalog.Find(args)
	if !ok {
		var help strings.Builder
		usage(&help)
		return fail(env, asJSON, ExitUsage, CodeUsage, fmt.Sprintf("bobr: unknown command %q", strings.Join(args, " ")), help.String())
	}
	return runCommand(ctx, env, cmd, rest)
}

// usage lists every command: the local ones, then the catalog's.
func usage(w io.Writer) {
	var b strings.Builder
	b.WriteString("Usage: bobr <command> [arguments] [flags]\n\nCommands:\n")
	printLocalUsage(&b)
	for _, c := range catalog.All() {
		helpLine(&b, c.Usage(), c.Summary)
	}
	b.WriteString("\nExit codes:\n")
	for _, e := range exitCodes {
		fmt.Fprintf(&b, "  %d  %s\n", e.Code, e.Meaning)
	}
	b.WriteString(`
Every command takes --json. Run "bobr <command> --help" for its flags.
The CLI reaches bobr at BOBR_URL (default http://127.0.0.1:8080) with the key in
BOBR_KEY; whatever is unset comes from $HOME/.config/bobr/config.json. The saved
key is sent only to the saved URL: with BOBR_URL set to another server, set
BOBR_KEY too.
`)
	fmt.Fprint(w, b.String())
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
// Every failure goes through fail or answerError, so under --json stdout holds one JSON value.
func runCommand(ctx context.Context, env Env, cmd catalog.Command, args []string) int {
	asJSON := jsonWanted(args)
	fs := flag.NewFlagSet("bobr "+strings.Join(cmd.Path, " "), flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var positional []catalog.Arg // in the order declared
	all := cmd.AllArgs()
	for _, a := range all {
		if a.Positional {
			positional = append(positional, a)
			continue
		}
		fs.Var(&argValue{kind: a.Kind}, a.Name, a.Help)
	}
	fs.Bool("json", false, jsonFlagHelp) // read with jsonWanted, which also sees a --json after an unexpected word
	curlOut := fs.Bool("curl", false, curlFlagHelp)

	// The positional args are the bare words right after the command's words, in order. A word that
	// starts with "-" is a flag, except "-" itself.
	v := catalog.Values{}
	for _, p := range positional {
		if len(args) == 0 || (strings.HasPrefix(args[0], "-") && args[0] != "-") {
			break
		}
		v[p.Name] = args[0]
		args = args[1:]
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			commandHelp(env.Stdout, cmd)
			return ExitOK
		}
		return usageError(env, asJSON, cmd, err)
	}
	if fs.NArg() > 0 {
		return usageError(env, asJSON, cmd, fmt.Errorf("unexpected %q", strings.Join(fs.Args(), " ")))
	}
	fs.Visit(func(f *flag.Flag) {
		if f.Name != "json" && f.Name != "curl" {
			v[f.Name] = f.Value.(*argValue).v
		}
	})
	if *curlOut && slices.ContainsFunc(all, func(a catalog.Arg) bool { return a.Stdin }) {
		return usageError(env, asJSON, cmd, errors.New("--curl would print the secret; send it with bobr"))
	}
	for _, a := range all {
		if a.Stdin && v.String(a.Name) == "-" {
			b, err := io.ReadAll(env.Stdin)
			if err != nil {
				return fail(env, asJSON, ExitError, CodeLocal, fmt.Sprintf("read --%s from standard input: %v", a.Name, err), "")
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
				v.SetFileName(a.Name, path)
			}
			if err != nil {
				return fail(env, asJSON, ExitError, CodeLocal, fmt.Sprintf("read %s: %v", path, err), "")
			}
			v[a.Name] = string(b)
		}
	}
	req, err := cmd.Prepare(v)
	if err != nil {
		return usageError(env, asJSON, cmd, err)
	}
	// A request HTTP cannot carry is the command's fault or the config's, never a reason to retry.
	if p := headerProblem(req.Header); p != "" {
		return usageError(env, asJSON, cmd, fmt.Errorf("%s: check --reason, --on-behalf-of, and the name, which a write's default reason repeats", p))
	}

	c, err := connection(env.Getenv)
	if err != nil {
		return fail(env, asJSON, ExitConfig, CodeConfig, err.Error(), "")
	}
	if p := urlProblem(c.url); p != "" {
		return fail(env, asJSON, ExitConfig, CodeConfig, p, "")
	}
	if *curlOut {
		line := curlLine(c, req)
		if asJSON {
			writeJSONValue(env.Stdout, map[string]string{"curl": line})
		} else {
			fmt.Fprintln(env.Stdout, line)
		}
		return ExitOK
	}
	if p := keyProblem(c); p != "" {
		return fail(env, asJSON, ExitConfig, CodeConfig, p, "")
	}
	status, body, err := send(ctx, c, req)
	if err != nil {
		return fail(env, asJSON, ExitNetwork, CodeUnreachable, fmt.Sprintf("cannot reach bobr at %s: %v", c.url, err), "")
	}
	if status >= 400 {
		return answerError(env, asJSON, status, body)
	}
	if cmd.Check != nil {
		if err := cmd.Check(v, body); err != nil {
			return fail(env, asJSON, ExitAPI, CodeUnsupported, err.Error(), "")
		}
	}
	printer := cmd.Print
	if cmd.PrintArgs != nil {
		printer = func(w io.Writer, b []byte) error { return cmd.PrintArgs(w, v, b) }
	}
	if asJSON || printer == nil {
		if err := answerJSONError(body); asJSON && err != nil {
			return fail(env, asJSON, ExitError, CodeLocal, fmt.Sprintf("cannot read the answer: %v", err), "")
		}
		printJSON(env.Stdout, body)
		return answerExit(cmd, body)
	}
	if err := printer(env.Stdout, body); err != nil {
		return fail(env, asJSON, ExitError, CodeLocal, fmt.Sprintf("cannot read the answer: %v", err), "")
	}
	return answerExit(cmd, body)
}

// answerExit is the exit code of a 2xx answer the CLI has printed: cmd.Exit(body) when the command has
// one, such as a check that failed (ExitCheckFailed) or could not decide (ExitUndecided), else ExitOK.
// Exit may answer only the codes catalog.Command.Exit names; any other is a bug in the command, so it
// exits ExitError rather than tell the caller to fix its config (3) or retry (4).
func answerExit(cmd catalog.Command, body []byte) int {
	if cmd.Exit == nil {
		return ExitOK
	}
	switch code := cmd.Exit(body); code {
	case ExitOK, ExitAPI, ExitAPIRetry, ExitCheckFailed, ExitUndecided:
		return code
	}
	return ExitError
}

// answerError prints an error answer and returns exitFor(status): under --json its body on stdout
// (or, when the body is not JSON, a CodeHTTP error, so stdout still holds one JSON value), else one
// line on stderr. Either way its message names the flags, not the headers they are sent as (flagWords).
func answerError(env Env, jsonOut bool, status int, body []byte) int {
	exit := exitFor(status)
	body = flagWords(body)
	if jsonOut {
		if answerJSONError(body) != nil || len(strings.TrimSpace(string(body))) == 0 {
			return fail(env, true, exit, CodeHTTP, httpAnswerText(status, body), "")
		}
		printJSON(env.Stdout, body)
		return exit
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
		fmt.Fprintf(env.Stderr, "error: %s\n", httpAnswerText(status, body))
	}
	return exit
}

// flagHeaders are the headers the CLI sends from one of its flags, by header. The CLI sends none of them from
// anything else a refusal could be about (a write's default reason is the command line), so an error answer
// that names one is about its flag.
var flagHeaders = map[string]string{
	core.HeaderReason:         "--reason",
	core.HeaderOnBehalf:       "--on-behalf-of",
	core.HeaderIdempotencyKey: "--idempotency-key",
}

// flagWords names, in an error answer's message, each header of flagHeaders as its flag, as the MCP server names
// the tool's argument: the admin API's "X-Bobr-On-Behalf-Of is required for a change key" is "--on-behalf-of is
// required for a change key". An answer that names no such header, or is not JSON, comes back as it came.
func flagWords(body []byte) []byte {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var ans map[string]any
	if dec.Decode(&ans) != nil {
		return body
	}
	e, _ := ans["error"].(map[string]any)
	msg, ok := e["message"].(string)
	if !ok {
		return body
	}
	words := msg
	for _, header := range slices.Sorted(maps.Keys(flagHeaders)) {
		words = strings.ReplaceAll(words, header, flagHeaders[header])
	}
	if words == msg {
		return body
	}
	e["message"] = words
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if enc.Encode(ans) != nil {
		return body
	}
	return out.Bytes()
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

// usageError reports a usage error of a catalog command through fail: the problem, and the command's help.
func usageError(env Env, asJSON bool, cmd catalog.Command, err error) int {
	var help strings.Builder
	commandHelp(&help, cmd)
	return fail(env, asJSON, ExitUsage, CodeUsage, fmt.Sprintf("bobr %s: %v", strings.Join(cmd.Path, " "), err), help.String())
}

// commandHelp prints a command's summary and flags.
func commandHelp(w io.Writer, cmd catalog.Command) {
	var b strings.Builder
	fmt.Fprintf(&b, "Usage: bobr %s [flags]\n\n%s\n\n", cmd.Usage(), cmd.Summary)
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
		writeFlagHelp(&b, name, help)
	}
	writeFlagHelp(&b, "--json", jsonFlagHelp)
	writeFlagHelp(&b, "--curl", curlFlagHelp)
	fmt.Fprint(w, b.String())
}

// flagColumn is the width of the flag names in a command's help; the help starts after it.
const flagColumn = 28

// writeFlagHelp writes one flag's line of a command's help: "  --name kind   help". A name wider than the
// column puts its help on the next line, at the column.
func writeFlagHelp(b *strings.Builder, name, help string) {
	if len(name) > flagColumn && help != "" {
		b.WriteString("  " + name + "\n")
		name = ""
	}
	b.WriteString(strings.TrimRight(fmt.Sprintf("  %-*s %s", flagColumn, name, help), " ") + "\n")
}

const versionUsageLine = "Usage: bobr version [--json]\n"

// runVersion is `bobr version`.
func runVersion(_ context.Context, env Env, args []string) int {
	fs := flag.NewFlagSet("bobr version", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	jsonOut := fs.Bool("json", false, "print the version as JSON")
	err := fs.Parse(args)
	switch {
	case errors.Is(err, flag.ErrHelp):
		fmt.Fprint(env.Stdout, versionUsageLine)
		return ExitOK
	case err == nil && fs.NArg() > 0:
		err = fmt.Errorf("unexpected %q", strings.Join(fs.Args(), " "))
	}
	if err != nil {
		return fail(env, jsonWanted(args), ExitUsage, CodeUsage, "bobr version: "+err.Error(), versionUsageLine)
	}
	if *jsonOut {
		b, _ := json.Marshal(map[string]string{"version": env.Version})
		printJSON(env.Stdout, b)
		return ExitOK
	}
	fmt.Fprintf(env.Stdout, "bobr %s\n", env.Version)
	return ExitOK
}
