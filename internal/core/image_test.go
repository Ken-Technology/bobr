// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"maps"
	"strings"
	"testing"
)

func TestImageFacts(t *testing.T) {
	long := strings.Repeat("9", MaxFactLen+1)
	for _, c := range []struct {
		name          string
		size, quality string
		want          map[string]string
	}{
		{"both set", "1024x1024", "high", map[string]string{"size": "1024x1024", "quality": "high"}},
		{"quality empty", "1024x1024", "", map[string]string{"size": "1024x1024"}},
		{"size empty", "", "low", map[string]string{"quality": "low"}},
		{"a 65-character size is dropped", long, "high", map[string]string{"quality": "high"}},
		{"a 64-character size is kept", long[:MaxFactLen], "", map[string]string{"size": long[:MaxFactLen]}},
		{"a control character is dropped", "1024x1024", "hi\ngh", map[string]string{"size": "1024x1024"}},
		{"neither", "", "", nil},
		{"neither valid", long, "\t", nil},
	} {
		got := ImageFacts(c.size, c.quality)
		if !maps.Equal(got, c.want) || (c.want == nil) != (got == nil) {
			t.Errorf("%s: ImageFacts(%q, %q) = %v, want %v", c.name, c.size, c.quality, got, c.want)
		}
	}
}
