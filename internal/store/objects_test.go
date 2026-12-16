// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// newProject creates a project and its admin key, as POST /admin/v1/projects does with the bootstrap token.
func newProject(t *testing.T, st *store.PG, name string) {
	t.Helper()
	admin := core.APIKey{ID: core.NewID(), Project: name, Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_" + name}
	if _, err := st.CreateProject(context.Background(), name, admin, "hash-"+name, false); err != nil {
		t.Fatal(err)
	}
}

func TestPutVersionsChangesAndDryRun(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	zero := int64(0)
	put := func(spec string, edit ...func(*core.PutObject)) (*core.Object, *core.Change, error) {
		in := core.PutObject{Project: "demo", Kind: core.KindGroup, Name: "support",
			Spec: json.RawMessage(spec), Reason: "test", Actor: "admin", ActorKind: "key"}
		for _, e := range edit {
			e(&in)
		}
		return st.Put(ctx, in)
	}
	createOnly := func(in *core.PutObject) { in.ExpectedVersion = &zero }

	obj, ch, err := put(`{"owners":["a@example.com"]}`, createOnly)
	if err != nil || obj.Version != 1 || ch.ID == 0 || ch.Before != nil || ch.After == nil || obj.UpdatedBy != "admin" {
		t.Fatalf("create: %+v %+v %v", obj, ch, err)
	}
	if _, _, err := put(`{"owners":["a@example.com"]}`); !errors.Is(err, core.ErrNoChange) {
		t.Fatalf("same spec: want ErrNoChange, got %v", err)
	}
	if _, _, err := put(`{}`, createOnly); !errors.Is(err, core.ErrVersionConflict) {
		t.Fatalf("create twice: want ErrVersionConflict, got %v", err)
	}
	if _, _, err := put(`{"nope":1}`); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("unknown field: want ErrInvalid, got %v", err)
	}
	if _, _, err := put(`{}`, func(in *core.PutObject) { in.Actor = "" }); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("no actor: want ErrInvalid, got %v", err)
	}

	last, _ := st.LastChangeID(ctx, "demo")
	obj, ch, err = put(`{"owners":["b@example.com"]}`, func(in *core.PutObject) { in.DryRun = true })
	if err != nil || ch.ID != 0 || obj.Version != 2 {
		t.Fatalf("dry run: %+v %+v %v", obj, ch, err)
	}
	if got, _ := st.GetObject(ctx, "demo", core.KindGroup, "support"); got.Version != 1 {
		t.Fatalf("dry run wrote version %d", got.Version)
	}
	if now, _ := st.LastChangeID(ctx, "demo"); now != last {
		t.Fatalf("dry run wrote a change row")
	}

	obj, ch, err = put(`{"owners":["b@example.com"]}`)
	if err != nil || obj.Version != 2 || ch.Before == nil {
		t.Fatalf("update: %+v %+v %v", obj, ch, err)
	}
	if _, _, err := st.Put(ctx, core.PutObject{Project: "demo", Kind: core.KindGroup, Name: "support",
		Delete: true, Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetObject(ctx, "demo", core.KindGroup, "support"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("after delete: want ErrNotFound, got %v", err)
	}
	obj, ch, err = put(`{}`, createOnly)
	if err != nil || obj.Version != 4 || ch.Before != nil {
		t.Fatalf("re-create: %+v %+v %v", obj, ch, err)
	}

	changes, err := st.ListChanges(ctx, "demo", core.KindGroup, "support", 0, 0)
	if err != nil || len(changes) != 4 || changes[0].Version != 4 || changes[3].Version != 1 {
		t.Fatalf("changes: %+v %v", changes, err)
	}
	older, err := st.ListChanges(ctx, "demo", core.KindGroup, "support", changes[1].ID, 0)
	if err != nil || len(older) != 2 || older[0].Version != 2 || older[1].Version != 1 {
		t.Fatalf("changes before %d: %+v %v", changes[1].ID, older, err)
	}
	snap, err := st.LoadSnapshot(ctx, "demo")
	if err != nil || snap.LastChangeID != ch.ID {
		t.Fatalf("snapshot: %+v %v", snap, err)
	}
	if _, ok := snap.Groups["support"]; !ok || snap.Operations == nil || snap.Vendors == nil {
		t.Fatalf("snapshot maps: %+v", snap)
	}
}

func TestPutRefusesBadInput(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	base := core.PutObject{Project: "demo", Kind: core.KindGroup, Name: "support",
		Spec: json.RawMessage(`{}`), Reason: "test", Actor: "admin", ActorKind: "key"}
	for name, edit := range map[string]func(*core.PutObject){
		"kind key":          func(in *core.PutObject) { in.Kind = core.KindKey },
		"kind secret":       func(in *core.PutObject) { in.Kind = core.KindSecret },
		"unknown kind":      func(in *core.PutObject) { in.Kind = "nope" },
		"bad name":          func(in *core.PutObject) { in.Name = "Bad Name" },
		"settings name":     func(in *core.PutObject) { in.Kind, in.Name = core.KindSettings, "other" },
		"no actor":          func(in *core.PutObject) { in.Actor = "" },
		"actor kind":        func(in *core.PutObject) { in.ActorKind = "bootstrap" },
		"spec not object":   func(in *core.PutObject) { in.Spec = json.RawMessage(`[]`) },
		"invalid operation": func(in *core.PutObject) { in.Kind = core.KindOperation },
	} {
		in := base
		edit(&in)
		if _, _, err := st.Put(ctx, in); !errors.Is(err, core.ErrInvalid) {
			t.Errorf("%s: want ErrInvalid, got %v", name, err)
		}
	}
	del := base
	del.Delete, del.Spec = true, nil
	if _, _, err := st.Put(ctx, del); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("delete of a missing object: want ErrNotFound, got %v", err)
	}
	other := base
	other.Project = "nope"
	if _, _, err := st.Put(ctx, other); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("unknown project: want ErrNotFound, got %v", err)
	}
	if id, _ := st.LastChangeID(ctx, "demo"); id != 1 {
		t.Errorf("refused puts wrote changes: last change %d, want 1 (the bootstrap key)", id)
	}

	settings := base
	settings.Kind, settings.Name, settings.Spec = core.KindSettings, "project", json.RawMessage(`{"capture_days":7}`)
	if _, _, err := st.Put(ctx, settings); err != nil {
		t.Fatalf("settings: %v", err)
	}
	snap, err := st.LoadSnapshot(ctx, "demo")
	if err != nil || snap.Settings.CaptureDays != 7 {
		t.Fatalf("snapshot settings: %+v %v", snap, err)
	}
}

