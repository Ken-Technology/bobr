// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog_test

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/catalog"
)

// TestEvalShowLeadsWithTheResult: bobr eval show prints each verdict's sentence right after the run's first line,
// then the lines that kept it from passing, and no info line.
func TestEvalShowLeadsWithTheResult(t *testing.T) {
	show, _, ok := catalog.Find([]string{"eval", "show"})
	if !ok {
		t.Fatal("no command eval show")
	}
	var out bytes.Buffer
	body := `{"id":"r1","kind":"run","suite":"s","status":"done","spent_usd":0,"cap_usd":1,"verdicts":[` +
		`{"candidate":"model:small-2","role":"candidate","result":"undecided","against":"baseline","baseline":"stable","n":4,` +
		`"score":null,"low":null,"high":null,"min_n":6,` +
		`"sentence":"model:small-2 is undecided: only 4 cases were scored by both sides; the gate needs 6.",` +
		`"reasons":[{"code":"code_checks","text":"decided on the code checks","effect":"info"},` +
		`{"code":"too_few_cases","text":"4 cases scored by both sides, fewer than min_n 6","effect":"blocks","count":4,"limit":6}]}]}`
	if err := show.Print(&out, []byte(body)); err != nil {
		t.Fatal(err)
	}
	want := "run r1  kind run  suite s  status done\n" +
		"result: model:small-2 is undecided: only 4 cases were scored by both sides; the gate needs 6.\n" +
		"  why: 4 cases scored by both sides, fewer than min_n 6\n"
	if got := out.String(); !strings.HasPrefix(got, want) || strings.Contains(got, "decided on the code checks") {
		t.Errorf("eval show printed\n%s\nwant it to start with\n%s", got, want)
	}
}

// TestEvalShowVerdictsInOrder: with several verdicts, each result line is followed by its own why lines, a line that
// fails is printed as one that blocks is, and what the run tested comes after the last of them.
func TestEvalShowVerdictsInOrder(t *testing.T) {
	show, _, ok := catalog.Find([]string{"eval", "show"})
	if !ok {
		t.Fatal("no command eval show")
	}
	var out bytes.Buffer
	body := `{"id":"r1","kind":"run","suite":"s","status":"done","spent_usd":0,"cap_usd":1,` +
		`"tested":{"operation":"support.reply","dataset":"gold","cases":6,"split":"holdout","repeats":1},"verdicts":[` +
		`{"candidate":"stable","role":"baseline","result":"undecided","against":"none","n":6,"score":1,"low":0.6,"high":1,"min_n":6,` +
		`"sentence":"stable is the baseline the other candidates are compared with.",` +
		`"reasons":[{"code":"is_baseline","text":"stable is the baseline: the other candidates are compared with it","effect":"info"}]},` +
		`{"candidate":"model:small-2","role":"candidate","result":"failed","against":"baseline","baseline":"stable","n":6,` +
		`"score":0.3,"low":0.1,"high":0.5,"min_n":6,` +
		`"sentence":"model:small-2 failed: 0.700 worse than stable (0.300 vs 1.000; a drop of at most 0.050 is allowed).",` +
		`"reasons":[{"code":"diff","text":"diff -0.700 [-1.000, -0.400] on 6 cases, max_drop 0.050","effect":"fails"},` +
		`{"code":"cost_over","text":"cost per item 0.0031 above max_cost_usd 0.002","effect":"fails"}]}]}`
	if err := show.Print(&out, []byte(body)); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(out.String(), "\n")
	want := []string{
		"run r1  kind run  suite s  status done",
		"result: stable is the baseline the other candidates are compared with.",
		"result: model:small-2 failed: 0.700 worse than stable (0.300 vs 1.000; a drop of at most 0.050 is allowed).",
		"  why: diff -0.700 [-1.000, -0.400] on 6 cases, max_drop 0.050",
		"  why: cost per item 0.0031 above max_cost_usd 0.002",
	}
	if len(lines) <= len(want) || !slices.Equal(lines[:len(want)], want) || !strings.HasPrefix(lines[len(want)], "tested: ") {
		t.Errorf("eval show printed\n%s\nwant it to start with\n%s\nthen the tested line", out.String(), strings.Join(want, "\n"))
	}
}

// TestEvalShowWithoutVerdicts: a run with no verdicts (a calibration run) prints no result line; its first line is
// followed by what came after it before.
func TestEvalShowWithoutVerdicts(t *testing.T) {
	show, _, ok := catalog.Find([]string{"eval", "show"})
	if !ok {
		t.Fatal("no command eval show")
	}
	var out bytes.Buffer
	body := `{"id":"r1","kind":"calibration","suite":"s","status":"done","spent_usd":0,"cap_usd":1,"verdicts":[]}`
	if err := show.Print(&out, []byte(body)); err != nil {
		t.Fatal(err)
	}
	if got, want := out.String(), "run r1  kind calibration  suite s  status done\nspent $0.000000 of $1.000000\nnext: bobr eval results r1\n"; got != want {
		t.Errorf("eval show printed %q, want %q", got, want)
	}
}
