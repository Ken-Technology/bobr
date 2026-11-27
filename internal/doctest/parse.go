// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package doctest runs the commands of docs pages and checks their output (make docs-test).
// docs/README.md is the page syntax: the front matter, the blocks that run and the expected output.
package doctest

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Page is a parsed docs page.
type Page struct {
	Path       string   // as given to Parse
	Test       string   // "demo" or "none"
	FakeVendor []string // extra fake vendor flags
	Title      string   // the first "# " heading, "" when none
	Blocks     []Block  // every fenced block, in order
}

// Block is one fenced block.
type Block struct {
	Line     int    // 1-based line of the opening fence
	Info     string // the info string, trimmed
	Lang     string // its first word ("sh", "python", "text", ...)
	Run      bool   // "sh test ..." or "python test"
	Setup    bool   // "sh test setup"
	Exit     int    // the exit code expected, 0 unless "exit=N"
	Body     string
	Expected *string // the body of the "text output" block that follows a runnable block, nil when none
}

// parseError is an error at one line of a page. noFrontMatter marks a page that has no front matter at
// all, which the page harness skips when it looks for pages to run.
type parseError struct {
	path          string
	line          int
	msg           string
	noFrontMatter bool
}

func (e *parseError) Error() string { return fmt.Sprintf("%s:%d: %s", e.path, e.line, e.msg) }

// hasNoFrontMatter reports whether err is Parse's error for a page with no front matter.
func hasNoFrontMatter(err error) bool {
	var pe *parseError
	return errors.As(err, &pe) && pe.noFrontMatter
}

// fence is an open fenced block: its character, how many of them, and how far the opening line is indented.
type fence struct {
	char   byte
	n      int
	indent int
}

// Parse reads a page's front matter and fenced blocks. Every error names the file and the line.
func Parse(path string, data []byte) (*Page, error) {
	// An editor may start the file with a UTF-8 byte order mark; the page's first line is still its ---.
	lines := strings.Split(strings.TrimPrefix(string(data), "\ufeff"), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSuffix(l, "\r")
	}
	fail := func(line int, format string, args ...any) error {
		return &parseError{path: path, line: line, msg: fmt.Sprintf(format, args...)}
	}

	if lines[0] != "---" {
		return nil, &parseError{path: path, line: 1, noFrontMatter: true,
			msg: "no front matter: a page starts with a --- line, its YAML (test: demo or test: none), and another --- line"}
	}
	end := -1
	for i := 1; i < len(lines); i++ {
		if lines[i] == "---" {
			end = i
			break
		}
	}
	if end < 0 {
		return nil, fail(1, "the front matter is never closed with a --- line")
	}
	p := &Page{Path: path}
	if err := p.frontMatter(strings.Join(lines[1:end], "\n")); err != nil {
		return nil, fail(1, "front matter: %v", err)
	}

	var (
		open    *fence
		cur     Block
		body    []string
		lastRun = -1 // index in p.Blocks of a runnable block followed so far only by blank lines
	)
	for i := end + 1; i < len(lines); i++ {
		n, l := i+1, lines[i]
		if open != nil {
			if closesFence(l, *open) {
				cur.Body = ""
				if len(body) > 0 {
					cur.Body = strings.Join(body, "\n") + "\n"
				}
				p.Blocks = append(p.Blocks, cur)
				if cur.Run {
					lastRun = len(p.Blocks) - 1
				} else {
					lastRun = -1
				}
				open, body = nil, nil
				continue
			}
			body = append(body, dropIndent(l, open.indent))
			continue
		}
		if f, info, ok := opensFence(l); ok {
			b, err := block(n, info)
			if err != nil {
				return nil, fail(n, "%v", err)
			}
			if isOutput(b) && lastRun < 0 {
				return nil, fail(n, "a ```text output block must be the next fenced block after a runnable block (sh test or python test), with only blank lines between")
			}
			open, cur = &f, b
			continue
		}
		if strings.TrimSpace(l) != "" {
			lastRun = -1
		}
		if p.Title == "" && strings.HasPrefix(l, "# ") {
			p.Title = strings.TrimSpace(l[2:])
		}
	}
	if open != nil {
		return nil, fail(cur.Line, "the fence opened here is never closed")
	}
	// An output block opens only right after a runnable block (checked above), so the block before it is that one.
	for i := 1; i < len(p.Blocks); i++ {
		if isOutput(p.Blocks[i]) {
			p.Blocks[i-1].Expected = &p.Blocks[i].Body
		}
	}
	return p, nil
}