func TestSpecRoundTripsInStructOrder(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	putClean(t, st, core.KindVendor, core.KindModel, core.KindGroup)
	if _, _, err := st.Put(ctx, core.PutObject{Project: "demo", Kind: core.KindModel, Name: "small-1", Reason: "test", Actor: "admin", ActorKind: "key",
		Spec: json.RawMessage(`{"types":["chat"],"capabilities":{"thinking_levels":["low"]},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-1"}]}]}`)}); err != nil {
		t.Fatal(err) // the operation below asks low of small-1, which a write refuses unless small-1 has it
	}
	// Keys out of struct order, as jsonb would also reorder them.
	spec := `{"settings":{"max_tokens":512,"thinking":"low","model":"small-1"},"type":"chat","group":"support"}`
	obj, _, err := st.Put(ctx, core.PutObject{Project: "demo", Kind: core.KindOperation, Name: "support.reply",
		Spec: json.RawMessage(spec), Reason: "test", Actor: "admin", ActorKind: "key"})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"group":"support","type":"chat","settings":{"model":"small-1","thinking":"low","max_tokens":512}}`
	if string(obj.Spec) != want {
		t.Errorf("put returned spec %s, want %s", obj.Spec, want)
	}
	got, err := st.GetObject(ctx, "demo", core.KindOperation, "support.reply")
	if err != nil || string(got.Spec) != want {
		t.Errorf("get returned spec %s (%v), want %s", got.Spec, err, want)
	}
	list, err := st.ListObjects(ctx, "demo", core.KindOperation)
	if err != nil || len(list) != 1 || string(list[0].Spec) != want {
		t.Errorf("list: %+v %v", list, err)
	}
}

func TestListObjectsSortedAndLive(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	for _, n := range []string{"c", "a", "b"} {
		if _, _, err := st.Put(ctx, core.PutObject{Project: "demo", Kind: core.KindGroup, Name: n,
			Spec: json.RawMessage(`{}`), Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := st.Put(ctx, core.PutObject{Project: "demo", Kind: core.KindGroup, Name: "b",
		Delete: true, Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
		t.Fatal(err)
	}
	list, err := st.ListObjects(ctx, "demo", core.KindGroup)
	if err != nil || len(list) != 2 || list[0].Name != "a" || list[1].Name != "c" {
		t.Fatalf("list: %+v %v", list, err)
	}
	empty, err := st.ListObjects(ctx, "demo", core.KindVendor)
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("empty list: %#v %v", empty, err)
	}
}

func TestPutManyAllOrNothing(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	group := func(name, spec string, edit ...func(*core.PutObject)) core.PutObject {
		in := core.PutObject{Project: "demo", Kind: core.KindGroup, Name: name,
			Spec: json.RawMessage(spec), Reason: "test", Actor: "admin", ActorKind: "key"}
		for _, e := range edit {
			e(&in)
		}
		return in
	}
	zero, five := int64(0), int64(5)
	createOnly := func(in *core.PutObject) { in.ExpectedVersion = &zero }
	dryRun := func(in *core.PutObject) { in.DryRun = true }

	if _, _, err := st.Put(ctx, group("a", `{"owners":["a@example.com"]}`)); err != nil {
		t.Fatal(err)
	}

	objs, chs, err := st.PutMany(ctx, nil)
	if err != nil || objs == nil || chs == nil || len(objs) != 0 || len(chs) != 0 {
		t.Fatalf("no puts: %#v %#v %v", objs, chs, err)
	}

	_, _, err = st.PutMany(ctx, []core.PutObject{
		group("b", `{}`, createOnly),
		group("a", `{}`, func(in *core.PutObject) { in.ExpectedVersion = &five }),
	})
	if !errors.Is(err, core.ErrVersionConflict) || strings.Count(err.Error(), "group a") != 1 {
		t.Fatalf("conflict: want ErrVersionConflict naming group a once, got %v", err)
	}
	// An error whose message does not name the object gets the name in front.
	_, _, err = st.PutMany(ctx, []core.PutObject{group("b", `{}`), group("a", `{"nope":1}`)})
	if !errors.Is(err, core.ErrInvalid) || !strings.HasPrefix(err.Error(), "group a: ") || strings.Count(err.Error(), "group a") != 1 {
		t.Fatalf("bad spec: want ErrInvalid starting with group a, got %v", err)
	}
	if _, err := st.GetObject(ctx, "demo", core.KindGroup, "b"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("b after a failed batch: want ErrNotFound, got %v", err)
	}

	before, _ := st.LastChangeID(ctx, "demo")
	objs, chs, err = st.PutMany(ctx, []core.PutObject{
		group("b", `{}`, createOnly),
		group("a", `{"owners":["a@example.com"]}`),
		group("c", `{}`, createOnly),
	})
	if err != nil || len(objs) != 2 || len(chs) != 2 || objs[0].Name != "b" || objs[1].Name != "c" ||
		chs[0].Name != "b" || chs[1].Name != "c" || chs[0].ID == 0 {
		t.Fatalf("batch: %+v %+v %v", objs, chs, err)
	}
	if after, _ := st.LastChangeID(ctx, "demo"); after != before+2 {
		t.Fatalf("last change moved from %d to %d, want +2", before, after)
	}

	before = chs[1].ID
	objs, chs, err = st.PutMany(ctx, []core.PutObject{
		group("d", `{}`, createOnly, dryRun),
		group("e", `{}`, createOnly, dryRun),
	})
	if err != nil || len(objs) != 2 || len(chs) != 2 || chs[0].ID != 0 || chs[1].ID != 0 || objs[0].Version != 1 {
		t.Fatalf("dry run batch: %+v %+v %v", objs, chs, err)
	}
	if _, err := st.GetObject(ctx, "demo", core.KindGroup, "d"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("dry run wrote d: %v", err)
	}
	if after, _ := st.LastChangeID(ctx, "demo"); after != before {
		t.Fatalf("dry run batch wrote changes: %d -> %d", before, after)
	}

	if _, _, err := st.PutMany(ctx, []core.PutObject{group("f", `{}`), group("g", `{}`, dryRun)}); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("mixed dry run: want ErrInvalid, got %v", err)
	}
	if _, _, err := st.PutMany(ctx, []core.PutObject{group("f", `{}`), group("f", `{"owners":["x@example.com"]}`)}); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("same object twice: want ErrInvalid, got %v", err)
	}
	if _, err := st.GetObject(ctx, "demo", core.KindGroup, "f"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("a refused batch wrote f: %v", err)
	}
}

func TestListChangesPaging(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	for i := 0; i < 5; i++ {
		spec := `{"settings":{"max_tokens":` + string(rune('1'+i)) + `}}`
		if _, _, err := st.Put(ctx, core.PutObject{Project: "demo", Kind: core.KindGroup, Name: "g",
			Spec: json.RawMessage(spec), Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
			t.Fatal(err)
		}
	}
	all, err := st.ListChanges(ctx, "demo", "", "", 0, 0)
	if err != nil || len(all) != 6 { // the bootstrap key's change and five group changes
		t.Fatalf("all: %d %v", len(all), err)
	}
	if all[5].Kind != core.KindKey {
		t.Fatalf("oldest change kind %s, want key", all[5].Kind)
	}
	var paged []core.Change
	var before int64
	for {
		page, err := st.ListChanges(ctx, "demo", "", "", before, 2)
		if err != nil {
			t.Fatal(err)
		}
		if len(page) == 0 {
			break
		}
		if len(page) > 2 {
			t.Fatalf("page of %d, want at most 2", len(page))
		}
		paged = append(paged, page...)
		before = page[len(page)-1].ID
	}
	if len(paged) != len(all) {
		t.Fatalf("paged %d changes, want %d", len(paged), len(all))
	}
	for i := range all {
		if paged[i].ID != all[i].ID {
			t.Fatalf("page order differs at %d", i)
		}
	}
	got, err := st.GetChange(ctx, "demo", all[0].ID)
	if err != nil || got.ID != all[0].ID || got.Version != 5 {
		t.Fatalf("get change: %+v %v", got, err)
	}
	if _, err := st.GetChange(ctx, "other", all[0].ID); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("get change of another project: want ErrNotFound, got %v", err)
	}
	if id, err := st.LastChangeID(ctx, "nope"); err != nil || id != 0 {
		t.Fatalf("last change of a project with none: %d %v", id, err)
	}
}

// An object this binary cannot decode, such as one a newer version wrote, is left out of the snapshot and named in
// Skipped: the rest of the project still loads.
func TestLoadSnapshotSkipsWhatDoesNotDecode(t *testing.T) {
	ctx := context.Background()
	st := refsStore(t)
	snap, err := st.LoadSnapshot(ctx, "demo")
	if err != nil || len(snap.Skipped) != 0 {
		t.Fatalf("a clean snapshot: skipped %q, %v", snap.Skipped, err)
	}
	if _, err := st.Pool().Exec(ctx, `UPDATE registry_objects SET spec = spec || '{"unknown_field":"eu"}'
		WHERE project = 'demo' AND kind = 'vendor' AND name = 'fake-a'`); err != nil {
		t.Fatal(err)
	}
	snap, err = st.LoadSnapshot(ctx, "demo")
	if err != nil {
		t.Fatalf("a snapshot with an object that does not decode: %v", err)
	}
	if _, ok := snap.Vendors["fake-a"]; ok {
		t.Error("vendor fake-a, which does not decode, is in the snapshot")
	}
	if len(snap.Skipped) != 1 || !strings.HasPrefix(snap.Skipped[0], "vendor fake-a: ") || !strings.Contains(snap.Skipped[0], "unknown_field") {
		t.Errorf("skipped = %q, want vendor fake-a and its error", snap.Skipped)
	}
	if got := snap.SkippedNames; len(got) != 1 || !slices.Equal(got[core.KindVendor], []string{"fake-a"}) {
		t.Errorf("skipped names = %v, want vendor fake-a", got)
	}
	if _, ok := snap.Operations["support.reply"]; !ok || len(snap.Models) != 1 || len(snap.Keys) != 1 {
		t.Errorf("the rest of the project did not load: %+v", snap)
	}
}

// tenancy: a skipped group, override or settings object keeps its privacy requirement, read on its own, in
// SkippedPrivacy, so the resolver still narrows the calls it reaches. Other kinds add nothing there.
func TestLoadSnapshotKeepsSkippedPrivacy(t *testing.T) {
	ctx := context.Background()
	st := refsStore(t)
	if _, _, err := st.Put(ctx, core.PutObject{Project: "demo", Kind: core.KindOverride, Name: "eu-tenant",
		Spec: json.RawMessage(`{"tenant":"t-eu","settings":{"privacy":{"regions":["eu"]}}}`), Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
		t.Fatal(err)
	}
	if snap, err := st.LoadSnapshot(ctx, "demo"); err != nil || snap.SkippedPrivacy != nil || len(snap.Overrides) != 1 {
		t.Fatalf("a clean snapshot: skipped privacy %+v, overrides %+v, %v", snap.SkippedPrivacy, snap.Overrides, err)
	}
	if _, err := st.Pool().Exec(ctx, `UPDATE registry_objects SET spec = spec || '{"field_from_a_newer_bobr":"x"}'
		WHERE project = 'demo' AND (kind, name) IN (('override', 'eu-tenant'), ('group', 'support'), ('vendor', 'fake-a'))`); err != nil {
		t.Fatal(err)
	}
	snap, err := st.LoadSnapshot(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Overrides) != 0 || len(snap.Skipped) != 3 {
		t.Fatalf("overrides %+v, skipped %q: want eu-tenant skipped with two more", snap.Overrides, snap.Skipped)
	}
	want := []core.SkippedPrivacy{
		{Kind: core.KindGroup, Name: "support"},
		{Kind: core.KindOverride, Name: "eu-tenant", Match: core.OverrideSpec{Tenant: "t-eu"}, Need: &core.PrivacyNeed{Regions: []string{"eu"}}},
	}
	if !reflect.DeepEqual(snap.SkippedPrivacy, want) {
		t.Errorf("skipped privacy:\n got %+v\nwant %+v", snap.SkippedPrivacy, want)
	}
}

func TestLoadSnapshotExperiments(t *testing.T) {
	ctx := context.Background()
	st := abStore(t)
	abPut(t, st, core.KindExperiment, "draft-concise", abRunning)
	snap, err := st.LoadSnapshot(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	want, err := core.DecodeSpec(core.KindExperiment, json.RawMessage(abRunning))
	if err != nil {
		t.Fatal(err)
	}
	got, ok := snap.Experiments["draft-concise"]
	if !ok || len(snap.Experiments) != 1 || !reflect.DeepEqual(&got, want) {
		t.Errorf("experiments = %+v, want draft-concise %+v", snap.Experiments, want)
	}
	if name, _ := snap.RunningExperiment("support.draft"); name != "draft-concise" {
		t.Errorf("running on support.draft: %q, want draft-concise", name)
	}
}
