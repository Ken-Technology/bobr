// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package doclint

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// testCommands are the commands of testdata/schema.json.
func testCommands(t *testing.T) commands {
	t.Helper()
	schema, err := os.ReadFile("testdata/schema.json")
	if err != nil {
		t.Fatal(err)
	}
	cs, err := parseSchema(schema)
	if err != nil {
		t.Fatal(err)
	}
	return cs
}

// checkLine returns the problems of every bobr command in one shell line.
func checkLine(t *testing.T, line string) []string {
	t.Helper()
	cs := testCommands(t)
	lines, _ := bobrLines(line)
	var out []string
	for _, l := range lines {
		out = append(out, cs.check(l)...)
	}
	return out
}

func TestUnknownFlag(t *testing.T) {
	root := testTree(t, map[string]string{
		"docs/page.md": page("```sh\nbobr op set support.triage --model m --reasn x\n```\n"),
	})
	wantProblems(t, lintTree(t, root), `docs/page.md:7: unknown flag --reasn for "bobr op set"`)
}

func TestCommandLines(t *testing.T) {
	body := "```sh\n" +
		"bobr op set support.triage \\\n  --model m --nope1 x\n" + // line 7: a continuation
		"bobr calls list --nope2 --json | jq .\n" + // 9: a pipeline
		"true && bobr whoami --nope3\n" + // 10
		"BOBR_KEY=x bobr status --nope4\n" + // 11: a variable before the command
		"$ bobr status --nope5\n" + // 12: a prompt
		"echo bobr status --nope6\n" + // 13: not a command line
		"x=$(bobr whoami --nope7 | jq -r .name)\n" + // 14: inside $(...)
		"if bobr status --nope8; then echo up; fi # bobr status --nope9\n" + // 15: a keyword first, a comment after
		"```\n\n" +
		"```console\n$ bobr whoami --nope10\nbobr whoami --nope11 is output\n```\n\n" + // 19, 20
		"```json\n{\"run\": \"bobr whoami --nope12\"}\n```\n\n" + // 24
		"Run `bobr whoami --nope13`, not `echo bobr --nope14`.\n" // 27: a code span in prose
	root := testTree(t, map[string]string{"docs/page.md": page(body)})
	wantProblems(t, lintTree(t, root),
		`docs/page.md:7: unknown flag --nope1 for "bobr op set"`,
		`docs/page.md:9: unknown flag --nope2 for "bobr calls list"`,
		`docs/page.md:10: unknown flag --nope3 for "bobr whoami"`,
		`docs/page.md:11: unknown flag --nope4 for "bobr status"`,
		`docs/page.md:12: unknown flag --nope5 for "bobr status"`,
		`docs/page.md:14: unknown flag --nope7 for "bobr whoami"`,
		`docs/page.md:15: unknown flag --nope8 for "bobr status"`,
		`docs/page.md:19: unknown flag --nope10 for "bobr whoami"`,
		`docs/page.md:27: unknown flag --nope13 for "bobr whoami"`)
}

func TestCatalogArgs(t *testing.T) {
	for line, want := range map[string]string{
		"bobr get group billing --json":                         "",
		"bobr get group billing extra":                          `too many arguments for "bobr get"`,
		"bobr get <kind> <name> <more>":                         `too many arguments for "bobr get"`,
		`bobr audit revert "$change" --dry-run --reason x`:      "",
		"bobr audit revert $ID --dry-run x":                     `too many arguments for "bobr audit revert"`,
		"bobr op set support.triage --reason=x --model=m":       "",
		"bobr op set support.triage --model --dry-run":          "", // --model takes the next word as its value
		"bobr op set support.triage --dry-run=true --json":      "",
		"bobr calls list --limit 20 --op a.b --help":            "",
		"bobr calls list -h":                                    "",
		"bobr status > out.json 2>&1 < /dev/null":               "",
		"bobr whoami 'quoted words' \"and more\"":               `too many arguments for "bobr whoami"`,
		"bobr op show support.triage --json | jq -r .model >&2": "",
	} {
		got := checkLine(t, line)
		if want == "" && len(got) != 0 || want != "" && !slices.Equal(got, []string{want}) {
			t.Errorf("%s: %q, want %q", line, got, want)
		}
	}
}

func TestLocalUsageFlags(t *testing.T) {
	flags := usageFlags("bobr price set <model> [--vendor V] [--force] [--json]")
	if len(flags) != 3 || !flags["vendor"] || flags["force"] || flags["json"] {
		t.Fatalf("usageFlags = %v", flags)
	}
	flags = usageFlags("bobr init --project <name> [--force] [--agent a|b] [--x | --y]")
	if !flags["project"] || flags["force"] || !flags["agent"] || flags["x"] || flags["y"] {
		t.Fatalf("usageFlags = %v", flags)
	}
	flags = usageFlags("bobr wire check <base-url> [--key -] [--json]")
	if !flags["key"] || flags["json"] {
		t.Fatalf("usageFlags = %v; want --key to take a value, - for standard input", flags)
	}
	for line, want := range map[string][]string{
		"bobr price set <model> [--vendor -] [--json]":  nil, // a usage line: "-]" is a value, not a flag
		"bobr price set small-2 --vendor x --force":     nil,
		"bobr price set small-2 --vendor --force x y z": nil, // --vendor takes --force; positional words are not counted
		"bobr price set small-2 --forse":                {`unknown flag --forse for "bobr price set"`},
		"bobr init --project demo --json --help":        nil,
		"bobr help vendor add":                          nil,
	} {
		if got := checkLine(t, line); !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", line, got, want)
		}
	}
}

func TestUnknownCommand(t *testing.T) {
	for line, want := range map[string][]string{
		"bobr nope":                   {`unknown command "bobr nope"`},
		"bobr op nope --json":         {`unknown command "bobr op nope"`},
		"bobr skills list more words": {`unknown command "bobr skills list"`},
		"bobr":                        nil,
		"bobr --help":                 nil,
		"bobr -h":                     nil,
		"bobr --version":              {`unknown command "bobr --version"`},
		"bobr --json op show x":       {`unknown command "bobr --json"`},
		"bobr <command> --help":       nil,
		"bin/bobr nope":               {`unknown command "bobr nope"`},
		"./bin/bobr nope":             {`unknown command "bobr nope"`},
		"bobr2 nope":                  nil,
	} {
		if got := checkLine(t, line); !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", line, got, want)
		}
	}
	cs := testCommands(t)
	cs = slices.DeleteFunc(cs, func(c command) bool { return slices.Equal(c.words, []string{"help"}) })
	if got := cs.check([]string{"help", "nope"}); got != nil {
		t.Errorf("bobr help nope with no help command: %q, want it skipped", got)
	}
}

func TestSplitShell(t *testing.T) {
	segs, subs, heredoc := splitShell(`A=1 bobr "a b" 'c d' e\ f <op> --x=<v> $(bobr x | y) 2>&1 >/dev/null; next & bg || or <<'EOF' # comment`)
	var got []string
	for _, s := range segs {
		got = append(got, strings.Join(s, "|"))
	}
	want := []string{"A=1|bobr|a b|c d|e f|<op>|--x=<v>|$(bobr x | y)", "next", "bg", "or"}
	if !slices.Equal(got, want) || !slices.Equal(subs, []string{"bobr x | y"}) || heredoc != "EOF" {
		t.Errorf("splitShell = %q %q %q, want %q", got, subs, heredoc, want)
	}
}
