// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bufio"
	"cmp"
	"fmt"
	"io"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	defaultSecs = 30  // what a package missing from the times file counts as
	legSecs     = 240 // the recorded test time that adds a leg to a scoped run
	maxLegs     = 4   // the legs of a complete run, and the most a scoped run gets
	driftShare  = 0.3 // how far off the times file a measured time may be before the report warns
	driftSecs   = 60  // packages under this many seconds are not checked one by one
)

// timesHeader starts the times file, which goplan times prints whole.
const timesHeader = `# The seconds each Go test package took in a complete CI run, and how many processes a slow
# package's tests split across: "<package folder> <seconds> [<processes>]". scripts/goplan reads it to
# share the packages a run tests among its legs; a package missing here counts as 30 s.
#
# Do not edit the times by hand. A complete run (the hourly or a dispatched ci run) prints this file with
# the times it measured in the summary of its go times job, and warns when they drift more than 30% from
# these: refresh it in a pull request by pasting that file over this one. The processes are yours to set.
`

// times is the times file: by package folder, its seconds and, when it splits, its processes.
type times struct {
	secs  map[string]float64
	procs map[string]int
}

func parseTimes(text string) (times, error) {
	t := times{secs: map[string]float64{}, procs: map[string]int{}}
	for i, line := range strings.Split(text, "\n") {
		line, _, _ = strings.Cut(line, "#")
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		if len(f) < 2 || len(f) > 3 {
			return t, fmt.Errorf("line %d: want <package folder> <seconds> [<processes>], got %q", i+1, line)
		}
		secs, err := strconv.ParseFloat(f[1], 64)
		if err != nil || secs < 0 {
			return t, fmt.Errorf("line %d: %q is not a number of seconds", i+1, f[1])
		}
		t.secs[f[0]] = secs
		if len(f) == 3 {
			n, err := strconv.Atoi(f[2])
			if err != nil || n < 1 {
				return t, fmt.Errorf("line %d: %q is not a number of processes", i+1, f[2])
			}
			if n > 1 {
				t.procs[f[0]] = n
			}
		}
	}
	return t, nil
}

// format prints the times file.
func (t times) format() string {
	var b strings.Builder
	b.WriteString(timesHeader)
	for _, dir := range sortedKeys(t.secs) {
		fmt.Fprintf(&b, "%s %d", dir, int(math.Round(t.secs[dir])))
		if n := t.procs[dir]; n > 1 {
			fmt.Fprintf(&b, " %d", n)
		}
		b.WriteString("\n")
	}
	return b.String()
}

func (t times) of(dir string) float64 {
	if s, ok := t.secs[dir]; ok {
		return s
	}
	return defaultSecs
}

// A target is a package a run tests: every test, or the tests named.
type target struct {
	dir   string
	tests []string
}

// parseTarget reads ./<folder> or ./<folder>:<Test>,<Test>, as scope prints them.
func parseTarget(s string) target {
	dir, tests, _ := strings.Cut(s, ":")
	t := target{dir: strings.TrimPrefix(dir, "./")}
	if t.dir == "" {
		t.dir = "."
	}
	if tests != "" {
		t.tests = strings.Split(tests, ",")
	}
	return t
}

// An item is one process of a leg: a package's tests, the tests a target names, or one shard of a package
// that splits.
type item struct {
	dir       string
	tests     []string // the tests a target names, or nil
	shard, of int      // shard (from 1) of of; of is 0 when the item is not a shard
	ms        int64    // its recorded time
}

// items splits the targets into the processes a run starts. A target that names tests counts as at most
// 30 s, its package's time when that is less.
func items(targets []target, t times) []item {
	var out []item
	for _, tg := range targets {
		secs := t.of(tg.dir)
		switch n := t.procs[tg.dir]; {
		case tg.tests != nil:
			out = append(out, item{dir: tg.dir, tests: tg.tests, ms: int64(1000 * min(secs, defaultSecs))})
		case n > 1:
			for k := 1; k <= n; k++ {
				out = append(out, item{dir: tg.dir, shard: k, of: n, ms: int64(1000 * secs / float64(n))})
			}
		default:
			out = append(out, item{dir: tg.dir, ms: int64(1000 * secs)})
		}
	}
	return out
}

