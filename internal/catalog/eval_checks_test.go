// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog_test

import (
	"bytes"
	"regexp"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/catalog"
)

// TestEvalChecksPrints: bobr eval checks prints one row per check, one column per candidate, each cell the passed
// cases of the scored ones with the mean and the grader errors, or - when nothing scored.
func TestEvalChecksPrints(t *testing.T) {
	checks, _, ok := catalog.Find([]string{"eval", "checks"})
	if !ok {
		t.Fatal("no command eval checks")
	}
	req, err := checks.Build(catalog.Values{"run": "r1"})
	if err != nil || req.Method != "GET" || req.Path != "/admin/v1/eval/runs/r1/checks" {
		t.Fatalf("build %+v %v", req, err)
	}
	body := `{"run":"r1","item_pass":0.5,"checks":[
		{"name":"good","kind":"code","sides":[{"candidate":"stable","cases":3,"passed":3,"errors":0,"mean":1},
			{"candidate":"model:large-1","cases":3,"passed":2,"errors":0,"mean":0.6666666666666666}]},
		{"name":"helpful","criterion":"answers","kind":"judge","sides":[{"candidate":"stable","cases":2,"passed":2,"errors":1,"mean":1},
			{"candidate":"model:large-1","cases":0,"passed":0,"errors":0,"mean":null}]}]}`
	var out bytes.Buffer
	if err := checks.Print(&out, []byte(body)); err != nil {
		t.Fatal(err)
	}
	cells := regexp.MustCompile(` {2,}`)
	var got []string
	for _, line := range strings.Split(strings.TrimRight(out.String(), "\n"), "\n") {
		got = append(got, cells.ReplaceAllString(strings.TrimRight(line, " "), " | "))
	}
	want := []string{
		"CHECK | KIND | stable | model:large-1",
		"good | code | 3/3 (mean 1.000) | 2/3 (mean 0.667)",
		"helpful/answers | judge | 2/2 (mean 1.000, 1 grader error) | -",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("eval checks printed\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	out.Reset()
	if err := checks.Print(&out, []byte(`{"run":"r1","item_pass":0.5,"checks":[]}`)); err != nil {
		t.Fatal(err)
	}
	if out.String() != "no check has scored this run yet\n" {
		t.Errorf("no check printed %q", out.String())
	}
}
