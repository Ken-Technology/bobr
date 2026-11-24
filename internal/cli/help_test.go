// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"testing"

	"github.com/Ken-Technology/bobr/internal/catalog"
)

// TestCatalogHelpMarksCLIOnly checks that help --json lists a CLI-only catalog command with mcp false.
func TestCatalogHelpMarksCLIOnly(t *testing.T) {
	c := catalog.Command{Path: []string{"thing", "open"}, Summary: "s", CLIOnly: true}
	if hc := catalogHelp(c); hc.MCP {
		t.Errorf("a CLI-only command: mcp %v, want false", hc.MCP)
	}
	c.CLIOnly = false
	if hc := catalogHelp(c); !hc.MCP {
		t.Errorf("a served command: mcp %v, want true", hc.MCP)
	}
}
