// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func targetsOf(s ...string) []target {
	var out []target
	for _, x := range s {
		out = append(out, parseTarget(x))
	}
	return out
}

func describe(its []item) []string {
	var out []string
	for _, it := range its {
		s := it.dir
		switch {
		case it.tests != nil:
			s += ":" + strings.Join(it.tests, ",")
		case it.of > 0:
			s += fmt.Sprintf("[%d/%d]", it.shard, it.of)
		}
		out = append(out, fmt.Sprintf("%s=%d", s, it.ms/1000))
	}
	return out
}

func TestItems(t *testing.T) {
	tm, err := parseTimes("# times\napi 400 4\nstore 100 2\nleaf 12\nnotests 0\n")
	if err != nil {
		t.Fatal(err)
	}
	got := describe(items(targetsOf("./api", "./store", "./leaf", "./new", "./notests", "./api:TestX,TestY", "./leaf:TestZ"), tm))
	want := []string{"api[1/4]=100", "api[2/4]=100", "api[3/4]=100", "api[4/4]=100", "store[1/2]=50", "store[2/2]=50",
		"leaf=12", "new=30", "notests=0", "api:TestX,TestY=30", "leaf:TestZ=12"}
	if !slices.Equal(got, want) {
		t.Errorf("items %v\nwant %v", got, want)
	}
}

func TestLegCount(t *testing.T) {
	tm, _ := parseTimes("a 44\nb 200\nc 1000\nd 5000 4\n")
	for _, tc := range []struct {
		targets []string
		want    int
	}{
		{[]string{"./a"}, 1},               // a leaf package
		{[]string{"./a", "./b"}, 2},        // 244 s
		{[]string{"./c"}, 1},               // one process cannot be shared
		{[]string{"./a", "./c"}, 2},        // 1044 s, but two processes
		{[]string{"./a", "./b", "./c"}, 3}, // 1244 s, three processes
		{[]string{"./d"}, 4},               // 5000 s in four processes
		{[]string{"./a", "./b", "./d"}, 4}, // never more than 4
		{[]string{"./new"}, 1},             // 30 s
		{[]string{"./c:TestX", "./a"}, 1},  // a named test counts as 30 s
		{[]string{"./x", "./y", "./z"}, 1}, // 90 s
		{[]string{"./b", "./c:TestX"}, 1},  // 230 s
		{[]string{"./b", "./c:TestX", "./y"}, 2},
	} {
		if got := legCount(items(targetsOf(tc.targets...), tm)); got != tc.want {
			t.Errorf("%v: %d legs, want %d", tc.targets, got, tc.want)
		}
	}
}

// Every item lands in exactly one leg, the legs are balanced longest first, and the plan does not depend
// on the order the items come in, so every leg computes the same one.
func TestAssign(t *testing.T) {
	tm, _ := parseTimes("api 1600 4\nstore 900 2\nbatch 450\ncli 400\neval 380\ntraces 230\nmodelcat 220\nsmall 10\n")
	its := items(targetsOf("./api", "./store", "./batch", "./cli", "./eval", "./traces", "./modelcat", "./small", "./new"), tm)
	legs := assign(its, 4)
	var all []string
	var loads []int64
	for _, leg := range legs {
		var ms int64
		for _, it := range leg {
			ms += it.ms
		}
		loads = append(loads, ms/1000)
		all = append(all, describe(leg)...)
	}
	want := describe(its)
	slices.Sort(all)
	slices.Sort(want)
	if !slices.Equal(all, want) {
		t.Errorf("the legs hold %v\nwant each of %v once", all, want)
	}
	if lo, hi := slices.Min(loads), slices.Max(loads); hi-lo > 450 {
		t.Errorf("leg loads %v: the longest item is 450 s, so no two legs should differ by more", loads)
	}
	for range 20 {
		shuffled := slices.Clone(its)
		rand.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
		again := assign(shuffled, 4)
		for i := range legs {
			if !slices.Equal(describe(again[i]), describe(legs[i])) {
				t.Fatalf("leg %d is %v from one order and %v from another", i+1, describe(legs[i]), describe(again[i]))
			}
		}
	}
	// One leg holds everything.
	if one := assign(its, 1); len(one[0]) != len(its) {
		t.Errorf("one leg holds %d of %d items", len(one[0]), len(its))
	}
}

