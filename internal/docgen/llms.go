// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package docgen

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// defaultSummary is llms.txt's summary while docs/index.md does not exist.
const defaultSummary = "bobr is an open-source, self-hosted control plane for AI calls."

// LLMsFullLimit is the size llms-full.txt stays under, in bytes: 1 MB. Over it, each page under reference/
// is cut to a link, then the biggest other pages until it fits; over it with every page cut, Generate fails.
// A variable, so tests can lower it.
var LLMsFullLimit = 1024 * 1024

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
		summary = docsLinks(summary, p.Path)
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
			summary = docsLinks(s, "index.md")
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

	full, err := llmsFull(pages)
	if err != nil {
		return nil, err
	}
	return []File{
		{Path: llmsPath, Content: []byte(b.String())},
		{Path: llmsFullPath, Content: []byte(full)},
	}, nil
}

// llmsFull makes llms-full.txt: for each page, a line <!-- path --> and the page. Over LLMsFullLimit, each
// page under reference/ is that line and one line "See <path>: <summary>" instead; still over it, the
// biggest of the other pages is cut the same way, one at a time, until it fits. Over it with every page cut,
// an error names the size and the biggest pages, at most five.
func llmsFull(pages []llmsPage) (string, error) {
	entries := make([]string, len(pages))
	size := max(len(pages)-1, 0) // the "\n" between two entries
	for i, p := range pages {
		entries[i] = "<!-- " + p.path + " -->\n" + cutInfoStrings(strings.Trim(p.body, "\n")) + "\n"
		size += len(entries[i])
	}
	if size <= LLMsFullLimit {
		return strings.Join(entries, "\n"), nil
	}
	link := func(i int) {
		line := "See " + pages[i].path
		if pages[i].summary != "" {
			line += ": " + pages[i].summary
		}
		size -= len(entries[i])
		entries[i] = "<!-- " + pages[i].path + " -->\n" + line + "\n"
		size += len(entries[i])
	}
	cut := make([]bool, len(pages))
	for i, p := range pages {
		cut[i] = strings.HasPrefix(p.path, "reference/")
		if cut[i] {
			link(i)
		}
	}
	order := make([]int, len(pages))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return len(entries[b]) - len(entries[a]) })
	for _, i := range order {
		if size <= LLMsFullLimit {
			return strings.Join(entries, "\n"), nil
		}
		if !cut[i] {
			link(i)
		}
	}
	full := strings.Join(entries, "\n")
	if len(full) <= LLMsFullLimit {
		return full, nil
	}
	slices.SortStableFunc(order, func(a, b int) int { return len(entries[b]) - len(entries[a]) })
	var top []string
	for _, i := range order[:min(5, len(order))] {
		top = append(top, fmt.Sprintf("%s (%d KB)", pages[i].path, KB(len(entries[i]))))
	}
	return "", fmt.Errorf("llms-full.txt is %d KB, over the %d KB limit, after every page was cut to a link; the biggest pages: %s",
		KB(len(full)), KB(LLMsFullLimit), strings.Join(top, ", "))
}

// KB is n bytes in KB, rounded up.
func KB(n int) int { return (n + 1023) / 1024 }

// linkTarget matches "](" and the target of an inline Markdown link or image.
var linkTarget = regexp.MustCompile(`\]\(([^)\s]+)`)

// hasScheme matches a target that starts with a URL scheme, such as "https:" or "mailto:".
var hasScheme = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)

// docsLinks makes the relative link targets in text, from the page at page (relative to docs/), relative to
// docs/, where llms.txt is: "../run/x.md" in concepts/a.md becomes "run/x.md", and "#part" becomes
// "concepts/a.md#part". A target with a scheme, or that starts with "/" or "<", stays as it is.
func docsLinks(text, page string) string {
	return linkTarget.ReplaceAllStringFunc(text, func(m string) string {
		target := m[len("]("):]
		switch {
		case hasScheme.MatchString(target) || strings.HasPrefix(target, "/") || strings.HasPrefix(target, "<"):
			return m
		case strings.HasPrefix(target, "#"):
			return "](" + page + target
		}
		return "](" + path.Join(path.Dir(page), target)
	})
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
