// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package docgen

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// llmsFixture is a docs folder with a nav.yaml of two sections and four pages: index.md with front matter
// and a title, reference/gen.md generated, plain.md hand-written with only a "# " title, and missing.md,
// which does not exist. It returns the root and the generator of reference/gen.md.
func llmsFixture(t *testing.T) (string, Generator) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"docs/nav.yaml": `strict: false
sections:
  - Start
  - Reference
pages:
  - {path: index.md, section: Start, title: Home, owner: t}
  - {path: plain.md, section: Reference, title: Plain in the menu, owner: t}
  - {path: missing.md, section: Start, title: Missing, owner: t}
  - {path: reference/gen.md, section: Reference, title: Generated, owner: t}
`,
		"docs/index.md": "---\ntest: demo\nfakevendor: [\"-cache\", \"auto\"]\n---\n# What bobr is\n\nbobr runs every AI call\nyour app makes.\n\n" +
			"```sh test exit=5\nbobr status\n```\n\n```text output\nready\n```\n\n~~~python test\nprint(1)\n~~~\n",
		"docs/plain.md": "```sh\n# not a title\n```\n\n# Plain page\n\n- a list comes first\n\n| a | table |\n\n## A heading\n\nThe plain summary.\n",
	})
	gen := Generator{Name: "gen", Run: func(Input) ([]File, error) {
		return []File{{Path: "reference/gen.md", Content: Page("Generated page", "The generated summary.", "## Part\n\nText.")}}, nil
	}}
	return root, gen
}

