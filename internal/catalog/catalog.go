// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package catalog declares every bobr command once: its words, its arguments,
// the admin API call it makes and how to print the answer. The CLI and the
// MCP server are both built from All.
package catalog

import (
	"fmt"
	"io"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// ArgKind is the type of an argument's value.
type ArgKind string

const (
	ArgString ArgKind = "string"
	ArgInt    ArgKind = "int"
	ArgFloat  ArgKind = "float"
	ArgBool   ArgKind = "bool"
	ArgList   ArgKind = "list" // a repeatable string flag; the value is []string in the order given
)

// Arg is one argument of a command: a CLI flag (or a positional word) and an MCP tool input field.
type Arg struct {
	Name       string // without dashes; the key in Values and in MCP tool input: "base-url"
	Kind       ArgKind
	Help       string
	Required   bool
	Default    string // parsed by Kind when the caller gives no value; "" means no default
	Positional bool   // a bare word: up to three per command, first in Args; the CLI reads them in order from the bare words right after the command's words
	Stdin      bool   // the CLI reads the value from standard input when it is "-"
	File       bool   // the CLI passes the content of the file this names, or of standard input for "-"; the MCP server takes the content itself
}

// Values are parsed arguments, keyed by Arg.Name. A key is present only when the caller gave the
// argument or the Arg has a Default, or is a file name SetFileName recorded. Value types by ArgKind: string, int,
// float64, bool, []string.
type Values map[string]any

// String returns a string argument, or "".
func (v Values) String(name string) string {
	s, _ := v[name].(string)
	return s
}

// Int returns an int argument, or 0. It also takes a float64, as JSON numbers decode.
func (v Values) Int(name string) int {
	switch x := v[name].(type) {
	case int:
		return x
	case float64:
		return int(x)
	}
	return 0
}

// Float returns a float argument, or 0. It also takes an int.
func (v Values) Float(name string) float64 {
	switch x := v[name].(type) {
	case float64:
		return x
	case int:
		return float64(x)
	}
	return 0
}

// Bool returns a bool argument, or false.
func (v Values) Bool(name string) bool {
	b, _ := v[name].(bool)
	return b
}

// List returns a list argument, or nil. It also takes []any of strings, as JSON arrays decode.
func (v Values) List(name string) []string {
	switch x := v[name].(type) {
	case []string:
		return x
	case []any:
		out := make([]string, 0, len(x))
		for _, e := range x {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// Has reports whether the argument is present.
func (v Values) Has(name string) bool {
	_, ok := v[name]
	return ok
}

// SetFileName records the name of the file the CLI read the File argument name from. Its key holds a space, so it
// is never an argument's.
func (v Values) SetFileName(name, file string) { v[name+" file"] = file }

// FileName returns the name of the file the File argument name was read from: "" for standard input, and on the
// MCP server, which takes the content itself.
func (v Values) FileName(name string) string { return v.String(name + " file") }

// Request is the admin API call a command makes.
type Request struct {
	Method string            // "GET", "PUT", "POST", "DELETE"
	Path   string            // starts with "/"; path segments already escaped
	Query  url.Values        // nil for none
	Header map[string]string // nil for none
	Body   any               // marshaled as JSON; nil sends no body
	// Timeout is how long the CLI and the MCP server wait for the answer; 0 means the client's default (60
	// seconds). A command whose route works for minutes before it answers sets it.
	Timeout time.Duration
}

// Command is one CLI command and, unless CLIOnly, one MCP tool.
type Command struct {
	Path    []string // the words after "bobr": {"vendor", "add"}
	Summary string   // one line: the CLI help and the MCP tool description
	Args    []Arg
	// Write marks a command whose API call is an audited write (a registry object, a key or a secret).
	// It gets the arguments reason, on-behalf-of and dry-run: every audited route has a dry run.
	Write bool
	// NeedsReason makes reason required. Otherwise a Write command's reason defaults to its command line,
	// "bobr " + the words + " " + the positional value ("bobr vendor add fake-a").
	NeedsReason bool
	// ReasonHelp, when set, is the reason argument's help in place of the default, for a Write whose reason is
	// stored elsewhere than on an audit change.
	ReasonHelp string
	Build      func(v Values) (Request, error)
	// Print writes the human form of a successful response body. Nil prints the body as indented JSON.
	Print func(w io.Writer, body []byte) error
	// PrintArgs, when set, is Print with the command's arguments too, for a command whose answer alone cannot tell
	// its forms apart (traces delete: one trace or a filter, a dry run or not). It wins over Print.
	PrintArgs func(w io.Writer, v Values, body []byte) error
	// Exit picks the exit code of a 2xx answer from its body: 0, 7 (a check failed) or 8 (a check
	// could not decide), or 5 and 6 (a call inside the answer failed, as cli.ExitAPI and cli.ExitAPIRetry).
	// Nil exits 0. The CLI calls it after it has printed the body; the MCP server answers the body and marks
	// it a tool error only on 5 and 6. A check that can be undecided returns 8, never 0, for a body without the
	// field it decides on, so a CI gate does not pass on an answer it cannot read.
	Exit func(body []byte) int
	// CLIOnly keeps the command off MCP: the CLI runs it, and the MCP server neither lists nor serves it.
	CLIOnly bool
	// Mutates marks a command that stores data without being a Write (an outcome), or that sends data or a test
	// message to an outside endpoint (otel replay, channel test), so the MCP server does not list it as read-only.
	// A Write always mutates.
	Mutates bool
	// Destructive marks a command that deletes or replaces data without being a Write (view delete, comment delete,
	// view save), or that cancels or stops work so what is left undone is dropped (batch cancel, eval stop), so the
	// MCP server lists it as destructive, and so not read-only. A Write always is.
	Destructive bool
	// OneOf names arguments of which a call gives exactly one, such as a comment's target, trace or session. Build
	// still checks it; the MCP tool's description says it, since a tool's input schema cannot.
	OneOf []string
	// ToolAnswer, when set, turns a 2xx answer into the MCP tool's answer: for a list command whose route answers
	// a whole object (variant list reads the operation), the list the CLI prints, as {"<items>": [...]} like the
	// other lists. The CLI's --json prints the answer as it came.
	ToolAnswer func(body []byte) ([]byte, error)
	// Check, when set, reads a 2xx answer with the command's arguments before anything shows it, and its error
	// refuses the answer: the CLI, under --json too, exits 5 with code unsupported, and the MCP tool answers that
	// error. It catches an answer that ignored an argument, as a server older than the argument does with a query
	// parameter it does not know, so the caller never takes it for the answer it asked for.
	Check func(v Values, body []byte) error
}

// ToolName is the MCP tool name of c: its words joined by "_", each "-" in a word made "_" too, so every tool name
// has one style: "tenant-key mode" is tenant_key_mode. It is the only place a tool name is built.
func ToolName(c Command) string {
	return strings.ReplaceAll(strings.Join(c.Path, "_"), "-", "_")
}

// Usage is c's words and its positional arguments: "get <kind> <name>".
func (c Command) Usage() string {
	s := strings.Join(c.Path, " ")
	for _, a := range c.Args {
		if a.Positional {
			s += " <" + a.Name + ">"
		}
	}
	return s
}

// OnBehalfHelp is the help of every on-behalf-of argument. A key with the change role must give it; a signed-in
// person who leaves it out acts for themselves, and an admin key needs none.
const OnBehalfHelp = "the issue or person this change is made for; required with a key of the change role"

// AllArgs is c.Args, plus reason and on-behalf-of (strings) and dry-run (bool) when c.Write.
func (c Command) AllArgs() []Arg {
	args := slices.Clone(c.Args)
	if c.Write {
		reason := "why this change is made; it is stored on the change (default: the command line)"
		if c.NeedsReason {
			reason = "why this change is made; it is stored on the change"
		}
		if c.ReasonHelp != "" {
			reason = c.ReasonHelp
		}
		args = append(args,
			Arg{Name: "reason", Kind: ArgString, Required: c.NeedsReason, Help: reason},
			Arg{Name: "on-behalf-of", Kind: ArgString, Help: OnBehalfHelp},
			Arg{Name: "dry-run", Kind: ArgBool, Help: "check the change and show it, without writing anything"},
		)
	}
	return args
}

// Prepare checks that every Required argument is present, calls Build, and for a Write command sets
// the X-Bobr-Reason and X-Bobr-On-Behalf-Of headers and, when dry-run is true, the query dry_run=true.
// An argument the caller left out takes its Default first.
func (c Command) Prepare(v Values) (Request, error) {
	v, err := c.withDefaults(v)
	if err != nil {
		return Request{}, err
	}
	for _, a := range c.AllArgs() {
		if a.Required && !v.Has(a.Name) {
			if a.Positional {
				return Request{}, fmt.Errorf("<%s> is required: bobr %s", a.Name, c.Usage())
			}
			return Request{}, fmt.Errorf("--%s is required", a.Name)
		}
	}
	req, err := c.Build(v)
	if err != nil {
		return Request{}, err
	}
	if !c.Write {
		return req, nil
	}
	reason := strings.TrimSpace(v.String("reason"))
	if reason == "" {
		reason = c.defaultReason(v)
	}
	if req.Header == nil {
		req.Header = map[string]string{}
	}
	req.Header[core.HeaderReason] = reason
	if o := strings.TrimSpace(v.String("on-behalf-of")); o != "" {
		req.Header[core.HeaderOnBehalf] = o
	}
	if v.Bool("dry-run") {
		if req.Query == nil {
			req.Query = url.Values{}
		}
		req.Query.Set("dry_run", "true")
	}
	return req, nil
}

// defaultReason is the command line: "bobr vendor add fake-a". A File argument's value is the file's content, so it is left out.
func (c Command) defaultReason(v Values) string {
	words := append([]string{"bobr"}, c.Path...)
	for _, a := range c.Args {
		if a.Positional && !a.File && v.String(a.Name) != "" {
			words = append(words, v.String(a.Name))
		}
	}
	return strings.Join(words, " ")
}

// withDefaults returns v with the Default of every argument it lacks.
func (c Command) withDefaults(v Values) (Values, error) {
	out := Values{}
	for k, x := range v {
		out[k] = x
	}
	for _, a := range c.AllArgs() {
		if a.Default == "" || out.Has(a.Name) {
			continue
		}
		x, err := ParseValue(a.Kind, a.Default)
		if err != nil {
			return nil, fmt.Errorf("the default of %s: %w", a.Name, err)
		}
		out[a.Name] = x
	}
	return out, nil
}

// ParseValue parses one value given as text for an argument of kind k. A list takes a comma-separated text.
func ParseValue(k ArgKind, s string) (any, error) {
	switch k {
	case ArgInt:
		n, err := strconv.Atoi(s)
		if err != nil {
			return nil, fmt.Errorf("%q is not a whole number", s)
		}
		return n, nil
	case ArgFloat:
		// NaN and Inf parse, but no argument means them, and JSON cannot carry them.
		f, err := strconv.ParseFloat(s, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, fmt.Errorf("%q is not a number", s)
		}
		return f, nil
	case ArgBool:
		b, err := strconv.ParseBool(s)
		if err != nil {
			return nil, fmt.Errorf("%q is not true or false", s)
		}
		return b, nil
	case ArgList:
		return strings.Split(s, ","), nil
	}
	return s, nil
}

var commands []Command

// All returns every registered command, sorted by its words.
func All() []Command {
	out := slices.Clone(commands)
	slices.SortFunc(out, func(a, b Command) int { return slices.Compare(a.Path, b.Path) })
	return out
}

// Find returns the command whose words are the longest prefix of args, and the args after those words.
func Find(args []string) (cmd Command, rest []string, ok bool) {
	for _, c := range commands {
		if len(c.Path) > len(cmd.Path) && len(c.Path) <= len(args) && slices.Equal(c.Path, args[:len(c.Path)]) {
			cmd, ok = c, true
		}
	}
	if !ok {
		return Command{}, args, false
	}
	return cmd, args[len(cmd.Path):], true
}

// register adds a command. Each command file calls it from init(). It panics on a duplicate path.
func register(c Command) {
	for _, have := range commands {
		if slices.Equal(have.Path, c.Path) {
			panic("catalog: command registered twice: " + strings.Join(c.Path, " "))
		}
	}
	commands = append(commands, c)
}
