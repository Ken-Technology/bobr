// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog_test

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

func TestAuditUndoSet(t *testing.T) {
	srv := servertest.Start(t)
	ctx := context.Background()
	set, _, _, err := core.PutSet(ctx, srv.Store, core.ChangeSetInput{Title: "Add two groups", Actor: "admin", ActorKind: "key"}, []core.PutObject{
		{Project: "demo", Kind: core.KindGroup, Name: "billing", Spec: json.RawMessage(`{}`), Reason: "t", Actor: "admin", ActorKind: "key"},
		{Project: "demo", Kind: core.KindGroup, Name: "sales", Spec: json.RawMessage(`{}`), Reason: "t", Actor: "admin", ActorKind: "key"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Parts.Registry.Refresh(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	id := strconv.FormatInt(set.ID, 10)
	sets := srv.MustCLI(t, "audit", "sets")
	if !strings.Contains(sets, "Add two groups") || !strings.Contains(sets, "CHANGES") {
		t.Fatalf("audit sets printed %q", sets)
	}
	if out := srv.MustCLI(t, "audit", "sets", "--actor", "upstream"); strings.Contains(out, "Add two groups") {
		t.Fatalf("audit sets --actor upstream printed %q", out)
	}
	list := srv.MustCLI(t, "audit", "list", "--sets")
	if !strings.Contains(list, "set "+id+": Add two groups (2 changes)") {
		t.Fatalf("audit list --sets printed %q", list)
	}
	one := srv.MustCLI(t, "audit", "list", "--set", id)
	if !strings.Contains(one, "set "+id+": Add two groups (2 changes)") || !strings.Contains(one, "billing") || !strings.Contains(one, "sales") {
		t.Fatalf("audit list --set printed %q", one)
	}
	dry := srv.MustCLI(t, "audit", "undo-set", id, "--reason", "not needed", "--dry-run")
	if !strings.Contains(dry, "would delete group billing") ||
		!strings.Contains(dry, "dry run: undoing change set "+id+" would write 2 changes; nothing was written") {
		t.Fatalf("audit undo-set --dry-run printed %q", dry)
	}
	out := srv.MustCLI(t, "audit", "undo-set", id, "--reason", "not needed")
	if !strings.Contains(out, "undid change set "+id+" as change set ") || !strings.Contains(out, "(2 changes)") ||
		!strings.Contains(out, "deleted group billing") {
		t.Fatalf("audit undo-set printed %q", out)
	}
	// The groups are gone, so the undo now has nothing to write: each one changed after the set.
	if _, errOut, code := srv.CLI(t, "audit", "undo-set", id, "--reason", "again"); code == 0 ||
		!strings.Contains(errOut, "group billing was deleted after it") {
		t.Fatalf("a second undo-set: %d %q", code, errOut)
	}
	if out := srv.MustCLI(t, "audit", "undo-set", id, "--reason", "again", "--force"); !strings.Contains(out, "group billing is unchanged") {
		t.Fatalf("audit undo-set --force printed %q", out)
	}
	if _, errOut, code := srv.CLI(t, "audit", "undo-set", "x"); code == 0 || !strings.Contains(errOut, "the change set id must be a positive number") {
		t.Fatalf("a bad set id: %d %q", code, errOut)
	}
}
