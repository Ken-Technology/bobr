// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core_test

import (
	"slices"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestMerge(t *testing.T) {
	t1, t2, off := 0.1, 0.7, false
	got := core.MergeSettings(core.Settings{Model: "a", MaxTokens: 10, Temperature: &t1}, core.Settings{Thinking: core.ThinkingLow, Temperature: &t2, Capture: &off})
	if got.Model != "a" || got.MaxTokens != 10 || *got.Temperature != 0.7 || got.Thinking != core.ThinkingLow || *got.Capture {
		t.Fatalf("merged = %+v", got)
	}
	// Vendors: a level that sets them replaces them; a level that changes the model without setting them drops them.
	base := core.Settings{Model: "a", Vendors: []string{"x", "y"}}
	for _, c := range []struct {
		over core.Settings
		want []string
	}{
		{core.Settings{MaxTokens: 5}, []string{"x", "y"}},
		{core.Settings{Model: "a"}, []string{"x", "y"}},
		{core.Settings{Vendors: []string{"y"}}, []string{"y"}},
		{core.Settings{Model: "b"}, nil},
		{core.Settings{Model: "b", Vendors: []string{"z"}}, []string{"z"}},
	} {
		if got := core.MergeSettings(base, c.over).Vendors; !slices.Equal(got, c.want) {
			t.Errorf("MergeSettings(%+v).Vendors = %v, want %v", c.over, got, c.want)
		}
	}
}
