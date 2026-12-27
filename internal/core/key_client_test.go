// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"regexp"
	"strings"
	"testing"
)

// ValidKeyClient is written by hand, so it is checked against the pattern the API contract holds.
func TestValidKeyClient(t *testing.T) {
	re := regexp.MustCompile(KeyClientPattern)
	for _, s := range []string{"a", "0", "claude-code", "codex", "openai.sdk", "my_agent-2", strings.Repeat("a", 64),
		"-a", ".a", "_a", "A", "claude code", "claude/code", "é", strings.Repeat("a", 65), "a\n"} {
		if got, want := ValidKeyClient(s), re.MatchString(s); got != want {
			t.Errorf("ValidKeyClient(%q) = %v, the pattern says %v", s, got, want)
		}
	}
	if !ValidKeyClient("") {
		t.Error("no client must be valid")
	}
}
