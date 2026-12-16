// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/catalog"
)

// TestRenameHelpNamesEveryKind: the CLI's rename help names every kind the route takes.
func TestRenameHelpNamesEveryKind(t *testing.T) {
	cmd, _, ok := catalog.Find([]string{"rename"})
	if !ok {
		t.Fatal("no rename command")
	}
	var help string
	for _, a := range cmd.Args {
		if a.Name == "kind" {
			help = a.Help
		}
	}
	for _, k := range renameKinds {
		if !strings.Contains(help, string(k)) {
			t.Errorf("the kind help %q leaves out %s", help, k)
		}
	}
}
