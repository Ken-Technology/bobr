// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

// rootReaders are the packages whose Go files name the repo root, each with what they read there. The scan
// cannot follow a path joined to a root at run time, so each one is checked by hand: what it reads from the
// root is in scripts/go-readers.txt, or it reads nothing a change there could break. TestReadersListed fails
// when a package names the root and is not here, so a new one is checked too.
var rootReaders = map[string]string{
	"internal/cli":                   "examples/evals/ through acc.file, which the scan cannot see (the examples/evals/ line lists it), and the builds of cmd/bobr, fake-runner and fakevendor, which it finds",
	"internal/docgen":                "docs/, api/openapi.yaml, internal/config/config.go and internal/core, joined to the root: the scan finds them",
	"internal/docgen/cmd/docgen":     "go.mod, api/ and internal/ through links, for one run of the docgen code, whose reads the scan finds",
	"internal/doclint":               "its HeaderFiles and skills/, which its code names: the scan finds them",
	"internal/doctest":               "docs/, examples/demo/ and deploy/compose.demo.yaml, joined to the root it walks up to: the scan finds them",
	"internal/eval/subscription":     "every package's imports, with go list ./...: it runs with every change (always in go-readers.txt)",
	"internal/langfuse/langfusetest": "internal/langfuse/testdata/shapes_*.json, joined to the root it walks up to: the scan finds it",
	"internal/skilltrial":            "skills/ and examples/demo/, which the scan finds, and bin/, which make build writes and git does not hold",
	"scripts/goplan":                 "every package's Go files and the files git holds, to check go-readers.txt: it runs with every change (always in go-readers.txt)",
	"sdk/testcases/runner":           "nothing in go test: a driver runs from the root only in the SDK jobs (TestCasesWithSDKDriver skips without one)",
}

// A read is a repo path a package's Go files name.
type read struct {
	dir  string // the package
	path string // a file, or a folder ending in /
	test string // the Test function the name is in; "" for a helper or package-level name
	code bool   // the name is in non-test code, so the tests of every package that imports it read it too
	pos  string
}

