// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// refsClean is a registry in which every name resolves.
var refsClean = map[store.ObjKey]string{
	{Kind: core.KindVendor, Name: "fake-a"}:           `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`,
	{Kind: core.KindModel, Name: "small-1"}:           `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-1"}]}]}`,
	{Kind: core.KindGroup, Name: "support"}:           `{"settings":{"model":"small-1"}}`,
	{Kind: core.KindOperation, Name: "support.reply"}: `{"group":"support","type":"chat","settings":{"model":"small-1"}}`,
	{Kind: core.KindOverride, Name: "t0"}:             `{"tenant":"t0","operation":"support.reply","settings":{"model":"small-1"}}`,
	{Kind: core.KindSettings, Name: "project"}:        `{"defaults":{"model":"small-1"}}`,
}

func TestRefProblems(t *testing.T) {
	key := func(kind core.Kind, name string) store.ObjKey { return store.ObjKey{Kind: kind, Name: name} }
	for _, c := range []struct {
		name     string
		kind     core.Kind
		obj      string
		spec     string
		want     string       // "" means no problem
		from, to store.ObjKey // of the problem, when want is set
	}{
		{"clean", core.KindGroup, "support", `{"settings":{"model":"small-1"}}`, "", store.ObjKey{}, store.ObjKey{}},
		{"model routes to a missing vendor", core.KindModel, "small-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-z","vendor_model":"z-1"}]}]}`,
			"model small-1 routes to vendor fake-z, which does not exist", key(core.KindModel, "small-1"), key(core.KindVendor, "fake-z")},
		{"project defaults name a missing model", core.KindSettings, "project", `{"defaults":{"model":"nope-9"}}`,
			"settings project names model nope-9, which does not exist", key(core.KindSettings, "project"), key(core.KindModel, "nope-9")},
		{"group names a missing model", core.KindGroup, "support", `{"settings":{"model":"nope-9"}}`,
			"group support names model nope-9, which does not exist", key(core.KindGroup, "support"), key(core.KindModel, "nope-9")},
		{"operation names a missing model", core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"model":"nope-9"}}`,
			"operation support.reply names model nope-9, which does not exist", key(core.KindOperation, "support.reply"), key(core.KindModel, "nope-9")},
		{"variant names a missing model", core.KindOperation, "support.reply", `{"group":"support","type":"chat","variants":[
			{"name":"a","weight":50},{"name":"b","weight":50,"settings":{"model":"nope-9"}}]}`,
			"operation support.reply names model nope-9, which does not exist", key(core.KindOperation, "support.reply"), key(core.KindModel, "nope-9")},
		{"override names a missing model", core.KindOverride, "t0", `{"tenant":"t0","operation":"support.reply","settings":{"model":"nope-9"}}`,
			"override t0 names model nope-9, which does not exist", key(core.KindOverride, "t0"), key(core.KindModel, "nope-9")},
		{"operation in a missing group", core.KindOperation, "x.y", `{"group":"nogroup","type":"chat"}`,
			"operation x.y is in group nogroup, which does not exist", key(core.KindOperation, "x.y"), key(core.KindGroup, "nogroup")},
		{"operation in group unsorted", core.KindOperation, "x.y", `{"group":"unsorted","type":"chat"}`, "", store.ObjKey{}, store.ObjKey{}},
		{"override names a missing operation", core.KindOverride, "t1", `{"tenant":"t1","operation":"x.y","settings":{"max_tokens":10}}`,
			"override t1 names operation x.y, which does not exist", key(core.KindOverride, "t1"), key(core.KindOperation, "x.y")},
		{"override names a missing group", core.KindOverride, "t1", `{"tenant":"t1","group":"nogroup","settings":{"max_tokens":10}}`,
			"override t1 names group nogroup, which does not exist", key(core.KindOverride, "t1"), key(core.KindGroup, "nogroup")},
		{"override on group unsorted", core.KindOverride, "t1", `{"tenant":"t1","group":"unsorted","settings":{"max_tokens":10}}`, "", store.ObjKey{}, store.ObjKey{}},
		{"operation binds a missing prompt", core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"prompt":{"name":"p1"}}}`,
			"operation support.reply binds prompt p1, which does not exist", key(core.KindOperation, "support.reply"), key(core.KindPrompt, "p1")},
		{"vendor order outside the model's route", core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"vendors":["fake-b"]}}`,
			"operation support.reply: vendors names fake-b, which is not in the route of model small-1", key(core.KindOperation, "support.reply"), key(core.KindModel, "small-1")},
		{"an object that does not decode still exists", core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1","unknown_field":"eu"}`,
			"", store.ObjKey{}, store.ObjKey{}},
	} {
		objs := map[store.ObjKey]json.RawMessage{}
		for k, spec := range refsClean {
			objs[k] = json.RawMessage(spec)
		}
		objs[key(c.kind, c.obj)] = json.RawMessage(c.spec)
		got := store.RefProblems(objs)
		// catalog: a missing model name is a problem to family <name> too, with the same text; this test reads the model one.
		got = slices.DeleteFunc(got, func(p store.RefProblem) bool { return p.To.Kind == core.KindFamily })
		switch {
		case c.want == "" && len(got) != 0:
			t.Errorf("%s: got %+v, want no problem", c.name, got)
		case c.want != "" && (len(got) != 1 || got[0].Text != c.want || got[0].From != c.from || got[0].To != c.to):
			t.Errorf("%s: got %+v, want one problem %q from %v to %v", c.name, got, c.want, c.from, c.to)
		}
	}

	// Problems come sorted by text.
	objs := map[store.ObjKey]json.RawMessage{}
	for k, spec := range refsClean {
		objs[k] = json.RawMessage(spec)
	}
	delete(objs, key(core.KindModel, "small-1"))
	var texts []string
	for _, p := range store.RefProblems(objs) {
		texts = append(texts, p.Text)
	}
	texts = slices.Compact(texts) // catalog: each text is a problem to model small-1 and to family small-1
	want := []string{
		"group support names model small-1, which does not exist",
		"operation support.reply names model small-1, which does not exist",
		"override t0 names model small-1, which does not exist",
		"settings project names model small-1, which does not exist",
	}
	if strings.Join(texts, "\n") != strings.Join(want, "\n") {
		t.Errorf("without model small-1: got %q, want %q", texts, want)
	}
}

