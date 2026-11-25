// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"fmt"
	"slices"
	"testing"
)

func caseIDs() []string {
	ids := make([]string, 40)
	for i := range ids {
		ids[i] = fmt.Sprintf("c%02d", i+1)
	}
	return ids
}

// Of c01 to c40, exactly six are held out: the example dataset's 34 dev and 6 held-out cases.
func TestCaseSplit(t *testing.T) {
	var holdout []string
	for _, id := range caseIDs() {
		if CaseSplit(id) == SplitHoldout {
			holdout = append(holdout, id)
		} else if CaseSplit(id) != SplitDev {
			t.Fatalf("CaseSplit(%s) = %q", id, CaseSplit(id))
		}
	}
	want := []string{"c09", "c25", "c27", "c28", "c32", "c40"}
	if !slices.Equal(holdout, want) {
		t.Fatalf("held out = %v, want %v", holdout, want)
	}
}

// Of the 34 dev ids, LabelSplit holds out these 19: a labelled example's side does not follow its
// source case's side.
func TestLabelSplit(t *testing.T) {
	var holdout []string
	for _, id := range caseIDs() {
		if CaseSplit(id) != SplitDev {
			continue
		}
		if LabelSplit(id) == SplitHoldout {
			holdout = append(holdout, id)
		}
	}
	want := []string{"c04", "c06", "c07", "c08", "c10", "c12", "c13", "c17", "c18", "c19", "c21", "c22", "c24", "c26", "c29", "c30", "c35", "c36", "c38"}
	if !slices.Equal(holdout, want) {
		t.Fatalf("held out = %v, want %v", holdout, want)
	}
}