// scanReads finds what each package in dirs reads outside its own folder. A package reads a path when one
// of its files has a string literal that names one that exists (exists reports it, and whether it is a
// folder); a glob stops at the folder before it:
//   - a literal that starts with ../ and names a path below the parents it climbs ("../../examples/x.json"),
//     or a filepath.Join or path.Join whose first arguments are literals that start that way
//     (filepath.Join("..", "..", "testdata", name) names testdata/);
//   - a literal that names a docs path ("docs/x.md", or "docs" alone as an argument of a Join), which reads
//     docs/ from whatever root the code has;
//   - in non-test code, a literal with a / that names a path from the repo root ("internal/core/headers.go"):
//     code reads such paths from a root its caller gives it;
//   - in test code, a literal that starts with ./ and names a path in the folder of another package below
//     the package's own ("./cmd/tool", a command its test builds): go test runs a package's tests in its
//     folder.
//
// A package is a root user when a literal climbs to the repo root or above and names nothing below it
// ("../..", filepath.Join("..", "..")), or when it joins "go.mod" to a folder, to find the root: it joins
// names to the root at run time. In a root user, test code that names a path from the root reads it too: a
// literal with a /, or a Join of a value and literals, or of literals alone (filepath.Join(root, "api",
// "openapi.yaml")). tests holds each package's Test functions, by package.
func scanReads(root string, dirs []string, exists func(p string) (dir, ok bool)) (reads []read, rootUsers map[string]string, tests map[string]map[string]bool, err error) {
	rootUsers, tests = map[string]string{}, map[string]map[string]bool{}
	fset := token.NewFileSet()
	for _, dir := range dirs {
		entries, err := os.ReadDir(filepath.Join(root, filepath.FromSlash(dir)))
		if err != nil {
			return nil, nil, nil, err
		}
		tests[dir] = map[string]bool{}
		var fromRoot []read // paths named from the root, read when the package is a root user
		for _, de := range entries {
			name := de.Name()
			if de.IsDir() || !strings.HasSuffix(name, ".go") {
				continue
			}
			isTest := strings.HasSuffix(name, "_test.go")
			f, err := parser.ParseFile(fset, filepath.Join(root, filepath.FromSlash(dir), name), nil, parser.SkipObjectResolution)
			if err != nil {
				return nil, nil, nil, err
			}
			for _, d := range f.Decls {
				test := ""
				if fd, ok := d.(*ast.FuncDecl); ok && fd.Recv == nil && isTest && isTestFunc(fd.Name.Name) {
					test = fd.Name.Name
					tests[dir][test] = true
				}
				at := func(n ast.Node, p string) read {
					return read{dir: dir, path: p, test: test, code: !isTest, pos: fmt.Sprintf("%s/%s:%d", dir, name, fset.Position(n.Pos()).Line)}
				}
				usesRoot := func(n ast.Node) {
					if rootUsers[dir] == "" {
						rootUsers[dir] = at(n, "").pos
					}
				}
				// relative notes a read of rel, a path from the package's folder, or that the package uses the root.
				relative := func(n ast.Node, rel string) {
					p := path.Join(dir, rel)
					if strings.Trim(path.Clean(rel), "./") != "" {
						reads = append(reads, at(n, p))
					} else if p == "." || p == ".." || strings.HasPrefix(p, "../") {
						usesRoot(n)
					}
				}
				joined := map[*ast.BasicLit]bool{}
				ast.Inspect(d, func(n ast.Node) bool {
					call, ok := n.(*ast.CallExpr)
					if !ok || !isJoin(call.Fun) || len(call.Args) == 0 {
						return true
					}
					var lits []string // the literals the call starts with, or that follow its first argument
					for i, a := range call.Args {
						lit, ok := a.(*ast.BasicLit)
						if !ok || lit.Kind != token.STRING {
							if i == 0 {
								continue
							}
							break
						}
						s, _ := strconv.Unquote(lit.Value)
						lits = append(lits, s)
					}
					for _, a := range call.Args {
						if lit, ok := a.(*ast.BasicLit); ok && lit.Kind == token.STRING {
							joined[lit] = true
						}
					}
					_, lead := call.Args[0].(*ast.BasicLit)
					switch {
					case len(lits) == 0:
					case lits[len(lits)-1] == "go.mod":
						usesRoot(call)
					case lead && (lits[0] == ".." || strings.HasPrefix(lits[0], "../")):
						relative(call, path.Join(lits...))
					default:
						fromRoot = append(fromRoot, at(call, path.Join(lits...)))
					}
					return true
				})
				ast.Inspect(d, func(n ast.Node) bool {
					lit, ok := n.(*ast.BasicLit)
					if !ok || lit.Kind != token.STRING {
						return true
					}
					s, err := strconv.Unquote(lit.Value)
					if err != nil || strings.ContainsAny(s, " \t\r\n") || strings.Contains(s, "://") {
						return true
					}
					if namesDocs(s) || s == "docs" && joined[lit] {
						reads = append(reads, at(lit, "docs"))
					}
					switch {
					case joined[lit]:
					case strings.HasPrefix(s, "../"):
						relative(lit, s)
					case strings.Contains(strings.TrimPrefix(s, "./"), "/") && !path.IsAbs(s) && !isTest:
						reads = append(reads, at(lit, s))
					case strings.Contains(strings.TrimPrefix(s, "./"), "/") && !path.IsAbs(s):
						fromRoot = append(fromRoot, at(lit, s))
						if strings.HasPrefix(s, "./") { // go test runs a package's tests in its folder
							relative(lit, s)
						}
					}
					return true
				})
			}
		}
		if rootUsers[dir] != "" {
			reads = append(reads, fromRoot...)
		}
	}
	// Keep the reads of paths git holds outside the reading package's folder, or in the folder of a package
	// below it, such as a command its tests build.
	pkgs := map[string]bool{}
	for _, d := range dirs {
		pkgs[d] = true
	}
	owner := func(p string) string { // the package whose folder holds p, the nearest one up
		for d := path.Dir(p); d != "." && d != "/"; d = path.Dir(d) {
			if pkgs[d] {
				return d
			}
		}
		return ""
	}
	kept := reads[:0]
	for _, r := range reads {
		if r.path = existing(r.path, exists); r.path != "" && (!strings.HasPrefix(r.path, r.dir+"/") || owner(r.path) != r.dir) {
			kept = append(kept, r)
		}
	}
	return kept, rootUsers, tests, nil
}

// existing returns p, a path from the repo root, as a file or a folder ending in / when git holds it, cut at
// the folder before a glob; or "" when it is not in the repo.
func existing(p string, exists func(p string) (dir, ok bool)) string {
	elems := strings.Split(path.Clean(p), "/")
	for i, e := range elems {
		if strings.ContainsAny(e, "*?[") {
			elems = elems[:i]
			break
		}
	}
	p = path.Join(elems...)
	if p == "" || p == "." || p == ".." || strings.HasPrefix(p, "../") {
		return ""
	}
	isDir, ok := exists(p)
	switch {
	case !ok:
		return ""
	case isDir:
		return p + "/"
	}
	return p
}

