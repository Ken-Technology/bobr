// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package judge

import (
	"slices"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// panelRubric: helpful (nominal, yes or no) and tone (ordinal, poor, fair, good), codes x and y.
var panelRubric = core.RubricSpec{
	Criteria: []core.Criterion{
		{Name: "helpful", Question: "Does it help?", Choices: []core.Choice{{Key: "yes", Score: 1}, {Key: "no", Score: 0}}},
		{Name: "tone", Question: "Is the tone right?", Ordinal: true,
			Choices: []core.Choice{{Key: "poor", Score: 0}, {Key: "fair", Score: 0.5}, {Key: "good", Score: 1}}},
	},
	Codes: []core.Code{{Key: "x"}, {Key: "y"}},
}

// member is a verdict with helpful and tone ("" leaves one out, listed in Missing), its reason
// on helpful, and codes.
func member(helpful, tone, reason string, codes ...string) Verdict {
	v := Verdict{Choices: map[string]string{}, Reasons: map[string]string{}, Codes: codes}
	for _, c := range []struct{ name, key string }{{"helpful", helpful}, {"tone", tone}} {
		if c.key == "" {
			v.Missing = append(v.Missing, c.name)
			continue
		}
		v.Choices[c.name] = c.key
	}
	if reason != "" {
		v.Reasons["helpful"] = reason
	}
	return v
}

// failed is a member whose call failed.
func failed() Verdict { return Verdict{Missing: []string{"helpful", "tone"}} }

func TestReduceMajority(t *testing.T) {
	pv := Reduce(panelRubric, []Verdict{member("no", "good", "r1"), member("yes", "good", "r2"), member("yes", "good", "r3")})
	if pv.Choices["helpful"] != "yes" || !slices.Contains(pv.Split, "helpful") || len(pv.Unscored) != 0 || len(pv.Missing) != 0 {
		t.Fatalf("yes, yes, no: %+v", pv)
	}
	if pv.Reasons["helpful"] != "r2" {
		t.Fatalf("the reason is %q, want the first yes member's r2", pv.Reasons["helpful"])
	}
	pv = Reduce(panelRubric, []Verdict{member("yes", "good", "r1"), member("yes", "good", "r2"), member("yes", "good", "r3")})
	if pv.Choices["helpful"] != "yes" || len(pv.Split) != 0 || pv.Reasons["helpful"] != "r1" {
		t.Fatalf("yes, yes, yes: %+v", pv)
	}
}

func TestReduceNoMajority(t *testing.T) {
	for name, members := range map[string][]Verdict{
		"yes, no":              {member("yes", "good", "r1"), member("no", "good", "r2")},
		"yes, no, and missing": {member("yes", "good", "r1"), member("no", "good", "r2"), member("", "good", "")},
	} {
		pv := Reduce(panelRubric, members)
		if _, ok := pv.Choices["helpful"]; ok || pv.Reasons["helpful"] != "" {
			t.Errorf("%s: helpful has the choice %q and the reason %q, want none", name, pv.Choices["helpful"], pv.Reasons["helpful"])
		}
		if !slices.Equal(pv.Unscored, []string{"helpful"}) || !slices.Equal(pv.Split, []string{"helpful"}) || len(pv.Missing) != 0 {
			t.Errorf("%s: %+v, want helpful unscored and split", name, pv)
		}
	}
}

func TestReduceMedian(t *testing.T) {
	for _, tc := range []struct {
		name    string
		members []Verdict
		want    string
		split   bool
	}{
		{"good, poor, fair", []Verdict{member("yes", "good", ""), member("yes", "poor", ""), member("yes", "fair", "")}, "fair", true},
		{"poor, good", []Verdict{member("yes", "poor", ""), member("yes", "good", "")}, "poor", true},
		{"good alone", []Verdict{member("yes", "", ""), member("yes", "good", ""), failed()}, "good", false},
	} {
		pv := Reduce(panelRubric, tc.members)
		if pv.Choices["tone"] != tc.want || slices.Contains(pv.Split, "tone") != tc.split || slices.Contains(pv.Unscored, "tone") {
			t.Errorf("%s: tone %q, split %v, unscored %v; want %q, split %v", tc.name, pv.Choices["tone"], pv.Split, pv.Unscored, tc.want, tc.split)
		}
	}
}

func TestReduceMissing(t *testing.T) {
	pv := Reduce(panelRubric, []Verdict{member("", "good", ""), member("", "fair", ""), failed()})
	if !slices.Equal(pv.Missing, []string{"helpful"}) || slices.Contains(pv.Split, "helpful") || slices.Contains(pv.Unscored, "helpful") {
		t.Fatalf("%+v, want helpful missing", pv)
	}
	if _, ok := pv.Choices["helpful"]; ok {
		t.Fatalf("helpful has the choice %q", pv.Choices["helpful"])
	}
	if pv.Choices["tone"] != "fair" {
		t.Fatalf("tone %q, want fair", pv.Choices["tone"])
	}
	// A member that lists a criterion in Missing has not answered it, whatever its Choices hold.
	odd := member("yes", "good", "")
	odd.Missing = append(odd.Missing, "helpful")
	if pv := Reduce(panelRubric, []Verdict{odd, failed()}); !slices.Equal(pv.Missing, []string{"helpful"}) {
		t.Fatalf("%+v, want helpful missing", pv)
	}
}

func TestReduceCodes(t *testing.T) {
	pv := Reduce(panelRubric, []Verdict{member("yes", "good", "", "x", "y"), member("yes", "good", "", "x"), member("yes", "good", "")})
	if !slices.Equal(pv.Codes, []string{"x"}) {
		t.Fatalf("codes %v, want x (2 of 3) and not y (1 of 3)", pv.Codes)
	}
	// A member that answered nothing does not count in the half, even with codes.
	nothing := failed()
	nothing.Codes = []string{"y"}
	pv = Reduce(panelRubric, []Verdict{member("yes", "good", "", "x", "y"), member("yes", "good", "", "x"), member("yes", "good", ""), nothing})
	if !slices.Equal(pv.Codes, []string{"x"}) {
		t.Fatalf("codes %v with a member that answered nothing, want x", pv.Codes)
	}
	// Codes come in rubric order.
	pv = Reduce(panelRubric, []Verdict{member("yes", "good", "", "y", "x"), member("yes", "good", "", "y", "x")})
	if !slices.Equal(pv.Codes, []string{"x", "y"}) {
		t.Fatalf("codes %v, want x, y", pv.Codes)
	}
}
