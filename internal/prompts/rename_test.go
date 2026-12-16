// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package prompts

import (
	"context"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// moved is p as a rename of the object called from to p's name.
func moved(from string, p core.PutObject) core.PutObject {
	p.RenameFrom = from
	return p
}

// A rename moves a prompt with its labels and its versions: the guard reads the labels as the old name's, so it
// sees no label move and runs no check, and reads a pinned version of the new name from the old name's history,
// which the store relabels only when it writes the rename.
func TestGuardRename(t *testing.T) {
	ctx := context.Background()
	st := demoStore(t)
	var seen []MoveInput
	advisory := false
	w := guardedStore(st, testChecks(&seen, &advisory)...)
	admin := func(p core.PutObject) core.PutObject { return as(core.RoleAdmin, p) }
	bound := func(prompt string) core.PutObject {
		return putObj(core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"prompt":{"name":"`+prompt+`","version":1}}}`)
	}
	write(t, w, admin(text("a", "A1")), admin(text("a", "A2")), admin(labels("a", `{"production":2,"staging":1}`)),
		admin(putObj(core.KindGroup, "support", `{}`)), admin(bound("a")))

	if _, _, err := w.PutMany(ctx, []core.PutObject{
		as(core.RoleChange, moved("a", text("b", "A2"))),
		as(core.RoleChange, moved("a", labels("b", `{"production":2,"staging":1}`))),
		as(core.RoleChange, bound("b")),
	}); err != nil {
		t.Fatalf("rename: %v", err)
	}
	if len(seen) != 0 {
		t.Fatalf("a rename moves no label, yet the checks saw %+v", seen)
	}
	snap, err := w.LoadSnapshot(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if snap.PromptLatest["b"] != 3 || snap.Prompts["b@v1"] == nil || snap.Prompts["b@production"] != snap.Prompts["b@v2"] {
		t.Fatalf("the snapshot after the rename: latest %d, v1 %v, production %v", snap.PromptLatest["b"], snap.Prompts["b@v1"],
			snap.Prompts["b@production"])
	}
	if _, ok := snap.PromptLatest["a"]; ok {
		t.Fatal("the old name is still a live prompt")
	}

	// A rename that leaves the prompt's labels behind, as a revert of a rename made before the labels, is refused.
	write(t, w, admin(text("l", "L1")), admin(labels("l", `{"production":1}`)))
	wantRefused(t, put(w, admin(moved("l", text("m", "L1")))), core.ErrConflict,
		"prompt l has labels production, which this write would leave behind; "+
			"rename it with bobr rename prompt l m, which moves its labels with it")

	// A lock on either name holds the prompt below admin.
	write(t, w, admin(text("x", "X1")), admin(putObj(core.KindSettings, "project", `{"prompts":{"locked":["x","z"]}}`)))
	wantRefused(t, put(w, as(core.RoleChange, moved("x", text("y", "X1")))), core.ErrForbidden,
		"prompt x is locked; only an admin may change it or its labels")
	write(t, w, admin(text("w", "W1")))
	wantRefused(t, put(w, as(core.RoleChange, moved("w", text("z", "W1")))), core.ErrForbidden,
		"prompt z is locked; only an admin may change it or its labels")
	write(t, w, admin(moved("x", text("y", "X1"))))

	// A rename ends the old name, which an include may still use: user is written past the guard.
	write(t, w, admin(text("inc", "I1")))
	write(t, st, text("user", "Start {{> inc@v1}}"))
	wantRefused(t, put(w, admin(moved("inc", text("inc2", "I1")))), core.ErrConflict,
		"prompt inc is still used by user v1 (an include)")
}
