// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// pickStore is a fresh store with project demo.
func pickStore(t *testing.T) *store.PG {
	t.Helper()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	return st
}

// opPick is a pick of model on operation support.pickable for tenant.
func opPick(tenant, model string) core.Pick {
	return core.Pick{Project: "demo", Operation: "support.pickable", Tenant: tenant, Model: model}
}

// pickChanges answers the project's pick changes, newest first.
func pickChanges(t *testing.T, st *store.PG, project string) []core.Change {
	t.Helper()
	changes, err := st.ListChanges(context.Background(), project, core.KindPick, "", 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	return changes
}

// listAll answers every pick of the project that matches f.
func listAll(t *testing.T, st *store.PG, project string, f core.PickFilter) []core.Pick {
	t.Helper()
	f.Limit = 500
	picks, next, err := st.ListPicks(context.Background(), project, f)
	if err != nil || next != "" {
		t.Fatalf("list picks: %v, next %q", err, next)
	}
	return picks
}

func TestPickPutAndList(t *testing.T) {
	ctx := context.Background()
	st := pickStore(t)
	in := opPick("t2", "alt-1")
	in.SetBy, in.SetAt = "someone else", time.Unix(1, 0) // the store ignores both
	got, ch, err := st.PutPick(ctx, in, audit)
	if err != nil {
		t.Fatal(err)
	}
	if got.Project != "demo" || got.Operation != "support.pickable" || got.Group != "" || got.Tenant != "t2" || got.Entity != "" ||
		got.Model != "alt-1" || got.SetBy != "admin" || got.SetAt.Location() != time.UTC || time.Since(got.SetAt) > time.Minute {
		t.Fatalf("put answered %+v", got)
	}
	if ch == nil || ch.ID == 0 || ch.Kind != core.KindPick || ch.Name != "operation=support.pickable tenant=t2" || ch.Version != 1 ||
		ch.Before != nil || ch.Actor != "admin" || ch.ActorKind != "key" || ch.Reason != "test" || ch.OnBehalfOf != "OPS-1" {
		t.Fatalf("change %+v", ch)
	}
	if !sameJSON(t, ch.After, `{"operation":"support.pickable","tenant":"t2","model":"alt-1"}`) {
		t.Fatalf("change after %s", ch.After)
	}
	stored := pickChanges(t, st, "demo")
	if len(stored) != 1 || stored[0].ID != ch.ID || stored[0].Before != nil ||
		!sameJSON(t, stored[0].After, `{"operation":"support.pickable","tenant":"t2","model":"alt-1"}`) {
		t.Fatalf("stored changes %+v", stored)
	}
	picks := listAll(t, st, "demo", core.PickFilter{})
	if len(picks) != 1 || picks[0] != *got {
		t.Fatalf("list %+v, want %+v", picks, *got)
	}
}

func TestPickPutUnchanged(t *testing.T) {
	ctx := context.Background()
	st := pickStore(t)
	first, _, err := st.PutPick(ctx, opPick("t2", "alt-1"), audit)
	if err != nil {
		t.Fatal(err)
	}
	again, ch, err := st.PutPick(ctx, opPick("t2", "alt-1"), core.Audit{Reason: "again", Actor: "other", ActorKind: "key"})
	if err != nil || ch != nil || *again != *first {
		t.Fatalf("the same pick again: %+v, %+v, %v; want the stored pick and no change", again, ch, err)
	}
	if n := len(pickChanges(t, st, "demo")); n != 1 {
		t.Fatalf("%d change rows, want 1", n)
	}
	second, ch, err := st.PutPick(ctx, opPick("t2", "own-1"), audit)
	if err != nil || ch == nil || ch.Version != 2 || second.Model != "own-1" {
		t.Fatalf("another model: %+v, %+v, %v", second, ch, err)
	}
	if !sameJSON(t, ch.Before, `{"operation":"support.pickable","tenant":"t2","model":"alt-1"}`) ||
		!sameJSON(t, ch.After, `{"operation":"support.pickable","tenant":"t2","model":"own-1"}`) {
		t.Fatalf("before %s, after %s", ch.Before, ch.After)
	}
	if picks := listAll(t, st, "demo", core.PickFilter{}); len(picks) != 1 || picks[0].Model != "own-1" {
		t.Fatalf("list %+v", picks)
	}
}

func TestPickDelete(t *testing.T) {
	ctx := context.Background()
	st := pickStore(t)
	if _, _, err := st.PutPick(ctx, opPick("t2", "alt-1"), audit); err != nil {
		t.Fatal(err)
	}
	gone, ch, err := st.DeletePick(ctx, core.Pick{Project: "demo", Operation: "support.pickable", Tenant: "t2"}, audit)
	if err != nil || gone.Model != "alt-1" || gone.Tenant != "t2" {
		t.Fatalf("delete: %+v, %v", gone, err)
	}
	if ch == nil || ch.Kind != core.KindPick || ch.Name != "operation=support.pickable tenant=t2" || ch.Version != 2 || ch.After != nil ||
		!sameJSON(t, ch.Before, `{"operation":"support.pickable","tenant":"t2","model":"alt-1"}`) {
		t.Fatalf("delete change %+v", ch)
	}
	if picks := listAll(t, st, "demo", core.PickFilter{}); len(picks) != 0 {
		t.Fatalf("list after the delete: %+v", picks)
	}
	_, ch, err = st.DeletePick(ctx, core.Pick{Project: "demo", Operation: "support.pickable", Tenant: "t2"}, audit)
	if !errors.Is(err, core.ErrNotFound) || ch != nil || err.Error() != "there is no stored pick for this scope" {
		t.Fatalf("a second delete: %v", err)
	}
	if n := len(pickChanges(t, st, "demo")); n != 2 {
		t.Fatalf("%d change rows, want 2", n)
	}
}

func TestPickInputChecks(t *testing.T) {
	ctx := context.Background()
	st := pickStore(t)
	cases := []struct {
		name string
		edit func(*core.Pick)
		a    core.Audit
		msg  string
	}{
		{"both operation and group", func(p *core.Pick) { p.Group = "support" }, audit, "a pick names an operation or a group, not both"},
		{"neither operation nor group", func(p *core.Pick) { p.Operation = "" }, audit, "a pick names an operation or a group"},
		{"neither tenant nor entity", func(p *core.Pick) { p.Tenant = "" }, audit, "a pick names a tenant, an entity or both"},
		{"a tenant with a line break", func(p *core.Pick) { p.Tenant = "t2\n" }, audit, "tenant must be at most 256 bytes of plain text"},
		{"a tenant of 257 bytes", func(p *core.Pick) { p.Tenant = strings.Repeat("t", 257) }, audit, "tenant must be at most 256 bytes of plain text"},
		{"an entity with a tab", func(p *core.Pick) { p.Entity = "e\t1" }, audit, "entity must be at most 256 bytes of plain text"},
		{"model Bad Name", func(p *core.Pick) { p.Model = "Bad Name" }, audit, `model name "Bad Name"`},
		{"operation Bad Name", func(p *core.Pick) { p.Operation = "Bad Name" }, audit, `operation name "Bad Name"`},
		{"group Bad Name", func(p *core.Pick) { p.Operation, p.Group = "", "Bad Name" }, audit, `group name "Bad Name"`},
		{"no reason", func(*core.Pick) {}, core.Audit{Actor: "admin", ActorKind: "key"}, "a write needs a reason"},
	}
	for _, c := range cases {
		p := opPick("t2", "alt-1")
		c.edit(&p)
		_, ch, err := st.PutPick(ctx, p, c.a)
		if !errors.Is(err, core.ErrInvalid) || ch != nil || !strings.HasPrefix(err.Error(), c.msg) {
			t.Errorf("put, %s: %v, want ErrInvalid %q", c.name, err, c.msg)
		}
		if c.name == "model Bad Name" {
			continue // a delete does not read the model
		}
		_, _, err = st.DeletePick(ctx, p, c.a)
		if !errors.Is(err, core.ErrInvalid) || !strings.HasPrefix(err.Error(), c.msg) {
			t.Errorf("delete, %s: %v, want ErrInvalid %q", c.name, err, c.msg)
		}
	}
	// A tenant or entity with a space at either end is never stored: a call trims its headers, so the pick would
	// never apply.
	for _, edit := range []func(*core.Pick){
		func(p *core.Pick) { p.Tenant = " t2" },
		func(p *core.Pick) { p.Tenant = "t2 " },
		func(p *core.Pick) { p.Entity = "e1 " },
	} {
		p := opPick("t2", "alt-1")
		edit(&p)
		field := "tenant"
		if p.Entity != "" {
			field = "entity"
		}
		_, ch, err := st.PutPick(ctx, p, audit)
		if want := field + " must be at most 256 bytes of plain text, with no space at either end"; !errors.Is(err, core.ErrInvalid) || ch != nil || err.Error() != want {
			t.Errorf("put %q/%q: %v, want ErrInvalid %q", p.Tenant, p.Entity, err, want)
		}
	}
	// A tenant of exactly 256 bytes is fine.
	if _, _, err := st.PutPick(ctx, opPick(strings.Repeat("t", 256), "alt-1"), audit); err != nil {
		t.Errorf("a tenant of 256 bytes: %v", err)
	}
	if n := len(pickChanges(t, st, "demo")); n != 1 {
		t.Fatalf("%d change rows, want only the 256-byte tenant's", n)
	}
	if picks := listAll(t, st, "demo", core.PickFilter{}); len(picks) != 1 {
		t.Fatalf("refused writes stored picks: %+v", picks)
	}
}

// TestPickDeleteKeepsOldTenants: a pick stored before the core.ValidTenant rule, here for a tenant with a leading
// space, can still be deleted.
func TestPickDeleteKeepsOldTenants(t *testing.T) {
	ctx := context.Background()
	st := pickStore(t)
	if _, err := st.Pool().Exec(ctx, `INSERT INTO picks (project, operation, tenant, model, set_by)
		VALUES ('demo', 'support.pickable', ' t2', 'alt-1', 'test')`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.DeletePick(ctx, opPick(" t2", ""), audit); err != nil {
		t.Fatalf("delete the pick of %q: %v", " t2", err)
	}
	if picks := listAll(t, st, "demo", core.PickFilter{}); len(picks) != 0 {
		t.Fatalf("picks left: %+v", picks)
	}
}

func TestPickCap(t *testing.T) {
	ctx := context.Background()
	st := pickStore(t)
	if _, err := st.Pool().Exec(ctx, `INSERT INTO picks (project, operation, tenant, model, set_by)
		SELECT 'demo', 'support.pickable', 'bulk-' || n, 'alt-1', 'test' FROM generate_series(1, $1::int) AS n`, core.MaxPicks-1); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.PutPick(ctx, opPick("t-last", "alt-1"), audit); err != nil {
		t.Fatalf("the 10,000th pick: %v", err)
	}
	_, ch, err := st.PutPick(ctx, opPick("t-over", "alt-1"), audit)
	if !errors.Is(err, core.ErrConflict) || ch != nil || err.Error() != "the project has 10000 stored picks, the most it may have" {
		t.Fatalf("the 10,001st pick: %v", err)
	}
	if _, ch, err := st.PutPick(ctx, opPick("bulk-7", "own-1"), audit); err != nil || ch == nil {
		t.Fatalf("replacing a pick at the cap: %v", err)
	}
	if _, _, err := st.DeletePick(ctx, core.Pick{Project: "demo", Operation: "support.pickable", Tenant: "bulk-1"}, audit); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.PutPick(ctx, opPick("t-over", "alt-1"), audit); err != nil {
		t.Fatalf("a new pick after a delete: %v", err)
	}
	var n int
	if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM picks WHERE project = 'demo'`).Scan(&n); err != nil || n != core.MaxPicks {
		t.Fatalf("%d picks (%v), want %d", n, err, core.MaxPicks)
	}
}

func TestPickListPages(t *testing.T) {
	ctx := context.Background()
	st := pickStore(t)
	for _, p := range []core.Pick{
		{Project: "demo", Operation: "a", Tenant: "t1", Model: "m1"},
		{Project: "demo", Operation: "a", Tenant: "t2", Model: "m2"},
		{Project: "demo", Group: "g", Tenant: "t1", Model: "m3"},
		{Project: "demo", Operation: "b", Entity: "e1", Model: "m4"},
	} {
		if _, _, err := st.PutPick(ctx, p, audit); err != nil {
			t.Fatal(err)
		}
	}
	models := func(picks []core.Pick) string {
		var out []string
		for _, p := range picks {
			out = append(out, p.Model)
		}
		return strings.Join(out, ",")
	}
	// Ordered by operation, group, tenant and entity, bytewise: "" sorts first, so the group pick leads.
	page, next, err := st.ListPicks(ctx, "demo", core.PickFilter{Limit: 2})
	if err != nil || models(page) != "m3,m1" || next == "" {
		t.Fatalf("page 1: %s, next %q, %v", models(page), next, err)
	}
	page, next, err = st.ListPicks(ctx, "demo", core.PickFilter{Limit: 2, Cursor: next})
	if err != nil || models(page) != "m2,m4" || next != "" {
		t.Fatalf("page 2: %s, next %q, %v", models(page), next, err)
	}
	page, next, err = st.ListPicks(ctx, "demo", core.PickFilter{})
	if err != nil || models(page) != "m3,m1,m2,m4" || next != "" {
		t.Fatalf("the default limit: %s, next %q, %v", models(page), next, err)
	}
	for _, c := range []struct {
		f    core.PickFilter
		want string
	}{
		{core.PickFilter{Tenant: "t1"}, "m3,m1"},
		{core.PickFilter{Group: "g"}, "m3"},
		{core.PickFilter{Entity: "e1"}, "m4"},
		{core.PickFilter{Operation: "a"}, "m1,m2"},
		{core.PickFilter{Operation: "a", Tenant: "t2"}, "m2"},
		{core.PickFilter{Tenant: "t9"}, ""},
	} {
		if got := models(listAll(t, st, "demo", c.f)); got != c.want {
			t.Errorf("filter %+v: %s, want %s", c.f, got, c.want)
		}
	}
	if picks := listAll(t, st, "demo", core.PickFilter{Tenant: "t9"}); picks == nil {
		t.Error("an empty page is nil, want an empty slice")
	}
	// A forged cursor of four values that are not UTF-8 is refused as one this route never gave, not sent to
	// Postgres, which refuses it as text: a 500 and an ERROR line in its log.
	forged := base64.RawURLEncoding.EncodeToString([]byte("\xff\x00\x00t1\x00"))
	for _, f := range []core.PickFilter{{Cursor: "xyz"}, {Cursor: "!!"}, {Cursor: forged}, {Limit: 501}, {Limit: -1}} {
		if _, _, err := st.ListPicks(ctx, "demo", f); !errors.Is(err, core.ErrInvalid) {
			t.Errorf("filter %+v: %v, want ErrInvalid", f, err)
		}
	}
	if _, _, err := st.ListPicks(ctx, "demo", core.PickFilter{Limit: 501}); err == nil || err.Error() != "limit must be from 1 to 500, not 501" {
		t.Errorf("limit 501: %v", err)
	}
	if _, _, err := st.ListPicks(ctx, "demo", core.PickFilter{Cursor: "xyz"}); err == nil || err.Error() != "the cursor is not one this route gave" {
		t.Errorf("cursor xyz: %v", err)
	}
}

func TestPickConcurrentPuts(t *testing.T) {
	ctx := context.Background()
	st := pickStore(t)
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, errs[i] = st.PutPick(ctx, opPick("t2", fmt.Sprintf("m%d", i+1)), audit)
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("put m%d: %v", i+1, err)
		}
	}
	if picks := listAll(t, st, "demo", core.PickFilter{}); len(picks) != 1 {
		t.Fatalf("%d picks, want 1: %+v", len(picks), picks)
	}
	changes := pickChanges(t, st, "demo")
	if len(changes) != 8 {
		t.Fatalf("%d change rows, want 8", len(changes))
	}
	for i, ch := range changes { // newest first
		if ch.Version != int64(8-i) {
			t.Errorf("change %d has version %d, want %d", ch.ID, ch.Version, 8-i)
		}
	}
}

func TestPickSnapshot(t *testing.T) {
	ctx := context.Background()
	st := pickStore(t)
	if _, _, err := st.PutPick(ctx, opPick("t2", "alt-1"), audit); err != nil {
		t.Fatal(err)
	}
	snap, err := st.LoadSnapshot(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if p, ok := snap.Picks[core.PickKey("support.pickable", "", "t2", "")]; !ok || p.Model != "alt-1" {
		t.Fatalf("snapshot picks %+v", snap.Picks)
	}
	if _, _, err := st.DeletePick(ctx, core.Pick{Project: "demo", Operation: "support.pickable", Tenant: "t2"}, audit); err != nil {
		t.Fatal(err)
	}
	if snap, err = st.LoadSnapshot(ctx, "demo"); err != nil || len(snap.Picks) != 0 {
		t.Fatalf("snapshot picks after the delete: %+v, %v", snap.Picks, err)
	}
}

func TestPickProjectsApart(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "p1")
	newProject(t, st, "p2")
	p := core.Pick{Project: "p2", Operation: "support.pickable", Tenant: "t2", Model: "alt-1"}
	if _, _, err := st.PutPick(ctx, p, audit); err != nil {
		t.Fatal(err)
	}
	if picks := listAll(t, st, "p1", core.PickFilter{}); len(picks) != 0 {
		t.Fatalf("p1 lists p2's pick: %+v", picks)
	}
	p.Project = "p1"
	if _, _, err := st.DeletePick(ctx, p, audit); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("deleting p2's pick in p1: %v", err)
	}
	if picks := listAll(t, st, "p2", core.PickFilter{}); len(picks) != 1 {
		t.Fatalf("p2's pick: %+v", picks)
	}
	if n := len(pickChanges(t, st, "p1")); n != 0 {
		t.Fatalf("p1 has %d pick changes", n)
	}
}
