// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Command goplan plans the Go tests of a CI run. .github/workflows/ci.yml and scripts/go-test.sh run it
// with go run, from the repo root:
//
//	goplan scope -go <go> [-base <rev>] [-head <rev>]
//	    Prints, for $GITHUB_OUTPUT, what a change needs: go_lint, go_build (the legs build bin/ first:
//	    false only for a change to docs/ alone), go_test, go_packages (the packages whose tests it can
//	    reach, as make test takes them in PKG) and go_legs (the legs, a JSON list). With no base, a
//	    complete run: every package, in 4 legs.
//	goplan plan -go <go> [-leg <i>/<n>] [-split '<folder>=<processes> ...'] <package>...
//	    Prints the processes one leg of a run starts, one per line: pkg <import path> (a package, run
//	    with the others in one go test), run <import path> <regexp> (a package's named tests), and
//	    shard <import path> <k> <n> (every nth test of a package that splits, from the kth).
//	goplan times [-summary <file>] <go-test.sh output>...
//	    Prints the times file with the times the output shows, to the summary file (or stdout), and a
//	    go times drift warning when they are more than 30% off scripts/go-times.txt.
//	goplan passed [-workflow ci.yml]
//	    Prints passed=true when another complete run of the workflow (an event of schedule or
//	    workflow_dispatch) already passed on this commit on its first attempt, from GITHUB_* variables.
//
// A change runs the packages whose tests depend, at any depth, on a package it changed: a file in a
// package's folder counts as that package. scripts/go-readers.txt places the files the import graph does
// not (docs/, examples/, testdata/, files a test reads from another package's folder) and names those
// that run every package; any other file outside every package runs every package too.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	readersPath = "scripts/go-readers.txt"
	timesPath   = "scripts/go-times.txt"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: goplan scope | plan | times | passed [flags]")
		os.Exit(2)
	}
	root, err := moduleRoot()
	if err == nil {
		cmd, args := os.Args[1], os.Args[2:]
		switch cmd {
		case "scope":
			err = runScope(root, args, os.Stdout)
		case "plan":
			err = runPlan(root, args, os.Stdout)
		case "times":
			err = runTimes(root, args, os.Stdout)
		case "passed":
			err = runPassed(args, os.Stdout)
		default:
			err = fmt.Errorf("unknown command %q", cmd)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "goplan:", err)
		os.Exit(1)
	}
}

// moduleRoot is the folder holding go.mod, from the working folder up.
func moduleRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("no go.mod in the working folder or above")
		}
		dir = parent
	}
}

func runScope(root string, args []string, w io.Writer) error {
	fs := flag.NewFlagSet("scope", flag.ContinueOnError)
	goBin := fs.String("go", "go", "the go command")
	base := fs.String("base", "", "the commit the change is compared with; none runs every package")
	head := fs.String("head", "HEAD", "the commit of the change")
	if err := fs.Parse(args); err != nil {
		return err
	}
	complete := func(why string) error {
		fmt.Fprintf(os.Stderr, "goplan scope: %s; every package runs\n", why)
		legs := make([]string, maxLegs)
		for i := range legs {
			legs[i] = strconv.Itoa(i + 1)
		}
		_, err := fmt.Fprintf(w, "go_lint=true\ngo_build=true\ngo_test=true\ngo_packages=./...\ngo_legs=[%s]\n", strings.Join(legs, ","))
		return err
	}
	if *base == "" {
		return complete("no base to compare with")
	}
	diff := exec.Command("git", "diff", "-z", "--name-only", "--no-renames", *base, *head)
	diff.Dir = root
	out, err := diff.Output()
	if err != nil {
		return complete(fmt.Sprintf("git diff %s %s failed (%v)", *base, *head, err))
	}
	files := strings.FieldsFunc(string(out), func(r rune) bool { return r == 0 })
	if len(files) == 0 {
		return complete("the diff is empty")
	}
	text, err := os.ReadFile(filepath.Join(root, readersPath))
	if err != nil {
		return complete(err.Error())
	}
	m, err := parseReaders(string(text))
	if err != nil {
		return complete(fmt.Sprintf("%s: %v", readersPath, err))
	}
	g, err := loadGraph(*goBin, root)
	if err != nil {
		return complete(err.Error())
	}
	all, sel, lint := scope(files, m, g)
	if all {
		return complete("the change holds a file the readers file cannot place or that runs every package")
	}
	t, err := readTimes(root)
	if err != nil {
		return complete(err.Error())
	}
	var targets []target
	pkgs := sel.targets()
	for _, p := range pkgs {
		targets = append(targets, parseTarget(p))
	}
	n := 0
	if len(targets) > 0 {
		n = legCount(items(targets, t))
	}
	legs := make([]string, max(n, 1))
	for i := range legs {
		legs[i] = strconv.Itoa(i + 1)
	}
	fmt.Fprintf(os.Stderr, "goplan scope: %d changed files reach %d packages, %d legs\n", len(files), len(pkgs), n)
	_, err = fmt.Fprintf(w, "go_lint=%t\ngo_build=%t\ngo_test=%t\ngo_packages=%s\ngo_legs=[%s]\n",
		lint, needsBuild(files), n > 0, strings.Join(pkgs, " "), strings.Join(legs, ","))
	return err
}

