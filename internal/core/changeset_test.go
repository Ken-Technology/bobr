// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"
)

func TestDefaultChangeSetTitle(t *testing.T) {
	spec := json.RawMessage(`{}`)
	ch := func(kind Kind, before, after json.RawMessage) Change {
		return Change{Kind: kind, Before: before, After: after}
	}
	for _, tc := range []struct {
		want    string
		changes []Change
	}{
		{"Add 3 groups", []Change{ch(KindGroup, nil, spec), ch(KindGroup, nil, spec), ch(KindGroup, nil, spec)}},
		{"Edit 2 operations", []Change{ch(KindOperation, spec, spec), ch(KindOperation, spec, spec)}},
		{"Delete 2 families", []Change{ch(KindFamily, spec, nil), ch(KindFamily, spec, nil)}},
		{"Edit 2 budgets", []Change{ch(KindBudget, nil, spec), ch(KindBudget, spec, spec)}},
		{"Edit 2 prompt labels", []Change{ch(KindPromptLabels, spec, spec), ch(KindPromptLabels, spec, spec)}},
		{"Edit 2 rate limits", []Change{ch(KindRateLimit, spec, spec), ch(KindRateLimit, spec, spec)}},
		{"Edit 2 objects", []Change{ch(KindGroup, spec, spec), ch(KindOperation, spec, spec)}},
	} {
		if got := DefaultChangeSetTitle(tc.changes); got != tc.want {
			t.Errorf("DefaultChangeSetTitle = %q, want %q", got, tc.want)
		}
	}
}

func TestFormerNames(t *testing.T) {
	var none FormerNames
	if _, ok := none.Current(KindOperation, "a"); ok || none.Of(KindOperation, "a") != nil {
		t.Fatal("a nil FormerNames must answer nothing")
	}
	f := FormerNames{KindOperation: {"a": "c", "b": "c"}, KindModel: {"a": "x"}}
	if cur, ok := f.Current(KindOperation, "a"); !ok || cur != "c" {
		t.Fatalf("Current(operation, a) = %q %v, want c true", cur, ok)
	}
	if _, ok := f.Current(KindOperation, "c"); ok {
		t.Fatal("a live name is not a former name")
	}
	if got := f.Of(KindOperation, "c"); !slices.Equal(got, []string{"a", "b"}) {
		t.Fatalf("Of(operation, c) = %v, want [a b]", got)
	}
	if got := f.Of(KindModel, "c"); got != nil {
		t.Fatalf("Of(model, c) = %v, want nil", got)
	}
}

func TestModelByNameFormerNames(t *testing.T) {
	s := &Snapshot{
		Models: map[string]ModelSpec{"small-2": {}, "small-1": {}},
		FormerNames: FormerNames{KindModel: {"small-1": "small-2", "tiny-0": "small-2", "gone-0": "deleted-1"},
			KindOperation: {"support.reply": "support.answer"}},
		Operations: map[string]OperationSpec{"support.answer": {}},
	}
	s.IndexModelAliases()
	if m, ok := s.ModelByName("tiny-0"); !ok || m != "small-2" {
		t.Fatalf("former name: %q %v", m, ok)
	}
	if m, ok := s.ModelByName("small-1"); !ok || m != "small-1" {
		t.Fatalf("a live name wins over a former name: %q %v", m, ok)
	}
	if _, ok := s.ModelByName("gone-0"); ok {
		t.Fatal("a former name whose current model is gone answers nothing")
	}
	if m, level, err := s.CanonicalModel("tiny-0@high"); err != nil || m != "small-2" || level != ThinkingHigh {
		t.Fatalf("former name with a level: %q %q %v", m, level, err)
	}
	if cur, ok := s.CurrentName(KindOperation, "support.reply"); !ok || cur != "support.answer" {
		t.Fatalf("CurrentName: %q %v", cur, ok)
	}
	if cur, ok := s.CurrentName(KindModel, "small-1"); ok || cur != "small-1" {
		t.Fatalf("CurrentName of a live name: %q %v", cur, ok)
	}
	if cur, ok := s.CurrentName(KindModel, "gone-0"); ok || cur != "gone-0" {
		t.Fatalf("CurrentName of a former name whose object is gone: %q %v", cur, ok)
	}
	if cur, ok := (*Snapshot)(nil).CurrentName(KindModel, "tiny-0"); ok || cur != "tiny-0" {
		t.Fatalf("CurrentName on a nil snapshot: %q %v", cur, ok)
	}
	if got := RenamedNote(KindModel, "tiny-0", "small-2"); got != "model tiny-0 is now small-2" {
		t.Fatalf("RenamedNote = %q", got)
	}
}

