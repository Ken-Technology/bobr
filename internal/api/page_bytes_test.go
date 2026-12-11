// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"strings"
	"testing"
)

// fitPage keeps items while their JSON fits the budget, counting '<' as the six bytes of its escape, and always the
// first.
func TestFitPage(t *testing.T) {
	ten := strings.Repeat("x", 8)  // "xxxxxxxx" is 10 bytes of JSON
	tags := strings.Repeat("<", 8) // 8 escapes of six bytes and the quotes: 50 bytes
	for _, c := range []struct {
		items  []string
		budget int
		want   int
	}{
		{nil, 10, 0},
		{[]string{ten, ten, ten}, 30, 3},
		{[]string{ten, ten, ten}, 29, 2},
		{[]string{ten, ten, ten}, 0, 1},
		{[]string{tags, ten}, 50, 1},
		{[]string{ten, tags}, 59, 1},
		{[]string{ten, tags}, 60, 2},
	} {
		if got := fitPage(c.items, c.budget); got != c.want {
			t.Errorf("fitPage(%d items, %d) = %d, want %d", len(c.items), c.budget, got, c.want)
		}
	}
}
