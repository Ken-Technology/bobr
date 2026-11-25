// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package docgen

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// defaultSummary is llms.txt's summary while docs/index.md does not exist.
const defaultSummary = "bobr is an open-source, self-hosted control plane for AI calls."

// LLMsFullLimit is the size llms-full.txt should stay under. Over it, the docgen command warns.
const LLMsFullLimit = 400 * 1024

// llmsPage is one page of nav.yaml that exists.
type llmsPage struct {
	path, section, title, summary string
	body                          string // the page without its front matter
}

// makeLLMs makes llms.txt and llms-full.txt over the pages of root/docs/nav.yaml, in its order. A page's
// content is the generated file of that path, else root/docs/<path>; a page that is neither is left out.
func makeLLMs(root string, generated []File) ([]File, error) {
	n, err := readNav(root)
	if err != nil {
		return nil, err
	}
	gen := map[string]string{}
	for _, f := range generated {
		gen[f.Path] = string(f.Content)
	}
	var pages []llmsPage
	seen := map[string]bool{}
	sections := slices.Clone(n.Sections)
	for _, p := range n.Pages {
		if p.Path == "" || seen[p.Path] {
			continue
		}
		seen[p.Path] = true
		content, ok, err := pageContent(root, p.Path, gen)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		body := stripFrontMatter(content)
		title, summary := titleAndSummary(body)
		if title == "" {
			title = p.Title
		}
		pages = append(pages, llmsPage{path: p.Path, section: p.Section, title: title, summary: summary, body: body})
		if !slices.Contains(sections, p.Section) {
			sections = append(sections, p.Section)
		}
	}

	summary := defaultSummary
	if content, ok, err := pageContent(root, "index.md", gen); err != nil {
		return nil, err
	} else if ok {
		if _, s := titleAndSummary(stripFrontMatter(content)); s != "" {
			summary = s
		}
	}
	var b strings.Builder
	b.WriteString("# bobr\n\n> " + summary + "\n")
	for _, s := range sections {
		var lines []string
		for _, p := range pages {
			if p.section != s {
				continue
			}
			line := "- [" + p.title + "](" + p.path + ")"
			if p.summary != "" {
				line += ": " + p.summary
			}
			lines = append(lines, line)
		}
		if len(lines) > 0 {
			b.WriteString("\n## " + s + "\n\n" + strings.Join(lines, "\n") + "\n")
		}
	}

	var full []string
	for _, p := range pages {
		full = append(full, "<!-- "+p.path+" -->\n"+cutInfoStrings(strings.Trim(p.body, "\n"))+"\n")
	}
	return []File{
		{Path: llmsPath, Content: []byte(b.String())},
		{Path: llmsFullPath, Content: []byte(strings.Join(full, "\n"))},
	}, nil
}

// pageContent returns the page at path, relative to docs/: the generated file, else root/docs/<path>.
// ok is false when it is neither. A file left under docs/reference/ that no generator made this time is
// not a page: Write removes that folder.
func pageContent(root, path string, gen map[string]string) (content string, ok bool, err error) {
	if c, ok := gen[path]; ok {
		return c, true, nil
	}
	if strings.HasPrefix(path, "reference/") || !filepath.IsLocal(filepath.FromSlash(path)) {
		return "", false, nil
	}
	data, err := os.ReadFile(filepath.Join(root, "docs", filepath.FromSlash(path)))
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return string(data), true, nil
}

// stripFrontMatter returns a page without its front matter: the lines from a first "---" line to the next.
func stripFrontMatter(content string) string {
	content = strings.ReplaceAll(content, "\r\n", "\n")
	if rest, ok := strings.CutPrefix(content, "---\n"); ok {
		if rest == "---" || strings.HasPrefix(rest, "---\n") {
			return strings.TrimPrefix(strings.TrimPrefix(rest, "---"), "\n")
		}
		if i := strings.Index(rest, "\n---\n"); i >= 0 {
			return rest[i+len("\n---\n"):]
		}
		if strings.HasSuffix(rest, "\n---") {
			return ""
		}
	}
	return content
}

// titleAndSummary returns a page's title, its first "# " line, and its summary, the first paragraph after
// the title: its lines joined with one space, skipping a paragraph that starts with a fence, a heading, a
// list item or a table. body has no front matter.
func titleAndSummary(body string) (title, summary string) {
	lines := strings.Split(body, "\n")
	start := 0
	for i := 0; i < len(lines); i++ {
		trimmed := strings.TrimLeft(lines[i], " \t")
		if f := fenceOf(trimmed); f != "" {
			i = fenceEnd(lines, i, f)
			continue
		}
		if t, ok := strings.CutPrefix(lines[i], "# "); ok {
			title, start = strings.TrimSpace(t), i+1
			break
		}
	}
	for i := start; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" {
			continue
		}
		if f := fenceOf(trimmed); f != "" {
			i = fenceEnd(lines, i, f)
			continue
		}
		var para []string
		for ; i < len(lines) && strings.TrimSpace(lines[i]) != "" && (len(para) == 0 || fenceOf(strings.TrimSpace(lines[i])) == ""); i++ {
			para = append(para, strings.TrimSpace(lines[i]))
		}
		i-- // the loop's i++ moves to the line that ended the paragraph
		if !startsBlock(para[0]) {
			return title, strings.Join(para, " ")
		}
	}
	return title, ""
}

// startsBlock reports whether a paragraph's first line, trimmed, makes it something other than prose:
// a heading, a list item or a table.
func startsBlock(line string) bool {
	if strings.HasPrefix(line, "#") || strings.HasPrefix(line, "|") {
		return true
	}
	if len(line) >= 2 && strings.ContainsRune("-*+", rune(line[0])) && line[1] == ' ' {
		return true
	}
	digits := len(line) - len(strings.TrimLeft(line, "0123456789"))
	return digits > 0 && digits+1 < len(line) && strings.ContainsRune(".)", rune(line[digits])) && line[digits+1] == ' '
}

// cutInfoStrings cuts the info string of each fenced block of body to its first word: "```sh test exit=5"
// becomes "```sh".
func cutInfoStrings(body string) string {
	lines := strings.Split(body, "\n")
	for i := 0; i < len(lines); i++ {
		trimmed := strings.TrimLeft(lines[i], " \t")
		f := fenceOf(trimmed)
		if f == "" {
			continue
		}
		indent := lines[i][:len(lines[i])-len(trimmed)]
		line := indent + f
		if words := strings.Fields(trimmed[len(f):]); len(words) > 0 {
			line += words[0]
		}
		lines[i] = line
		i = fenceEnd(lines, i, f)
	}
	return strings.Join(lines, "\n")
}

// fenceOf returns the fence a line, trimmed on the left, opens: three or more ` or ~, or "". A backtick
// fence's info string holds no backtick. It reads fences as internal/doclint does.
func fenceOf(trimmed string) string {
	for _, c := range []byte{'`', '~'} {
		n := 0
		for n < len(trimmed) && trimmed[n] == c {
			n++
		}
		if n >= 3 && (c == '~' || !strings.Contains(trimmed[n:], "`")) {
			return trimmed[:n]
		}
	}
	return ""
}

// fenceEnd returns the index of the line that closes the fence f opened on line open, or the last line.
func fenceEnd(lines []string, open int, f string) int {
	for i := open + 1; i < len(lines); i++ {
		trimmed := strings.TrimLeft(lines[i], " \t")
		if strings.HasPrefix(trimmed, f) && strings.TrimSpace(strings.TrimLeft(trimmed, f[:1])) == "" {
			return i
		}
	}
	return len(lines) - 1
}
