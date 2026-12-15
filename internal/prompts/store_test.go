// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package prompts

import (
	"context"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestUncheckedDryRun: Unchecked lets a batch of dry runs past the guard to the store's own checks, and a batch
// with a put that writes is guarded as always. The push route plans with it, so a push that sets a label in the
// same batch as a prompt that needs it is not refused by a plan that lacks the label.
func TestUncheckedDryRun(t *testing.T) {
	st := demoStore(t)
	w := guardedStore(st)
	ctx := context.Background()
	last := lastChange(t, st)

	// Labels of a prompt that does not exist: the guard's label rule refuses them, the store beneath does not.
	const refused = "labels of prompt x, which does not exist"
	dry := as(core.RoleAdmin, labels("x", `{"production":1}`))
	dry.DryRun = true

	_, _, err := w.PutMany(ctx, []core.PutObject{dry})
	wantRefused(t, err, core.ErrInvalid, refused)

	objs, changes, err := w.PutMany(Unchecked(ctx), []core.PutObject{dry})
	if err != nil {
		t.Fatalf("unchecked dry run: %v", err)
	}
	if len(objs) != 1 || objs[0].Name != "x" || len(changes) != 1 || changes[0].ID != 0 {
		t.Fatalf("unchecked dry run gave objects %+v, changes %+v; want the one labels object, change id 0", objs, changes)
	}

	// A marked batch that writes is guarded: alone, or beside a dry run.
	real := dry
	real.DryRun = false
	_, _, err = w.PutMany(Unchecked(ctx), []core.PutObject{real})
	wantRefused(t, err, core.ErrInvalid, refused)
	dryText := as(core.RoleAdmin, text("y", "Y"))
	dryText.DryRun = true
	_, _, err = w.PutMany(Unchecked(ctx), []core.PutObject{dryText, real})
	wantRefused(t, err, core.ErrInvalid, refused)

	if got := lastChange(t, st); got != last {
		t.Fatalf("last change %d, want %d: nothing may be written", got, last)
	}
}

// TestPutSetThroughTheGuard: a change set rides on ctx through the guard. The guard's own dry run of a write goes
// through the same ctx first, and the set the caller gets is the one the real write made; a batch of dry runs gets
// the set it would make, with ID 0, and writes nothing.
func TestPutSetThroughTheGuard(t *testing.T) {
	st := demoStore(t)
	w := guardedStore(st)
	ctx := context.Background()
	in := core.ChangeSetInput{Note: "two prompts", Actor: "admin", ActorKind: "key"}
	last := lastChange(t, st)

	dry := []core.PutObject{as(core.RoleAdmin, text("a", "A")), as(core.RoleAdmin, text("b", "B"))}
	for i := range dry {
		dry[i].DryRun = true
	}
	set, _, changes, err := core.PutSet(ctx, w, in, dry)
	if err != nil || set == nil || set.ID != 0 || set.Size != 2 || set.Title != "Add 2 prompts" || len(changes) != 2 {
		t.Fatalf("dry run: set %+v, changes %+v, %v", set, changes, err)
	}
	if got := lastChange(t, st); got != last {
		t.Fatalf("a dry run wrote change %d", got)
	}

	set, _, changes, err = core.PutSet(ctx, w, in, []core.PutObject{as(core.RoleAdmin, text("a", "A")), as(core.RoleAdmin, text("b", "B"))})
	if err != nil || set == nil || set.ID == 0 || set.Size != 2 || len(changes) != 2 {
		t.Fatalf("write: set %+v, changes %+v, %v", set, changes, err)
	}
	for _, c := range changes {
		if c.ChangeSet == nil || *c.ChangeSet != set.ID {
			t.Fatalf("change %d has change_set %v, want %d", c.ID, c.ChangeSet, set.ID)
		}
	}
	got, gotChanges, err := st.GetChangeSet(ctx, "demo", set.ID)
	if err != nil || got.Size != 2 || len(gotChanges) != 2 {
		t.Fatalf("GetChangeSet: %+v %+v %v", got, gotChanges, err)
	}
}
