// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package scripts

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// goTestRepo makes a module that holds go-test.sh, goplan and the packages a test runs it on: fine passes,
// broken always fails, flaky fails the first time it runs (it leaves a mark in $FLAKY_MARK), split, whose
// tests the times file splits across two processes, holds a flaky test too, and racy has a data race the
// first time it runs.
func goTestRepo(t *testing.T, times string) string {
	t.Helper()
	files := map[string]string{
		"go.mod":               "module example.com/m\n\ngo 1.22\n",
		"scripts/go-times.txt": times,
		"fine/fine_test.go":    "package fine\n\nimport \"testing\"\n\nfunc TestFine(t *testing.T) {}\n",
		"broken/broken_test.go": "package broken\n\nimport \"testing\"\n\n" +
			"func TestBroken(t *testing.T) { t.Fatal(\"always\") }\n\nfunc TestFine(t *testing.T) {}\n",
		"flaky/flaky_test.go": "package flaky\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\n" +
			"func TestFlaky(t *testing.T) {\n\tif err := os.Mkdir(os.Getenv(\"FLAKY_MARK\")+\"/flaky\", 0o755); err == nil {\n" +
			"\t\tt.Fatal(\"the first run fails\")\n\t}\n}\n\nfunc TestFine(t *testing.T) {}\n",
		"split/split_test.go": "package split\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\n" +
			"func TestA(t *testing.T) {}\nfunc TestB(t *testing.T) {}\nfunc TestC(t *testing.T) {}\n" +
			"func TestD(t *testing.T) {\n\tif os.Getenv(\"FLAKY_MARK\") == \"\" {\n\t\treturn\n\t}\n" +
			"\tif err := os.Mkdir(os.Getenv(\"FLAKY_MARK\")+\"/split\", 0o755); err == nil {\n" +
			"\t\tt.Fatal(\"the first run fails\")\n\t}\n}\n",
		"racy/racy_test.go": "package racy\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\n" +
			"func TestRace(t *testing.T) {\n\tif err := os.Mkdir(os.Getenv(\"FLAKY_MARK\")+\"/racy\", 0o755); err != nil {\n" +
			"\t\treturn\n\t}\n\tx := 0\n\tdone := make(chan bool)\n\tgo func() { x = 1; done <- true }()\n" +
			"\tx = 2\n\t<-done\n\t_ = x\n}\n",
	}
	goplan, err := filepath.Glob("goplan/*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range goplan {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		files["scripts/"+filepath.ToSlash(f)] = string(b)
	}
	return repo(t, files, "go-test.sh")
}

// goTest runs go-test.sh from the module root on the packages, with the environment plus env.
func goTest(t *testing.T, root string, pkgs []string, env ...string) (string, int) {
	t.Helper()
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go command on PATH")
	}
	cmd := exec.Command("sh", append([]string{filepath.Join(root, "scripts", "go-test.sh"), goBin}, pkgs...)...)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), append([]string{"GOFLAGS=", "GOWORK=off", "GOPROXY=off", "LEG=", "RETRY=", "FRESH=",
		"FLAKY_MARK=" + t.TempDir()}, env...)...)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return string(out), 0
	case errors.As(err, &exit):
		return string(out), exit.ExitCode()
	}
	t.Fatalf("go-test.sh: %v", err)
	return "", 0
}

