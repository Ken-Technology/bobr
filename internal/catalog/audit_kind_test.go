// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestAuditKindHelpNamesEveryKind checks that the help of audit list --kind names every registry kind, then every
// kind that appears only in the change log, so a new kind shows up there with no edit.
func TestAuditKindHelpNamesEveryKind(t *testing.T) {
	var help string
	for _, a := range mustFind(t, "audit", "list").Args {
		if a.Name == "kind" {
			help = a.Help
		}
	}
	if want := "only changes of this kind: " + core.JoinKinds(core.AllKinds, core.ChangeOnlyKinds); help != want {
		t.Errorf("audit list --kind help: %q, want %q", help, want)
	}
	for _, k := range append(append([]core.Kind{}, core.AllKinds...), core.ChangeOnlyKinds...) {
		if !strings.Contains(help, string(k)) {
			t.Errorf("audit list --kind help %q does not name %s", help, k)
		}
	}
}
