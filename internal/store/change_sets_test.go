// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

func groupPut(name, spec string) core.PutObject {
	return core.PutObject{Project: "demo", Kind: core.KindGroup, Name: name, Spec: json.RawMessage(spec),
		Reason: "test", Actor: "admin", ActorKind: "key"}
}

func setCount(t *testing.T, st *store.PG) int {
	t.Helper()
	var n int
	if err := st.Pool().QueryRow(context.Background(), `SELECT count(*) FROM registry_change_sets`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestPutSetGroupsTwoOrMoreChanges(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	in := core.ChangeSetInput{Note: "split support", Actor: "admin", ActorKind: "key"}

	// Three creates: one set of three, each change names it.
	set, objs, changes, err := core.PutSet(ctx, st, in, []core.PutObject{
		groupPut("support", `{}`), groupPut("billing", `{}`), groupPut("sales", `{}`)})
	if err != nil {
		t.Fatal(err)
	}
	if set == nil || set.ID == 0 || set.Size != 3 || set.Title != "Add 3 groups" || set.Note != "split support" ||
		set.Actor != "admin" || set.ActorKind != "key" || len(objs) != 3 || len(changes) != 3 {
		t.Fatalf("set %+v, %d objects, %d changes", set, len(objs), len(changes))
	}
	for _, c := range changes {
		if c.ChangeSet == nil || *c.ChangeSet != set.ID {
			t.Fatalf("change %d of the set has change_set %v, want %d", c.ID, c.ChangeSet, set.ID)
		}
	}
	got, gotChanges, err := st.GetChangeSet(ctx, "demo", set.ID)
	if err != nil || got.ID != set.ID || got.Size != 3 || len(gotChanges) != 3 ||
		!slices.IsSortedFunc(gotChanges, func(a, b core.Change) int { return int(a.ID - b.ID) }) {
		t.Fatalf("GetChangeSet: %+v %v %v", got, gotChanges, err)
	}
	if one, err := st.GetChange(ctx, "demo", changes[1].ID); err != nil || one.ChangeSet == nil || *one.ChangeSet != set.ID {
		t.Fatalf("GetChange of a set's change: %+v %v", one, err)
	}

	// Only one of two puts changes anything: no set, a plain change.
	set, _, changes, err = core.PutSet(ctx, st, in, []core.PutObject{
		groupPut("support", `{}`), groupPut("billing", `{"owners":["a@example.com"]}`)})
	if err != nil || set != nil || len(changes) != 1 || changes[0].ChangeSet != nil {
		t.Fatalf("one change: set %+v, changes %+v, %v", set, changes, err)
	}

	// A dry run: the set it would write, ID 0, and nothing written.
	dry := []core.PutObject{groupPut("ops", `{}`), groupPut("legal", `{}`)}
	for i := range dry {
		dry[i].DryRun = true
	}
	before := setCount(t, st)
	set, _, changes, err = core.PutSet(ctx, st, in, dry)
	if err != nil || set == nil || set.ID != 0 || set.Size != 2 || len(changes) != 2 || changes[0].ID != 0 {
		t.Fatalf("dry run: set %+v, changes %+v, %v", set, changes, err)
	}
	if setCount(t, st) != before {
		t.Fatal("a dry run wrote a change set")
	}
	if _, err := st.GetObject(ctx, "demo", core.KindGroup, "ops"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("a dry run wrote group ops: %v", err)
	}

	// A refused batch writes no set.
	_, _, _, err = core.PutSet(ctx, st, in, []core.PutObject{groupPut("ops", `{}`), groupPut("legal", `{"nope":1}`)})
	if !errors.Is(err, core.ErrInvalid) || setCount(t, st) != before {
		t.Fatalf("refused batch: %v, sets %d (want %d)", err, setCount(t, st), before)
	}

	// A plain PutMany with no set on ctx makes no set, however many objects change.
	_, changes, err = st.PutMany(ctx, []core.PutObject{groupPut("ops", `{}`), groupPut("legal", `{}`)})
	if err != nil || changes[0].ChangeSet != nil || setCount(t, st) != before {
		t.Fatalf("plain PutMany: %+v %v", changes, err)
	}

	if _, _, err := st.GetChangeSet(ctx, "demo", 999999); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("missing set: want ErrNotFound, got %v", err)
	}
}

func TestPutSetLimits(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	newProject(t, st, "other")
	in := core.ChangeSetInput{Actor: "admin", ActorKind: "key"}

	many := make([]core.PutObject, core.MaxChangeSetWrites+1)
	for i := range many {
		many[i] = groupPut(fmt.Sprintf("g%d", i), `{}`)
	}
	if _, _, _, err := core.PutSet(ctx, st, in, many); !errors.Is(err, core.ErrInvalid) ||
		!strings.Contains(err.Error(), "at most 1000 writes") {
		t.Fatalf("1001 writes: %v", err)
	}

	two := []core.PutObject{groupPut("a", `{}`), groupPut("b", `{}`)}
	two[1].Project = "other"
	if _, _, _, err := core.PutSet(ctx, st, in, two); !errors.Is(err, core.ErrInvalid) ||
		!strings.Contains(err.Error(), "one project") {
		t.Fatalf("two projects: %v", err)
	}

	if _, _, _, err := core.PutSet(ctx, st, core.ChangeSetInput{}, []core.PutObject{groupPut("a", `{}`), groupPut("b", `{}`)}); !errors.Is(err, core.ErrInvalid) ||
		!strings.Contains(err.Error(), "needs an actor") {
		t.Fatalf("no actor: %v", err)
	}
}

func TestRecordRenameChainsAndRenamesBack(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	op := core.KindOperation
	formers := func() core.FormerNames {
		t.Helper()
		snap, err := st.LoadSnapshot(ctx, "demo")
		if err != nil {
			t.Fatal(err)
		}
		return snap.FormerNames
	}

	if err := st.RecordRename(ctx, "demo", op, "a", "b"); err != nil {
		t.Fatal(err)
	}
	if err := st.RecordRename(ctx, "demo", op, "b", "c"); err != nil {
		t.Fatal(err)
	}
	f := formers()
	if cur, _ := f.Current(op, "a"); cur != "c" {
		t.Fatalf("a -> %q, want c", cur)
	}
	if got := f.Of(op, "c"); !slices.Equal(got, []string{"a", "b"}) {
		t.Fatalf("Of(c) = %v, want [a b]", got)
	}

	// Renamed back: a is live again, b and c lead to a.
	if err := st.RecordRename(ctx, "demo", op, "c", "a"); err != nil {
		t.Fatal(err)
	}
	f = formers()
	if _, ok := f.Current(op, "a"); ok {
		t.Fatal("a is live again: it is no former name")
	}
	if got := f.Of(op, "a"); !slices.Equal(got, []string{"b", "c"}) {
		t.Fatalf("Of(a) = %v, want [b c]", got)
	}
	// Kinds are apart: a model named a has no former names.
	if got := f.Of(core.KindModel, "a"); got != nil {
		t.Fatalf("Of(model, a) = %v", got)
	}
	if err := st.RecordRename(ctx, "demo", op, "a", "a"); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("rename to itself: want ErrInvalid, got %v", err)
	}
}