// TestCurrentNameChecksLiveObjects: a former name of a vendor, group, budget or rate limit stands for the object it
// was renamed to only while that object is live and no live object holds the name again, as for an operation.
func TestCurrentNameChecksLiveObjects(t *testing.T) {
	s := &Snapshot{
		Vendors:    map[string]VendorSpec{"fake-a": {}, "fake-b": {}},
		Groups:     map[string]GroupSpec{"help": {}},
		Budgets:    map[string]BudgetSpec{"month-2": {}},
		RateLimits: map[string]RateLimitSpec{},
		FormerNames: FormerNames{
			KindVendor:    {"fake-a": "fake-c", "fake-d": "fake-b", "fake-e": "fake-c"},
			KindGroup:     {"support": "help"},
			KindBudget:    {"month-1": "month-2"},
			KindRateLimit: {"rpm-1": "rpm-2"},
			KindAlert:     {"slow-1": "slow-2"},
		},
	}
	for _, tc := range []struct {
		kind    Kind
		name    string
		want    string
		renamed bool
	}{
		{KindVendor, "fake-a", "fake-a", false},  // a new fake-a is live: its spend is its own
		{KindVendor, "fake-e", "fake-e", false},  // fake-c, which it was renamed to, is gone
		{KindVendor, "fake-d", "fake-b", true},   // renamed to a live vendor
		{KindGroup, "support", "help", true},     // renamed to a live group
		{KindBudget, "month-1", "month-2", true}, // renamed to a live budget
		{KindRateLimit, "rpm-1", "rpm-1", false}, // rpm-2 is gone
		{KindAlert, "slow-1", "slow-2", true},    // the snapshot holds no alerts: not checked
	} {
		if cur, renamed := s.CurrentName(tc.kind, tc.name); cur != tc.want || renamed != tc.renamed {
			t.Errorf("CurrentName(%s, %s) = %q %v, want %q %v", tc.kind, tc.name, cur, renamed, tc.want, tc.renamed)
		}
	}
}

// putManyStub is a Store whose PutMany answers changes without writing a set, as a guard that answers a dry run
// itself does.
type putManyStub struct {
	Store
	calls   int
	changes []Change
}

func (s *putManyStub) PutMany(ctx context.Context, puts []PutObject) ([]Object, []Change, error) {
	s.calls++
	return make([]Object, len(s.changes)), s.changes, nil
}

func TestPutSetBoundsAndPreview(t *testing.T) {
	ctx := context.Background()
	in := ChangeSetInput{Note: "n", Actor: "admin", ActorKind: "key"}
	spec := json.RawMessage(`{}`)
	two := []Change{{Kind: KindGroup, After: spec}, {Kind: KindGroup, After: spec}}
	puts := func(n int, dry bool) []PutObject {
		out := make([]PutObject, n)
		for i := range out {
			out[i] = PutObject{Project: "demo", Kind: KindGroup, Name: fmt.Sprintf("g%d", i), DryRun: dry}
		}
		return out
	}

	st := &putManyStub{changes: two}
	if _, _, _, err := PutSet(ctx, st, in, puts(MaxChangeSetWrites+1, false)); !errors.Is(err, ErrInvalid) || st.calls != 0 {
		t.Fatalf("1001 writes: %v, store called %d times", err, st.calls)
	}
	if _, _, _, err := PutSet(ctx, st, in, puts(MaxChangeSetWrites, false)); err != nil || st.calls != 1 {
		t.Fatalf("1000 writes: %v, store called %d times", err, st.calls)
	}

	// A dry run a guard answered: the preview set is built from its changes.
	set, _, _, err := PutSet(ctx, st, in, puts(2, true))
	if err != nil || set == nil || set.ID != 0 || set.Size != 2 || set.Title != "Add 2 groups" || set.Project != "demo" ||
		set.Note != "n" {
		t.Fatalf("guarded dry run: %+v %v", set, err)
	}
	titled := in
	titled.Title = "Split support"
	if set, _, _, _ := PutSet(ctx, st, titled, puts(2, true)); set == nil || set.Title != "Split support" {
		t.Fatalf("guarded dry run with a title: %+v", set)
	}
	// A real write the store made no set for: no made-up set with ID 0.
	if set, _, changes, err := PutSet(ctx, st, in, puts(2, false)); err != nil || set != nil || len(changes) != 2 {
		t.Fatalf("real write with no set: %+v %v", set, err)
	}
}

// TestPutSetNoWritesAndUndoOfOne: a write of nothing (a Replace with no place ticked) answers no set and no error; a
// guarded dry run of an undo of a set that puts back one object previews a set of one, and of any other write none.
func TestPutSetNoWritesAndUndoOfOne(t *testing.T) {
	ctx := context.Background()
	in := ChangeSetInput{Actor: "admin", ActorKind: "key"}
	if set, objs, changes, err := PutSet(ctx, &putManyStub{}, in, nil); err != nil || set != nil || len(objs) != 0 || len(changes) != 0 {
		t.Fatalf("no writes: %+v %v %v %v", set, objs, changes, err)
	}
	one := &putManyStub{changes: []Change{{Kind: KindGroup, Name: "g0", After: json.RawMessage(`{}`)}}}
	dry := []PutObject{{Project: "demo", Kind: KindGroup, Name: "g0", DryRun: true}}
	if set, _, _, err := PutSet(ctx, one, in, dry); err != nil || set != nil {
		t.Fatalf("a dry run of one change: %+v %v, want no set", set, err)
	}
	var undone int64 = 12
	undo := in
	undo.RevertOf = &undone
	if set, _, _, err := PutSet(ctx, one, undo, dry); err != nil || set == nil || set.ID != 0 || set.Size != 1 || set.RevertOf == nil || *set.RevertOf != 12 {
		t.Fatalf("a dry run of an undo of one change: %+v %v, want a preview set of one", set, err)
	}
}
