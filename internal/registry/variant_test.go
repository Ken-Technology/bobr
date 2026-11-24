// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package registry_test

import (
	"fmt"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// units is u0001 to u2000.
func units() []string {
	out := make([]string, 2000)
	for i := range out {
		out[i] = fmt.Sprintf("u%04d", i+1)
	}
	return out
}

func split(a, b int) []core.Variant {
	return []core.Variant{{Name: core.DefaultVariant, Weight: a}, {Name: "concise", Weight: b}}
}

// TestPickVariantSaltMatters: the salt is a parameter. Two salts draw independently, so they agree on about half
// the units by chance; one salt twice agrees on every unit.
func TestPickVariantSaltMatters(t *testing.T) {
	vs := split(50, 50)
	same, again := 0, 0
	for _, u := range units() {
		a := registry.PickVariant("support.draft", vs, u)
		if a.Name == registry.PickVariant("draft-concise", vs, u).Name {
			same++
		}
		if a.Name == registry.PickVariant("support.draft", vs, u).Name {
			again++
		}
	}
	if same != 975 {
		t.Errorf("salts support.draft and draft-concise agree on %d of 2000 units, want 975", same)
	}
	if again != 2000 {
		t.Errorf("salt support.draft twice agrees on %d of 2000 units, want 2000", again)
	}
}

// TestPickVariantRampMovesOnlyIn: raising concise from 10 to 50 moves units only into concise.
func TestPickVariantRampMovesOnlyIn(t *testing.T) {
	before, after := split(90, 10), split(50, 50)
	in, kept := 0, 0
	for _, u := range units() {
		if registry.PickVariant("support.draft", before, u).Name != "concise" {
			continue
		}
		in++
		if registry.PickVariant("support.draft", after, u).Name == "concise" {
			kept++
		}
	}
	if in == 0 || kept != in {
		t.Errorf("%d units in concise at 90/10, %d of them still there at 50/50", in, kept)
	}
}

// TestStableVariant: the default variant while it has weight, else the first with the highest weight.
func TestStableVariant(t *testing.T) {
	if v := registry.StableVariant(nil); v.Name != core.DefaultVariant {
		t.Errorf("no variants: %+v", v)
	}
	if v := registry.StableVariant(split(10, 90)); v.Name != core.DefaultVariant {
		t.Errorf("default at 10: %+v", v)
	}
	if v := registry.StableVariant(split(0, 90)); v.Name != "concise" {
		t.Errorf("default at 0: %+v", v)
	}
	if v := registry.PickVariant("op", nil, "u1"); v.Name != core.DefaultVariant {
		t.Errorf("no variants: %+v", v)
	}
}
