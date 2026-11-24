// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package textdiff

import (
	"strings"
	"testing"
)

func TestUnified(t *testing.T) {
	if got := Unified("v1", "v2", "same\ntext\n", "same\ntext\n"); got != "" {
		t.Fatalf("equal texts: %q, want \"\"", got)
	}
	got := Unified("support/a@v1", "support/a@v2", "Hello there.\nBe brief.\n", "Hello there.\nBe kind.\n")
	var minus, plus []string
	for line := range strings.SplitSeq(got, "\n") {
		switch {
		case strings.HasPrefix(line, "---"), strings.HasPrefix(line, "+++"):
		case strings.HasPrefix(line, "-"):
			minus = append(minus, line)
		case strings.HasPrefix(line, "+"):
			plus = append(plus, line)
		}
	}
	if len(minus) != 1 || minus[0] != "-Be brief." || len(plus) != 1 || plus[0] != "+Be kind." {
		t.Errorf("diff has - %q and + %q, want one line each:\n%s", minus, plus, got)
	}
	if !strings.Contains(got, "--- support/a@v1\n") || !strings.Contains(got, "+++ support/a@v2\n") {
		t.Errorf("diff does not name both labels:\n%s", got)
	}
	if !strings.Contains(got, " Hello there.\n") {
		t.Errorf("diff has no context line:\n%s", got)
	}
}