// frontMatter reads the YAML between the two --- lines: test is required, fakevendor optional, nothing else.
func (p *Page) frontMatter(src string) error {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(src), &doc); err != nil {
		return err
	}
	if doc.Kind == 0 || len(doc.Content) == 0 {
		return errors.New("test is required: demo or none")
	}
	m := doc.Content[0]
	if m.Kind != yaml.MappingNode {
		return errors.New("it must be a mapping, like test: demo")
	}
	seen := map[string]bool{}
	for i := 0; i+1 < len(m.Content); i += 2 {
		k, v := m.Content[i].Value, m.Content[i+1]
		if seen[k] {
			return fmt.Errorf("%s is set twice", k)
		}
		seen[k] = true
		switch k {
		case "test":
			if v.Kind != yaml.ScalarNode || v.Tag != "!!str" || (v.Value != "demo" && v.Value != "none") {
				return fmt.Errorf("test must be demo or none, not %q", v.Value)
			}
			p.Test = v.Value
		case "fakevendor":
			if v.Kind != yaml.SequenceNode {
				return errors.New(`fakevendor must be a list of strings, like ["-delay", "10ms"]`)
			}
			p.FakeVendor = []string{}
			for _, item := range v.Content {
				if item.Kind != yaml.ScalarNode || item.Tag != "!!str" {
					return errors.New(`fakevendor must be a list of strings, like ["-delay", "10ms"]`)
				}
				p.FakeVendor = append(p.FakeVendor, item.Value)
			}
		default:
			return fmt.Errorf("unknown key %q: a page's front matter takes only test and fakevendor", k)
		}
	}
	if p.Test == "" {
		return errors.New("test is required: demo or none")
	}
	return nil
}

// block reads a fence's info string into a Block. Words after "sh test" or "python test" must be ones it knows.
func block(line int, info string) (Block, error) {
	b := Block{Line: line, Info: info}
	words := strings.Fields(info)
	if len(words) == 0 {
		return b, nil
	}
	b.Lang = words[0]
	if len(words) < 2 {
		return b, nil
	}
	switch words[1] {
	case "output":
		if b.Lang != "text" || len(words) > 2 {
			return b, fmt.Errorf("an output block's info string is text output, not %q", info)
		}
	case "test":
		if b.Lang != "sh" && b.Lang != "python" {
			return b, fmt.Errorf("only sh test and python test blocks run, not %q", info)
		}
		b.Run = true
		for _, w := range words[2:] {
			switch {
			case w == "setup" && b.Lang == "sh":
				b.Setup = true
			case w == "setup":
				return b, errors.New("setup is for sh test blocks only: a reader brings the stack up from a shell")
			case strings.HasPrefix(w, "exit="):
				code, err := exitCode(w[len("exit="):])
				if err != nil {
					return b, err
				}
				b.Exit = code
			default:
				return b, fmt.Errorf("unknown word %q in %q: a runnable block takes setup (sh only) and exit=N", w, info)
			}
		}
	}
	return b, nil
}

// exitCode reads N of exit=N: a whole number from 0 to 255.
func exitCode(s string) (int, error) {
	bad := fmt.Errorf("exit=%s: the exit code must be a whole number from 0 to 255", s)
	if s == "" || len(s) > 3 || strings.Trim(s, "0123456789") != "" {
		return 0, bad
	}
	n, err := strconv.Atoi(s)
	if err != nil || n > 255 {
		return 0, bad
	}
	return n, nil
}

func isOutput(b Block) bool {
	w := strings.Fields(b.Info)
	return len(w) == 2 && w[0] == "text" && w[1] == "output"
}

// opensFence reports whether l opens a fenced block: optional spaces, then three or more backticks or
// tildes, then the info string (which, after backticks, holds no backtick).
func opensFence(l string) (fence, string, bool) {
	rest := strings.TrimLeft(l, " ")
	indent := len(l) - len(rest)
	if len(rest) < 3 || (rest[0] != '`' && rest[0] != '~') {
		return fence{}, "", false
	}
	c := rest[0]
	n := 0
	for n < len(rest) && rest[n] == c {
		n++
	}
	if n < 3 {
		return fence{}, "", false
	}
	info := strings.TrimSpace(rest[n:])
	if c == '`' && strings.ContainsRune(info, '`') {
		return fence{}, "", false
	}
	return fence{char: c, n: n, indent: indent}, info, true
}

// closesFence reports whether l closes f: optional spaces, at least f.n of f's character, then only spaces.
func closesFence(l string, f fence) bool {
	rest := strings.TrimLeft(l, " ")
	n := 0
	for n < len(rest) && rest[n] == f.char {
		n++
	}
	return n >= f.n && strings.TrimRight(rest[n:], " \t") == ""
}

// dropIndent removes up to n leading spaces, as the fence's own indentation.
func dropIndent(l string, n int) string {
	for n > 0 && strings.HasPrefix(l, " ") {
		l, n = l[1:], n-1
	}
	return l
}
