// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog_test

import (
	"bytes"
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
