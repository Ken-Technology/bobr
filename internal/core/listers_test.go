// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"slices"
	"testing"
)

// A catalog.list is empty, off or a registered lister's name; any other names no lister, and the problem says
// which listers there are.
func TestCatalogListProblem(t *testing.T) {
	for _, name := range []string{"openai", "anthropic", "openai"} { // a repeat is a no-op
		RegisterLister(name)
	}
	if got := ListerNames(); !slices.Equal(got, []string{"anthropic", "openai"}) {
		t.Fatalf("ListerNames = %v, want anthropic and openai, sorted", got)
	}
	for _, list := range []string{"", "off", "openai", "anthropic"} {
		if p := CatalogListProblem(list); p != "" {
			t.Errorf("list %q: %q, want no problem", list, p)
		}
	}
	if p, want := CatalogListProblem("opnai"), "catalog.list names opnai, which is not a lister; the listers are anthropic, openai, or off"; p != want {
		t.Errorf("list opnai: %q, want %q", p, want)
	}
}
