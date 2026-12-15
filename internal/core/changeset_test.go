// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestDefaultChangeSetTitle(t *testing.T) {
	spec := json.RawMessage(`{}`)
	ch := func(kind Kind, before, after json.RawMessage) Change {
		return Change{Kind: kind, Before: before, After: after}
	}
	for _, tc := range []struct {
		want    string
		changes []Change
	}{
		{"Add 3 groups", []Change{ch(KindGroup, nil, spec), ch(KindGroup, nil, spec), ch(KindGroup, nil, spec)}},
		{"Edit 2 operations", []Change{ch(KindOperation, spec, spec), ch(KindOperation, spec, spec)}},
		{"Delete 2 families", []Change{ch(KindFamily, spec, nil), ch(KindFamily, spec, nil)}},
		{"Edit 2 budgets", []Change{ch(KindBudget, nil, spec), ch(KindBudget, spec, spec)}},
		{"Edit 2 prompt labels", []Change{ch(KindPromptLabels, spec, spec), ch(KindPromptLabels, spec, spec)}},
		{"Edit 2 rate limits", []Change{ch(KindRateLimit, spec, spec), ch(KindRateLimit, spec, spec)}},
		{"Edit 2 objects", []Change{ch(KindGroup, spec, spec), ch(KindOperation, spec, spec)}},
	} {
		if got := DefaultChangeSetTitle(tc.changes); got != tc.want {
			t.Errorf("DefaultChangeSetTitle = %q, want %q", got, tc.want)
		}
	}
}

func TestFormerNames(t *testing.T) {
	var none FormerNames
	if _, ok := none.Current(KindOperation, "a"); ok || none.Of(KindOperation, "a") != nil {
		t.Fatal("a nil FormerNames must answer nothing")
	}
	f := FormerNames{KindOperation: {"a": "c", "b": "c"}, KindModel: {"a": "x"}}
	if cur, ok := f.Current(KindOperation, "a"); !ok || cur != "c" {
		t.Fatalf("Current(operation, a) = %q %v, want c true", cur, ok)
	}
	if _, ok := f.Current(KindOperation, "c"); ok {
		t.Fatal("a live name is not a former name")
	}
	if got := f.Of(KindOperation, "c"); !slices.Equal(got, []string{"a", "b"}) {
		t.Fatalf("Of(operation, c) = %v, want [a b]", got)
	}
	if got := f.Of(KindModel, "c"); got != nil {
		t.Fatalf("Of(model, c) = %v, want nil", got)
	}
}
