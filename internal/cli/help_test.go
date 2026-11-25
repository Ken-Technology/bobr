// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"context"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/catalog"
)

// TestCatalogHelpMarksCLIOnly checks that help --json lists a CLI-only catalog command with mcp false.
func TestCatalogHelpMarksCLIOnly(t *testing.T) {
	c := catalog.Command{Path: []string{"thing", "open"}, Summary: "s", CLIOnly: true}
	if hc := catalogHelp(c); hc.MCP {
		t.Errorf("a CLI-only command: mcp %v, want false", hc.MCP)
	}
	c.CLIOnly = false
	if hc := catalogHelp(c); !hc.MCP {
		t.Errorf("a served command: mcp %v, want true", hc.MCP)
	}
}

// TestTwoPositionals checks that the CLI reads a command's two positional args, in the order declared,
// from the bare words right after its words, and that the help shows both.
func TestTwoPositionals(t *testing.T) {
	cmd := catalog.Command{Path: []string{"thing", "get"}, Summary: "s",
		Args: []catalog.Arg{
			{Name: "kind", Kind: catalog.ArgString, Positional: true, Required: true},
			{Name: "name", Kind: catalog.ArgString, Positional: true},
			{Name: "x", Kind: catalog.ArgString},
		},
		Build: func(v catalog.Values) (catalog.Request, error) {
			return catalog.Request{Method: "GET", Path: "/" + v.String("kind") + "/" + v.String("name") + "/" + v.String("x")}, nil
		},
	}
	run := func(args ...string) (string, string, int) {
		var out, errOut strings.Builder
		env := map[string]string{"BOBR_URL": "http://127.0.0.1:9", "BOBR_KEY": "k"}
		code := runCommand(context.Background(), Env{Args: args, Getenv: func(k string) string { return env[k] },
			Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut}, cmd, args)
		return out.String(), errOut.String(), code
	}
	for _, c := range []struct {
		args []string
		path string
	}{
		{[]string{"a", "b", "--x", "c", "--curl"}, "/a/b/c"},
		{[]string{"a", "--x", "c", "--curl"}, "/a//c"}, // the second is left out: a flag comes first
		{[]string{"-", "b", "--curl"}, "/-/b/"},        // "-" is a word
		{[]string{"--curl", "a"}, ""},                  // a word after a flag is unexpected
		{[]string{"a", "b", "extra", "--curl"}, ""},    // a third word is unexpected
	} {
		out, errOut, code := run(c.args...)
		if c.path == "" {
			if code != ExitUsage {
				t.Errorf("%q: exit %d, want %d", c.args, code, ExitUsage)
			}
			continue
		}
		if code != ExitOK || !strings.Contains(out, "'http://127.0.0.1:9"+c.path+"'") {
			t.Errorf("%q: exit %d, stdout %q, stderr %q; want the path %s", c.args, code, out, errOut, c.path)
		}
	}
	var help strings.Builder
	commandHelp(&help, cmd)
	if !strings.HasPrefix(help.String(), "Usage: bobr thing get <kind> <name> [flags]\n") {
		t.Errorf("help:\n%s", help.String())
	}
}

// TestLongFlagHelp checks that a flag name wider than the help column puts its help on the next line, at the
// column, and that a name that fits keeps its help on the same line.
func TestLongFlagHelp(t *testing.T) {
	var b strings.Builder
	writeFlagHelp(&b, "--cache-ignore value (repeatable)", "a field left out")
	writeFlagHelp(&b, "--model string", "the model")
	want := "  --cache-ignore value (repeatable)\n" + strings.Repeat(" ", 31) + "a field left out\n" +
		"  --model string               the model\n"
	if b.String() != want {
		t.Errorf("help:\n%q\nwant\n%q", b.String(), want)
	}
}
