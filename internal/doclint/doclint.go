// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package doclint lints the docs pages under docs/ and the agent skills under skills/: the docs map
// (docs/nav.yaml), each page's front matter and code blocks, every link, each skill's front matter and
// size, the server rules a skill restates (the eval gate's lookup, the MCP tool name), and every bobr
// command, flag and X-Bobr-* header a page or a skill names, against `bobr schema` and the HeaderFiles.
// docs/README.md says how a page is written.
package doclint

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// Problem is one thing the lint found.
type Problem struct {
	Path    string // relative to the repo root, "/" separated
	Line    int    // 1-based; 0 when the problem is the whole file
	Message string
}

func (p Problem) String() string { return fmt.Sprintf("%s:%d: %s", p.Path, p.Line, p.Message) }

// Options says what to lint.
type Options struct {
	Root    string   // the repo root
	Schema  []byte   // the JSON of `bobr schema`
	Headers []string // the X-Bobr-* header names that exist
}

// Lint checks every page under docs/ and every skill under skills/, and returns the problems sorted by
// path and line, with the counts of pages and skills it read. err is for what stops the lint itself.
func Lint(o Options) (problems []Problem, pages, skills int, err error) {
	cmds, err := parseSchema(o.Schema)
	if err != nil {
		return nil, 0, 0, err
	}
	l := &linter{root: o.Root, cmds: cmds, headers: map[string]bool{}}
	for _, h := range o.Headers {
		l.headers[strings.ToLower(h)] = true
	}
	if err := l.readNav(); err != nil {
		return nil, 0, 0, err
	}
	if pages, err = l.lintPages(); err != nil {
		return nil, 0, 0, err
	}
	if skills, err = l.lintSkills(); err != nil {
		return nil, 0, 0, err
	}
	slices.SortStableFunc(l.problems, func(a, b Problem) int {
		if c := strings.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		return a.Line - b.Line
	})
	return l.problems, pages, skills, nil
}

// headerLiteral matches a Go string literal that starts with X-Bobr-.
var headerLiteral = regexp.MustCompile(`"(X-Bobr-[^"\\]*)"`)

// HeadersFrom returns the X-Bobr-* header names in the text of a Go file, such as internal/core/headers.go.
func HeadersFrom(src []byte) []string {
	var out []string
	for _, m := range headerLiteral.FindAllSubmatch(src, -1) {
		out = append(out, string(m[1]))
	}
	return out
}

// HeaderFiles are the Go files, relative to the repo root, whose X-Bobr-* string literals are the headers a page
// or a skill may name: the API's headers and those of the wire protocol.
var HeaderFiles = []string{"internal/core/headers.go", "internal/adapter/wire/types.go"}

// ReadHeaders returns the X-Bobr-* header names in the HeaderFiles of the repo at root.
func ReadHeaders(root string) ([]string, error) {
	var out []string
	for _, f := range HeaderFiles {
		src, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f)))
		if err != nil {
			return nil, err
		}
		out = append(out, HeadersFrom(src)...)
	}
	return out, nil
}

type linter struct {
	root     string
	cmds     commands
	headers  map[string]bool // lower case
	problems []Problem

	navRead bool            // docs/nav.yaml parsed; without it no page is checked against it
	nav     map[string]bool // page paths, relative to docs/
}

func (l *linter) add(p string, line int, format string, args ...any) {
	l.problems = append(l.problems, Problem{Path: p, Line: line, Message: fmt.Sprintf(format, args...)})
}

// exists reports whether a repo-relative path exists.
func (l *linter) exists(rel string) bool {
	_, err := os.Stat(filepath.Join(l.root, filepath.FromSlash(rel)))
	return err == nil
}

// ---- The map: docs/nav.yaml ----

const navPath = "docs/nav.yaml"

