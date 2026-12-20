// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/catalog"
)

// localCommand is a command the CLI runs itself, outside the catalog, because it makes
// no request, more than one, or reads a file. Each one registers from init() in its own file.
type localCommand struct {
	path    []string                                              // the words after "bobr": {"price", "set"}
	usage   string                                                // what follows "bobr ": "price set <model> [flags]"
	summary string                                                // one line for bobr help
	run     func(ctx context.Context, env Env, args []string) int // args are the words after path
}

var locals []localCommand

func init() {
	help := localCommand{path: []string{"help"}, usage: "help [--json]", summary: "list every command"}
	help.run = func(_ context.Context, env Env, args []string) int { return runHelpDoc(env, help, args, false) }
	registerLocal(help)
	registerLocal(localCommand{path: []string{"init"}, usage: "init --project <name> [--force] [--json]",
		summary: "create the first project and save its admin key", run: runInit})
	registerLocal(localCommand{path: []string{"serve"}, usage: "serve [--json]",
		summary: "run the bobr server, with settings from BOBR_* variables", run: runServe})
	registerLocal(localCommand{path: []string{"version"}, usage: "version [--json]", summary: "print the bobr version", run: runVersion})
}

// registerLocal adds a local command. It panics on a duplicate path.
func registerLocal(c localCommand) {
	for _, o := range locals {
		if slices.Equal(o.path, c.path) {
			panic("cli: duplicate local command " + strings.Join(c.path, " "))
		}
	}
	locals = append(locals, c)
	slices.SortFunc(locals, func(a, b localCommand) int {
		return strings.Compare(strings.Join(a.path, " "), strings.Join(b.path, " "))
	})
}

// localCommands returns every local command, sorted by its words.
func localCommands() []localCommand { return slices.Clone(locals) }

// findLocal returns the local command whose words begin args, and the args after those words.
func findLocal(args []string) (localCommand, []string, bool) {
	for _, c := range locals {
		if len(args) >= len(c.path) && slices.Equal(args[:len(c.path)], c.path) {
			return c, args[len(c.path):], true
		}
	}
	return localCommand{}, nil, false
}

// printLocalUsage lists the local commands, for bobr help: each one's words and positional
// arguments (its usage up to the first optional flag), then its summary.
func printLocalUsage(w io.Writer) {
	for _, c := range locals {
		words, _, _ := strings.Cut(c.usage, " [")
		helpLine(w, words, c.summary)
	}
}

// helpLine prints one command of bobr help: its words in a 24-character column, then its summary. Words that
// fill the column get two spaces before the summary, so the two never run together.
func helpLine(w io.Writer, words, summary string) {
	if len(words) >= 24 {
		fmt.Fprintf(w, "  %s  %s\n", words, summary)
		return
	}
	fmt.Fprintf(w, "  %-24s %s\n", words, summary)
}

// localParse reads a local command's arguments: the words before the first flag ("-" counts
// as a word) are positional, then the flags, then any words after them. Every local command
// takes --json: localParse adds the flag when fs has none. --help prints the usage on stdout;
// a bad flag prints the problem and the usage on stderr. In both cases ok is false and code
// is the exit code.
func localParse(env Env, c localCommand, fs *flag.FlagSet, args []string) (pos []string, code int, ok bool) {
	fs.SetOutput(io.Discard)
	if fs.Lookup("json") == nil {
		fs.Bool("json", false, "print the answer as JSON")
	}
	for len(args) > 0 && (args[0] == "-" || !strings.HasPrefix(args[0], "-")) {
		pos, args = append(pos, args[0]), args[1:]
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			localHelp(env.Stdout, c, fs)
			return nil, ExitOK, false
		}
		return nil, localUsageError(env, c, fs, err.Error()), false
	}
	return append(pos, fs.Args()...), ExitOK, true
}

// localUsageError prints problem and the command's usage on stderr and returns ExitUsage. When the
// command line asks for JSON, stdout gets {"error": {"code": "usage", ...}} too, as fail prints it.
func localUsageError(env Env, c localCommand, fs *flag.FlagSet, problem string) int {
	var help strings.Builder
	localHelp(&help, c, fs)
	return fail(env, jsonWanted(env.Args), ExitUsage, CodeUsage, fmt.Sprintf("bobr %s: %s", strings.Join(c.path, " "), problem), help.String())
}

// localHelp prints a local command's usage, summary and flags, each flag as a catalog command's help
// prints it: two dashes, the value's kind, the help and the default when there is one.
func localHelp(w io.Writer, c localCommand, fs *flag.FlagSet) {
	var b strings.Builder
	fmt.Fprintf(&b, "Usage: bobr %s\n\n%s\n\n", c.usage, c.summary)
	fs.VisitAll(func(f *flag.Flag) {
		kind, help := flag.UnquoteUsage(f) // kind is "" for a bool
		name := "--" + f.Name
		if kind != "" {
			name += " " + kind
		}
		if d := f.DefValue; d != "" && d != "false" && d != "0" {
			help += " (default " + d + ")"
		}
		writeFlagHelp(&b, name, help)
	})
	fmt.Fprint(w, b.String())
}