// legCount is the legs a scoped run gets: one per 240 s of recorded test time, 1 to 4, and no more than
// its items.
func legCount(its []item) int {
	var ms int64
	for _, it := range its {
		ms += it.ms
	}
	n := int((ms + legSecs*1000 - 1) / (legSecs * 1000))
	return max(1, min(n, maxLegs, len(its)))
}

// assign shares the items among legs: the longest first, each to the leg with the least time so far (the
// first of those on a tie). The order of the items does not change it, so each leg computes the same plan.
func assign(its []item, legs int) [][]item {
	its = slices.Clone(its)
	slices.SortFunc(its, func(a, b item) int {
		if c := cmp.Compare(b.ms, a.ms); c != 0 {
			return c
		}
		return compareItems(a, b)
	})
	out := make([][]item, legs)
	load := make([]int64, legs)
	for _, it := range its {
		i := 0
		for j := range load {
			if load[j] < load[i] {
				i = j
			}
		}
		out[i] = append(out[i], it)
		load[i] += it.ms
	}
	for _, leg := range out {
		slices.SortFunc(leg, compareItems)
	}
	return out
}

func compareItems(a, b item) int {
	if c := strings.Compare(a.dir, b.dir); c != 0 {
		return c
	}
	if c := strings.Compare(strings.Join(a.tests, ","), strings.Join(b.tests, ",")); c != 0 {
		return c
	}
	return a.shard - b.shard
}

// resultLine matches go test's line for a package, and the one go-test.sh prints for each process of a
// package that splits: ok or FAIL, the import path, then its seconds, [i/n] and its seconds, or (cached).
var resultLine = regexp.MustCompile(`^(?:ok  |FAIL|\?   )\t(\S+)\t(?:\[(\d+)/(\d+)\] (\d+)s|([0-9.]+)s|\[no test files\]|(\(cached\)))`)

// measure reads the times of the packages in go-test.sh's output. A package that splits takes the sum of
// its processes' times; one with no test files takes 0. A result go test took from its cache on a runner
// that keeps it has no time: the package keeps the one in file, or stays out when file has none.
func measure(module string, file times, logs ...io.Reader) times {
	t := times{secs: map[string]float64{}, procs: map[string]int{}}
	for _, r := range logs {
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
		for sc.Scan() {
			m := resultLine.FindStringSubmatch(sc.Text())
			if m == nil {
				continue
			}
			dir := strings.TrimPrefix(strings.TrimPrefix(m[1], module), "/")
			if dir == "" {
				dir = "."
			}
			switch {
			case m[2] != "":
				n, _ := strconv.Atoi(m[3])
				s, _ := strconv.ParseFloat(m[4], 64)
				t.secs[dir] += s
				t.procs[dir] = n
			case m[5] != "":
				t.secs[dir], _ = strconv.ParseFloat(m[5], 64)
			case m[6] != "":
				if s, ok := file.secs[dir]; ok {
					t.secs[dir] = s
				}
			default:
				t.secs[dir] = 0
			}
		}
	}
	return t
}

// drift compares measured times with the times file: the totals, and each package that took or should
// take over 60 s. It returns what is more than 30% off, or nothing.
func drift(file, measured times) []string {
	var out []string
	off := func(want, got float64) bool { return math.Abs(got-want) > driftShare*want }
	var fileTotal, total float64
	for _, s := range file.secs {
		fileTotal += s
	}
	for _, s := range measured.secs {
		total += s
	}
	if off(fileTotal, total) {
		out = append(out, fmt.Sprintf("all packages took %.0f s, the times file says %.0f s", total, fileTotal))
	}
	names := sortedKeys(file.secs)
	for _, dir := range sortedKeys(measured.secs) {
		if _, ok := file.secs[dir]; !ok {
			names = append(names, dir)
		}
	}
	slices.Sort(names)
	for _, dir := range names {
		want := file.of(dir)
		got, ran := measured.secs[dir]
		switch {
		case !ran && want > driftSecs:
			out = append(out, fmt.Sprintf("%s did not run, the times file says %.0f s", dir, want))
		case ran && max(got, want) > driftSecs && off(want, got):
			out = append(out, fmt.Sprintf("%s took %.0f s, the times file says %.0f s", dir, got, want))
		}
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