func (l *linter) readNav() error {
	data, err := os.ReadFile(filepath.Join(l.root, filepath.FromSlash(navPath)))
	if err != nil {
		return fmt.Errorf("read %s: %w", navPath, err)
	}
	var nav struct {
		Strict   bool        `yaml:"strict"`
		Sections []string    `yaml:"sections"`
		Pages    []yaml.Node `yaml:"pages"`
	}
	if err := yaml.Unmarshal(data, &nav); err != nil {
		l.add(navPath, yamlErrorLine(err), "does not parse: %v", err)
		return nil
	}
	l.navRead, l.nav = true, map[string]bool{}
	if len(nav.Sections) == 0 {
		l.add(navPath, 0, "lists no sections")
	}
	first := map[string]int{}
	for _, n := range nav.Pages {
		var p struct {
			Path, Section, Title, Owner string
		}
		if err := n.Decode(&p); err != nil {
			l.add(navPath, n.Line, "a page line is {path, section, title, owner}: %v", err)
			continue
		}
		var missing []string
		for _, f := range []struct{ name, v string }{{"path", p.Path}, {"section", p.Section}, {"title", p.Title}, {"owner", p.Owner}} {
			if strings.TrimSpace(f.v) == "" {
				missing = append(missing, f.name)
			}
		}
		if len(missing) > 0 {
			l.add(navPath, n.Line, "a page line needs path, section, title and owner: no %s", strings.Join(missing, ", "))
		}
		if p.Section != "" && !slices.Contains(nav.Sections, p.Section) {
			l.add(navPath, n.Line, "section %q is not one of the sections at the top of the file", p.Section)
		}
		if p.Path == "" {
			continue
		}
		if line, ok := first[p.Path]; ok {
			l.add(navPath, n.Line, "%s is listed twice: first on line %d", p.Path, line)
			continue
		}
		first[p.Path] = n.Line
		l.nav[p.Path] = true
		if nav.Strict && !l.exists("docs/"+p.Path) {
			l.add(navPath, n.Line, "docs/%s does not exist, and strict is true", p.Path)
		}
	}
	return nil
}

// yamlLine finds "line N" in a yaml error.
var yamlLine = regexp.MustCompile(`line (\d+)`)

func yamlErrorLine(err error) int {
	if m := yamlLine.FindStringSubmatch(err.Error()); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n
	}
	return 0
}

// ---- Pages ----

