// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package prompts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	pgstore "github.com/Ken-Technology/bobr/internal/store"
)

// as is p written by a caller of role.
func as(role core.Role4Key, p core.PutObject) core.PutObject {
	p.ActorRole = role
	return p
}

// guardedStore is Wrap(st) with checks, logging nowhere.
func guardedStore(st core.Store, checks ...Check) core.Store {
	return Wrap(st, slog.New(slog.DiscardHandler), checks...)
}

// lastChange is project demo's newest change id.
func lastChange(t *testing.T, st *pgstore.PG) int64 {
	t.Helper()
	id, err := st.LastChangeID(context.Background(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// wantRefused fails unless err wraps kind and its text is want.
func wantRefused(t *testing.T, err, kind error, want string) {
	t.Helper()
	if !errors.Is(err, kind) || err.Error() != want {
		t.Fatalf("err = %v, want %v %q", err, kind, want)
	}
}

// put writes one object through st and returns its error.
func put(st core.Store, p core.PutObject) error {
	_, _, err := st.Put(context.Background(), p)
	return err
}

func TestGuardLabelNamesVersion(t *testing.T) {
	st := demoStore(t)
	w := guardedStore(st)
	write(t, w, as(core.RoleAdmin, text("a", "A1")), as(core.RoleAdmin, text("a", "A2")))
	last := lastChange(t, st)

	err := put(w, as(core.RoleChange, labels("a", `{"production":9}`)))
	wantRefused(t, err, core.ErrInvalid, "prompt a has no version 9, so label production cannot name it")

	// Version 3 is a delete, so no label may name it.
	write(t, w, as(core.RoleAdmin, del(core.KindPrompt, "a")), as(core.RoleAdmin, text("a", "A4")))
	if err := put(w, as(core.RoleAdmin, labels("a", `{"production":3}`))); err == nil {
		t.Fatal("a label on a deleted version passed")
	}
	wantRefused(t, put(w, as(core.RoleChange, labels("a", `{"production":3}`))), core.ErrInvalid,
		"prompt a has no version 3, so label production cannot name it")
	wantRefused(t, put(w, as(core.RoleChange, labels("x", `{"production":1}`))), core.ErrInvalid,
		"labels of prompt x, which does not exist")
	if got := lastChange(t, st); got != last+2 {
		t.Fatalf("last change %d, want %d: a refused write wrote", got, last+2)
	}

	write(t, w, as(core.RoleChange, labels("a", `{"production":2}`)))
	if got := lastChange(t, st); got != last+3 {
		t.Fatalf("last change %d, want %d", got, last+3)
	}
}

func TestGuardBindingVersion(t *testing.T) {
	st := demoStore(t)
	w := guardedStore(st)
	write(t, w, as(core.RoleAdmin, text("a", "A1")), as(core.RoleAdmin, text("a", "A2")))
	defaults := func(ref string) core.PutObject {
		return as(core.RoleAdmin, putObj(core.KindSettings, "project", `{"defaults":{"prompt":`+ref+`}}`))
	}

	wantRefused(t, put(w, defaults(`{"name":"a","version":9}`)), core.ErrInvalid,
		"settings project binds prompt a@v9, and a has no version 9")
	wantRefused(t, put(w, defaults(`{"name":"a"}`)), core.ErrInvalid,
		"settings project binds prompt a with no label, which means production, and a has no label production")
	write(t, w, defaults(`{"name":"a","version":2}`))

	write(t, w, as(core.RoleAdmin, labels("a", `{"production":1}`)), defaults(`{"name":"a"}`))
	write(t, w, defaults(`{"name":"a","label":"latest"}`))
}

func TestGuardDeletePrompt(t *testing.T) {
	ctx := context.Background()
	st := demoStore(t)
	w := guardedStore(st)
	write(t, w, as(core.RoleAdmin, text("a", "A1")), as(core.RoleAdmin, labels("a", `{"production":1,"staging":1}`)))

	wantRefused(t, put(w, as(core.RoleAdmin, del(core.KindPrompt, "a"))), core.ErrConflict,
		"prompt a still has labels production, staging; remove them first")
	if _, _, err := w.PutMany(ctx, []core.PutObject{
		as(core.RoleChange, del(core.KindPromptLabels, "a")), as(core.RoleChange, del(core.KindPrompt, "a")),
	}); err != nil {
		t.Fatalf("delete the labels and the prompt: %v", err)
	}

	// An include is a use too: b is written past the guard, which refuses it while a has no label production.
	write(t, w, as(core.RoleAdmin, text("a", "A3")))
	write(t, st, text("b", "Start {{> a}}"))
	wantRefused(t, put(w, as(core.RoleAdmin, del(core.KindPrompt, "a"))), core.ErrConflict,
		"prompt a is still used by b v1 (an include)")
	// Deleting b first frees a.
	write(t, w, as(core.RoleAdmin, del(core.KindPrompt, "b")), as(core.RoleAdmin, del(core.KindPrompt, "a")))
}

func TestGuardRemoveLabel(t *testing.T) {
	st := demoStore(t)
	w := guardedStore(st)
	admin := func(p core.PutObject) core.PutObject { return as(core.RoleAdmin, p) }
	write(t, w, admin(text("a", "A1")), admin(text("a", "A2")), admin(labels("a", `{"production":1,"staging":2,"qa":1}`)),
		admin(putObj(core.KindSettings, "project", `{"defaults":{"prompt":{"name":"a"}}}`)))

	wantRefused(t, put(w, as(core.RoleChange, labels("a", `{"staging":2,"qa":1}`))), core.ErrConflict,
		"label production of a is still used by settings project, which binds it with no label")
	wantRefused(t, put(w, as(core.RoleChange, del(core.KindPromptLabels, "a"))), core.ErrConflict,
		"label production of a is still used by settings project, which binds it with no label")

	write(t, st, text("c", "Tone: {{> a@staging}}"))
	wantRefused(t, put(w, as(core.RoleChange, labels("a", `{"production":1,"qa":1}`))), core.ErrConflict,
		"label staging of a is still used by c v1 (an include)")

	// A label nothing uses goes.
	write(t, w, as(core.RoleChange, labels("a", `{"production":1,"staging":2}`)))

	// A binding that names the label is the store's reference rule, which answers first.
	write(t, w, admin(putObj(core.KindGroup, "support", `{}`)),
		admin(putObj(core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"prompt":{"name":"a","label":"staging"}}}`)))
	err := put(w, as(core.RoleChange, labels("a", `{"production":1}`)))
	if !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), "operation support.reply binds prompt a@staging, and a has no label staging") {
		t.Fatalf("remove a bound label: %v", err)
	}
}

func TestGuardChecksIncludes(t *testing.T) {
	st := demoStore(t)
	w := guardedStore(st)
	write(t, w, as(core.RoleAdmin, text("a", "A1")))
	wantRefused(t, put(w, as(core.RoleAdmin, text("p", "Start {{> a}}"))), core.ErrInvalid,
		"include {{> a}}: prompt a has no label production")
	write(t, w, as(core.RoleChange, putObj(core.KindPrompt, "q",
		`{"type":"chat","messages":[{"role":"system","content":"{{> a@v1}}"}]}`)))
}

// testChecks are the checks pass, always OK, and notThree, which fails a move to version 3 (advisory when
// *advisory is true). Each records the inputs it saw.
func testChecks(seen *[]MoveInput, advisory *bool) []Check {
	pass := func(_ context.Context, in MoveInput) core.CheckResult {
		*seen = append(*seen, in)
		return core.CheckResult{Name: "pass", OK: true}
	}
	notThree := func(_ context.Context, in MoveInput) core.CheckResult {
		if in.To == 3 {
			return core.CheckResult{Name: "notThree", Message: "v3 is not allowed", Advisory: *advisory}
		}
		return core.CheckResult{Name: "notThree", OK: true}
	}
	return []Check{pass, notThree}
}

func TestGuardChecksProtectedMove(t *testing.T) {
	ctx := context.Background()
	st := demoStore(t)
	var seen []MoveInput
	advisory := false
	w := guardedStore(st, testChecks(&seen, &advisory)...)
	admin := func(p core.PutObject) core.PutObject { return as(core.RoleAdmin, p) }
	write(t, w, admin(text("a", "A1 {{x}}")), admin(text("a", "A2 {{x}}")), admin(text("a", "A3")), admin(labels("a", `{"production":1}`)))
	if len(seen) != 0 {
		t.Fatalf("an admin write ran the checks: %+v", seen)
	}

	write(t, w, as(core.RoleChange, labels("a", `{"production":2}`)))
	if len(seen) != 1 {
		t.Fatalf("the checks saw %d moves, want 1", len(seen))
	}
	in := seen[0]
	if in.Project != "demo" || in.Name != "a" || in.Label != "production" || in.From != 1 || in.To != 2 ||
		in.Operations == nil || len(in.Operations) != 0 {
		t.Fatalf("the checks saw %+v", in)
	}
	spec, rp, err := in.Read(ctx, "a", 2)
	if err != nil || spec.Text != "A2 {{x}}" || rp == nil || rp.Name != "a" || rp.Version != 2 || rp.Text != "A2 {{x}}" ||
		!reflect.DeepEqual(rp.Variables, []core.PromptVariable{{Name: "x"}}) {
		t.Fatalf("Read(a, 2) = %+v, %+v, %v", spec, rp, err)
	}
	if _, _, err := in.Read(ctx, "a", 9); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("Read(a, 9) = %v", err)
	}

	last := lastChange(t, st)
	err = put(w, as(core.RoleChange, labels("a", `{"production":3}`)))
	var ce *core.CheckError
	if !errors.As(err, &ce) || !errors.Is(err, core.ErrCheckFailed) {
		t.Fatalf("move to 3: %v", err)
	}
	want := []core.CheckResult{{Name: "pass", OK: true}, {Name: "notThree", Message: "v3 is not allowed"}}
	if !reflect.DeepEqual(ce.Checks, want) || err.Error() != "checks failed: notThree: v3 is not allowed" {
		t.Fatalf("checks = %+v (%v)", ce.Checks, err)
	}
	if got := lastChange(t, st); got != last {
		t.Fatalf("last change %d, want %d: a move a check refused wrote", got, last)
	}

	// A failed advisory result refuses nothing.
	advisory = true
	write(t, w, as(core.RoleChange, labels("a", `{"production":3}`)))
	advisory = false
	write(t, w, admin(labels("a", `{"production":2}`)))

	// The operations whose calls the move changes.
	write(t, w, admin(putObj(core.KindGroup, "support", `{}`)),
		admin(putObj(core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"prompt":{"name":"a"}}}`)))
	seen = nil
	write(t, w, as(core.RoleChange, labels("a", `{"production":1}`)))
	if len(seen) != 1 || !slices.Equal(seen[0].Operations, []string{"support.reply"}) {
		t.Fatalf("the checks saw %+v", seen)
	}

	// An admin, a revert and an unprotected label skip the checks.
	seen = nil
	write(t, w, admin(labels("a", `{"production":3}`)), admin(labels("a", `{"production":1}`)))
	revert := as(core.RoleChange, labels("a", `{"production":3}`))
	id := lastChange(t, st)
	revert.RevertOf = &id
	write(t, w, revert, admin(labels("a", `{"production":1}`)))
	write(t, w, as(core.RoleChange, labels("a", `{"production":1,"staging":3}`)))
	if len(seen) != 0 {
		t.Fatalf("the checks ran: %+v", seen)
	}

	// A new label is a move from 0.
	write(t, w, admin(text("b", "B1")))
	write(t, w, as(core.RoleChange, labels("b", `{"production":1}`)))
	if len(seen) != 1 || seen[0].Name != "b" || seen[0].From != 0 || seen[0].To != 1 {
		t.Fatalf("the checks saw %+v", seen)
	}

	// The project's protected labels decide.
	write(t, w, admin(putObj(core.KindSettings, "project", `{"prompts":{"protected_labels":["staging"]}}`)),
		admin(labels("a", `{"production":1,"staging":1}`)))
	err = put(w, as(core.RoleChange, labels("a", `{"production":1,"staging":3}`)))
	if !errors.As(err, &ce) {
		t.Fatalf("move staging to 3 with staging protected: %v", err)
	}
	write(t, w, as(core.RoleChange, labels("a", `{"production":3,"staging":1}`)))
}

func TestGuardPinsVersions(t *testing.T) {
	ctx := context.Background()
	st := demoStore(t)
	raced := false
	racer := func(ctx context.Context, in MoveInput) core.CheckResult {
		if !raced {
			raced = true
			if _, _, err := st.Put(ctx, labels("a", `{"production":1,"staging":1}`)); err != nil {
				t.Errorf("the write in between: %v", err)
			}
		}
		return core.CheckResult{Name: "racer", OK: true}
	}
	w := guardedStore(st, racer)
	write(t, w, as(core.RoleAdmin, text("a", "A1")), as(core.RoleAdmin, text("a", "A2")), as(core.RoleAdmin, labels("a", `{"production":1}`)))

	err := put(w, as(core.RoleChange, labels("a", `{"production":2}`)))
	if !raced || !errors.Is(err, core.ErrVersionConflict) {
		t.Fatalf("raced %v, err %v", raced, err)
	}
	obj, err := st.GetObject(ctx, "demo", core.KindPromptLabels, "a")
	if err != nil || obj.Version != 2 || !jsonIs(obj.Spec, `{"labels":{"production":1,"staging":1}}`) {
		t.Fatalf("labels a = %+v, %v", obj, err)
	}

	// The batch the guard pins in place: an ExpectedVersion is kept as it is, every other put is pinned.
	g := w.(*store)
	two := int64(2)
	kept := as(core.RoleChange, labels("a", `{"production":2,"staging":1}`))
	kept.ExpectedVersion = &two
	got := []core.PutObject{kept, as(core.RoleChange, text("a", "A3")), as(core.RoleChange, text("a2", "new")),
		as(core.RoleChange, putObj(core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`))}
	if _, err := g.guard(ctx, got); err != nil {
		t.Fatal(err)
	}
	if pins := expected(got); !slices.Equal(pins, []int64{2, 2, 0, 0}) {
		t.Fatalf("expected versions %v", pins)
	}
	if got[0].ExpectedVersion != &two || got[1].Spec == nil || got[1].DryRun {
		t.Fatalf("the pinned batch = %+v", got)
	}
	// An unchanged put is pinned to its version too.
	write(t, st, putObj(core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`))
	got = []core.PutObject{as(core.RoleChange, text("a", "A2")),
		as(core.RoleChange, putObj(core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`))}
	if _, err := g.guard(ctx, got); err != nil || !slices.Equal(expected(got), []int64{2, 1}) {
		t.Fatalf("unchanged puts: %v %v", expected(got), err)
	}

	// A re-create after a delete expects 0, as the store's version check wants for an object that is not live.
	write(t, w, as(core.RoleChange, text("z", "Z1")), as(core.RoleChange, del(core.KindPrompt, "z")))
	got = []core.PutObject{as(core.RoleChange, text("z", "Z3"))}
	if _, err := g.guard(ctx, got); err != nil || !slices.Equal(expected(got), []int64{0}) {
		t.Fatalf("re-create: %v %v", expected(got), err)
	}
	write(t, w, as(core.RoleChange, text("z", "Z3")))
	if obj, err := st.GetObject(ctx, "demo", core.KindPrompt, "z"); err != nil || obj.Version != 3 {
		t.Fatalf("z = %+v, %v", obj, err)
	}

	// A write that lands between the dry run and the state read: the put the dry run found unchanged would make a
	// change no rule saw, so it is a version conflict, and the write in between stands.
	r := &listRacer{Store: st, race: func(ctx context.Context) {
		if _, _, err := st.Put(ctx, text("a", "A9")); err != nil {
			t.Errorf("the write in between: %v", err)
		}
	}}
	err = put(guardedStore(r), as(core.RoleChange, text("a", "A2")))
	if r.race != nil || !errors.Is(err, core.ErrVersionConflict) {
		t.Fatalf("an unchanged put raced: %v", err)
	}
	if obj, err := st.GetObject(ctx, "demo", core.KindPrompt, "a"); err != nil || obj.Version != 3 || !jsonIs(obj.Spec, `{"type":"text","text":"A9"}`) {
		t.Fatalf("a = %+v, %v", obj, err)
	}
}

// listRacer runs race once, at the first ListObjects: the state read that follows the guard's dry run.
type listRacer struct {
	core.Store
	race func(ctx context.Context)
}

func (r *listRacer) ListObjects(ctx context.Context, project string, kind core.Kind) ([]core.Object, error) {
	if race := r.race; race != nil {
		r.race = nil
		race(ctx)
	}
	return r.Store.ListObjects(ctx, project, kind)
}

// expected is each put's ExpectedVersion; -1 for none.
func expected(puts []core.PutObject) []int64 {
	out := make([]int64, len(puts))
	for i, p := range puts {
		out[i] = -1
		if p.ExpectedVersion != nil {
			out[i] = *p.ExpectedVersion
		}
	}
	return out
}

func jsonIs(got json.RawMessage, want string) bool {
	var a, b any
	return json.Unmarshal(got, &a) == nil && json.Unmarshal([]byte(want), &b) == nil && reflect.DeepEqual(a, b)
}

func TestGuardDryRun(t *testing.T) {
	ctx := context.Background()
	st := demoStore(t)
	w := guardedStore(st)
	write(t, w, as(core.RoleAdmin, text("a", "A1")))
	last := lastChange(t, st)
	dry := func(p core.PutObject) core.PutObject {
		p.DryRun = true
		return as(core.RoleChange, p)
	}

	// The batch writes v2 and points production at it: the rules see the state after the whole batch.
	objs, changes, err := w.PutMany(ctx, []core.PutObject{dry(labels("a", `{"production":2}`)), dry(text("a", "A2"))})
	if err != nil || len(objs) != 2 || len(changes) != 2 {
		t.Fatalf("dry run: %+v %+v %v", objs, changes, err)
	}
	if objs[0].Kind != core.KindPromptLabels || objs[0].Version != 1 || objs[1].Kind != core.KindPrompt || objs[1].Version != 2 ||
		changes[0].ID != 0 || changes[1].ID != 0 || changes[1].Version != 2 || !jsonIs(changes[0].After, `{"labels":{"production":2}}`) {
		t.Fatalf("dry run: %+v %+v", objs, changes)
	}
	if got := lastChange(t, st); got != last {
		t.Fatal("the dry run wrote")
	}
	if _, err := st.GetObject(ctx, "demo", core.KindPromptLabels, "a"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("labels a after the dry run: %v", err)
	}

	_, _, err = w.PutMany(ctx, []core.PutObject{dry(labels("a", `{"production":2}`))})
	wantRefused(t, err, core.ErrInvalid, "prompt a has no version 2, so label production cannot name it")
	_, _, err = w.Put(ctx, dry(labels("a", `{"production":9}`)))
	wantRefused(t, err, core.ErrInvalid, "prompt a has no version 9, so label production cannot name it")
	if got := lastChange(t, st); got != last {
		t.Fatal("a refused dry run wrote")
	}
}

func TestGuardLockCalled(t *testing.T) {
	st := demoStore(t)
	w := guardedStore(st)
	write(t, w, as(core.RoleAdmin, putObj(core.KindSettings, "project", `{"prompts":{"locked":["a"]}}`)))
	// A change key may not write a locked prompt; an admin may.
	wantRefused(t, put(w, as(core.RoleChange, text("a", "A1"))), core.ErrForbidden,
		"prompt a is locked; only an admin may change it or its labels")
	write(t, w, as(core.RoleAdmin, text("a", "A2")))
}

// A prompts grant on the put lets a write of a locked prompt it covers through, and its labels; never a delete, a
// revert, or a prompt it does not cover.
func TestGuardLockGrant(t *testing.T) {
	st := demoStore(t)
	w := guardedStore(st)
	write(t, w, as(core.RoleAdmin, putObj(core.KindSettings, "project", `{"prompts":{"locked":["app/","b"]}}`)))
	grant := func(p core.PutObject) core.PutObject {
		p = as(core.RoleCall, p)
		p.ActorGrants = []string{core.PromptsGrant("app/")}
		return p
	}
	write(t, w, grant(text("app/a", "A1")), grant(text("app/a", "A2")), grant(labels("app/a", `{"staging":1}`)))
	wantRefused(t, put(w, grant(text("b", "B1"))), core.ErrForbidden,
		"prompt b is locked; only an admin may change it or its labels")
	wantRefused(t, put(w, grant(del(core.KindPromptLabels, "app/a"))), core.ErrForbidden,
		"prompt app/a is locked; only an admin may change it or its labels")
	revert := grant(text("app/a", "A1"))
	revert.RevertOf = new(int64)
	wantRefused(t, put(w, revert), core.ErrForbidden, "prompt app/a is locked; only an admin may change it or its labels")
	// The role alone, with no grant on the put, is refused as before.
	wantRefused(t, put(w, as(core.RoleChange, text("app/a", "A3"))), core.ErrForbidden,
		"prompt app/a is locked; only an admin may change it or its labels")
}

// outerStore is another store wrapper around the guard, as the wrappers of other workstreams are.
type outerStore struct{ core.Store }

func TestCheckMove(t *testing.T) {
	ctx := context.Background()
	st := demoStore(t)
	var seen []MoveInput
	advisory := false
	w := guardedStore(st, testChecks(&seen, &advisory)...)
	write(t, w, as(core.RoleAdmin, text("a", "A1")), as(core.RoleAdmin, text("a", "A2")), as(core.RoleAdmin, text("a", "A3")),
		as(core.RoleAdmin, labels("a", `{"production":1}`)), as(core.RoleAdmin, text("b", "B1")))
	last := lastChange(t, st)
	want := []core.CheckResult{{Name: "pass", OK: true}, {Name: "notThree", Message: "v3 is not allowed"}}

	// The checks run whatever the caller's role would be: CheckMove refuses nothing for a failed check.
	for _, s := range []core.Store{w, outerStore{w}} {
		seen = nil
		results, err := CheckMove(ctx, s, "demo", "a", "production", 3)
		if err != nil || !reflect.DeepEqual(results, want) {
			t.Fatalf("CheckMove(a, production, 3) = %+v, %v", results, err)
		}
		if len(seen) != 1 || seen[0].From != 1 || seen[0].To != 3 || seen[0].Label != "production" {
			t.Fatalf("the checks saw %+v", seen)
		}
	}
	// An unprotected label and a new label run them too.
	if results, err := CheckMove(ctx, w, "demo", "a", "staging", 3); err != nil || !reflect.DeepEqual(results, want) {
		t.Fatalf("CheckMove(a, staging, 3) = %+v, %v", results, err)
	}
	seen = nil
	if results, err := CheckMove(ctx, outerStore{w}, "demo", "b", "production", 1); err != nil || len(results) != 2 || !results[1].OK ||
		len(seen) != 1 || seen[0].From != 0 || seen[0].To != 1 {
		t.Fatalf("CheckMove(b, production, 1) = %+v, %v; seen %+v", results, err, seen)
	}
	if got := lastChange(t, st); got != last {
		t.Fatal("CheckMove wrote")
	}

	_, err := CheckMove(ctx, w, "demo", "a", "production", 9)
	wantRefused(t, err, core.ErrInvalid, "prompt a has no version 9, so label production cannot name it")
	if results, err := CheckMove(ctx, w, "demo", "a", "production", 1); err != nil || len(results) != 0 {
		t.Fatalf("CheckMove to the version the label has = %+v, %v", results, err)
	}
	if got := lastChange(t, st); got != last {
		t.Fatal("CheckMove wrote")
	}
}

func TestIncludeTargets(t *testing.T) {
	for _, c := range []struct {
		spec core.PromptSpec
		want []core.PromptRef
	}{
		{core.PromptSpec{Type: "text", Text: "No includes {{x}}"}, nil},
		{core.PromptSpec{Type: "text", Text: "{{> a}} {{> b@staging}} {{> a}} {{> c@v2}} {{> a@latest}}"},
			[]core.PromptRef{{Name: "a"}, {Name: "b", Label: "staging"}, {Name: "c", Version: 2}, {Name: "a", Label: "latest"}}},
		{core.PromptSpec{Type: "chat", Messages: []core.PromptMessage{{Role: core.RoleSystem, Content: "{{> s}}"}, {Placeholder: "history"},
			{Role: core.RoleUser, Content: "{{> u@v1}} {{> s}}"}}}, []core.PromptRef{{Name: "s"}, {Name: "u", Version: 1}}},
	} {
		if got := includeTargets(c.spec); !reflect.DeepEqual(got, c.want) {
			t.Errorf("includeTargets(%+v) = %+v, want %+v", c.spec, got, c.want)
		}
	}
}

func TestGuardRemoveLabelIncludes(t *testing.T) {
	st := demoStore(t)
	w := guardedStore(st)
	write(t, w, as(core.RoleAdmin, text("a", "A1")), as(core.RoleAdmin, text("a", "A2")),
		as(core.RoleAdmin, labels("a", `{"production":1,"staging":2}`)))

	// An include with no label uses production.
	write(t, st, text("c", "Tone: {{> a}}"))
	wantRefused(t, put(w, as(core.RoleChange, labels("a", `{"staging":2}`))), core.ErrConflict,
		"label production of a is still used by c v1 (an include)")
	// An include at latest uses no label: every label may go.
	write(t, st, text("c", "Tone: {{> a@latest}}"))
	write(t, w, as(core.RoleChange, labels("a", `{}`)))
}

func TestGuardRefusalJoinsProblems(t *testing.T) {
	st := demoStore(t)
	w := guardedStore(st)
	write(t, w, as(core.RoleAdmin, text("a", "A1")))
	wantRefused(t, put(w, as(core.RoleChange, labels("a", `{"production":9,"staging":8}`))), core.ErrInvalid,
		"prompt a has no version 8, so label staging cannot name it; prompt a has no version 9, so label production cannot name it")
}

func TestGuardIgnoresProblemsAlreadyThere(t *testing.T) {
	st := demoStore(t)
	w := guardedStore(st)
	write(t, w, as(core.RoleAdmin, text("a", "A1")))
	// Written past the guard: a label and a binding that name a version a does not have.
	write(t, st, labels("a", `{"qa":9}`), putObj(core.KindSettings, "project", `{"defaults":{"prompt":{"name":"a","version":9}}}`))

	// A batch that leaves them as they were is not refused for them.
	write(t, w, as(core.RoleChange, labels("a", `{"qa":9,"production":1}`)), as(core.RoleChange, text("b", "B1")))
	// One that writes them again is.
	wantRefused(t, put(w, as(core.RoleChange, putObj(core.KindSettings, "project",
		`{"defaults":{"prompt":{"name":"a","version":9},"max_tokens":10}}`))), core.ErrInvalid,
		"settings project binds prompt a@v9, and a has no version 9")
}

// countingStore counts what reaches the store beneath it.
type countingStore struct {
	core.Store
	gets     int                     // GetObject calls
	lists    map[core.Kind]int       // ListObjects calls by kind
	dryRuns  int                     // Put and PutMany calls that are dry runs
	versions []core.ObjectVersionRef // every version GetObjectVersions was asked for
}

func (c *countingStore) GetObject(ctx context.Context, project string, kind core.Kind, name string) (*core.Object, error) {
	c.gets++
	return c.Store.GetObject(ctx, project, kind, name)
}

func (c *countingStore) ListObjects(ctx context.Context, project string, kind core.Kind) ([]core.Object, error) {
	if c.lists == nil {
		c.lists = map[core.Kind]int{}
	}
	c.lists[kind]++
	return c.Store.ListObjects(ctx, project, kind)
}

func (c *countingStore) Put(ctx context.Context, in core.PutObject) (*core.Object, *core.Change, error) {
	if in.DryRun {
		c.dryRuns++
	}
	return c.Store.Put(ctx, in)
}

func (c *countingStore) PutMany(ctx context.Context, puts []core.PutObject) ([]core.Object, []core.Change, error) {
	if len(puts) > 0 && puts[0].DryRun {
		c.dryRuns++
	}
	return c.Store.PutMany(ctx, puts)
}

func (c *countingStore) GetObjectVersions(ctx context.Context, project string, kind core.Kind, refs []core.ObjectVersionRef) ([]core.Change, error) {
	c.versions = append(c.versions, refs...)
	return c.Store.GetObjectVersions(ctx, project, kind, refs)
}

func TestGuardReadsOtherKindsOnce(t *testing.T) {
	ctx := context.Background()
	st := demoStore(t)
	vendor := func(name string) core.PutObject {
		return putObj(core.KindVendor, name, `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`)
	}
	write(t, st, vendor("fake-a"), vendor("fake-b"), vendor("fake-c"))
	c := &countingStore{Store: st}

	// An apply of an export: a prompt, and three vendors as they are, each pinned from one read of the kind.
	if _, _, err := guardedStore(c).PutMany(ctx, []core.PutObject{as(core.RoleChange, text("a", "A1")),
		as(core.RoleChange, vendor("fake-a")), as(core.RoleChange, vendor("fake-b")), as(core.RoleChange, vendor("fake-c"))}); err != nil {
		t.Fatal(err)
	}
	if c.gets != 0 || c.lists[core.KindVendor] != 1 {
		t.Fatalf("%d GetObject calls and %d vendor lists, want 0 and 1", c.gets, c.lists[core.KindVendor])
	}
	if obj, err := st.GetObject(ctx, "demo", core.KindPrompt, "a"); err != nil || obj.Version != 1 {
		t.Fatalf("a = %+v, %v", obj, err)
	}
}

func TestGuardDryRunOnce(t *testing.T) {
	ctx := context.Background()
	st := demoStore(t)
	var seen []MoveInput
	advisory := false
	c := &countingStore{Store: st}
	w := guardedStore(c, testChecks(&seen, &advisory)...)
	write(t, w, as(core.RoleAdmin, text("a", "A1")), as(core.RoleAdmin, text("a", "A2")), as(core.RoleAdmin, labels("a", `{"production":1}`)))
	last := lastChange(t, st)

	// CheckMove, as the check route runs it for a read key: one dry run reaches the store, so one write transaction.
	c.dryRuns = 0
	if results, err := CheckMove(ctx, w, "demo", "a", "production", 2); err != nil || len(results) != 2 {
		t.Fatalf("CheckMove = %+v, %v", results, err)
	}
	if c.dryRuns != 1 {
		t.Fatalf("CheckMove sent %d dry runs to the store, want 1", c.dryRuns)
	}

	// A dry run answers as the store beneath does.
	dry := func(p core.PutObject) core.PutObject {
		p.DryRun = true
		return as(core.RoleChange, p)
	}
	c.dryRuns = 0
	obj, ch, err := w.Put(ctx, dry(text("a", "A3")))
	if err != nil || obj == nil || obj.Version != 3 || ch == nil || ch.ID != 0 || ch.Version != 3 {
		t.Fatalf("dry Put = %+v, %+v, %v", obj, ch, err)
	}
	obj, ch, err = w.Put(ctx, dry(text("a", "A2")))
	if !errors.Is(err, core.ErrNoChange) || obj == nil || obj.Version != 2 || ch != nil {
		t.Fatalf("unchanged dry Put = %+v, %+v, %v", obj, ch, err)
	}
	objs, changes, err := w.PutMany(ctx, []core.PutObject{dry(labels("a", `{"production":2}`))})
	if err != nil || len(objs) != 1 || len(changes) != 1 || changes[0].ID != 0 || !jsonIs(changes[0].After, `{"labels":{"production":2}}`) {
		t.Fatalf("dry PutMany = %+v, %+v, %v", objs, changes, err)
	}
	objs, changes, err = w.PutMany(ctx, []core.PutObject{dry(text("a", "A2"))})
	if err != nil || objs == nil || changes == nil || len(objs) != 0 || len(changes) != 0 {
		t.Fatalf("unchanged dry PutMany = %+v, %+v, %v", objs, changes, err)
	}
	if c.dryRuns != 4 || lastChange(t, st) != last {
		t.Fatalf("%d dry runs for 4 dry writes, last change %d (want %d)", c.dryRuns, lastChange(t, st), last)
	}

	// A batch that mixes dry runs and writes is the store's to refuse, as before.
	_, _, err = w.PutMany(ctx, []core.PutObject{dry(text("a", "A3")), as(core.RoleChange, text("b", "B1"))})
	if !errors.Is(err, core.ErrInvalid) || lastChange(t, st) != last {
		t.Fatalf("a mixed batch: %v", err)
	}
}

func TestGuardCheckMarkOnlyOnDryRun(t *testing.T) {
	ctx := context.Background()
	st := demoStore(t)
	var seen []MoveInput
	advisory := false
	w := guardedStore(st, testChecks(&seen, &advisory)...)
	admin := func(p core.PutObject) core.PutObject { return as(core.RoleAdmin, p) }
	write(t, w, admin(putObj(core.KindSettings, "project", `{"prompts":{"locked":["a"]}}`)),
		admin(text("a", "A1")), admin(text("a", "A2")), admin(labels("a", `{"production":1}`)),
		admin(text("b", "B1")), admin(text("b", "B2")), admin(text("b", "B3")), admin(labels("b", `{"production":1}`)))
	last := lastChange(t, st)

	// A write that carries CheckMove's mark is guarded as always: the lock and a failed check refuse it.
	marked := context.WithValue(ctx, checkAllKey{}, &checkAll{})
	_, _, err := w.Put(marked, as(core.RoleChange, labels("a", `{"production":2}`)))
	wantRefused(t, err, core.ErrForbidden, "prompt a is locked; only an admin may change it or its labels")
	_, _, err = w.Put(marked, as(core.RoleChange, labels("b", `{"production":3}`)))
	if !errors.Is(err, core.ErrCheckFailed) {
		t.Fatalf("a marked write to a failing version: %v", err)
	}
	if got := lastChange(t, st); got != last {
		t.Fatalf("last change %d, want %d: a marked write passed the guard", got, last)
	}
}

// failingVersions fails a GetObjectVersions that asks for version, while on, with err, as a store that went down
// does.
type failingVersions struct {
	core.Store
	on      bool
	version int64
	err     error
}

func (f *failingVersions) GetObjectVersions(ctx context.Context, project string, kind core.Kind, refs []core.ObjectVersionRef) ([]core.Change, error) {
	if f.on && slices.ContainsFunc(refs, func(r core.ObjectVersionRef) bool { return r.Version == f.version }) {
		return nil, f.err
	}
	return f.Store.GetObjectVersions(ctx, project, kind, refs)
}

func TestGuardCheckStoreFailure(t *testing.T) {
	ctx := context.Background()
	st := demoStore(t)
	boom := errors.New("connection reset by peer")
	f := &failingVersions{Store: st, err: boom}
	w := guardedStore(f, DefaultChecks()...)
	write(t, w, as(core.RoleAdmin, text("a", "A1")), as(core.RoleAdmin, text("a", "A2")), as(core.RoleAdmin, text("a", "A3")),
		as(core.RoleAdmin, labels("a", `{"production":1}`)))
	last := lastChange(t, st)

	// The state after the move holds v2 (the label) and v3 (the newest). The variables check reads v1, the
	// version behind the label now, and the store fails: that is the answer, not a failed check.
	f.on, f.version = true, 1
	err := put(w, as(core.RoleChange, labels("a", `{"production":2}`)))
	if !errors.Is(err, boom) || errors.Is(err, core.ErrCheckFailed) {
		t.Fatalf("a move whose check could not read: %v", err)
	}
	if got := lastChange(t, st); got != last {
		t.Fatal("a move whose check could not read wrote")
	}

	if _, err := CheckMove(ctx, w, "demo", "a", "production", 2); !errors.Is(err, boom) {
		t.Fatalf("CheckMove whose check could not read: %v", err)
	}
}

func TestRulesReadIncludesOnce(t *testing.T) {
	// 200 live prompts, each including base; the batch deletes, or removes a label of, n prompts nothing includes.
	after := &state{prompts: map[string]*promptState{}}
	for i := range 200 {
		after.prompts[fmt.Sprintf("p%03d", i)] = &promptState{newest: 1,
			specs: map[int64]core.PromptSpec{1: {Type: "text", Text: "Hi {{> base}} and {{name}}"}}}
	}
	deletes := func(n int) *batch {
		b := &batch{project: "demo", after: after}
		for i := range n {
			b.changes = append(b.changes, core.Change{Kind: core.KindPrompt, Name: fmt.Sprintf("gone%03d", i), Before: json.RawMessage(`{}`)})
		}
		return b
	}
	removals := func(n int) *batch {
		b := &batch{project: "demo", after: after, before: map[core.Kind]map[string]core.Object{core.KindPromptLabels: {}}}
		for i := range n {
			name := fmt.Sprintf("l%03d", i)
			b.before[core.KindPromptLabels][name] = core.Object{Spec: json.RawMessage(`{"labels":{"qa":1}}`)}
			b.changes = append(b.changes, core.Change{Kind: core.KindPromptLabels, Name: name, After: json.RawMessage(`{"labels":{}}`)})
		}
		return b
	}
	allocs := func(rule func() error) float64 {
		return testing.AllocsPerRun(5, func() {
			if err := rule(); err != nil {
				t.Fatal(err)
			}
		})
	}
	// Reading the includes once per batch, the cost barely grows with n; once per delete or removal, it grows n-fold.
	if one, many := allocs(deletes(1).deleteRule), allocs(deletes(20).deleteRule); many > 2*one {
		t.Errorf("deleteRule: %.0f allocations for 1 delete, %.0f for 20", one, many)
	}
	if one, many := allocs(removals(1).labelRemovalRule), allocs(removals(20).labelRemovalRule); many > 2*one {
		t.Errorf("labelRemovalRule: %.0f allocations for 1 removal, %.0f for 20", one, many)
	}
}

func TestLoadReadsOnlyItsPrompt(t *testing.T) {
	ctx := context.Background()
	st := demoStore(t)
	write(t, st, text("base", "B1"), text("base", "B2"), labels("base", `{"production":1}`),
		text("a", "Hi {{> base}}"), text("a", "Hi again"),
		text("other", "O1"), text("other", "O2"), labels("other", `{"production":1}`))
	c := &countingStore{Store: st}

	rp, err := Load(ctx, c, "demo", core.PromptRef{Name: "a", Version: 1})
	if err != nil || rp.Version != 1 || rp.Text != "Hi B1" {
		t.Fatalf("Load(a@v1) = %+v, %v", rp, err)
	}
	// It reads a v1 and the version its include names, and lists only the two prompt kinds.
	if want := []core.ObjectVersionRef{{Name: "a", Version: 1}, {Name: "base", Version: 1}}; !slices.Equal(c.versions, want) {
		t.Fatalf("read versions %+v, want %+v", c.versions, want)
	}
	if want := map[core.Kind]int{core.KindPrompt: 1, core.KindPromptLabels: 1}; !reflect.DeepEqual(c.lists, want) {
		t.Fatalf("listed kinds %v, want %v", c.lists, want)
	}
}

// TestGuardAnswersStoreWarningsOnce: the guard's dry run runs the store's checks before the write runs them again,
// so a warning the store adds (here thinking_level) must reach the answer once, through Put and PutMany, dry run
// or not.
func TestGuardAnswersStoreWarningsOnce(t *testing.T) {
	st := demoStore(t)
	w := guardedStore(st)
	write(t, w,
		putObj(core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`),
		putObj(core.KindModel, "small-1", `{"types":["chat"],"capabilities":{"thinking_levels":["low","high"]},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-1"}]}]}`),
		putObj(core.KindGroup, "support", `{}`),
		putObj(core.KindOperation, "support.plain", `{"group":"support","type":"chat","settings":{"model":"small-1"}}`))
	for i, level := range []string{"max", "medium", "minimal", "none"} {
		in := putObj(core.KindGroup, "support", `{"settings":{"thinking":"`+level+`"}}`)
		in.DryRun = i%2 == 0
		var warnings []core.CheckResult
		ctx := core.CollectWarnings(context.Background(), &warnings)
		var err error
		if i < 2 {
			_, _, err = w.Put(ctx, in)
		} else {
			_, _, err = w.PutMany(ctx, []core.PutObject{in})
		}
		if err != nil {
			t.Fatalf("group thinking %s: %v", level, err)
		}
		if len(warnings) != 1 || warnings[0].Name != "thinking_level" ||
			!strings.HasPrefix(warnings[0].Message, "operation support.plain takes thinking "+level+" from group support, but model small-1 has only low and high") {
			t.Errorf("group thinking %s (dry run %v): warnings %+v, want one thinking_level", level, in.DryRun, warnings)
		}
	}
}
