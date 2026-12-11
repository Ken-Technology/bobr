// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"flag"
	"fmt"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/catalog"
)

// helpDoc is what `bobr help --json` and `bobr schema` print.
type helpDoc struct {
	Commands  []helpCommand `json:"commands"`
	ExitCodes []helpExit    `json:"exit_codes"`
}

type helpCommand struct {
	Words   []string  `json:"words"`
	Summary string    `json:"summary"`
	Write   bool      `json:"write"`           // an audited write: takes --reason, --on-behalf-of and --dry-run
	MCP     bool      `json:"mcp"`             // a catalog command served as an MCP tool; false for a local command or a CLI-only one
	Usage   string    `json:"usage,omitempty"` // a local command's usage line
	Args    []helpArg `json:"args"`            // a catalog command's AllArgs, then json and curl; [] for a local command
}

type helpArg struct {
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	Help       string `json:"help"`
	Required   bool   `json:"required,omitempty"`
	Default    string `json:"default,omitempty"`
	Positional bool   `json:"positional,omitempty"`
	Stdin      bool   `json:"stdin,omitempty"`
}

type helpExit struct {
	Code    int    `json:"code"`
	Meaning string `json:"meaning"`
}

// exitCodes is the one list bobr help, bobr help --json and docs/cli.md describe.
var exitCodes = []helpExit{
	{ExitOK, `success, a "no change" answer included`},
	{ExitError, "a local or internal error: standard input, printing or saving failed"},
	{ExitUsage, "usage error: unknown command, unknown or missing flag, bad value; nothing was sent"},
	{ExitConfig, "no usable config or key, or bobr rejected the key (401)"},
	{ExitNetwork, "bobr could not be reached or did not answer in time: retry"},
	{ExitAPI, "bobr answered a 4xx error other than 401 and 429, or an answer that ignored an argument: do not retry the same command"},
	{ExitAPIRetry, "bobr answered 429 or a 5xx error: retry later"},
	{ExitCheckFailed, "a check ran and failed"},
	{ExitUndecided, "a check could not decide yet"},
}

func init() {
	schema := localCommand{path: []string{"schema"}, usage: "schema [--json]", summary: "Print every command and argument as JSON"}
	schema.run = func(_ context.Context, env Env, args []string) int { return runHelpDoc(env, schema, args, true) }
	registerLocal(schema)
}

// buildHelp describes every command of catalog.All() and of localCommands().
func buildHelp() helpDoc {
	doc := helpDoc{Commands: []helpCommand{}, ExitCodes: exitCodes}
	for _, c := range localCommands() {
		doc.Commands = append(doc.Commands, helpCommand{Words: c.path, Summary: c.summary, Usage: "bobr " + c.usage, Args: []helpArg{}})
	}
	for _, c := range catalog.All() {
		doc.Commands = append(doc.Commands, catalogHelp(c))
	}
	return doc
}

// catalogHelp describes one catalog command for help --json.
func catalogHelp(c catalog.Command) helpCommand {
	hc := helpCommand{Words: c.Path, Summary: c.Summary, Write: c.Write, MCP: !c.CLIOnly, Args: []helpArg{}}
	for _, a := range c.AllArgs() {
		hc.Args = append(hc.Args, helpArg{Name: a.Name, Kind: string(a.Kind), Help: a.Help, Required: a.Required,
			Default: a.Default, Positional: a.Positional, Stdin: a.Stdin})
	}
	hc.Args = append(hc.Args,
		helpArg{Name: "json", Kind: string(catalog.ArgBool), Help: jsonFlagHelp},
		helpArg{Name: "curl", Kind: string(catalog.ArgBool), Help: curlFlagHelp})
	return hc
}

// runHelpDoc is `bobr help` and `bobr schema`: buildHelp as JSON under --json, or always for schema;
// otherwise the usage, on stdout. help ignores words after it, as it always has ("bobr help vendor add"
// prints the usage); schema takes none. "bobr help --help" prints the usage too, as it did before help
// parsed its flags.
func runHelpDoc(env Env, c localCommand, args []string, always bool) int {
	if !always && slices.ContainsFunc(args, func(a string) bool { return slices.Contains([]string{"-h", "--h", "-help", "--help"}, a) }) {
		usage(env.Stdout)
		return ExitOK
	}
	fs := flag.NewFlagSet("bobr "+strings.Join(c.path, " "), flag.ContinueOnError)
	pos, code, ok := localParse(env, c, fs, args)
	if !ok {
		return code
	}
	if always && len(pos) > 0 {
		return localUsageError(env, c, fs, fmt.Sprintf("unexpected %q", strings.Join(pos, " ")))
	}
	if always || fs.Lookup("json").Value.String() == "true" {
		writeJSONValue(env.Stdout, buildHelp())
		return ExitOK
	}
	usage(env.Stdout)
	return ExitOK
}