// TestWriteRefusesMissingNames: every write is checked for the names it leaves, against the registry as the write
// leaves it, and only a problem the write adds refuses it.
func TestWriteRefusesMissingNames(t *testing.T) {
	ctx := context.Background()
	st := refsStore(t)
	obj := func(kind core.Kind, name, spec string) core.PutObject {
		return core.PutObject{Project: "demo", Kind: kind, Name: name, Spec: json.RawMessage(spec), Reason: "test", Actor: "admin", ActorKind: "key"}
	}
	del := func(kind core.Kind, name string) core.PutObject {
		return core.PutObject{Project: "demo", Kind: kind, Name: name, Delete: true, Reason: "test", Actor: "admin", ActorKind: "key"}
	}
	last := func() int64 {
		t.Helper()
		id, err := st.LastChangeID(ctx, "demo")
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	refused := func(what string, err error, kind error, want ...string) {
		t.Helper()
		if !errors.Is(err, kind) {
			t.Fatalf("%s: got %v, want %v", what, err, kind)
		}
		for _, w := range want {
			if !strings.Contains(err.Error(), w) {
				t.Fatalf("%s: %q does not name %q", what, err, w)
			}
		}
	}

	before := last()
	_, _, err := st.Put(ctx, obj(core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"model":"nope-9"}}`))
	refused("an operation on a missing model", err, core.ErrInvalid,
		"this change names objects that do not exist: operation support.reply names model nope-9, which does not exist")
	dry := obj(core.KindOperation, "x.y", `{"group":"nogroup","type":"chat"}`)
	dry.DryRun = true
	_, _, err = st.Put(ctx, dry)
	refused("a dry run in a missing group", err, core.ErrInvalid, "operation x.y is in group nogroup, which does not exist")
	_, _, err = st.Put(ctx, obj(core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"prompt":{"name":"p1"}}}`))
	refused("a prompt binding", err, core.ErrInvalid,
		"this change names objects that do not exist: operation support.reply binds prompt p1, which does not exist")
	_, _, err = st.PutMany(ctx, []core.PutObject{obj(core.KindModel, "small-2", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-z","vendor_model":"z-1"}]}]}`)})
	refused("a model on a missing vendor", err, core.ErrInvalid, "model small-2 routes to vendor fake-z, which does not exist")
	if got := last(); got != before {
		t.Fatalf("refused writes moved the last change from %d to %d", before, got)
	}
	if o, err := st.GetObject(ctx, "demo", core.KindOperation, "support.reply"); err != nil || !strings.Contains(string(o.Spec), "small-1") {
		t.Fatalf("support.reply after the refused writes: %+v %v", o, err)
	}

	// A batch is checked as a whole: an operation may come before its group.
	if _, _, err := st.PutMany(ctx, []core.PutObject{
		obj(core.KindOperation, "billing.run", `{"group":"billing","type":"chat","settings":{"model":"small-1"}}`),
		obj(core.KindGroup, "billing", `{}`),
	}); err != nil {
		t.Fatalf("an operation, then its group, in one batch: %v", err)
	}
	if _, _, err := st.Put(ctx, obj(core.KindOperation, "misc.thing", `{"group":"unsorted","type":"chat"}`)); err != nil {
		t.Fatalf("an operation in group unsorted: %v", err)
	}

	// Deleting what something uses is a conflict that names the users.
	before = last()
	_, _, err = st.Put(ctx, del(core.KindGroup, "support"))
	refused("delete group support", err, core.ErrConflict, "group support is still used by operation support.reply")
	_, _, err = st.Put(ctx, del(core.KindModel, "small-1"))
	refused("delete model small-1", err, core.ErrConflict,
		"model small-1 is still used by group support, operation billing.run, operation support.reply")
	_, _, err = st.Put(ctx, del(core.KindVendor, "fake-a"))
	refused("delete vendor fake-a", err, core.ErrConflict, "vendor fake-a is still used by model small-1")
	_, _, err = st.PutMany(ctx, []core.PutObject{del(core.KindModel, "small-1"), del(core.KindGroup, "billing")})
	refused("delete model small-1 and group billing", err, core.ErrConflict,
		"group billing is still used by operation billing.run; model small-1 is still used by group support, operation billing.run, operation support.reply")
	if got := last(); got != before {
		t.Fatalf("refused deletes moved the last change from %d to %d", before, got)
	}
	if _, err := st.GetObject(ctx, "demo", core.KindGroup, "support"); err != nil {
		t.Fatalf("group support after a refused delete: %v", err)
	}
	// Deleting the users first, in the same batch, is fine.
	if _, _, err := st.PutMany(ctx, []core.PutObject{del(core.KindOperation, "billing.run"), del(core.KindGroup, "billing")}); err != nil {
		t.Fatalf("delete an operation and its group: %v", err)
	}

	// A problem already in the registry does not block an unrelated write.
	if _, err := st.Pool().Exec(ctx, `UPDATE registry_objects SET deleted = true WHERE project = 'demo' AND kind = 'group' AND name = 'support'`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.Put(ctx, obj(core.KindModel, "small-1", `{"types":["chat"],"price":{"input":3},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-1"}]}]}`)); err != nil {
		t.Fatalf("a price edit beside a dangling group: %v", err)
	}
	_, _, err = st.Put(ctx, obj(core.KindOperation, "support.other", `{"group":"support","type":"chat"}`))
	refused("a new operation in the dangling group", err, core.ErrInvalid, "operation support.other is in group support, which does not exist")
}

// refsStore is a store with project demo holding vendor fake-a, model small-1 routed to it, group support and
// operation support.reply on small-1.
func refsStore(t *testing.T) *store.PG {
	t.Helper()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	putClean(t, st, core.KindVendor, core.KindModel, core.KindGroup, core.KindOperation)
	return st
}

// putClean writes the objects of refsClean of these kinds to project demo, in this order.
func putClean(t *testing.T, st *store.PG, kinds ...core.Kind) {
	t.Helper()
	for _, kind := range kinds {
		for k, spec := range refsClean {
			if k.Kind != kind {
				continue
			}
			if _, _, err := st.Put(context.Background(), core.PutObject{Project: "demo", Kind: k.Kind, Name: k.Name,
				Spec: json.RawMessage(spec), Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
				t.Fatalf("put %v: %v", k, err)
			}
		}
	}
}

// TestRefRules checks the foundation's rules and their order; the prompt binding rule is one of them.
func TestRefRules(t *testing.T) {
	want := []string{"modelVendorRule", "modelAliasRule", "settingsModelRule", "promptBindingRule", "vendorOrderRule", "operationGroupRule", "overrideTargetRule"}
	want = append(want,
		// ab: an experiment names an operation that exists
		"experimentRefs",
		// evals: a suite names rubrics and judges that exist
		"evalsRefRule",
		// budgets: a budget names what exists
		"budgetRefsRule",

		// rate limits: a rate limit names what exists
		"rateLimitRefsRule",
		// rate limits: a route entry names a rate limit at entry that exists
		"entryRateLimitRule",

		// observability: an alert names channels that exist
		"channelRule",

		// catalog: a family names models that exist
		"familyCurrentRule",
	)
	if got := store.RefRuleNames(); !slices.Equal(got, want) {
		t.Errorf("refRules: got %q, want %q", got, want)
	}
}

// TestModelNameKinds: with a test-only kind in modelNameKinds, a setting may name an object of that kind, and
// deleting that object while a setting names it is refused as still used. Not parallel: it changes package lists.
func TestModelNameKinds(t *testing.T) {
	const alias core.Kind = "test-alias"
	store.AddModelNameKind(t, alias)
	key := func(kind core.Kind, name string) store.ObjKey { return store.ObjKey{Kind: kind, Name: name} }

	objs := map[store.ObjKey]json.RawMessage{}
	for k, spec := range refsClean {
		objs[k] = json.RawMessage(spec)
	}
	objs[key(alias, "swift")] = json.RawMessage(`{}`)
	objs[key(core.KindSettings, "project")] = json.RawMessage(`{"defaults":{"model":"swift"}}`)
	if got := store.RefProblems(objs); len(got) != 0 {
		t.Errorf("a setting that names a test-alias: got %+v, want no problem", got)
	}
	// A name no kind holds is one text, as a problem to each kind it could be.
	delete(objs, key(alias, "swift"))
	got := store.RefProblems(objs)
	const text = "settings project names model swift, which does not exist"
	// catalog: and to family swift, first by its key.
	if len(got) != 3 || got[0].Text != text || got[1].Text != text || got[2].Text != text || got[0].To != key(core.KindFamily, "swift") ||
		got[1].To != key(core.KindModel, "swift") || got[2].To != key(alias, "swift") {
		t.Errorf("without test-alias swift: got %+v, want %q to family swift, model swift and test-alias swift", got, text)
	}

	// Through the store: the store takes the kind only while it is in core.AllKinds.
	allKinds := core.AllKinds
	core.AllKinds = append(slices.Clone(allKinds), alias)
	t.Cleanup(func() { core.AllKinds = allKinds })
	ctx := context.Background()
	st := refsStore(t)
	if _, err := st.Pool().Exec(ctx, `INSERT INTO registry_objects (project, kind, name, version, spec, updated_by)
		VALUES ('demo', $1, 'swift', 1, '{}', 'test')`, string(alias)); err != nil {
		t.Fatal(err)
	}
	put := func(in core.PutObject) error {
		in.Project, in.Reason, in.Actor, in.ActorKind = "demo", "test", "admin", "key"
		_, _, err := st.Put(ctx, in)
		return err
	}
	if err := put(core.PutObject{Kind: core.KindSettings, Name: "project", Spec: json.RawMessage(`{"defaults":{"model":"swift"}}`)}); err != nil {
		t.Fatalf("settings that name test-alias swift: %v", err)
	}
	err := put(core.PutObject{Kind: alias, Name: "swift", Delete: true})
	if want := "test-alias swift is still used by settings project"; !errors.Is(err, core.ErrConflict) || err.Error() != want {
		t.Fatalf("delete test-alias swift: got %v, want conflict %q", err, want)
	}
	// A missing name is named once, though it is a problem to each kind.
	err = put(core.PutObject{Kind: core.KindGroup, Name: "support", Spec: json.RawMessage(`{"settings":{"model":"nope-9"}}`)})
	if want := "this change names objects that do not exist: group support names model nope-9, which does not exist"; !errors.Is(err, core.ErrInvalid) || err.Error() != want {
		t.Fatalf("a group on a missing model: got %v, want invalid %q", err, want)
	}
}
