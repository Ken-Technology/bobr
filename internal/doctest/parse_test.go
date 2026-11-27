// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package doctest

import (
	"slices"
	"strconv"
	"strings"
	"testing"
)

// page joins lines into a page, so a test reads its line numbers from the list.
func page(lines ...string) []byte { return []byte(strings.Join(lines, "\n") + "\n") }

func TestParseFrontMatter(t *testing.T) {
	p, err := Parse("docs/a.md", page("---", "test: demo", `fakevendor: ["-delay", "10ms"]`, "---", "# A"))
	if err != nil {
		t.Fatal(err)
	}
	if p.Path != "docs/a.md" || p.Test != "demo" || !slices.Equal(p.FakeVendor, []string{"-delay", "10ms"}) {
		t.Errorf("got path %q, test %q, fakevendor %q", p.Path, p.Test, p.FakeVendor)
	}
	p, err = Parse("docs/b.md", page("---", "test: none", "---"))
	if err != nil || p.Test != "none" || p.FakeVendor != nil {
		t.Errorf("test: none: got %+v, %v", p, err)
	}
	// A UTF-8 byte order mark before the first --- is not a page without front matter, which the harness
	// would skip.
	p, err = Parse("docs/c.md", page("\ufeff---", "test: demo", "---", "# C"))
	if err != nil || p.Test != "demo" || p.Title != "C" {
		t.Errorf("a page that starts with a byte order mark: got %+v, %v", p, err)
	}

	for name, data := range map[string][]byte{
		"no front matter":   page("# A", "", "text"),
		"front matter late": page("", "---", "test: demo", "---"),
		"never closed":      page("---", "test: demo", "# A"),
		"empty":             page("---", "---"),
		"unknown key":       page("---", "test: demo", "title: A", "---"),
		"test missing":      page("---", `fakevendor: ["-x"]`, "---"),
		"test: maybe":       page("---", "test: maybe", "---"),
		"test twice":        page("---", "test: demo", "test: none", "---"),
		"fakevendor: -x":    page("---", "test: demo", `fakevendor: "-x"`, "---"),
		"fakevendor ints":   page("---", "test: demo", `fakevendor: ["-max-inflight", 2]`, "---"),
		"not a mapping":     page("---", "- test", "---"),
		"bad yaml":          page("---", "test: [demo", "---"),
	} {
		_, err := Parse("docs/x.md", data)
		if err == nil {
			t.Errorf("%s: no error", name)
			continue
		}
		if !strings.HasPrefix(err.Error(), "docs/x.md:1: ") {
			t.Errorf("%s: %q does not name docs/x.md:1", name, err)
		}
	}
	if _, err := Parse("docs/x.md", page("# A")); !hasNoFrontMatter(err) {
		t.Errorf("a page without front matter: %v is not the no-front-matter error", err)
	}
	if _, err := Parse("docs/x.md", page("---", "test: maybe", "---")); hasNoFrontMatter(err) {
		t.Errorf("a bad front matter is reported as none at all: %v", err)
	}
}

func TestParseBlocks(t *testing.T) {
	data := page(
		"---",               // 1
		"test: demo",        // 2
		"---",               // 3
		"# Blocks",          // 4
		"",                  // 5
		"```sh test",        // 6
		"echo hi",           // 7
		"```",               // 8
		"",                  // 9
		"```text output",    // 10
		"hi",                // 11
		"...",               // 12
		"```",               // 13
		"",                  // 14
		"```sh test setup",  // 15
		"make build",        // 16
		"```",               // 17
		"```sh test exit=3", // 18
		"exit 3",            // 19
		"```",               // 20
		"```python test",    // 21
		"print(1)",          // 22
		"```",               // 23
		"```sh",             // 24
		"rm -rf /",          // 25
		"```",               // 26
		"```ts",             // 27
		"const a = 1",       // 28
		"```",               // 29
		"````md",            // 30
		"```sh test",        // 31
		"```",               // 32
		"````",              // 33
		"  ```sh test",      // 34
		"  echo indented",   // 35
		"    echo more",     // 36
		"  ```",             // 37
	)
	p, err := Parse("docs/b.md", data)
	if err != nil {
		t.Fatal(err)
	}
	type want struct {
		line        int
		lang        string
		run, setup  bool
		exit        int
		body        string
		expected    string
		expectedSet bool
	}
	wants := []want{
		{line: 6, lang: "sh", run: true, body: "echo hi\n", expected: "hi\n...\n", expectedSet: true},
		{line: 10, lang: "text", body: "hi\n...\n"},
		{line: 15, lang: "sh", run: true, setup: true, body: "make build\n"},
		{line: 18, lang: "sh", run: true, exit: 3, body: "exit 3\n"},
		{line: 21, lang: "python", run: true, body: "print(1)\n"},
		{line: 24, lang: "sh", body: "rm -rf /\n"},
		{line: 27, lang: "ts", body: "const a = 1\n"},
		{line: 30, lang: "md", body: "```sh test\n```\n"},
		{line: 34, lang: "sh", run: true, body: "echo indented\n  echo more\n"},
	}
	if len(p.Blocks) != len(wants) {
		t.Fatalf("got %d blocks, want %d: %+v", len(p.Blocks), len(wants), p.Blocks)
	}
	for i, w := range wants {
		b := p.Blocks[i]
		got := want{line: b.Line, lang: b.Lang, run: b.Run, setup: b.Setup, exit: b.Exit, body: b.Body, expectedSet: b.Expected != nil}
		if b.Expected != nil {
			got.expected = *b.Expected
		}
		if got != w {
			t.Errorf("block %d:\ngot  %+v\nwant %+v", i, got, w)
		}
	}
	if p.Blocks[0].Info != "sh test" || p.Blocks[3].Info != "sh test exit=3" {
		t.Errorf("info strings: %q, %q", p.Blocks[0].Info, p.Blocks[3].Info)
	}
}