// TestPutSetCarriesItsFields: a caller's title wins over the default, an empty note is fine, revert_of is kept, and
// every read of a change (ListChanges, the change webhook) names its set. A set of another project is not found.
func TestPutSetCarriesItsFields(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	newProject(t, st, "other")

	first, _, _, err := core.PutSet(ctx, st, core.ChangeSetInput{Actor: "admin", ActorKind: "key"},
		[]core.PutObject{groupPut("a", `{}`), groupPut("b", `{}`)})
	if err != nil || first == nil || first.Note != "" || first.Title != "Add 2 groups" {
		t.Fatalf("first set: %+v %v", first, err)
	}
	in := core.ChangeSetInput{Title: "Undo the split", Actor: "alice@example.com", ActorKind: "user",
		OnBehalfOf: "ops", RevertOf: &first.ID}
	set, _, changes, err := core.PutSet(ctx, st, in, []core.PutObject{
		groupPut("a", `{"owners":["a@example.com"]}`), groupPut("b", `{"owners":["b@example.com"]}`)})
	if err != nil || set == nil || set.Title != "Undo the split" || set.RevertOf == nil || *set.RevertOf != first.ID ||
		set.OnBehalfOf != "ops" || set.ActorKind != "user" || len(changes) != 2 {
		t.Fatalf("second set: %+v %v", set, err)
	}
	got, _, err := st.GetChangeSet(ctx, "demo", set.ID)
	if err != nil || got.Title != "Undo the split" || got.RevertOf == nil || *got.RevertOf != first.ID ||
		got.OnBehalfOf != "ops" || got.Actor != "alice@example.com" || got.CreatedAt.IsZero() {
		t.Fatalf("GetChangeSet: %+v %v", got, err)
	}
	if _, _, err := st.GetChangeSet(ctx, "other", set.ID); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("a set of another project: want ErrNotFound, got %v", err)
	}

	listed, err := st.ListChanges(ctx, "demo", core.KindGroup, "", 0, 10)
	if err != nil || len(listed) != 4 {
		t.Fatalf("ListChanges: %+v %v", listed, err)
	}
	for _, c := range listed {
		want := first.ID
		if c.Version == 2 {
			want = set.ID
		}
		if c.ChangeSet == nil || *c.ChangeSet != want {
			t.Fatalf("listed change %s v%d has change_set %v, want %d", c.Name, c.Version, c.ChangeSet, want)
		}
	}

	var delivered []core.Change
	if _, err := st.DeliverWebhook(ctx, "demo", 20, func(changes []core.Change, _ int) (int, time.Duration) {
		delivered = changes
		return len(changes), 0
	}); err != nil {
		t.Fatal(err)
	}
	sets := 0
	for _, c := range delivered {
		if c.ChangeSet != nil {
			sets++
		}
	}
	if sets != 4 {
		t.Fatalf("the webhook delivered %d changes with a set, want 4: %+v", sets, delivered)
	}
}

