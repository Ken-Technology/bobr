// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// A reader is a package whose tests read a file: all of its tests, or only the ones named.
type reader struct {
	dir   string   // the package folder, from the module root
	tests []string // nil: every test of the package
}

// An entry is a line of the readers file: a path and what a change to a file under it runs.
type entry struct {
	path    string // a file, or a folder ending in /
	all     bool   // every package
	notPkg  bool   // "-": the file is not part of the package whose folder holds it
	readers []reader
}

// readersFile is the map of the files the Go import graph does not place.
type readersFile struct {
	entries []entry
	always  []reader // the packages that run with every change that runs a Go test
}

// parseReaders reads the readers file: "<path> [all | -] [<package folder>[:<Test>,<Test>...]]..." lines,
// and one "always <package folder>..." line; # starts a comment.
func parseReaders(text string) (*readersFile, error) {
	var m readersFile
	for i, line := range strings.Split(text, "\n") {
		line, _, _ = strings.Cut(line, "#")
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		e := entry{path: f[0]}
		for _, tok := range f[1:] {
			switch {
			case tok == "all":
				e.all = true
			case tok == "-":
				e.notPkg = true
			default:
				dir, tests, _ := strings.Cut(tok, ":")
				r := reader{dir: path.Clean(dir)}
				if tests != "" {
					r.tests = strings.Split(tests, ",")
				}
				e.readers = append(e.readers, r)
			}
		}
		if e.path == "always" {
			m.always = append(m.always, e.readers...)
			continue
		}
		if p := strings.TrimSuffix(e.path, "/"); p != path.Clean(p) || p == "." || p == ".." || strings.HasPrefix(p, "../") || path.IsAbs(p) {
			return nil, fmt.Errorf("line %d: %q is not a path from the repo root", i+1, e.path)
		}
		if e.all && (e.notPkg || len(e.readers) > 0) {
			return nil, fmt.Errorf("line %d: all runs every package, so it takes no other word", i+1)
		}
		m.entries = append(m.entries, e)
	}
	return &m, nil
}

// lookup returns the entries whose path is f or a folder holding it.
func (m *readersFile) lookup(f string) []*entry {
	var out []*entry
	for i := range m.entries {
		if e := &m.entries[i]; e.path == f || strings.HasSuffix(e.path, "/") && strings.HasPrefix(f, e.path) {
			out = append(out, e)
		}
	}
	return out
}

// A graph is the module's packages and what each one's tests depend on.
type graph struct {
	module string
	dirs   map[string]bool            // the package folders, from the module root
	tested map[string]map[string]bool // a package folder with tests -> the folders its test binary depends on
}

// loadGraph lists the module's packages with go list, each with the packages its test binary depends on,
// test-only imports included.
func loadGraph(goBin, root string) (*graph, error) {
	cmd := exec.Command(goBin, "list", "-test", "-json=ImportPath,Dir,Deps", "./...")
	cmd.Dir = root
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list: %w", err)
	}
	module, err := modulePath(root)
	if err != nil {
		return nil, err
	}
	g := &graph{module: module, dirs: map[string]bool{}, tested: map[string]map[string]bool{}}
	dec := json.NewDecoder(strings.NewReader(string(out)))
	for {
		var p struct {
			ImportPath string
			Deps       []string
		}
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, err
		}
		switch {
		case strings.Contains(p.ImportPath, " ["): // a package as a test binary recompiles it
		case strings.HasSuffix(p.ImportPath, ".test"): // a test binary
			deps := map[string]bool{}
			for _, d := range p.Deps {
				d, _, _ = strings.Cut(d, " [")
				if dir, ok := g.folder(d); ok {
					deps[dir] = true
				}
			}
			if dir, ok := g.folder(strings.TrimSuffix(p.ImportPath, ".test")); ok {
				deps[dir] = true
				g.tested[dir] = deps
			}
		default:
			if dir, ok := g.folder(p.ImportPath); ok {
				g.dirs[dir] = true
			}
		}
	}
	return g, nil
}

// folder returns the folder of a package of the module, from the module root.
func (g *graph) folder(importPath string) (string, bool) {
	if importPath == g.module {
		return ".", true
	}
	dir, ok := strings.CutPrefix(importPath, g.module+"/")
	return dir, ok
}

func (g *graph) importPath(dir string) string {
	if dir == "." {
		return g.module
	}
	return g.module + "/" + dir
}