// On a pull request (RETRY=1) a test that fails once and passes on its rerun leaves the run green with a
// flaky warning that names it; without RETRY, as on a complete run, the same failure fails the run.
func TestGoTestRetry(t *testing.T) {
	if testing.Short() {
		t.Skip("builds test binaries with -race")
	}
	const times = "fine 1\nflaky 1\nbroken 1\nsplit 40 2\n"
	for _, tc := range []struct {
		name  string
		pkgs  []string
		retry bool
		code  int
		want  []string // lines in the output
		never string   // a part of no line
	}{
		{"a flaky test on a pull request", []string{"./fine", "./flaky"}, true, 0, []string{
			"--- FAIL: TestFlaky",
			"::warning title=flaky::example.com/m/flaky TestFlaky failed once and passed on its retry",
		}, "failed again"},
		{"a flaky test on a complete run", []string{"./fine", "./flaky"}, false, 1, []string{
			"--- FAIL: TestFlaky", "FAIL\texample.com/m/flaky\t",
		}, "::warning"},
		{"a broken test on a pull request", []string{"./broken"}, true, 1, []string{
			"--- FAIL: TestBroken",
			"FAIL\texample.com/m/broken\tTestBroken failed again on its retry",
		}, "::warning"},
		{"a flaky test in a split package", []string{"./split"}, true, 0, []string{
			"--- FAIL: TestD", "FAIL\texample.com/m/split\t[1/2] ",
			"::warning title=flaky::example.com/m/split TestD failed once and passed on its retry",
		}, "failed again"},
		{"a flaky test named alone", []string{"./flaky:TestFlaky"}, true, 0, []string{
			"::warning title=flaky::example.com/m/flaky TestFlaky failed once and passed on its retry",
		}, "TestFine"},
		// The race detector found a real bug, even when a rerun would not hit it again.
		{"a data race on a pull request", []string{"./fine", "./racy"}, true, 1, []string{
			"WARNING: DATA RACE", "--- FAIL: TestRace", "so none is retried",
		}, "::warning"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := goTestRepo(t, times)
			retry := "RETRY="
			if tc.retry {
				retry = "RETRY=1"
			}
			out, code := goTest(t, root, tc.pkgs, retry)
			if code != tc.code {
				t.Errorf("exit %d, want %d", code, tc.code)
			}
			for _, w := range tc.want {
				if !strings.Contains(out, w) {
					t.Errorf("no %q in the output", w)
				}
			}
			if strings.Contains(out, tc.never) {
				t.Errorf("%q in the output", tc.never)
			}
			if t.Failed() {
				t.Logf("output:\n%s", out)
			}
		})
	}
}

// A complete run (FRESH=1) runs every test again: a second run of the same packages with nothing changed
// is not served from the go test cache, as it is without FRESH. ./fine runs in the go test of whole
// packages, ./broken:TestFine in a go test of its own.
func TestGoTestFresh(t *testing.T) {
	if testing.Short() {
		t.Skip("builds test binaries with -race")
	}
	root := goTestRepo(t, "fine 1\nbroken 1\n")
	cached := regexp.MustCompile(`(?m)^ok  \t\S+\t\(cached\)`)
	for _, tc := range []struct {
		fresh  string
		cached int // the second run's packages served from the cache
	}{
		{"FRESH=", 2},
		{"FRESH=1", 0},
	} {
		t.Run(tc.fresh, func(t *testing.T) {
			var out string
			for range 2 {
				var code int
				out, code = goTest(t, root, []string{"./fine", "./broken:TestFine"}, tc.fresh)
				if code != 0 {
					t.Fatalf("exit %d; output:\n%s", code, out)
				}
			}
			if got := len(cached.FindAllString(out, -1)); got != tc.cached {
				t.Errorf("second run: %d packages cached, want %d; output:\n%s", got, tc.cached, out)
			}
		})
	}
}

// Two legs given the same packages run each package, and each process of a split package, exactly once
// between them.
func TestGoTestLegs(t *testing.T) {
	if testing.Short() {
		t.Skip("builds test binaries with -race")
	}
	root := goTestRepo(t, "fine 100\nflaky 50\nbroken 20\nsplit 120 2\n")
	ok := regexp.MustCompile(`(?m)^ok  \t(\S+)\t(\[\d+/\d+\])?`)
	var ran []string
	for _, leg := range []string{"1/2", "2/2"} {
		// broken fails in whichever leg has it; this test counts what ran, not what passed.
		out, _ := goTest(t, root, []string{"./fine", "./flaky", "./split"}, "LEG="+leg, "FLAKY_MARK=")
		var here []string
		for _, m := range ok.FindAllStringSubmatch(out, -1) {
			here = append(here, strings.TrimSpace(m[1]+" "+m[2]))
		}
		if len(here) == 0 {
			t.Errorf("leg %s ran nothing; output:\n%s", leg, out)
		}
		t.Logf("leg %s ran %v", leg, here)
		ran = append(ran, here...)
	}
	slices.Sort(ran)
	want := []string{"example.com/m/flaky", "example.com/m/fine", "example.com/m/split [1/2]", "example.com/m/split [2/2]"}
	slices.Sort(want)
	if !slices.Equal(ran, want) {
		t.Errorf("the legs ran %v, want each of %v once", ran, want)
	}
}