func TestParseRefuses(t *testing.T) {
	front := []string{"---", "test: demo", "---"} // lines 1 to 3
	for name, c := range map[string]struct {
		lines []string
		line  int
	}{
		"output after plain sh":        {[]string{"```sh", "echo", "```", "```text output", "x", "```"}, 7},
		"output after a block between": {[]string{"```sh test", "echo", "```", "```ts", "x", "```", "```text output", "x", "```"}, 10},
		"output after text between":    {[]string{"```sh test", "echo", "```", "Then:", "```text output", "x", "```"}, 8},
		"output after output":          {[]string{"```sh test", "echo", "```", "```text output", "x", "```", "```text output", "x", "```"}, 10},
		"output first":                 {[]string{"```text output", "x", "```"}, 4},
		"unclosed fence":               {[]string{"text", "```sh test", "echo"}, 5},
		"unclosed by a shorter fence":  {[]string{"````sh", "```", "x"}, 4},
		"sh test exti=1":               {[]string{"```sh test exti=1", "x", "```"}, 4},
		"python test setup":            {[]string{"```python test setup", "x", "```"}, 4},
		"exit=256":                     {[]string{"```sh test exit=256", "x", "```"}, 4},
		"exit=x":                       {[]string{"```sh test exit=x", "x", "```"}, 4},
		"exit=-1":                      {[]string{"```sh test exit=-1", "x", "```"}, 4},
		"exit=":                        {[]string{"```sh test exit=", "x", "```"}, 4},
		"bash test":                    {[]string{"```bash test", "x", "```"}, 4},
		"text output extra":            {[]string{"```sh test", "x", "```", "```text output x", "x", "```"}, 7},
	} {
		_, err := Parse("docs/r.md", page(append(slices.Clone(front), c.lines...)...))
		if err == nil {
			t.Errorf("%s: no error", name)
			continue
		}
		prefix := "docs/r.md:" + strconv.Itoa(c.line) + ": "
		if !strings.HasPrefix(err.Error(), prefix) {
			t.Errorf("%s: %q does not start with %q", name, err, prefix)
		}
	}
	// What it accepts around those: exit=0 and exit=255, a blank line before the output, a setup block's output.
	ok := page(append(slices.Clone(front),
		"```sh test exit=0", "x", "```", "```sh test exit=255", "x", "```", "",
		"```text output", "x", "```", "```sh test setup", "x", "```", "```text output", "```")...)
	p, err := Parse("docs/ok.md", ok)
	if err != nil {
		t.Fatal(err)
	}
	if p.Blocks[1].Exit != 255 || p.Blocks[1].Expected == nil || *p.Blocks[1].Expected != "x\n" {
		t.Errorf("exit=255 block: %+v", p.Blocks[1])
	}
	if p.Blocks[3].Expected == nil || *p.Blocks[3].Expected != "" {
		t.Errorf("setup block with an empty output: %+v", p.Blocks[3])
	}
}

func TestParseTitle(t *testing.T) {
	p, err := Parse("docs/t.md", page("---", "test: none", "---", "", "```sh", "# not the title", "```", "## Sub", "# The title", "# Second"))
	if err != nil {
		t.Fatal(err)
	}
	if p.Title != "The title" {
		t.Errorf("title %q, want %q", p.Title, "The title")
	}
	p, err = Parse("docs/t.md", page("---", "test: none", "---", "#nospace"))
	if err != nil || p.Title != "" {
		t.Errorf("no title: got %q, %v", p.Title, err)
	}
}