func (l *linter) lintPages() (int, error) {
	var files []string
	err := filepath.WalkDir(filepath.Join(l.root, "docs"), func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && strings.HasPrefix(d.Name(), ".") && p != filepath.Join(l.root, "docs") {
			return filepath.SkipDir
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".md") {
			rel, err := filepath.Rel(l.root, p)
			if err != nil {
				return err
			}
			if rel = filepath.ToSlash(rel); rel != "docs/README.md" {
				files = append(files, rel)
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	for _, rel := range files {
		data, err := os.ReadFile(filepath.Join(l.root, filepath.FromSlash(rel)))
		if err != nil {
			return 0, err
		}
		if l.navRead && !l.nav[strings.TrimPrefix(rel, "docs/")] {
			l.add(rel, 0, "not in docs/nav.yaml: add a line for it under pages (see docs/README.md)")
		}
		d := parseDoc(string(data))
		l.pageFrontMatter(rel, d)
		l.pageBlocks(rel, d)
		l.links(rel, d, "")
		l.commandsAndHeaders(rel, d)
	}
	return len(files), nil
}

// pageFrontMatter checks a page's front matter by the rules of docs/README.md: a recipe, a page under
// docs/recipes/, runs on the demo.
func (l *linter) pageFrontMatter(rel string, d *doc) {
	if !d.hasFront {
		l.add(rel, 1, "no front matter: a page starts with a --- line, test: demo or test: none, and a --- line (see docs/README.md)")
		return
	}
	var n yaml.Node
	if err := yaml.Unmarshal([]byte(d.front), &n); err != nil {
		l.add(rel, 1+yamlErrorLine(err), "front matter does not parse: %v", err)
		return
	}
	hasTest, test, testLine := false, "", 1
	if len(n.Content) == 1 && n.Content[0].Kind == yaml.MappingNode {
		m := n.Content[0].Content
		for i := 0; i+1 < len(m); i += 2 {
			k, v := m[i], m[i+1]
			line := 1 + k.Line
			switch k.Value {
			case "test":
				hasTest, test, testLine = true, v.Value, line
				if v.Kind != yaml.ScalarNode || (v.Value != "demo" && v.Value != "none") {
					l.add(rel, line, "test must be demo or none, not %q", v.Value)
				}
			case "fakevendor":
				ok := v.Kind == yaml.SequenceNode
				for _, e := range v.Content {
					ok = ok && e.Kind == yaml.ScalarNode && e.Tag == "!!str"
				}
				if !ok {
					l.add(rel, line, "fakevendor must be a list of strings, like [\"-cache\", \"auto\"]")
				}
			default:
				l.add(rel, line, "unknown front matter key %q: a page takes only test and fakevendor", k.Value)
			}
		}
	} else if len(n.Content) == 1 {
		l.add(rel, 2, "front matter is not a map of keys")
	}
	switch {
	case strings.HasPrefix(rel, "docs/recipes/") && (!hasTest || test == "none"): // a bad value has its own problem
		l.add(rel, testLine, "a recipe runs on the demo: set test: demo")
	case !hasTest:
		l.add(rel, 1, "front matter has no test: write test: demo or test: none")
	}
}

// pageBlocks checks the info strings of a page's fenced blocks.
func (l *linter) pageBlocks(rel string, d *doc) {
	for i, b := range d.blocks {
		if !b.closed {
			l.add(rel, b.line, "this code block is never closed")
		}
		if b.runnable() {
			if b.lang != "sh" && b.lang != "python" {
				l.add(rel, b.line, "%q: only sh and python blocks run", b.info)
			}
			seenTest := false
			for _, w := range b.words {
				switch {
				case w == "test" && !seenTest:
					seenTest = true
				case w == "setup" && b.lang == "sh":
				case w == "setup":
					l.add(rel, b.line, "%q: only a sh block is a setup block", b.info)
				case strings.HasPrefix(w, "exit="):
					if n, err := strconv.Atoi(strings.TrimPrefix(w, "exit=")); err != nil || n < 0 || n > 255 {
						l.add(rel, b.line, "%q: exit=N takes a whole number from 0 to 255", b.info)
					}
				default:
					l.add(rel, b.line, "%q: unknown word %q; a block that runs takes setup and exit=N (see docs/README.md)", b.info, w)
				}
			}
		}
		if b.lang == "text" && slices.Contains(b.words, "output") {
			if i == 0 || !d.blocks[i-1].runnable() || !d.blankBetween(d.blocks[i-1].end, b.line) {
				l.add(rel, b.line, "a text output block must be the next block after a block that runs, with only blank lines between")
			}
		}
	}
}

// ---- Links ----

// link matches an inline link or image target: [text](target "title"), ![alt](<target>).
var link = regexp.MustCompile(`!?\[[^\]]*\]\(\s*(<[^>]*>|[^)\s]+)`)

// refDef matches a link reference definition: [id]: target.
var refDef = regexp.MustCompile(`^\s{0,3}\[[^\]]+\]:\s*(<[^>]*>|\S+)`)

// links checks every link of d's prose, rel the file it is in. skill is the skill's folder for a
// file of a skill: its links must stay inside it.
func (l *linter) links(rel string, d *doc, skill string) {
	for _, p := range d.prose {
		text := p.noCode
		var targets []string
		for _, m := range link.FindAllStringSubmatch(text, -1) {
			targets = append(targets, m[1])
		}
		if m := refDef.FindStringSubmatch(text); m != nil {
			targets = append(targets, m[1])
		}
		for _, t := range targets {
			l.checkLink(rel, p.line, strings.Trim(t, "<>"), skill)
		}
	}
}

func (l *linter) checkLink(rel string, line int, target, skill string) {
	lower := strings.ToLower(target)
	if strings.HasPrefix(lower, "http:") || strings.HasPrefix(lower, "https:") || strings.HasPrefix(lower, "mailto:") || strings.HasPrefix(target, "#") {
		return
	}
	p, _, _ := strings.Cut(target, "#")
	p, _, _ = strings.Cut(p, "?")
	if u, err := url.PathUnescape(p); err == nil {
		p = u
	}
	if p == "" {
		return
	}
	if strings.HasPrefix(p, "/") {
		p = path.Clean(strings.TrimPrefix(p, "/"))
	} else {
		p = path.Join(path.Dir(rel), p)
	}
	switch {
	case p == ".." || strings.HasPrefix(p, "../"):
		l.add(rel, line, "link to %s leaves the repo", target)
	case skill != "" && p != skill && !strings.HasPrefix(p, skill+"/"):
		l.add(rel, line, "link to %s leaves the skill's folder %s/", target, skill)
	case skill == "" && strings.HasPrefix(p, "docs/") && strings.HasSuffix(p, ".md") && p != "docs/README.md":
		if l.navRead && !l.nav[strings.TrimPrefix(p, "docs/")] {
			l.add(rel, line, "link to %s: %s is not in docs/nav.yaml", target, p)
		}
	case !l.exists(p):
		l.add(rel, line, "broken link to %s: %s does not exist", target, p)
	}
}

// ---- Skills ----

func (l *linter) lintSkills() (int, error) {
	entries, err := os.ReadDir(filepath.Join(l.root, "skills"))
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	n := 0
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), "bobr") {
			continue
		}
		n++
		if err := l.lintSkill("skills/" + e.Name()); err != nil {
			return 0, err
		}
	}
	trials, err := filepath.Glob(filepath.Join(l.root, "skills", "trials", "*.md"))
	if err != nil {
		return 0, err
	}
	for _, t := range trials {
		data, err := os.ReadFile(t)
		if err != nil {
			return 0, err
		}
		l.commandsAndHeaders("skills/trials/"+filepath.Base(t), parseDoc(string(data)))
	}
	return n, nil
}