// pkgOf returns the folder of the package whose folder holds f, the nearest one up, or "".
func (g *graph) pkgOf(f string) string {
	for d := path.Dir(f); ; d = path.Dir(d) {
		if g.dirs[d] {
			return d
		}
		if d == "." {
			return ""
		}
	}
}

// dependents returns the package in folder dir and every package whose tests depend on it.
func (g *graph) dependents(dir string) []string {
	out := []string{dir}
	for p, deps := range g.tested {
		if p != dir && deps[dir] {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return out
}

// A selection is the packages a change runs, by folder: nil runs every test of the package, else the tests
// named.
type selection map[string]map[string]bool

func (s selection) add(dir string, tests []string) {
	have, ok := s[dir]
	switch {
	case ok && have == nil: // every test already
	case tests == nil:
		s[dir] = nil
	default:
		if have == nil {
			have = map[string]bool{}
			s[dir] = have
		}
		for _, t := range tests {
			have[t] = true
		}
	}
}

// covers reports whether the selection runs the test (every test when test is "") of the package in dir.
func (s selection) covers(dir, test string) bool {
	have, ok := s[dir]
	return ok && (have == nil || test != "" && have[test])
}

// place returns what a change to file f runs: every package (all), or the packages it adds to sel; and
// whether the change can reach the build, so the lint job runs.
//
// Each entry whose path holds f adds its readers. A .go file, and any other file in a package's folder
// unless an entry that holds it says "-", is part of that package, so the package runs with every package
// whose tests depend on it. A file outside every package folder that no entry holds runs every package, as
// does one an entry with all holds.
func place(f string, m *readersFile, g *graph, sel selection) (all, lint bool) {
	es := m.lookup(f)
	notPkg := false
	for _, e := range es {
		if e.all {
			return true, true
		}
		notPkg = notPkg || e.notPkg
	}
	pkg := g.pkgOf(f)
	if pkg == "" && len(es) == 0 {
		return true, true
	}
	if pkg != "" && (!notPkg || strings.HasSuffix(f, ".go")) {
		for _, d := range g.dependents(pkg) {
			sel.add(d, nil)
		}
		lint = true
	}
	for _, e := range es {
		for _, r := range e.readers {
			sel.add(r.dir, r.tests)
		}
	}
	return false, lint
}

// scope returns what a change to files runs: every package (all), or a selection, which also holds the
// packages that always run when it is not empty; and whether the lint job runs.
func scope(files []string, m *readersFile, g *graph) (all bool, sel selection, lint bool) {
	sel = selection{}
	for _, f := range files {
		a, l := place(f, m, g, sel)
		if a {
			return true, nil, true
		}
		lint = lint || l
	}
	if len(sel) > 0 {
		for _, r := range m.always {
			sel.add(r.dir, r.tests)
		}
	}
	return false, sel, lint
}

// needsBuild reports whether the go test legs build bin/ (make build) before their tests: for every change
// but one to docs/ alone. Some readers of a file outside the import graph run bin/bobr and skip without it,
// such as the skill trials an example under examples/demo/ runs; the readers of docs/ need no binary.
func needsBuild(files []string) bool {
	for _, f := range files {
		if !strings.HasPrefix(f, "docs/") {
			return true
		}
	}
	return len(files) == 0
}

// targets returns the selection as go-test.sh takes its packages: ./<folder>, or ./<folder>:<Test>,<Test>
// for some of a package's tests, sorted.
func (s selection) targets() []string {
	var out []string
	for dir, tests := range s {
		t := "./" + dir
		if dir == "." {
			t = "."
		}
		if tests != nil {
			names := make([]string, 0, len(tests))
			for n := range tests {
				names = append(names, n)
			}
			slices.Sort(names)
			t += ":" + strings.Join(names, ",")
		}
		out = append(out, t)
	}
	slices.Sort(out)
	return out
}

// modulePath reads the module line of root/go.mod.
func modulePath(root string) (string, error) {
	f, err := os.Open(filepath.Join(root, "go.mod"))
	if err != nil {
		return "", err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if m, ok := strings.CutPrefix(strings.TrimSpace(sc.Text()), "module "); ok {
			return strings.Trim(strings.TrimSpace(m), `"`), nil
		}
	}
	return "", fmt.Errorf("%s/go.mod: no module line", root)
}
