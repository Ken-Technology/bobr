// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package doclint

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// testTree copies testdata into a temp folder, then writes files over it, by repo-relative path; a
// content of "" removes the file.
func testTree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	err := filepath.WalkDir("testdata", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel("testdata", p)
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		dst := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		return os.WriteFile(dst, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	for rel, content := range files {
		dst := filepath.Join(root, filepath.FromSlash(rel))
		if content == "" {
			if err := os.Remove(dst); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// lintTree lints root with the testdata schema and headers and returns each problem as its String.
func lintTree(t *testing.T, root string) []string {
	t.Helper()
	schema, err := os.ReadFile("testdata/schema.json")
	if err != nil {
		t.Fatal(err)
	}
	headers, err := os.ReadFile("testdata/headers.go")
	if err != nil {
		t.Fatal(err)
	}
	problems, _, _, err := Lint(Options{Root: root, Schema: schema, Headers: HeadersFrom(headers)})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, p := range problems {
		out = append(out, p.String())
	}
	return out
}

// wantProblems fails unless got holds exactly want, in order.
func wantProblems(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("problems:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// page is a page with a valid front matter and body.
func page(body string) string { return "---\ntest: none\n---\n# A page\n\n" + body }

func TestTestdataIsClean(t *testing.T) {
	root := testTree(t, nil)
	schema, _ := os.ReadFile("testdata/schema.json")
	headers, _ := os.ReadFile("testdata/headers.go")
	problems, pages, skills, err := Lint(Options{Root: root, Schema: schema, Headers: HeadersFrom(headers)})
	if err != nil || len(problems) != 0 || pages != 2 || skills != 1 {
		t.Fatalf("Lint = %v, %d pages, %d skills, %v; want no problem in 2 pages and 1 skill", problems, pages, skills, err)
	}
}

func TestLintCannotRun(t *testing.T) {
	root := testTree(t, map[string]string{"docs/nav.yaml": ""})
	schema, _ := os.ReadFile("testdata/schema.json")
	if _, _, _, err := Lint(Options{Root: root, Schema: schema}); err == nil {
		t.Error("no docs/nav.yaml: no error")
	}
	if _, _, _, err := Lint(Options{Root: testTree(t, nil), Schema: []byte("nope")}); err == nil {
		t.Error("a schema that is not JSON: no error")
	}
}

func TestNavCoversEveryPage(t *testing.T) {
	root := testTree(t, map[string]string{"docs/stray.md": page("Stray.\n")})
	wantProblems(t, lintTree(t, root),
		"docs/stray.md:0: not in docs/nav.yaml: add a line for it under pages (see docs/README.md)")

	nav, err := os.ReadFile("testdata/docs/nav.yaml")
	if err != nil {
		t.Fatal(err)
	}
	strict := strings.Replace(string(nav), "strict: false", "strict: true", 1)
	root = testTree(t, map[string]string{"docs/nav.yaml": strict})
	wantProblems(t, lintTree(t, root), "docs/nav.yaml:12: docs/later.md does not exist, and strict is true")

	broken := string(nav) + "  - {path: page.md, section: Nope, title: Twice}\n  - {path: x.md, section: Start, title: X, owner: \"\"}\n"
	root = testTree(t, map[string]string{"docs/nav.yaml": broken})
	wantProblems(t, lintTree(t, root),
		"docs/nav.yaml:13: a page line needs path, section, title and owner: no owner",
		`docs/nav.yaml:13: section "Nope" is not one of the sections at the top of the file`,
		"docs/nav.yaml:13: page.md is listed twice: first on line 10",
		"docs/nav.yaml:14: a page line needs path, section, title and owner: no owner")

	root = testTree(t, map[string]string{"docs/nav.yaml": "pages: [\n"})
	if got := lintTree(t, root); len(got) != 1 || !strings.HasPrefix(got[0], "docs/nav.yaml:") || !strings.Contains(got[0], "does not parse") {
		t.Errorf("a nav.yaml that does not parse: %v", got)
	}
}

func TestNonStrictNavAllowsMissingPage(t *testing.T) {
	nav := "strict: false\nsections: [Start]\npages:\n" +
		"  - {path: page.md, section: Start, title: T, owner: o}\n" +
		"  - {path: guide/other.md, section: Start, title: T, owner: o}\n" +
		"  - {path: later.md, section: Start, title: T, owner: o}\n" +
		"  - {path: gone.md, section: Start, title: T, owner: o}\n"
	wantProblems(t, lintTree(t, testTree(t, map[string]string{"docs/nav.yaml": nav})))
}

func TestRecipeMustRunOnTheDemo(t *testing.T) {
	nav := "strict: false\nsections: [Start, Recipes]\npages:\n" +
		"  - {path: page.md, section: Start, title: T, owner: o}\n" +
		"  - {path: guide/other.md, section: Start, title: T, owner: o}\n" +
		"  - {path: later.md, section: Start, title: T, owner: o}\n" +
		"  - {path: outside.md, section: Recipes, title: T, owner: o}\n" +
		"  - {path: recipes/none.md, section: Recipes, title: T, owner: o}\n" +
		"  - {path: recipes/notest.md, section: Recipes, title: T, owner: o}\n" +
		"  - {path: recipes/demo.md, section: Recipes, title: T, owner: o}\n" +
		"  - {path: recipes/bad.md, section: Recipes, title: T, owner: o}\n"
	root := testTree(t, map[string]string{
		"docs/nav.yaml":          nav,
		"docs/outside.md":        "---\ntest: none\n---\n# Outside\n",
		"docs/recipes/none.md":   "---\nfakevendor: [\"-x\"]\ntest: none\n---\n# None\n",
		"docs/recipes/notest.md": "---\nfakevendor: [\"-x\"]\n---\n# No test\n",
		"docs/recipes/demo.md":   "---\ntest: demo\n---\n# Demo\n",
		"docs/recipes/bad.md":    "---\ntest: Demo\n---\n# A bad value is one problem\n",
	})
	wantProblems(t, lintTree(t, root),
		`docs/recipes/bad.md:2: test must be demo or none, not "Demo"`,
		"docs/recipes/none.md:3: a recipe runs on the demo: set test: demo",
		"docs/recipes/notest.md:1: a recipe runs on the demo: set test: demo")
}

func TestFrontMatter(t *testing.T) {
	nav := "# map\nstrict: false\nsections: [Start]\npages:\n" +
		"  - {path: none.md, section: Start, title: T, owner: o}\n" +
		"  - {path: maybe.md, section: Start, title: T, owner: o}\n" +
		"  - {path: key.md, section: Start, title: T, owner: o}\n" +
		"  - {path: fake.md, section: Start, title: T, owner: o}\n" +
		"  - {path: notest.md, section: Start, title: T, owner: o}\n" +
		"  - {path: page.md, section: Start, title: T, owner: o}\n" +
		"  - {path: guide/other.md, section: Start, title: T, owner: o}\n" +
		"  - {path: later.md, section: Start, title: T, owner: o}\n"
	root := testTree(t, map[string]string{
		"docs/nav.yaml":  nav,
		"docs/none.md":   "# No front matter\n",
		"docs/maybe.md":  "---\ntest: maybe\n---\n# Maybe\n",
		"docs/key.md":    "---\ntest: none\ntitle: Key\n---\n# Key\n",
		"docs/fake.md":   "---\ntest: demo\nfakevendor: \"-x\"\n---\n# Fake\n",
		"docs/notest.md": "---\nfakevendor: [\"-x\"]\n---\n# No test\n",
	})
	wantProblems(t, lintTree(t, root),
		"docs/fake.md:3: fakevendor must be a list of strings, like [\"-cache\", \"auto\"]",
		`docs/key.md:3: unknown front matter key "title": a page takes only test and fakevendor`,
		`docs/maybe.md:2: test must be demo or none, not "maybe"`,
		"docs/none.md:1: no front matter: a page starts with a --- line, test: demo or test: none, and a --- line (see docs/README.md)",
		"docs/notest.md:1: front matter has no test: write test: demo or test: none")
}

func TestBlocks(t *testing.T) {
	body := "```sh test exti=1\ntrue\n```\n\n" +
		"```python test setup\nprint(1)\n```\n\n" +
		"```sh test exit=300\nfalse\n```\n\n" +
		"Text between.\n\n```text output\nstray\n```\n\n" +
		"```sh test exit=3\nexit 3\n```\n\n```text output\n```\n\n```text output\ntwo outputs\n```\n\n" +
		"```ts test\nx\n```\n\n```sh\nnever closed\n"
	root := testTree(t, map[string]string{"docs/page.md": page(body)})
	wantProblems(t, lintTree(t, root),
		`docs/page.md:6: "sh test exti=1": unknown word "exti=1"; a block that runs takes setup and exit=N (see docs/README.md)`,
		`docs/page.md:10: "python test setup": only a sh block is a setup block`,
		`docs/page.md:14: "sh test exit=300": exit=N takes a whole number from 0 to 255`,
		"docs/page.md:20: a text output block must be the next block after a block that runs, with only blank lines between",
		"docs/page.md:31: a text output block must be the next block after a block that runs, with only blank lines between",
		`docs/page.md:35: "ts test": only sh and python blocks run`,
		"docs/page.md:39: this code block is never closed")
}

func TestLinks(t *testing.T) {
	body := "[gone](../internal/nowhere.go) and [unlisted](unlisted.md) and [later](later.md).\n" +
		"[web](https://example.com/a.md), [mail](mailto:a@example.com), [anchor](#a-page), ![img](img/nope.png).\n" +
		"\n```sh\n# [in code](gone.md)\n```\n\n`[span](gone.md)` and [ref]: ../docs/gone-too.md\n" +
		"[dir](guide/) and [up](../../outside.md)\n"
	root := testTree(t, map[string]string{"docs/page.md": page(body)})
	wantProblems(t, lintTree(t, root),
		"docs/page.md:6: broken link to ../internal/nowhere.go: internal/nowhere.go does not exist",
		"docs/page.md:6: link to unlisted.md: docs/unlisted.md is not in docs/nav.yaml",
		"docs/page.md:7: broken link to img/nope.png: docs/img/nope.png does not exist",
		"docs/page.md:14: link to ../../outside.md leaves the repo")

	root = testTree(t, map[string]string{"docs/page.md": page("[ref]: ../docs/gone-too.md\n")})
	wantProblems(t, lintTree(t, root), "docs/page.md:6: link to ../docs/gone-too.md: docs/gone-too.md is not in docs/nav.yaml")
}

func TestSkillRules(t *testing.T) {
	long := strings.Repeat("x", 1024)
	lines := strings.Repeat("line\n", 495)
	root := testTree(t, map[string]string{
		"skills/bobr-wrong/SKILL.md":       "---\nname: bobr-other\ndescription: Wrong name.\n---\n# Wrong\n",
		"skills/bobr-long/SKILL.md":        "---\nname: bobr-long\ndescription: " + long + "\n---\n# Long\n",
		"skills/bobr-big/SKILL.md":         "---\nname: bobr-big\ndescription: Big.\n---\n# Big\n" + lines,
		"skills/bobr-empty/SKILL.md":       "---\nname: bobr-empty\n---\n# No description\n",
		"skills/bobr-none/README.md":       "# No SKILL.md\n",
		"skills/bobr-link/SKILL.md":        "---\nname: bobr-link\ndescription: Links.\n---\n[out](../bobr-demo/SKILL.md) [gone](references/gone.md)\n",
		"skills/bobr-ok/SKILL.md":          "---\nname: bobr-ok\ndescription: " + long[:1023] + "\n---\n# OK\n" + strings.Repeat("line\n", 494),
		"skills/not-a-skill/SKILL.md":      "# not checked\n",
		"skills/bobr-demo/references/x.md": "[back](../../../docs/page.md)\n",
	})
	wantProblems(t, lintTree(t, root),
		"skills/bobr-big/SKILL.md:0: SKILL.md has 500 lines; a skill keeps it under 500 and moves the rest into files it links to",
		"skills/bobr-demo/references/x.md:1: link to ../../../docs/page.md leaves the skill's folder skills/bobr-demo/",
		"skills/bobr-empty/SKILL.md:1: front matter has no description: say what the skill does and when to use it",
		"skills/bobr-link/SKILL.md:5: link to ../bobr-demo/SKILL.md leaves the skill's folder skills/bobr-link/",
		"skills/bobr-link/SKILL.md:5: broken link to references/gone.md: skills/bobr-link/references/gone.md does not exist",
		"skills/bobr-long/SKILL.md:1: the description has 1024 characters; it must be under 1024",
		"skills/bobr-none:0: a skill folder holds a SKILL.md, and it has none",
		`skills/bobr-wrong/SKILL.md:1: name "bobr-other" is not the folder's name, bobr-wrong`)
}

func TestSkillRestatesServerRules(t *testing.T) {
	skill := func(name, body string) string {
		return "---\nname: " + name + "\ndescription: A skill.\n---\n# Skill\n\n" + body
	}
	gate := "Read `spec.settings.eval_gate` in `bobr op show <op> --json`, else its group's. Unset means `off`.\n"
	fullGate := "Read `spec.settings.eval_gate`, else its group's, else `spec.defaults.eval_gate` in `bobr get settings --json`, else `off`.\n"
	mcp := "Through MCP, each command is the tool named by its words joined with `_` (`bobr op set` is `op_set`).\n"
	fullMCP := "Through MCP, each command is the tool named by its words joined with `_`, with each `-` made `_`.\n"
	root := testTree(t, map[string]string{
		"skills/bobr-gate/SKILL.md":                 skill("bobr-gate", "Intro.\n\n"+gate),
		"skills/bobr-mcp/SKILL.md":                  skill("bobr-mcp", mcp),
		"skills/bobr-ok/SKILL.md":                   skill("bobr-ok", fullMCP+"\n"+gate+"\nLater:\n\n"+fullGate),
		"skills/bobr-ok/references/contract.md":     "# Contract\n\nGate: <settings.eval_gate of the operation, else of its group>\n",
		"skills/bobr-ok/references/contract-ok.md":  "# Contract\n\nGate: <settings.eval_gate of the operation, else of its group, else defaults.eval_gate>\n",
		"skills/bobr-ok/references/nothing-said.md": "# Neither rule is restated here.\n",
	})
	wantProblems(t, lintTree(t, root),
		"skills/bobr-gate/SKILL.md:9: names settings.eval_gate but not defaults.eval_gate: the gate is the operation's, else its group's, else the project default's (spec.defaults.eval_gate in bobr get settings --json), else off",
		"skills/bobr-mcp/SKILL.md:7: an MCP tool name also makes each - in a command's words _ (tenant-key mode is tenant_key_mode): say \"with each `-` made `_`\"",
		"skills/bobr-ok/references/contract.md:3: names settings.eval_gate but not defaults.eval_gate: the gate is the operation's, else its group's, else the project default's (spec.defaults.eval_gate in bobr get settings --json), else off")
}

func TestHeaders(t *testing.T) {
	body := "Send `X-Bobr-Operation` and `x-bobr-reason`, not X-Bobr-Nope.\n\n```sh\ncurl -H 'X-Bobr-Tenant: a'\n```\n\nX-Bobr-* and X-Bobr- are no names.\n"
	root := testTree(t, map[string]string{
		"docs/page.md":          page(body),
		"skills/trials/demo.md": "# Trial\n\nSend X-Bobr-Trial. [gone](gone.md)\n",
	})
	wantProblems(t, lintTree(t, root),
		"docs/page.md:6: unknown header X-Bobr-Nope",
		"docs/page.md:9: unknown header X-Bobr-Tenant",
		"skills/trials/demo.md:3: unknown header X-Bobr-Trial")
}

func TestHeadersFrom(t *testing.T) {
	src, err := os.ReadFile("../core/headers.go")
	if err != nil {
		t.Fatal(err)
	}
	got := HeadersFrom(src)
	for _, want := range []string{"X-Bobr-Operation", "X-Bobr-Reason", "X-Bobr-On-Behalf-Of"} {
		if !slices.Contains(got, want) {
			t.Errorf("HeadersFrom(headers.go) = %v, want %s among them", got, want)
		}
	}
	for _, h := range got {
		if !strings.HasPrefix(h, "X-Bobr-") {
			t.Errorf("HeadersFrom gave %q", h)
		}
	}
}

// A page may name the wire protocol's headers as well as the API's.
func TestReadHeaders(t *testing.T) {
	got, err := ReadHeaders("../..")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"X-Bobr-Operation", "X-Bobr-Wire", "X-Bobr-Wire-Usage", "X-Bobr-Wire-Test"} {
		if !slices.Contains(got, want) {
			t.Errorf("ReadHeaders = %v, want %s among them", got, want)
		}
	}
	if _, err := ReadHeaders(t.TempDir()); err == nil {
		t.Error("ReadHeaders of a folder with no header files gave no error")
	}
}
