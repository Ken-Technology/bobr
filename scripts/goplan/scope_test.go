// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"slices"
	"strings"
	"testing"
)

// testGraph is a module of six packages: core, which store and api import; api's tests import web too;
// leaf, which nothing imports; web, whose folder holds the app's sources; and tool, which has no tests.
func testGraph() *graph {
	deps := func(dirs ...string) map[string]bool {
		m := map[string]bool{}
		for _, d := range dirs {
			m[d] = true
		}
		return m
	}
	return &graph{
		module: "example.com/m",
		dirs:   deps("internal/core", "internal/store", "internal/api", "internal/leaf", "web", "cmd/tool"),
		tested: map[string]map[string]bool{
			"internal/core":  deps("internal/core"),
			"internal/store": deps("internal/store", "internal/core"),
			"internal/api":   deps("internal/api", "internal/store", "internal/core", "web"),
			"internal/leaf":  deps("internal/leaf"),
			"web":            deps("web"),
		},
	}
}

const testReaders = `# a comment
go.mod all
go.sum all
Makefile all
scripts/ all
.github/ all
docs/ internal/leaf:TestDocs internal/store
docs/api.md internal/api:TestPage
examples/ internal/api
web/src/ -
web/src/tokens.css internal/api:TestTokens
README.md -
always internal/guard
`

func TestScope(t *testing.T) {
	m, err := parseReaders(testReaders)
	if err != nil {
		t.Fatal(err)
	}
	g := testGraph()
	g.dirs["internal/guard"] = true
	g.tested["internal/guard"] = map[string]bool{"internal/guard": true}
	for _, tc := range []struct {
		name  string
		files []string
		all   bool
		want  string // the targets, then the lint word
	}{
		{"a Go file of a leaf package", []string{"internal/leaf/leaf.go"}, false, "./internal/guard ./internal/leaf lint"},
		{"a Go file a package's tests import", []string{"internal/core/core.go"}, false,
			"./internal/api ./internal/core ./internal/guard ./internal/store lint"},
		{"a test file", []string{"internal/store/store_test.go"}, false, "./internal/api ./internal/guard ./internal/store lint"},
		{"a file in a package's testdata", []string{"internal/store/testdata/rows.json"}, false,
			"./internal/api ./internal/guard ./internal/store lint"},
		{"an embedded file", []string{"web/static/index.html"}, false, "./internal/api ./internal/guard ./web lint"},
		{"a page", []string{"docs/cli.md"}, false, "./internal/guard ./internal/leaf:TestDocs ./internal/store no-lint"},
		{"two lines hold a page", []string{"docs/api.md"}, false,
			"./internal/api:TestPage ./internal/guard ./internal/leaf:TestDocs ./internal/store no-lint"},
		{"a page and a Go file", []string{"docs/cli.md", "internal/leaf/leaf.go"}, false,
			"./internal/guard ./internal/leaf ./internal/store lint"},
		{"an example", []string{"examples/demo/x.yaml"}, false, "./internal/api ./internal/guard no-lint"},
		{"the app's sources", []string{"web/src/App.tsx"}, false, " no-lint"},
		{"a file of the app's sources a test reads", []string{"web/src/tokens.css"}, false,
			"./internal/api:TestTokens ./internal/guard no-lint"},
		{"a Go file in a folder a - line holds", []string{"web/src/gen.go"}, false, "./internal/api ./internal/guard ./web lint"},
		{"the README", []string{"README.md"}, false, " no-lint"},
		{"a package with no tests", []string{"cmd/tool/main.go"}, false, "./cmd/tool ./internal/guard lint"},
		{"go.mod", []string{"go.mod"}, true, ""},
		{"go.sum", []string{"internal/leaf/leaf.go", "go.sum"}, true, ""},
		{"the Makefile", []string{"Makefile"}, true, ""},
		{"a script", []string{"scripts/go-test.sh"}, true, ""},
		{"a Go file under scripts", []string{"scripts/goplan/main.go"}, true, ""},
		{"a workflow", []string{".github/workflows/ci.yml"}, true, ""},
		{"an unknown folder", []string{"newthing/x.txt"}, true, ""},
		{"a file at the root no line holds", []string{"Dockerfile"}, true, ""},
		{"a package the change removed", []string{"internal/gone/gone.go"}, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			all, sel, lint := scope(tc.files, m, g)
			if all != tc.all {
				t.Fatalf("all = %t, want %t", all, tc.all)
			}
			if all {
				return
			}
			word := "no-lint"
			if lint {
				word = "lint"
			}
			if got := strings.Join(sel.targets(), " ") + " " + word; got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// The legs build bin/ for every change but one to docs/ alone: an example's readers include the skill
// trials, whose end-to-end tests run bin/bobr and skip without it.
func TestScopeBuild(t *testing.T) {
	for _, tc := range []struct {
		files []string
		want  bool
	}{
		{[]string{"docs/x.md"}, false},
		{[]string{"docs/reference/a.md", "docs/b.md"}, false},
		{[]string{"examples/demo/x.json"}, true},
		{[]string{"docs/x.md", "examples/demo/x.json"}, true},
		{[]string{"internal/leaf/leaf.go"}, true},
		{[]string{"docs"}, true}, // a file named docs, not the folder
		{nil, true},
	} {
		if got := needsBuild(tc.files); got != tc.want {
			t.Errorf("needsBuild(%q) = %t, want %t", tc.files, got, tc.want)
		}
	}
}

func TestParseReaders(t *testing.T) {
	m, err := parseReaders("docs/ a b:TestX,TestY # read\nweb/src/ - c\nalways d\ngo.mod all\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(m.entries) != 3 || len(m.always) != 1 || m.always[0].dir != "d" {
		t.Fatalf("entries %+v, always %+v", m.entries, m.always)
	}
	if e := m.entries[0]; e.path != "docs/" || len(e.readers) != 2 || !slices.Equal(e.readers[1].tests, []string{"TestX", "TestY"}) {
		t.Errorf("docs/: %+v", e)
	}
	if e := m.entries[1]; !e.notPkg || e.readers[0].dir != "c" {
		t.Errorf("web/src/: %+v", e)
	}
	for _, bad := range []string{"/abs a\n", "../up a\n", "./x a\n", "a//b c\n", "go.mod all b\n"} {
		if _, err := parseReaders(bad); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
}

// The readers file in the repo parses, and its paths, readers and tests are checked by TestReadersListed.
func TestSelectionCovers(t *testing.T) {
	s := selection{}
	s.add("a", []string{"TestX"})
	s.add("b", nil)
	s.add("b", []string{"TestY"}) // the whole package already runs
	s.add("a", []string{"TestZ"})
	for _, tc := range []struct {
		dir, test string
		want      bool
	}{
		{"a", "TestX", true}, {"a", "TestZ", true}, {"a", "TestY", false}, {"a", "", false},
		{"b", "", true}, {"b", "TestQ", true}, {"c", "", false},
	} {
		if got := s.covers(tc.dir, tc.test); got != tc.want {
			t.Errorf("covers(%s, %q) = %t, want %t", tc.dir, tc.test, got, tc.want)
		}
	}
	if got := strings.Join(s.targets(), " "); got != "./a:TestX,TestZ ./b" {
		t.Errorf("targets %q", got)
	}
}