func readTimes(root string) (times, error) {
	text, err := os.ReadFile(filepath.Join(root, timesPath))
	if errors.Is(err, os.ErrNotExist) {
		text, err = nil, nil
	}
	if err != nil {
		return times{}, err
	}
	t, err := parseTimes(string(text))
	if err != nil {
		return t, fmt.Errorf("%s: %w", timesPath, err)
	}
	return t, nil
}

func runPlan(root string, args []string, w io.Writer) error {
	fs := flag.NewFlagSet("plan", flag.ContinueOnError)
	goBin := fs.String("go", "go", "the go command")
	leg := fs.String("leg", "", "the leg, <i>/<n>; none runs every process")
	var split *string // set, even to "", it replaces the processes of the times file
	fs.Func("split", "replaces the processes of the times file: '<folder>=<processes> ...'", func(s string) error {
		split = &s
		return nil
	})
	if err := fs.Parse(args); err != nil {
		return err
	}
	t, err := readTimes(root)
	if err != nil {
		return err
	}
	if split != nil {
		t.procs = map[string]int{}
		for _, s := range strings.Fields(*split) {
			dir, n, _ := strings.Cut(s, "=")
			k, err := strconv.Atoi(n)
			if err != nil || k < 1 {
				return fmt.Errorf("-split: %q is not <folder>=<processes>", s)
			}
			t.procs[dir] = k
		}
	}
	module, err := modulePath(root)
	if err != nil {
		return err
	}
	g := &graph{module: module}
	sel := selection{}
	var patterns []string
	for _, a := range fs.Args() {
		if strings.Contains(a, ":") {
			tg := parseTarget(a)
			sel.add(tg.dir, tg.tests)
		} else {
			patterns = append(patterns, a)
		}
	}
	if len(patterns) > 0 {
		list := exec.Command(*goBin, append([]string{"list", "-f", "{{.ImportPath}}"}, patterns...)...)
		list.Stderr = os.Stderr
		out, err := list.Output()
		if err != nil {
			return fmt.Errorf("go list %s: %w", strings.Join(patterns, " "), err)
		}
		for _, ip := range strings.Fields(string(out)) {
			if dir, ok := g.folder(ip); ok {
				sel.add(dir, nil)
			}
		}
	}
	var targets []target
	for _, p := range sel.targets() {
		targets = append(targets, parseTarget(p))
	}
	its := items(targets, t)
	if *leg != "" {
		i, n, err := parseLeg(*leg)
		if err != nil {
			return err
		}
		its = assign(its, n)[i-1]
		var ms int64
		for _, it := range its {
			ms += it.ms
		}
		fmt.Fprintf(os.Stderr, "goplan plan: leg %d of %d: %d processes, %d s of recorded test time\n", i, n, len(its), ms/1000)
	}
	for _, it := range its {
		ip := g.importPath(it.dir)
		switch {
		case it.tests != nil:
			fmt.Fprintf(w, "run %s ^(%s)$\n", ip, strings.Join(it.tests, "|"))
		case it.of > 0:
			fmt.Fprintf(w, "shard %s %d %d\n", ip, it.shard, it.of)
		default:
			fmt.Fprintf(w, "pkg %s\n", ip)
		}
	}
	return nil
}

func parseLeg(s string) (i, n int, err error) {
	a, b, _ := strings.Cut(s, "/")
	i, err1 := strconv.Atoi(a)
	n, err2 := strconv.Atoi(b)
	if err1 != nil || err2 != nil || n < 1 || i < 1 || i > n {
		return 0, 0, fmt.Errorf("-leg: %q is not <i>/<n> with 1 <= i <= n", s)
	}
	return i, n, nil
}

func runTimes(root string, args []string, w io.Writer) error {
	fs := flag.NewFlagSet("times", flag.ContinueOnError)
	summary := fs.String("summary", "", "the file the report is added to, such as $GITHUB_STEP_SUMMARY; none prints it")
	if err := fs.Parse(args); err != nil {
		return err
	}
	file, err := readTimes(root)
	if err != nil {
		return err
	}
	module, err := modulePath(root)
	if err != nil {
		return err
	}
	var logs []io.Reader
	for _, p := range fs.Args() {
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		logs = append(logs, f)
	}
	measured := measure(module, file, logs...)
	if len(measured.secs) == 0 {
		return errors.New("the output holds no package results")
	}
	// The processes are set by hand in the times file, so the report keeps them.
	for dir, n := range file.procs {
		if _, ok := measured.secs[dir]; ok {
			measured.procs[dir] = n
		}
	}
	found := drift(file, measured)
	if len(found) > 0 {
		fmt.Fprintf(w, "::warning title=go times drift::%s. Refresh %s from the summary of this run's go times job.\n",
			strings.Join(found, "; "), timesPath)
	}
	report := w
	if *summary != "" {
		f, err := os.OpenFile(*summary, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		defer f.Close()
		report = f
	}
	state := "within 30% of " + timesPath
	if len(found) > 0 {
		state = "more than 30% off " + timesPath + ": " + strings.Join(found, "; ")
	}
	_, err = fmt.Fprintf(report, "## Go test times\n\nThe times this run measured are %s. To refresh the file, paste this over it:\n\n```text\n%s```\n",
		state, measured.format())
	return err
}