// skillName is the Agent Skills rule for a name: lower-case letters, digits and single dashes.
var skillName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// lintSkill checks one skill folder: its SKILL.md by the Agent Skills rules, and every Markdown file in it.
func (l *linter) lintSkill(dir string) error {
	name := path.Base(dir)
	main := dir + "/SKILL.md"
	data, err := os.ReadFile(filepath.Join(l.root, filepath.FromSlash(main)))
	if errors.Is(err, fs.ErrNotExist) {
		l.add(dir, 0, "a skill folder holds a SKILL.md, and it has none")
	} else if err != nil {
		return err
	} else {
		d := parseDoc(string(data))
		l.skillFrontMatter(main, name, d)
		if n := strings.Count(string(data), "\n") + boolInt(!strings.HasSuffix(string(data), "\n") && len(data) > 0); n >= 500 {
			l.add(main, 0, "SKILL.md has %d lines; a skill keeps it under 500 and moves the rest into files it links to", n)
		}
	}
	return filepath.WalkDir(filepath.Join(l.root, filepath.FromSlash(dir)), func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			return err
		}
		rel, err := filepath.Rel(l.root, p)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		d := parseDoc(string(data))
		l.links(filepath.ToSlash(rel), d, dir)
		l.commandsAndHeaders(filepath.ToSlash(rel), d)
		l.serverRules(filepath.ToSlash(rel), d)
		return nil
	})
}