// isTestFunc reports whether a function of a _test.go file is a test go test -run can pick: Test, then
// nothing or a name that does not start with a lower-case letter, and not TestMain, which every run of the
// package runs.
func isTestFunc(name string) bool {
	rest, ok := strings.CutPrefix(name, "Test")
	return ok && name != "TestMain" && (rest == "" || !unicode.IsLower([]rune(rest)[0]))
}

// namesDocs reports whether a string literal is a path in docs/: no blank, not a URL, a / in it, and "docs"
// one of its /-separated parts.
func namesDocs(s string) bool {
	if strings.ContainsAny(s, " \t\r\n") || strings.Contains(s, "://") || !strings.Contains(s, "/") {
		return false
	}
	return slices.Contains(strings.Split(s, "/"), "docs")
}

// isJoin reports whether a call's function is filepath.Join or path.Join.
func isJoin(fun ast.Expr) bool {
	sel, ok := fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Join" {
		return false
	}
	x, ok := sel.X.(*ast.Ident)
	return ok && (x.Name == "filepath" || x.Name == "path")
}

// tracked returns the files git holds under root, and a function that reports whether a path is one of
// them or a folder that holds some.
func tracked(t *testing.T, root string) ([]string, func(p string) (dir, ok bool)) {
	t.Helper()
	cmd := exec.Command("git", "-C", root, "ls-files", "-z")
	cmd.Env = gitEnv()
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git ls-files: %v", err)
	}
	files := strings.FieldsFunc(string(out), func(r rune) bool { return r == 0 })
	return files, existsIn(files)
}

func existsIn(files []string) func(p string) (dir, ok bool) {
	isFile, isDir := map[string]bool{}, map[string]bool{}
	for _, f := range files {
		isFile[f] = true
		for d := path.Dir(f); d != "."; d = path.Dir(d) {
			isDir[d] = true
		}
	}
	return func(p string) (bool, bool) { return isDir[p], isDir[p] || isFile[p] }
}

// gitEnv is the environment without the GIT_ variables, so a git hook's GIT_DIR never points git at
// another repo.
func gitEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			env = append(env, kv)
		}
	}
	return env
}

