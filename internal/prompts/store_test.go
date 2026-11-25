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
