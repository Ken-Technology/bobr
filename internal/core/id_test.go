// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"strings"
	"testing"
)

func TestValidID(t *testing.T) {
	id := NewID()
	tests := []struct {
		s    string
		want bool
	}{
		{id, true},
		{strings.ToUpper(id), true},
		{"0190c3d4-5e6f-7a8b-9c0d-1e2f3a4b5c6d", true},
		{"", false},
		{id[:35], false},  // 35 characters
		{id + "0", false}, // 37 characters
		{id[:8] + id[9:10] + "-" + id[10:], false},      // a dash moved
		{"0190c3d4-5e6f-7a8b-9c0d-1e2f3a4b5c6g", false}, // a g
		{"0190c3d45e6f7a8b9c0d1e2f3a4b5c6d0000", false}, // no dashes
		{"0190c3d4-5e6f-7a8b-9c0d-1e2f3a4b5cé", false},  // a non-ASCII character
	}
	for _, tc := range tests {
		if got := ValidID(tc.s); got != tc.want {
			t.Errorf("ValidID(%q) = %v, want %v", tc.s, got, tc.want)
		}
	}
}