// When a file outside a package's folder is read by a package's tests by name, the import graph does not
// show it: scripts/go-readers.txt must, or a change to the file would not run those tests. This test scans
// every package for the paths it names (scanReads) and fails when a change to one of them, any file under
// a folder it names, would not run the tests that read it.
func TestReadersListed(t *testing.T) {
	root := filepath.Join("..", "..")
	g, err := loadGraph("go", root)
	if err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile(filepath.Join(root, readersPath))
	if err != nil {
		t.Fatal(err)
	}
	m, err := parseReaders(string(text))
	if err != nil {
		t.Fatalf("%s: %v", readersPath, err)
	}
	files, exists := tracked(t, root)
	dirs := sortedKeys(g.dirs)
	reads, rootUsers, tests, err := scanReads(root, dirs, exists)
	if err != nil {
		t.Fatal(err)
	}

	// The file names packages that exist and tests they hold, and paths git holds.
	for _, e := range m.entries {
		if _, ok := exists(strings.TrimSuffix(e.path, "/")); !ok {
			t.Errorf("%s names %s, which git does not hold: remove the line or fix its path", readersPath, e.path)
		}
		for _, r := range e.readers {
			checkReader(t, g, tests, e.path, r)
		}
	}
	for _, r := range m.always {
		checkReader(t, g, tests, "always", r)
	}

	// Each root user is checked by hand.
	for _, dir := range sortedKeys(rootUsers) {
		if rootReaders[dir] == "" {
			t.Errorf("%s names the repo root (%s): find what its tests read from there, list it in %s, and add "+
				"the package to rootReaders in this file with what it reads", dir, rootUsers[dir], readersPath)
		}
	}
	for _, dir := range sortedKeys(rootReaders) {
		if rootUsers[dir] == "" {
			t.Errorf("rootReaders has %s, which no longer names the repo root: remove it", dir)
		}
	}

	// The scan still finds reads known when it was written, so it has not gone blind.
	for _, want := range []read{
		{dir: "internal/cli", path: "docs/cli.md", test: "TestExitCodesMatchTheDoc"},
		{dir: "internal/core", path: "internal/traces/testdata/where.json", test: "TestTraceFilterVectors"},
		{dir: "internal/api", path: "testdata/catalog/"},
		{dir: "internal/docgen", path: "docs/"},
	} {
		if !slices.ContainsFunc(reads, func(r read) bool {
			return r.dir == want.dir && r.path == want.path && (want.test == "" || r.test == want.test)
		}) {
			t.Errorf("the scan no longer finds that %s reads %s: check scanReads", want.dir, want.path)
		}
	}

	// Every read is placed: a change to the path, or to any file under the folder, runs the tests that read it.
	byPrefix := func(p string) []string {
		if !strings.HasSuffix(p, "/") {
			return []string{p}
		}
		var out []string
		for _, f := range files {
			if strings.HasPrefix(f, p) {
				out = append(out, f)
			}
		}
		return out
	}
	seen := map[string]bool{}
	for _, r := range reads {
		var need []reader
		if r.code {
			for _, d := range g.dependents(r.dir) {
				if g.tested[d] != nil {
					need = append(need, reader{dir: d})
				}
			}
		} else if g.tested[r.dir] != nil {
			need = append(need, reader{dir: r.dir, tests: nonEmpty(r.test)})
		}
		for _, n := range need {
			what := n.dir
			if n.tests != nil {
				what += ":" + n.tests[0]
			}
			if seen[what+" "+r.path] {
				continue
			}
			seen[what+" "+r.path] = true
			for _, f := range byPrefix(r.path) {
				if all, sel, _ := scope([]string{f}, m, g); all || sel.covers(n.dir, strings.Join(n.tests, "")) {
					continue
				}
				t.Errorf("%s reads %s (%s), but a change to %s does not run it: add %s to the %s line of %s",
					what, r.path, r.pos, f, what, r.path, readersPath)
				break // one file is enough to show it
			}
		}
	}
}

