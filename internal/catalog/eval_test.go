// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/catalog"
)

// TestEvalCostsPrintSubCent: bobr eval results and eval show print a sub-cent cost with 6 places, as bobr calls list
// does, not as $0.0000.
func TestEvalCostsPrintSubCent(t *testing.T) {
	results, _, ok := catalog.Find([]string{"eval", "results"})
	if !ok {
		t.Fatal("no command eval results")
	}
	var out bytes.Buffer
	if err := results.Print(&out, []byte(`{"results":[{"case_id":"c01","candidate":"variant:default","repeat":0,"status":"ok",`+
		`"state":"pass","score":1,"cost_usd":0.000022}]}`)); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 || !strings.HasSuffix(lines[1], " $0.000022") {
		t.Errorf("eval results printed %q, want the item's cost as $0.000022", out.String())
	}

	show, _, ok := catalog.Find([]string{"eval", "show"})
	if !ok {
		t.Fatal("no command eval show")
	}
	out.Reset()
	if err := show.Print(&out, []byte(`{"id":"r1","kind":"run","suite":"s","status":"done","spent_usd":0.000748,"cap_usd":5,`+
		`"summary":{"candidates":[{"candidate":"variant:default","n":34,"scored":34,"cost_usd":0.000748}]}}`)); err != nil {
		t.Fatal(err)
	}
	if s := out.String(); !strings.Contains(s, "  $0.000748\n") || !strings.Contains(s, "spent $0.000748 of $5.000000\n") {
		t.Errorf("eval show printed %q, want the candidate's cost and the spend with 6 places", s)
	}
}

// TestEvalShowReadsDetail: bobr eval show reads an EvalRunDetail; with no tested and no verdicts it prints as before.
func TestEvalShowReadsDetail(t *testing.T) {
	show, _, ok := catalog.Find([]string{"eval", "show"})
	if !ok {
		t.Fatal("no command eval show")
	}
	var out bytes.Buffer
	if err := show.Print(&out, []byte(`{"id":"r1","kind":"run","suite":"s","status":"done","spent_usd":0,"cap_usd":1,`+
		`"candidates":[{"kind":"variant","raw":"variant:default","ran":{"source":"gateway","model":"small-1"}}]}`)); err != nil {
		t.Fatal(err)
	}
	if want := "run r1  kind run  suite s  status done\nspent $0.000000 of $1.000000\nnext: bobr eval results r1\n"; out.String() != want {
		t.Errorf("eval show printed %q, want %q", out.String(), want)
	}
}