// TestSingleEditsStayAsTheyWere: a Put, or a PutMany that changes one object, writes no set even under a set's ctx,
// and the change it returns has neither new field in its JSON, so today's answers do not change.
func TestSingleEditsStayAsTheyWere(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	var out core.ChangeSet
	setCtx := core.WithChangeSet(ctx, core.ChangeSetInput{Actor: "admin", ActorKind: "key"}, &out)

	_, ch, err := st.Put(setCtx, groupPut("solo", `{}`))
	if err != nil || ch.ChangeSet != nil || out.Size != 0 {
		t.Fatalf("Put under a set: %+v %+v %v", ch, out, err)
	}
	_, changes, err := st.PutMany(setCtx, []core.PutObject{groupPut("pair", `{}`)})
	if err != nil || len(changes) != 1 || changes[0].ChangeSet != nil || out.Size != 0 || setCount(t, st) != 0 {
		t.Fatalf("PutMany of one under a set: %+v %+v %v", changes, out, err)
	}
	read, err := st.GetChange(ctx, "demo", changes[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(read)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "change_set") || strings.Contains(string(body), "renamed_from") {
		t.Fatalf("a single change's JSON has a new field: %s", body)
	}
	snap, err := st.LoadSnapshot(ctx, "demo")
	if err != nil || snap.FormerNames != nil {
		t.Fatalf("a project with no rename has former names %v (%v)", snap.FormerNames, err)
	}
}

// TestRecordRenameAnyKindOneProject: a former name may be of a kind outside the registry (an API key, a dataset), and
// it belongs to its own project.
func TestRecordRenameAnyKindOneProject(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	newProject(t, st, "other")
	for _, k := range []core.Kind{"key", "dataset"} {
		if err := st.RecordRename(ctx, "demo", k, "old", "new"); err != nil {
			t.Fatalf("rename a %s: %v", k, err)
		}
	}
	demo, err := st.LoadSnapshot(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []core.Kind{"key", "dataset"} {
		if cur, ok := demo.FormerNames.Current(k, "old"); !ok || cur != "new" {
			t.Fatalf("%s old -> %q %v, want new", k, cur, ok)
		}
	}
	other, err := st.LoadSnapshot(ctx, "other")
	if err != nil || other.FormerNames != nil {
		t.Fatalf("another project sees demo's former names: %v %v", other.FormerNames, err)
	}
	if err := st.RecordRename(ctx, "nope", core.KindOperation, "a", "b"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("rename in a missing project: want ErrNotFound, got %v", err)
	}
}

// TestPutSetRevertOfIsASetOfTheProject: a set undoes only a set of its own project. A missing one, or one of another
// project, is refused as a missing set, on a dry run too, and nothing is written.
func TestPutSetRevertOfIsASetOfTheProject(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	newProject(t, st, "other")
	x, y := groupPut("x", `{}`), groupPut("y", `{}`)
	x.Project, y.Project = "other", "other"
	theirs, _, _, err := core.PutSet(ctx, st, core.ChangeSetInput{Actor: "admin", ActorKind: "key"}, []core.PutObject{x, y})
	if err != nil {
		t.Fatal(err)
	}
	missing := int64(999999)
	for _, dryRun := range []bool{false, true} {
		for _, id := range []int64{missing, theirs.ID} {
			puts := []core.PutObject{groupPut("a", `{}`), groupPut("b", `{}`)}
			for i := range puts {
				puts[i].DryRun = dryRun
			}
			in := core.ChangeSetInput{Actor: "admin", ActorKind: "key", RevertOf: &id}
			_, _, _, err := core.PutSet(ctx, st, in, puts)
			if want := fmt.Sprintf("change set %d does not exist", id); !errors.Is(err, core.ErrNotFound) || !strings.Contains(err.Error(), want) {
				t.Fatalf("revert_of %d (dry run %v): want ErrNotFound %q, got %v", id, dryRun, want, err)
			}
		}
	}
	if setCount(t, st) != 1 {
		t.Fatalf("a refused set was written: %d sets", setCount(t, st))
	}
	if _, err := st.GetObject(ctx, "demo", core.KindGroup, "a"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("a refused set wrote group a: %v", err)
	}
}
