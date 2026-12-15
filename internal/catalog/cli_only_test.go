// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import "testing"

// TestKeyCommandsAreCLIOnly checks that the commands that take a key or a secret value stay off MCP, so a key typed
// to an agent does not end up in its transcript, while the secret commands that take no value stay tools.
func TestKeyCommandsAreCLIOnly(t *testing.T) {
	for _, c := range []struct {
		words   []string
		cliOnly bool
	}{
		{[]string{"vendor", "key", "set"}, true},
		{[]string{"vendor", "key", "rotate"}, true},
		{[]string{"secret", "set"}, true},
		{[]string{"secret", "list"}, false},
		{[]string{"secret", "delete"}, false},
	} {
		if got := mustFind(t, c.words...).CLIOnly; got != c.cliOnly {
			t.Errorf("bobr %v: CLIOnly %v, want %v", c.words, got, c.cliOnly)
		}
	}
}