// localGiven returns the names of the flags the caller set.
func localGiven(fs *flag.FlagSet) map[string]bool {
	given := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
	return given
}

// localNote defines --note, with help, and --reason, its older name, on fs. The function it returns is the note
// they give after parsing, as catalog.NoteOf reads it: --note, else --reason, trimmed; "" when neither, and then
// the write sends no X-Bobr-Reason and its change has no note.
func localNote(fs *flag.FlagSet, help string) func() string {
	note := fs.String("note", "", help)
	reason := fs.String("reason", "", "the older name of --note")
	return func() string { return catalog.NoteOf(catalog.Values{"note": *note, "reason": *reason}) }
}

// localRequest is one request a local command sends.
type localRequest struct {
	Method      string
	Path        string // starts with "/"; path segments already escaped
	Query       url.Values
	Header      map[string]string
	ContentType string // the body's type; "" means application/json
	Body        []byte // nil sends no body
}

// localSend sends r to the server every bobr command reaches, with the key every command
// sends (see connection), and returns the status and the body. err is set only when the
// connection could not be read or is no http:// or https:// URL (a configError), a header
// of r cannot be sent (a usageErr), bobr could not be reached or its answer could not be read.
func localSend(ctx context.Context, env Env, r localRequest) (status int, body []byte, err error) {
	c, err := connection(env.Getenv)
	if err != nil {
		return 0, nil, configError{err}
	}
	if p := sendProblem(c); p != "" {
		return 0, nil, configError{errors.New(p)}
	}
	// A header HTTP cannot carry is the command's fault, never a reason to retry. Its message names the flags,
	// as a catalog command's does.
	if p := headerProblem(r.Header); p != "" {
		p += ": check --note, --on-behalf-of and the name"
		if lc, _, ok := findLocal(env.Args); ok {
			p = "bobr " + strings.Join(lc.path, " ") + ": " + p
		}
		return 0, nil, usageErr{errors.New(p)}
	}
	u := c.url + r.Path
	if len(r.Query) > 0 {
		u += "?" + r.Query.Encode()
	}
	var rd io.Reader
	if r.Body != nil {
		rd = bytes.NewReader(r.Body)
	}
	req, err := http.NewRequestWithContext(ctx, r.Method, u, rd)
	if err != nil {
		return 0, nil, configError{err}
	}
	if c.key != "" {
		req.Header.Set("Authorization", "Bearer "+c.key)
	}
	if r.Body != nil {
		ct := r.ContentType
		if ct == "" {
			ct = "application/json"
		}
		req.Header.Set("Content-Type", ct)
	}
	for k, v := range r.Header {
		req.Header.Set(k, v)
	}
	// A local command may send a large file, so it gets longer than a catalog command's minute.
	resp, err := (&http.Client{Transport: transport, Timeout: 5 * time.Minute}).Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("cannot reach bobr at %s: %w", c.url, err)
	}
	defer resp.Body.Close()
	body, err = io.ReadAll(resp.Body)
	if err != nil {
		return 0, nil, fmt.Errorf("cannot read the answer from bobr at %s: %w", c.url, err)
	}
	return resp.StatusCode, body, nil
}

// usageErr is a localSend error the command line caused, like a header with a line break.
type usageErr struct{ error }

func (e usageErr) Unwrap() error { return e.error }

// localUnreachable prints a localSend error through fail, "error: <err>" on stderr or the JSON
// error on stdout, and returns its exit code from localSendExit.
func localUnreachable(env Env, err error) int {
	exit, code := localSendExit(err)
	return fail(env, jsonWanted(env.Args), exit, code, err.Error(), "")
}

// localSendExit answers the exit code and error code of a localSend error: ExitConfig for a configError, ExitUsage
// for a usageErr, else ExitNetwork.
func localSendExit(err error) (int, string) {
	switch {
	case errors.As(err, new(configError)):
		return ExitConfig, CodeConfig
	case errors.As(err, new(usageErr)):
		return ExitUsage, CodeUsage
	}
	return ExitNetwork, CodeUnreachable
}

// localFail prints an error answer as a catalog command does and returns exitFor(status): under
// --json the body on stdout, otherwise "error: <code>: <message>" on stderr.
func localFail(env Env, jsonOut bool, status int, body []byte) int {
	return answerError(env, jsonOut, status, body)
}

// localPrintJSON prints body as indented JSON, {} when it is empty.
func localPrintJSON(w io.Writer, body []byte) { printJSON(w, body) }

// localWriteJSON prints v as indented JSON.
func localWriteJSON(w io.Writer, v any) {
	raw, _ := json.MarshalIndent(v, "", "  ")
	fmt.Fprintf(w, "%s\n", raw)
}
