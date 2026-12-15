// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

func TestListChangesBySet(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	g := func(name string) core.PutObject {
		return core.PutObject{Project: "demo", Kind: core.KindGroup, Name: name, Spec: json.RawMessage(`{}`),
			Reason: "test", Actor: "admin", ActorKind: "key"}
	}
	set, _, _, err := core.PutSet(ctx, st, core.ChangeSetInput{Actor: "admin", ActorKind: "key"}, []core.PutObject{g("a"), g("b"), g("c")})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.Put(ctx, g("d")); err != nil {
		t.Fatal(err)
	}

	all, err := st.ListChangesBy(ctx, "demo", core.ChangeFilter{Kind: core.KindGroup})
	if err != nil || len(all) != 4 {
		t.Fatalf("all: %d %v", len(all), err)
	}
	collapsed, err := st.ListChangesBy(ctx, "demo", core.ChangeFilter{Kind: core.KindGroup, CollapseSets: true})
	if err != nil || len(collapsed) != 2 || collapsed[0].Name != "d" || collapsed[1].Name != "c" || *collapsed[1].ChangeSet != set.ID {
		t.Fatalf("collapsed: %+v %v", collapsed, err)
	}
	inSet, err := st.ListChangesBy(ctx, "demo", core.ChangeFilter{ChangeSet: set.ID})
	if err != nil || len(inSet) != 3 {
		t.Fatalf("in set: %+v %v", inSet, err)
	}
	// ListChanges answers what it answered before.
	old, err := st.ListChanges(ctx, "demo", core.KindGroup, "", 0, 50)
	if err != nil || len(old) != 4 {
		t.Fatalf("ListChanges: %d %v", len(old), err)
	}
	sets, err := st.GetChangeSets(ctx, "demo", []int64{set.ID, 999999})
	if err != nil || len(sets) != 1 || sets[0].ID != set.ID {
		t.Fatalf("GetChangeSets: %+v %v", sets, err)
	}

	// A page cursor below a set's newest change does not bring the set back as an older change of it.
	page, err := st.ListChangesBy(ctx, "demo", core.ChangeFilter{CollapseSets: true, BeforeID: collapsed[1].ID})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range page {
		if c.ChangeSet != nil && *c.ChangeSet == set.ID {
			t.Fatalf("the next page repeats set %d: %+v", set.ID, c)
		}
	}
}

// TestListChangesBySetMixedKinds: with a kind filter, a set that changes several kinds still appears once, as its
// newest change of that kind.
func TestListChangesBySetMixedKinds(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	put := func(kind core.Kind, name, spec string) core.PutObject {
		return core.PutObject{Project: "demo", Kind: kind, Name: name, Spec: json.RawMessage(spec),
			Reason: "test", Actor: "admin", ActorKind: "key"}
	}
	set, _, _, err := core.PutSet(ctx, st, core.ChangeSetInput{Actor: "admin", ActorKind: "key"}, []core.PutObject{
		put(core.KindGroup, "a", `{}`), put(core.KindGroup, "b", `{}`), put(core.KindSettings, "project", `{}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	groups, err := st.ListChangesBy(ctx, "demo", core.ChangeFilter{Kind: core.KindGroup, CollapseSets: true})
	if err != nil || len(groups) != 1 || groups[0].Name != "b" || *groups[0].ChangeSet != set.ID {
		t.Fatalf("groups: %+v %v", groups, err)
	}
}

func TestListChangeSets(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	g := func(name, actor string) core.PutObject {
		return core.PutObject{Project: "demo", Kind: core.KindGroup, Name: name, Spec: json.RawMessage(`{}`),
			Reason: "test", Actor: actor, ActorKind: "system"}
	}
	first, _, _, err := core.PutSet(ctx, st, core.ChangeSetInput{Actor: "upstream", ActorKind: "system"},
		[]core.PutObject{g("a", "upstream"), g("b", "upstream")})
	if err != nil {
		t.Fatal(err)
	}
	second, _, _, err := core.PutSet(ctx, st, core.ChangeSetInput{Actor: "admin", ActorKind: "key"},
		[]core.PutObject{g("c", "admin"), g("d", "admin")})
	if err != nil {
		t.Fatal(err)
	}
	all, err := st.ListChangeSets(ctx, "demo", core.ChangeSetFilter{})
	if err != nil || len(all) != 2 || all[0].ID != second.ID || all[1].ID != first.ID {
		t.Fatalf("all sets: %+v %v", all, err)
	}
	mine, err := st.ListChangeSets(ctx, "demo", core.ChangeSetFilter{Actor: "upstream"})
	if err != nil || len(mine) != 1 || mine[0].ID != first.ID {
		t.Fatalf("upstream's sets: %+v %v", mine, err)
	}
	page, err := st.ListChangeSets(ctx, "demo", core.ChangeSetFilter{BeforeID: second.ID, Limit: 1})
	if err != nil || len(page) != 1 || page[0].ID != first.ID {
		t.Fatalf("page: %+v %v", page, err)
	}
}