// serverRules checks the two server rules a skill's file restates in its own words, which no schema
// check can see: the eval gate's lookup (core.EvalGateOf) and the MCP tool name (catalog.ToolName).
// A file that names the operation's or group's settings.eval_gate names defaults.eval_gate too, and a
// file that names tools by words joined with _ says that each - becomes _ as well.
func (l *linter) serverRules(rel string, d *doc) {
	first := func(subs ...string) int {
		for i, line := range d.lines {
			for _, s := range subs {
				if strings.Contains(line, s) {
					return i + 1
				}
			}
		}
		return 0
	}
	if n := first("settings.eval_gate"); n > 0 && first("defaults.eval_gate") == 0 {
		l.add(rel, n, "names settings.eval_gate but not defaults.eval_gate: the gate is the operation's, else its group's, "+
			"else the project default's (spec.defaults.eval_gate in bobr get settings --json), else off")
	}
	if n := first("joined with `_`", "joined by `_`"); n > 0 && first("`-` made `_`") == 0 {
		l.add(rel, n, "an MCP tool name also makes each - in a command's words _ (tenant-key mode is tenant_key_mode): "+
			"say \"with each `-` made `_`\"")
	}
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// skillFrontMatter checks a SKILL.md's front matter: a name equal to its folder's, and a description.
func (l *linter) skillFrontMatter(rel, folder string, d *doc) {
	if !d.hasFront {
		l.add(rel, 1, "no front matter: SKILL.md starts with a --- line, name and description, and a --- line")
		return
	}
	var fm struct {
		Name        string `yaml:"name"`
		Description string `yaml:"description"`
	}
	if err := yaml.Unmarshal([]byte(d.front), &fm); err != nil {
		l.add(rel, 1+yamlErrorLine(err), "front matter does not parse: %v", err)
		return
	}
	switch {
	case fm.Name == "":
		l.add(rel, 1, "front matter has no name: it is the folder's name, %s", folder)
	case fm.Name != folder:
		l.add(rel, 1, "name %q is not the folder's name, %s", fm.Name, folder)
	case len(fm.Name) > 64 || !skillName.MatchString(fm.Name):
		l.add(rel, 1, "name %q: at most 64 lower-case letters, digits and single dashes", fm.Name)
	}
	switch n := utf8.RuneCountInString(strings.TrimSpace(fm.Description)); {
	case n == 0:
		l.add(rel, 1, "front matter has no description: say what the skill does and when to use it")
	case n >= 1024:
		l.add(rel, 1, "the description has %d characters; it must be under 1024", n)
	}
}

// ---- Commands and headers ----

// shellLangs are the info-string languages whose lines are shell commands; "" is a block with none.
var shellLangs = []string{"sh", "bash", "shell", "console", ""}

// headerName matches an X-Bobr-* header name.
var headerName = regexp.MustCompile(`(?i)(^|[^A-Za-z0-9-])(x-bobr-[A-Za-z0-9-]+)`)

// commandsAndHeaders checks every bobr command line and every X-Bobr-* header of d.
func (l *linter) commandsAndHeaders(rel string, d *doc) {
	for _, b := range d.blocks {
		if !slices.Contains(shellLangs, b.lang) {
			continue
		}
		for i := 0; i < len(b.body); i++ {
			line := b.line + 1 + i
			text := b.body[i]
			for strings.HasSuffix(text, "\\") && i+1 < len(b.body) {
				i++
				text = strings.TrimSuffix(text, "\\") + b.body[i]
			}
			text = strings.TrimLeft(text, " \t")
			if b.lang == "console" && !strings.HasPrefix(text, "$ ") {
				continue // a console block's other lines are output
			}
			cmds, heredoc := bobrLines(strings.TrimPrefix(text, "$ "))
			l.checkCommands(rel, line, cmds)
			if heredoc != "" {
				for i+1 < len(b.body) && strings.TrimSpace(b.body[i+1]) != heredoc {
					i++
				}
				i++
			}
		}
	}
	for _, p := range d.prose {
		for _, span := range p.spans {
			if strings.HasPrefix(span, "bobr ") {
				cmds, _ := bobrLines(span)
				l.checkCommands(rel, p.line, cmds)
			}
		}
	}
	for i, line := range d.lines {
		for _, m := range headerName.FindAllStringSubmatch(line, -1) {
			h := strings.TrimRight(m[2], "-")
			if !l.headers[strings.ToLower(h)] {
				l.add(rel, i+1, "unknown header %s", h)
			}
		}
	}
}

func (l *linter) checkCommands(rel string, line int, cmds [][]string) {
	for _, c := range cmds {
		for _, msg := range l.cmds.check(c) {
			l.add(rel, line, "%s", msg)
		}
	}
}

// ---- Reading a Markdown file ----

// doc is a Markdown file read into its front matter, fenced blocks and prose lines.
type doc struct {
	lines    []string // every line, without its line break
	hasFront bool
	front    string // the YAML between the --- lines
	blocks   []block
	prose    []proseLine
}

// block is one fenced code block.
type block struct {
	line   int      // the opening fence's line, 1-based
	end    int      // the closing fence's line
	info   string   // the info string
	lang   string   // its first word
	words  []string // its other words
	body   []string // the lines inside
	closed bool
}

// runnable reports whether the block runs in the docs test: its info string holds the word test.
func (b block) runnable() bool { return slices.Contains(b.words, "test") }

// proseLine is a line outside the front matter and the fenced blocks.
type proseLine struct {
	line   int
	spans  []string // the text of its code spans
	noCode string   // the line with its code spans blanked out
}

// blankBetween reports whether every line strictly between lines a and b (1-based) is blank.
func (d *doc) blankBetween(a, b int) bool {
	for i := a; i < b-1 && i < len(d.lines); i++ {
		if strings.TrimSpace(d.lines[i]) != "" {
			return false
		}
	}
	return true
}

func parseDoc(text string) *doc {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	d := &doc{lines: strings.Split(strings.TrimSuffix(text, "\n"), "\n")}
	start := 0
	if len(d.lines) > 0 && d.lines[0] == "---" {
		for i := 1; i < len(d.lines); i++ {
			if d.lines[i] == "---" {
				d.hasFront, d.front, start = true, strings.Join(d.lines[1:i], "\n")+"\n", i+1
				break
			}
		}
	}
	var open *block
	var fence string
	for i := start; i < len(d.lines); i++ {
		line := d.lines[i]
		trimmed := strings.TrimLeft(line, " \t")
		if open != nil {
			if strings.HasPrefix(trimmed, fence) && strings.TrimSpace(strings.TrimLeft(trimmed, fence[:1])) == "" {
				open.end, open.closed = i+1, true
				d.blocks = append(d.blocks, *open)
				open = nil
				continue
			}
			open.body = append(open.body, line)
			continue
		}
		if f := fenceOf(trimmed); f != "" {
			fence = f
			info := strings.TrimSpace(trimmed[len(f):])
			words := strings.Fields(info)
			b := &block{line: i + 1, info: info}
			if len(words) > 0 {
				b.lang, b.words = words[0], words[1:]
			}
			open = b
			continue
		}
		spans, noCode := codeSpans(line)
		d.prose = append(d.prose, proseLine{line: i + 1, spans: spans, noCode: noCode})
	}
	if open != nil {
		open.end = len(d.lines)
		d.blocks = append(d.blocks, *open)
	}
	return d
}

// fenceOf returns the fence a line opens (three or more ` or ~), or "".
func fenceOf(trimmed string) string {
	for _, c := range []string{"`", "~"} {
		n := 0
		for n < len(trimmed) && trimmed[n] == c[0] {
			n++
		}
		if n >= 3 && (c == "~" || !strings.Contains(trimmed[n:], "`")) {
			return trimmed[:n]
		}
	}
	return ""
}

// codeSpans returns the text of each code span of a line, and the line with the spans blanked out.
func codeSpans(line string) (spans []string, noCode string) {
	var b strings.Builder
	for i := 0; i < len(line); {
		if line[i] != '`' {
			b.WriteByte(line[i])
			i++
			continue
		}
		n := 0
		for i+n < len(line) && line[i+n] == '`' {
			n++
		}
		run := line[i : i+n]
		end := -1
		for j := i + n; j < len(line); {
			k := strings.Index(line[j:], run)
			if k < 0 {
				break
			}
			k += j
			m := 0
			for k+m < len(line) && line[k+m] == '`' {
				m++
			}
			if m == n {
				end = k
				break
			}
			j = k + m
		}
		if end < 0 {
			b.WriteString(run)
			i += n
			continue
		}
		span := line[i+n : end]
		if len(span) > 2 && span[0] == ' ' && span[len(span)-1] == ' ' {
			span = span[1 : len(span)-1]
		}
		spans = append(spans, span)
		b.WriteString(strings.Repeat(" ", end+n-i))
		i = end + n
	}
	return spans, b.String()
}
