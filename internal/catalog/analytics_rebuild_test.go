// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import "testing"

// analytics rebuild stores marks without changing config: it Mutates, so its MCP tool is not read-only, and it is
// not a Write.
func TestAnalyticsRebuildMutates(t *testing.T) {
	if c := mustFind(t, "analytics", "rebuild"); !c.Mutates || c.Write {
		t.Fatalf("analytics rebuild: mutates %v, write %v, want mutates and no write", c.Mutates, c.Write)
	}
}