func TestLLMsListsEveryNavPage(t *testing.T) {
	root, gen := llmsFixture(t)
	files, err := generate([]Generator{gen}, Input{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	want := `# bobr

> bobr runs every AI call your app makes.

## Start

- [What bobr is](index.md): bobr runs every AI call your app makes.

## Reference

- [Plain page](plain.md): The plain summary.
- [Generated page](reference/gen.md): The generated summary.
`
	if got := fileContent(t, files, "llms.txt"); got != want {
		t.Fatalf("llms.txt =\n%s\nwant\n%s", got, want)
	}
}

func TestLLMsFull(t *testing.T) {
	root, gen := llmsFixture(t)
	files, err := generate([]Generator{gen}, Input{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	want := "<!-- index.md -->\n# What bobr is\n\nbobr runs every AI call\nyour app makes.\n\n" +
		"```sh\nbobr status\n```\n\n```text\nready\n```\n\n~~~python\nprint(1)\n~~~\n" +
		"\n" +
		"<!-- plain.md -->\n```sh\n# not a title\n```\n\n# Plain page\n\n- a list comes first\n\n| a | table |\n\n## A heading\n\nThe plain summary.\n" +
		"\n" +
		"<!-- reference/gen.md -->\n# Generated page\n\nThe generated summary.\n\nThis page is generated from the code by `make docs`: do not edit it.\n\n## Part\n\nText.\n"
	if got := fileContent(t, files, "llms-full.txt"); got != want {
		t.Fatalf("llms-full.txt =\n%s\nwant\n%s", got, want)
	}
}

func TestLLMsWithoutIndex(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"docs/nav.yaml": "sections: [Start, Run]\npages:\n  - {path: a.md, section: Start, title: A, owner: t}\n" +
			"  - {path: reference/old.md, section: Start, title: Old, owner: t}\n  - {path: b.md, section: Run, title: B in the menu, owner: t}\n",
		"docs/a.md":             "---\ntest: none\n---\n# A\n\nAbout a.\n",
		"docs/b.md":             "---\ntest: none\n---\nNo title here.\n",
		"docs/reference/old.md": "# Old\n\nLeft from an earlier run, and no generator makes it now.\n",
	})
	files, err := generate(nil, Input{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	want := "# bobr\n\n> " + defaultSummary + "\n\n## Start\n\n- [A](a.md): About a.\n\n## Run\n\n- [B in the menu](b.md): No title here.\n"
	if got := fileContent(t, files, "llms.txt"); got != want {
		t.Fatalf("llms.txt =\n%s\nwant\n%s", got, want)
	}
}

func TestLLMsSummaryLinksFromDocs(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"docs/nav.yaml": "sections: [Start]\npages:\n  - {path: index.md, section: Start, title: Home, owner: t}\n" +
			"  - {path: concepts/a.md, section: Start, title: A, owner: t}\n",
		"docs/index.md": "# Home\n\nStart at [a](concepts/a.md).\n",
		"docs/concepts/a.md": "# A\n\nSee [b](b.md), [run](../run/c.md#flags), [part](#part), ![img](./img.png),\n" +
			"[up](../../README.md), [site](https://example.com/x.md) and [root](/x.md).\n",
	})
	files, err := generate(nil, Input{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	want := "# bobr\n\n> Start at [a](concepts/a.md).\n\n## Start\n\n- [Home](index.md): Start at [a](concepts/a.md).\n" +
		"- [A](concepts/a.md): See [b](concepts/b.md), [run](run/c.md#flags), [part](concepts/a.md#part), ![img](concepts/img.png), " +
		"[up](../README.md), [site](https://example.com/x.md) and [root](/x.md).\n"
	if got := fileContent(t, files, "llms.txt"); got != want {
		t.Fatalf("llms.txt =\n%s\nwant\n%s", got, want)
	}
}

func TestLLMsNeedsNav(t *testing.T) {
	if _, err := generate(nil, Input{Root: t.TempDir()}); err == nil {
		t.Fatal("no error without docs/nav.yaml")
	}
}

func TestLLMsRealNav(t *testing.T) {
	files, err := Generate(Input{Root: repoRoot, Schema: schemaFromCatalog()})
	if err != nil {
		t.Fatal(err)
	}
	generated := map[string]bool{}
	for _, f := range files {
		generated[f.Path] = true
	}
	n, err := readNav(repoRoot)
	if err != nil {
		t.Fatal(err)
	}
	full := fileContent(t, files, "llms-full.txt")
	listed := map[string]int{} // the path of each page line of llms.txt: "- [title](path): summary"
	for _, line := range strings.Split(fileContent(t, files, "llms.txt"), "\n") {
		if rest, ok := strings.CutPrefix(line, "- ["); ok {
			_, target, _ := strings.Cut(rest, "](")
			target, _, _ = strings.Cut(target, ")")
			listed[target]++
		}
	}
	want := 0
	for _, p := range n.Pages {
		_, statErr := os.Stat(filepath.Join(repoRoot, "docs", filepath.FromSlash(p.Path)))
		exists := generated[p.Path] || (statErr == nil && !strings.HasPrefix(p.Path, "reference/"))
		switch {
		case exists && listed[p.Path] != 1:
			t.Errorf("llms.txt lists %s %d times, want once", p.Path, listed[p.Path])
		case !exists && listed[p.Path] > 0:
			t.Errorf("llms.txt lists %s, which does not exist", p.Path)
		case exists && strings.Count(full, "<!-- "+p.Path+" -->\n") != 1:
			t.Errorf("llms-full.txt does not hold %s once", p.Path)
		}
		if exists {
			want++
		}
	}
	for _, p := range []string{"reference/cli.md", "reference/mcp-tools.md", "reference/config.md"} {
		if listed[p] != 1 {
			t.Errorf("llms.txt does not list the generated page %s", p)
		}
	}
	if len(listed) != want {
		t.Errorf("llms.txt lists %d pages, want %d", len(listed), want)
	}
}

func TestTitleAndSummary(t *testing.T) {
	for _, c := range []struct{ body, title, summary string }{
		{"# T\n\nOne\ntwo\n\nThree.\n", "T", "One two"},
		{"# T\n1. first\n\n* star\n\n+ plus\n\nProse.", "T", "Prose."},
		{"# T\n\n```sh\n# comment\n\nmore\n```\nAfter the block.\n", "T", "After the block."},
		{"Text with no title.\n", "", "Text with no title."},
		{"# T\n", "T", ""},
	} {
		title, summary := titleAndSummary(c.body)
		if title != c.title || summary != c.summary {
			t.Errorf("titleAndSummary(%q) = %q, %q; want %q, %q", c.body, title, summary, c.title, c.summary)
		}
	}
}

// setLLMsFullLimit sets LLMsFullLimit to n for the test.
func setLLMsFullLimit(t *testing.T, n int) {
	old := LLMsFullLimit
	LLMsFullLimit = n
	t.Cleanup(func() { LLMsFullLimit = old })
}

// llmsFullFixture is llmsFixture with a second generated page and the reference pages between the others
// in nav.yaml, and the size of its whole llms-full.txt.
func llmsFullFixture(t *testing.T) (string, []Generator, int) {
	root, gen := llmsFixture(t)
	writeTree(t, root, map[string]string{"docs/nav.yaml": `sections: [Start, Reference]
pages:
  - {path: index.md, section: Start, title: Home, owner: t}
  - {path: reference/gen.md, section: Reference, title: Generated, owner: t}
  - {path: plain.md, section: Reference, title: Plain in the menu, owner: t}
  - {path: reference/two.md, section: Reference, title: Two, owner: t}
`})
	two := Generator{Name: "two", Run: func(Input) ([]File, error) {
		return []File{{Path: "reference/two.md", Content: Page("Second page", "The second summary.", "## More\n\n"+strings.Repeat("Words. ", 40))}}, nil
	}}
	gens := []Generator{gen, two}
	files, err := generate(gens, Input{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	return root, gens, len(fileContent(t, files, "llms-full.txt"))
}

const (
	llmsFullIndex = "<!-- index.md -->\n# What bobr is\n\nbobr runs every AI call\nyour app makes.\n\n" +
		"```sh\nbobr status\n```\n\n```text\nready\n```\n\n~~~python\nprint(1)\n~~~\n"
	llmsFullPlain = "<!-- plain.md -->\n```sh\n# not a title\n```\n\n# Plain page\n\n- a list comes first\n\n| a | table |\n\n## A heading\n\nThe plain summary.\n"
)

func TestLLMSFullUnderLimitIsWhole(t *testing.T) {
	root, gens, size := llmsFullFixture(t)
	setLLMsFullLimit(t, size)
	files, err := generate(gens, Input{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	want := llmsFullIndex + "\n" +
		"<!-- reference/gen.md -->\n# Generated page\n\nThe generated summary.\n\nThis page is generated from the code by `make docs`: do not edit it.\n\n## Part\n\nText.\n" +
		"\n" + llmsFullPlain + "\n" +
		"<!-- reference/two.md -->\n# Second page\n\nThe second summary.\n\nThis page is generated from the code by `make docs`: do not edit it.\n\n## More\n\n" +
		strings.TrimSpace(strings.Repeat("Words. ", 40)) + "\n"
	if got := fileContent(t, files, "llms-full.txt"); got != want {
		t.Fatalf("llms-full.txt =\n%s\nwant\n%s", got, want)
	}
}

func TestLLMSFullCutsReferencePagesWhenOver(t *testing.T) {
	root, gens, size := llmsFullFixture(t)
	setLLMsFullLimit(t, size-1)
	files, err := generate(gens, Input{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	want := llmsFullIndex + "\n" +
		"<!-- reference/gen.md -->\nSee reference/gen.md: The generated summary.\n" +
		"\n" + llmsFullPlain + "\n" +
		"<!-- reference/two.md -->\nSee reference/two.md: The second summary.\n"
	if got := fileContent(t, files, "llms-full.txt"); got != want {
		t.Fatalf("llms-full.txt =\n%s\nwant\n%s", got, want)
	}
	if got := fileContent(t, files, "llms.txt"); !strings.Contains(got, "- [Second page](reference/two.md): The second summary.\n") {
		t.Errorf("llms.txt changed:\n%s", got)
	}
}

func TestLLMSFullCutsBiggestHandPagesWhenStillOver(t *testing.T) {
	root, gens, _ := llmsFullFixture(t)
	writeTree(t, root, map[string]string{"docs/plain.md": "# Plain page\n\nThe plain summary.\n\n## Long\n\n" + strings.Repeat("A long line of words.\n", 200)})
	setLLMsFullLimit(t, 1024)
	files, err := generate(gens, Input{Root: root})
	if err != nil {
		t.Fatal(err)
	}
	// plain.md, the biggest page, is cut; index.md, also hand-written, fits once it is and stays whole.
	want := llmsFullIndex + "\n" +
		"<!-- reference/gen.md -->\nSee reference/gen.md: The generated summary.\n" +
		"\n<!-- plain.md -->\nSee plain.md: The plain summary.\n" +
		"\n<!-- reference/two.md -->\nSee reference/two.md: The second summary.\n"
	if got := fileContent(t, files, "llms-full.txt"); got != want {
		t.Fatalf("llms-full.txt =\n%s\nwant\n%s", got, want)
	}
	if got := fileContent(t, files, "llms.txt"); !strings.Contains(got, "- [Plain page](plain.md): The plain summary.\n") {
		t.Errorf("llms.txt changed:\n%s", got)
	}
}

func TestLLMSFullFailsWhenStillOver(t *testing.T) {
	root, gens, _ := llmsFullFixture(t)
	// The whole page is its summary, so its link is as big as the page.
	writeTree(t, root, map[string]string{"docs/plain.md": "# Plain page\n\n" + strings.Repeat("A long line of words.\n", 200)})
	setLLMsFullLimit(t, 1024)
	_, err := generate(gens, Input{Root: root})
	want := "llms-full.txt is 5 KB, over the 1 KB limit, after every page was cut to a link; the biggest pages: " +
		"plain.md (5 KB), index.md (1 KB), reference/gen.md (1 KB), reference/two.md (1 KB)"
	if err == nil || err.Error() != want {
		t.Fatalf("generate: %v\nwant the error %s", err, want)
	}
}