func TestParseTimes(t *testing.T) {
	for _, bad := range []string{"a\n", "a b\n", "a 1 2 3\n", "a -1\n", "a 1 0\n", "a 1 x\n"} {
		if _, err := parseTimes(bad); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
	tm, err := parseTimes("a 1.5\nb 30 1\nc 90 3\n")
	if err != nil {
		t.Fatal(err)
	}
	if tm.secs["a"] != 1.5 || tm.procs["b"] != 0 || tm.procs["c"] != 3 || tm.of("d") != defaultSecs {
		t.Errorf("times %+v", tm)
	}
	again, err := parseTimes(tm.format())
	if err != nil || again.format() != tm.format() {
		t.Errorf("format does not parse back (%v):\n%s", err, tm.format())
	}
}

// The times file in the repo parses and names only packages that exist.
func TestTimesFile(t *testing.T) {
	text, err := os.ReadFile(filepath.Join("..", "..", timesPath))
	if err != nil {
		t.Fatal(err)
	}
	tm, err := parseTimes(string(text))
	if err != nil {
		t.Fatalf("%s: %v", timesPath, err)
	}
	if !strings.HasPrefix(string(text), timesHeader) {
		t.Errorf("%s does not start with the header goplan times prints", timesPath)
	}
	for dir := range tm.secs {
		if files, _ := filepath.Glob(filepath.Join("..", "..", filepath.FromSlash(dir), "*.go")); len(files) == 0 {
			t.Errorf("%s names %s, which holds no Go package", timesPath, dir)
		}
	}
}

const testLog = "ok  \texample.com/m/api\t[1/2] 30s\n" +
	"--- FAIL: TestX (1.00s)\n" +
	"FAIL\texample.com/m/api\t[2/2] 34s\n" +
	"ok  \texample.com/m/store\t12.345s\n" +
	"?   \texample.com/m/cmd/tool\t[no test files]\n" +
	"ok  \texample.com/m/cached\t(cached)\n" +
	"ok  \texample.com/m/newcached\t(cached)\n" +
	"FAIL\texample.com/m/leaf\t2.100s\n" +
	"FAIL\texample.com/m/broken [build failed]\n"

func TestMeasure(t *testing.T) {
	// A cached result has no time: the package keeps the file's, or stays out when the file has none.
	file, _ := parseTimes("cached 7\nstore 99\n")
	got := measure("example.com/m", file, strings.NewReader(testLog))
	want := "api 64 2\ncached 7\ncmd/tool 0\nleaf 2\nstore 12\n"
	if f := strings.TrimPrefix(got.format(), timesHeader); f != want {
		t.Errorf("measured:\n%s\nwant:\n%s", f, want)
	}
}

func TestDrift(t *testing.T) {
	file, _ := parseTimes("api 1000 4\nstore 100\nleaf 50\ngone 90\n")
	for _, tc := range []struct {
		name     string
		measured string
		want     []string
	}{
		{"within 30%", "api 1200 4\nstore 75\nleaf 20\ngone 90\n", nil},
		{"a slow package grew", "api 1350 4\nstore 100\nleaf 50\ngone 90\n", []string{"api took 1350 s, the times file says 1000 s"}},
		{"a small package moved", "api 1000 4\nstore 100\nleaf 10\ngone 90\n", nil},
		{"a package crossed 60 s", "api 1000 4\nstore 100\nleaf 80\ngone 90\n", []string{"leaf took 80 s, the times file says 50 s"}},
		{"a new slow package", "api 1000 4\nstore 100\nleaf 50\ngone 90\nnew 200\n", []string{"new took 200 s, the times file says 30 s"}},
		{"a package that did not run", "api 1000 4\nstore 100\nleaf 50\n", []string{"gone did not run, the times file says 90 s"}},
		{"the total", "api 600 4\nstore 60\nleaf 50\ngone 60\n", []string{
			"all packages took 770 s, the times file says 1240 s", "api took 600 s, the times file says 1000 s",
			"gone took 60 s, the times file says 90 s", "store took 60 s, the times file says 100 s"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, err := parseTimes(tc.measured)
			if err != nil {
				t.Fatal(err)
			}
			if got := drift(file, m); !slices.Equal(got, tc.want) {
				t.Errorf("drift %q, want %q", got, tc.want)
			}
		})
	}
}