// The tests that run a binary make build writes in bin/ run with every change to the folder it is built
// from: nothing imports a command, so the import graph does not lead a change there back to them. bin/ is
// not in git, so TestReadersListed does not see these reads.
func TestBinReadersListed(t *testing.T) {
	root := filepath.Join("..", "..")
	makefile, err := os.ReadFile(filepath.Join(root, "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	built := map[string]string{} // bin/<name> -> the folder make build builds it from
	for _, m := range regexp.MustCompile(`(?m)-o bin/(\S+) \./(\S+)$`).FindAllStringSubmatch(string(makefile), -1) {
		built[m[1]] = path.Clean(m[2])
	}
	if built["bobr"] != "cmd/bobr" || built["fakevendor"] == "" {
		t.Fatalf("make build builds %v: check the pattern above against the Makefile's build target", built)
	}
	g, err := loadGraph("go", root)
	if err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile(filepath.Join(root, readersPath))
	if err != nil {
		t.Fatal(err)
	}
	m, err := parseReaders(string(text))
	if err != nil {
		t.Fatalf("%s: %v", readersPath, err)
	}
	files, _ := tracked(t, root)
	names := regexp.MustCompile(`"(?:(?:\.\./)+|\./)?bin/([\w.-]+)"`)
	found := 0
	for _, dir := range sortedKeys(g.tested) {
		tests, err := filepath.Glob(filepath.Join(root, filepath.FromSlash(dir), "*_test.go"))
		if err != nil {
			t.Fatal(err)
		}
		reads := map[string]bool{}
		for _, f := range tests {
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			for _, n := range names.FindAllStringSubmatch(string(b), -1) {
				if built[n[1]] != "" {
					reads[n[1]] = true
				}
			}
		}
		for _, name := range sortedKeys(reads) {
			found++
			from := built[name]
			for _, f := range files {
				if !strings.HasPrefix(f, from+"/") {
					continue
				}
				if all, sel, _ := scope([]string{f}, m, g); !all && !sel.covers(dir, "") {
					t.Errorf("%s runs bin/%s, but a change to %s does not run it: add %s to the %s/ line of %s",
						dir, name, f, dir, from, readersPath)
				}
				break // one file is enough to show it
			}
		}
	}
	if found == 0 {
		t.Error("no test names a binary make build writes: check the pattern above against internal/skilltrial")
	}
}

func checkReader(t *testing.T, g *graph, tests map[string]map[string]bool, line string, r reader) {
	t.Helper()
	if !g.dirs[r.dir] {
		t.Errorf("%s: %s names %s, which holds no Go package", readersPath, line, r.dir)
		return
	}
	if g.tested[r.dir] == nil {
		t.Errorf("%s: %s names %s, which has no tests to run", readersPath, line, r.dir)
	}
	for _, name := range r.tests {
		if !tests[r.dir][name] {
			t.Errorf("%s: %s names %s:%s, and %s has no test function %s", readersPath, line, r.dir, name, r.dir, name)
		}
	}
}

func nonEmpty(s string) []string {
	if s == "" {
		return nil
	}
	return []string{s}
}

// The scan on a small module: each way of naming a path is found, and a name that reads nothing is not.
func TestScanReadsRule(t *testing.T) {
	files := map[string]string{
		"go.mod":           "module example.com/m\n\ngo 1.22\n",
		"docs/cli.md":      "# CLI\n",
		"examples/a.json":  "{}\n",
		"examples/b/c.txt": "c\n",
		"testdata/t.json":  "{}\n",
		"lib/lib.go":       "package lib\n",
		"lib/testdata/x":   "x\n",
		// A test names a file, a folder through a Join, a glob, and a docs page from an unknown root.
		"a/a_test.go": "package a\n\nimport (\n\t\"os\"\n\t\"path/filepath\"\n)\n\n" +
			"func TestFile(t *testing.T) { os.ReadFile(\"../examples/a.json\") }\n\n" +
			"func TestJoin(t *testing.T) { os.ReadFile(filepath.Join(\"..\", \"testdata\", name)) }\n\n" +
			"func TestGlob(t *testing.T) { filepath.Glob(\"../examples/b/*.txt\") }\n\n" +
			"func helper(root string) { os.ReadFile(filepath.Join(root, \"docs\", \"cli.md\")) }\n\n" +
			"func TestOther(t *testing.T) { os.ReadFile(\"../lib/testdata/x\") }\n",
		// Code reads a folder; a URL, a word, a parent alone and a missing file read nothing.
		"x/b/b.go": "package b\n\nvar (\n\tdir = \"../../examples/b\"\n\tu   = \"https://example.com/docs/x\"\n" +
			"\tw   = \"docs\"\n\tup  = \"..\"\n\tup2 = \"../\"\n\tgone = \"../../examples/gone.json\"\n)\n",
		// The repo root, named two ways.
		"c/d/d_test.go": "package d\n\nconst root = \"../..\"\n",
		"e/e_test.go":   "package e\n\nimport \"path/filepath\"\n\nvar r, _ = filepath.Abs(filepath.Join(\"..\"))\n",
		// Its own folder is the package's.
		"f/f_test.go":    "package f\n\nconst p = \"../f/testdata/x\"\n",
		"f/testdata/x":   "x\n",
		"web/web.go":     "package web\n",
		"web/src/app.ts": "app\n",
		// A test builds a command in a folder below its own, and reads its own testdata.
		"g/g_test.go": "package g\n\nimport \"os/exec\"\n\n" +
			"func TestBuild(t *testing.T) { exec.Command(\"go\", \"build\", \"./cmd/tool\").Run(); os.ReadFile(\"./testdata/y\") }\n",
		"g/testdata/y":       "y\n",
		"g/cmd/tool/main.go": "package main\n",
	}
	root := t.TempDir()
	var names []string
	for name, body := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	reads, rootUsers, tests, err := scanReads(root, []string{"a", "c/d", "e", "f", "g", "g/cmd/tool", "lib", "web", "x/b"}, existsIn(names))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range reads {
		got = append(got, fmt.Sprintf("%s %s %s %t", r.dir, r.path, r.test, r.code))
	}
	slices.Sort(got)
	want := []string{
		"a docs/  false",
		"a examples/a.json TestFile false",
		"a examples/b/ TestGlob false",
		"a lib/testdata/x TestOther false",
		"a testdata/ TestJoin false",
		"g g/cmd/tool/ TestBuild false",
		"x/b examples/b/  true",
	}
	if !slices.Equal(got, want) {
		t.Errorf("reads:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if users := sortedKeys(rootUsers); !slices.Equal(users, []string{"c/d", "e"}) {
		t.Errorf("root users %v, want [c/d e]", users)
	}
	if !tests["a"]["TestJoin"] || tests["a"]["helper"] {
		t.Errorf("tests of a: %v", tests["a"])
	}
}
