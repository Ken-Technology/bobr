// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// purgeAudit is the audit of the purges these tests make.
var purgeAudit = core.Audit{Reason: "test", Actor: "admin", ActorKind: "key", OnBehalfOf: "issue-7"}

// cacheProjects is a fresh database with the given projects, so a purge can write its change row.
func cacheProjects(t *testing.T, projects ...string) *store.PG {
	t.Helper()
	st := testdb.Store(t)
	for _, p := range projects {
		if _, err := st.CreateProject(context.Background(), p, adminKey(p), "hash-"+p, false); err != nil {
			t.Fatal(err)
		}
	}
	return st
}

// cacheEntryOf is testCacheEntry with its project, scope, operation and size set.
func cacheEntryOf(key byte, project, scope, op string, size int) core.CacheEntry {
	e := testCacheEntry(key)
	e.Project, e.Scope, e.Operation, e.SizeBytes = project, scope, op, size
	return e
}

// putEntries stores entries or fails the test.
func putEntries(t *testing.T, st *store.PG, entries ...core.CacheEntry) {
	t.Helper()
	if err := st.PutCacheEntries(context.Background(), entries); err != nil {
		t.Fatal(err)
	}
}

// entryKeys is the first byte of each key response_cache holds, sorted.
func entryKeys(t *testing.T, st *store.PG) []byte {
	t.Helper()
	rows, err := st.Pool().Query(context.Background(), `SELECT key FROM response_cache ORDER BY key`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []byte
	for rows.Next() {
		var k []byte
		if err := rows.Scan(&k); err != nil {
			t.Fatal(err)
		}
		out = append(out, k[0])
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// cacheChanges counts the project's change rows of kind cache.
func cacheChanges(t *testing.T, st *store.PG, project string) int {
	t.Helper()
	var n int
	if err := st.Pool().QueryRow(context.Background(),
		`SELECT count(*) FROM registry_changes WHERE project = $1 AND kind = 'cache'`, project).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestPurgeCacheEntriesByOperation(t *testing.T) {
	ctx := context.Background()
	st := cacheProjects(t, "demo")
	scope := core.CacheScopeOfTenant("t1")
	putEntries(t, st, cacheEntryOf(1, "demo", scope, "support.reply", 10), cacheEntryOf(3, "demo", scope, "support.reply", 10),
		cacheEntryOf(5, "demo", scope, "support.other", 10))

	f := core.CachePurgeFilter{Operation: "support.reply"}
	deleted, ch, err := st.PurgeCacheEntries(ctx, "demo", f, false, purgeAudit)
	if err != nil || deleted != 2 {
		t.Fatalf("purge: deleted %d, %v; want 2", deleted, err)
	}
	if got := entryKeys(t, st); !bytes.Equal(got, []byte{5}) {
		t.Fatalf("entries left %v, want only support.other's", got)
	}
	if ch == nil || ch.ID == 0 || ch.Project != "demo" || ch.Kind != core.KindCache || ch.Name != "operation:support.reply" ||
		ch.Version != 1 || ch.Reason != "test" || ch.Actor != "admin" || ch.ActorKind != "key" || ch.OnBehalfOf != "issue-7" ||
		len(ch.Before) != 0 {
		t.Fatalf("change %+v", ch)
	}
	var after struct {
		Filter  core.CachePurgeFilter `json:"filter"`
		Deleted int64                 `json:"deleted"`
	}
	if err := json.Unmarshal(ch.After, &after); err != nil || after.Filter != f || after.Deleted != 2 {
		t.Fatalf("after %s: %v", ch.After, err)
	}

	// The stored row is the one returned, and the next purge of the same name is version 2, even when it deletes nothing.
	stored, err := st.ListChanges(ctx, "demo", core.KindCache, "operation:support.reply", 0, 10)
	if err != nil || len(stored) != 1 || stored[0].ID != ch.ID {
		t.Fatalf("stored changes %+v, %v", stored, err)
	}
	deleted, ch, err = st.PurgeCacheEntries(ctx, "demo", f, false, purgeAudit)
	if err != nil || deleted != 0 || ch == nil || ch.Version != 2 {
		t.Fatalf("second purge: deleted %d, change %+v, %v; want 0 and version 2", deleted, ch, err)
	}
}

func TestPurgeCacheEntriesByTenant(t *testing.T) {
	ctx := context.Background()
	st := cacheProjects(t, "demo")
	t1, t2 := core.CacheScopeOfTenant("t1"), core.CacheScopeOfTenant("t2")
	// The shared entries name the tenant whose call wrote them. The ledger holds no row of those calls (not
	// written yet, or lost while it was down): the purge needs none.
	sharedOfT1 := cacheEntryOf(5, "demo", core.CacheSharedScope, "support.reply", 10)
	sharedOfT1.SourceTenant = "t1"
	sharedOfT2 := cacheEntryOf(7, "demo", core.CacheSharedScope, "support.reply", 10)
	sharedOfT2.SourceTenant = "t2"
	// A shared entry t1 wrote in another project: never this project's to purge.
	otherProject := cacheEntryOf(9, "other", core.CacheSharedScope, "support.reply", 10)
	otherProject.SourceTenant = "t1"
	putEntries(t, st, cacheEntryOf(1, "demo", t1, "support.reply", 10), cacheEntryOf(3, "demo", t1, "support.other", 10),
		cacheEntryOf(11, "demo", t2, "support.reply", 10), sharedOfT1, sharedOfT2, otherProject)

	deleted, ch, err := st.PurgeCacheEntries(ctx, "demo", core.CachePurgeFilter{Tenant: "t1"}, false, purgeAudit)
	if err != nil || deleted != 3 || ch == nil || ch.Name != "tenant:t1" {
		t.Fatalf("purge t1: deleted %d, change %+v, %v; want 3 and tenant:t1", deleted, ch, err)
	}
	if got := entryKeys(t, st); !bytes.Equal(got, []byte{7, 9, 11}) {
		t.Fatalf("entries left %v, want t2's, the shared entry t2 wrote and the other project's", got)
	}
}

// Migration 101 gives each entry stored before it the tenant of its source call, from the ledger.
func TestCacheSourceTenantMigration(t *testing.T) {
	ctx := context.Background()
	st := cacheProjects(t, "demo")
	ofT1 := cacheEntryOf(5, "demo", core.CacheSharedScope, "support.reply", 10)
	noTenant := cacheEntryOf(7, "demo", core.CacheSharedScope, "support.reply", 10)
	noLedger := cacheEntryOf(9, "demo", core.CacheSharedScope, "support.reply", 10)
	putEntries(t, st, ofT1, noTenant, noLedger)
	at := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	src1 := callRow(ofT1.SourceCallID, 1, "support.reply", at)
	src1.Project, src1.Tenant = "demo", "t1"
	src2 := callRow(noTenant.SourceCallID, 1, "support.reply", at)
	src2.Project, src2.Tenant = "demo", ""
	if _, err := st.InsertCalls(ctx, []core.CallRow{src1, src2}); err != nil {
		t.Fatal(err)
	}

	// Undo migration 101, then apply it again.
	if _, err := st.Pool().Exec(ctx, `ALTER TABLE response_cache DROP COLUMN source_tenant; DELETE FROM schema_migrations WHERE version = 101`); err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		e      core.CacheEntry
		tenant string
	}{{ofT1, "t1"}, {noTenant, ""}, {noLedger, ""}} {
		if got := getEntry(t, st, c.e.Project, c.e.Scope, c.e.Key); got.SourceTenant != c.tenant {
			t.Errorf("entry %d: source tenant %q, want %q", c.e.Key[0], got.SourceTenant, c.tenant)
		}
	}
}

func TestPurgeCacheEntriesDryRun(t *testing.T) {
	ctx := context.Background()
	st := cacheProjects(t, "demo")
	scope := core.CacheScopeOfTenant("t1")
	putEntries(t, st, cacheEntryOf(1, "demo", scope, "support.reply", 10), cacheEntryOf(3, "demo", scope, "support.other", 10))
	before := cacheChanges(t, st, "demo")

	for _, f := range []core.CachePurgeFilter{{Operation: "support.reply"}, {Tenant: "t1"}, {All: true}} {
		want := int64(2)
		if f.Operation != "" {
			want = 1
		}
		deleted, ch, err := st.PurgeCacheEntries(ctx, "demo", f, true, purgeAudit)
		if err != nil || deleted != want || ch != nil {
			t.Fatalf("dry run %+v: deleted %d, change %+v, %v; want %d and no change", f, deleted, ch, err, want)
		}
	}
	if got := entryKeys(t, st); !bytes.Equal(got, []byte{1, 3}) {
		t.Fatalf("entries left %v, want both", got)
	}
	if n := cacheChanges(t, st, "demo"); n != before {
		t.Fatalf("%d change rows of kind cache, want %d", n, before)
	}
}

func TestPurgeCacheEntriesAll(t *testing.T) {
	ctx := context.Background()
	st := cacheProjects(t, "demo", "other")
	putEntries(t, st, cacheEntryOf(1, "demo", core.CacheScopeOfTenant("t1"), "support.reply", 10),
		cacheEntryOf(3, "demo", core.CacheSharedScope, "support.other", 10),
		cacheEntryOf(5, "other", core.CacheScopeOfTenant("t1"), "support.reply", 10))

	deleted, ch, err := st.PurgeCacheEntries(ctx, "demo", core.CachePurgeFilter{All: true}, false, purgeAudit)
	if err != nil || deleted != 2 || ch == nil || ch.Name != "all" || ch.Project != "demo" {
		t.Fatalf("purge all: deleted %d, change %+v, %v", deleted, ch, err)
	}
	if got := entryKeys(t, st); !bytes.Equal(got, []byte{5}) {
		t.Fatalf("entries left %v, want only project other's", got)
	}
	if n := cacheChanges(t, st, "other"); n != 0 {
		t.Fatalf("project other has %d cache changes, want 0", n)
	}
}

func TestPurgeCacheEntriesNeedsAudit(t *testing.T) {
	ctx := context.Background()
	st := cacheProjects(t, "demo")
	putEntries(t, st, cacheEntryOf(1, "demo", core.CacheScopeOfTenant("t1"), "support.reply", 10))
	noReason := purgeAudit
	noReason.Reason = ""
	if _, ch, err := st.PurgeCacheEntries(ctx, "demo", core.CachePurgeFilter{All: true}, false, noReason); !errors.Is(err, core.ErrInvalid) || ch != nil {
		t.Fatalf("no reason: change %+v, %v; want ErrInvalid", ch, err)
	}
	for _, f := range []core.CachePurgeFilter{{}, {Operation: "support.reply", All: true}, {Tenant: "t1", Operation: "support.reply"}} {
		if _, _, err := st.PurgeCacheEntries(ctx, "demo", f, false, purgeAudit); !errors.Is(err, core.ErrInvalid) {
			t.Errorf("filter %+v: %v, want ErrInvalid", f, err)
		}
	}
	if got := entryKeys(t, st); !bytes.Equal(got, []byte{1}) {
		t.Fatalf("entries left %v, want the one entry", got)
	}
}

func TestDeleteExpiredCacheEntries(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	now := time.Date(2026, 10, 2, 0, 0, 0, 0, time.UTC)
	a, b, c := testCacheEntry(1), testCacheEntry(3), testCacheEntry(5)
	a.ExpiresAt, b.ExpiresAt, c.ExpiresAt = now.Add(-time.Hour), now.Add(-time.Second), now.Add(time.Hour)
	b.Project = "other"
	putEntries(t, st, a, b, c)
	n, err := st.DeleteExpiredCacheEntries(ctx, now)
	if err != nil || n != 2 {
		t.Fatalf("deleted %d, %v; want 2", n, err)
	}
	if got := entryKeys(t, st); !bytes.Equal(got, []byte{5}) {
		t.Fatalf("entries left %v, want the one not expired", got)
	}
	if n, err := st.DeleteExpiredCacheEntries(ctx, now); err != nil || n != 0 {
		t.Fatalf("again: deleted %d, %v; want 0", n, err)
	}
}

func TestEvictCacheEntries(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	at := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	scope := core.CacheScopeOfTenant("t1")
	// Most recently used first: 3 (hit at +3m), 1 (hit at +2m), 5 (hit at +1m), then 7, never hit and created earliest.
	e1, e3, e5, e7 := cacheEntryOf(1, "demo", scope, "support.reply", 100), cacheEntryOf(3, "demo", scope, "support.reply", 100),
		cacheEntryOf(5, "demo", scope, "support.reply", 100), cacheEntryOf(7, "demo", scope, "support.reply", 100)
	e7.CreatedAt = at.Add(-time.Hour)
	other := cacheEntryOf(9, "other", scope, "support.reply", 100)
	putEntries(t, st, e1, e3, e5, e7, other)
	if err := st.AddCacheHits(ctx, []core.CacheHitCount{{Key: e1.Key, Hits: 1, LastHitAt: at.Add(2 * time.Minute)},
		{Key: e3.Key, Hits: 1, LastHitAt: at.Add(3 * time.Minute)}, {Key: e5.Key, Hits: 1, LastHitAt: at.Add(time.Minute)}}); err != nil {
		t.Fatal(err)
	}

	n, err := st.EvictCacheEntries(ctx, "demo", 250)
	if err != nil || n != 2 {
		t.Fatalf("evicted %d, %v; want 2", n, err)
	}
	if got := entryKeys(t, st); !bytes.Equal(got, []byte{1, 3, 9}) {
		t.Fatalf("entries left %v, want the two most recently used and project other's", got)
	}
	sums, err := st.CacheBytesByProject(ctx)
	if err != nil || len(sums) != 2 || sums["demo"] != 200 || sums["other"] != 100 {
		t.Fatalf("bytes by project %v, %v; want demo 200 and other 100", sums, err)
	}
	if n, err := st.EvictCacheEntries(ctx, "demo", 250); err != nil || n != 0 {
		t.Fatalf("under the target: evicted %d, %v; want 0", n, err)
	}
}

func TestCacheEntryStats(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	scope := core.CacheScopeOfTenant("t1")
	putEntries(t, st, cacheEntryOf(1, "demo", scope, "support.reply", 100), cacheEntryOf(3, "demo", core.CacheSharedScope, "support.reply", 50),
		cacheEntryOf(5, "demo", scope, "support.other", 7), cacheEntryOf(7, "other", scope, "support.reply", 1000))

	got, err := st.CacheEntryStats(ctx, "demo", "")
	want := []core.CacheEntryStat{{Operation: "support.other", Entries: 1, Bytes: 7}, {Operation: "support.reply", Entries: 2, Bytes: 150}}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("every operation: %+v, %v; want %+v", got, err, want)
	}
	got, err = st.CacheEntryStats(ctx, "demo", "support.reply")
	if err != nil || !slices.Equal(got, want[1:]) {
		t.Fatalf("support.reply: %+v, %v", got, err)
	}
	if got, err = st.CacheEntryStats(ctx, "demo", "support.none"); err != nil || len(got) != 0 {
		t.Fatalf("an operation with no entries: %+v, %v", got, err)
	}
}

func TestCacheCallStats(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	since := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	until := since.Add(24 * time.Hour)
	at := since.Add(time.Hour)

	row := func(callID string, attempt int, op string, status core.CacheStatus, reason string, at time.Time) core.CallRow {
		r := callRow(callID, attempt, op, at)
		r.Project, r.CacheStatus, r.CacheReason = "demo", status, reason
		return r
	}
	// A miss tried twice: the first attempt failed, the second answered in 900 ms.
	src := core.NewID()
	miss1 := row(src, 1, "support.reply", core.CacheMiss, "not_found", at)
	miss1.Status, miss1.LatencyMS = "error", 5000
	miss2 := row(src, 2, "support.reply", core.CacheMiss, "not_found", at.Add(time.Second))
	miss2.LatencyMS = 900
	// A hit of it that took 40 ms, and a hit whose source is not in the ledger.
	hit := row(core.NewID(), 1, "support.reply", core.CacheHit, "", at.Add(time.Minute))
	hit.LatencyMS, hit.CacheHitOf, hit.SavedUSD = 40, src, 0.0025
	lost := row(core.NewID(), 1, "support.reply", core.CacheHit, "", at.Add(2*time.Minute))
	lost.LatencyMS, lost.CacheHitOf, lost.SavedUSD = 30, core.NewID(), 0.001
	// Bypasses of two reasons, and one of another operation.
	rows := []core.CallRow{miss1, miss2, hit, lost,
		row(core.NewID(), 1, "support.reply", core.CacheBypass, "tools", at),
		row(core.NewID(), 1, "support.reply", core.CacheBypass, "tools", at),
		row(core.NewID(), 1, "support.reply", core.CacheBypass, "no_tenant", at),
		row(core.NewID(), 1, "support.other", core.CacheBypass, "tools", at),
		// A call refused before it named an operation: it has no row to show.
		row(core.NewID(), 1, "", core.CacheOff, "", at),
		// Outside the window, and of another project: never counted.
		row(core.NewID(), 1, "support.reply", core.CacheMiss, "not_found", since.Add(-time.Second)),
		row(core.NewID(), 1, "support.reply", core.CacheMiss, "not_found", until),
	}
	other := row(core.NewID(), 1, "support.reply", core.CacheMiss, "not_found", at)
	other.Project = "other"
	rows = append(rows, other)
	if _, err := st.InsertCalls(ctx, rows); err != nil {
		t.Fatal(err)
	}

	got, err := st.CacheCallStats(ctx, "demo", "", since, until)
	if err != nil {
		t.Fatal(err)
	}
	want := []core.CacheCallStat{
		{Operation: "support.other", Status: "bypass", Reason: "tools", Calls: 1},
		{Operation: "support.reply", Status: "bypass", Reason: "no_tenant", Calls: 1},
		{Operation: "support.reply", Status: "bypass", Reason: "tools", Calls: 2},
		{Operation: "support.reply", Status: "hit", Reason: "", Calls: 2, SavedUSD: 0.0035, SavedMS: 860},
		{Operation: "support.reply", Status: "miss", Reason: "not_found", Calls: 1},
	}
	if len(got) != len(want) {
		t.Fatalf("stats %+v, want %+v", got, want)
	}
	for i := range want {
		g, w := got[i], want[i]
		if g.Operation != w.Operation || g.Status != w.Status || g.Reason != w.Reason || g.Calls != w.Calls ||
			g.SavedMS != w.SavedMS || g.SavedUSD < w.SavedUSD-1e-12 || g.SavedUSD > w.SavedUSD+1e-12 {
			t.Errorf("row %d: %+v, want %+v", i, g, w)
		}
	}

	got, err = st.CacheCallStats(ctx, "demo", "support.other", since, until)
	if err != nil || len(got) != 1 || got[0].Operation != "support.other" || got[0].Calls != 1 {
		t.Fatalf("support.other: %+v, %v", got, err)
	}
}

// TestPurgeHoldsBackEarlierEntries: an entry filled before a purge that selects it, and written after it (another
// process's write-behind buffer held it), is left out with no error, for each kind of purge. An entry filled after the
// purge, and one the purge does not select, are stored.
func TestPurgeHoldsBackEarlierEntries(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name   string
		filter core.CachePurgeFilter
	}{
		{"operation", core.CachePurgeFilter{Operation: "support.reply"}},
		{"tenant", core.CachePurgeFilter{Tenant: "t1"}},
		{"all", core.CachePurgeFilter{All: true}},
	} {
		t.Run(c.name, func(t *testing.T) {
			st := cacheProjects(t, "demo")
			filled := time.Now()
			own := cacheEntryOf(1, "demo", core.CacheScopeOfTenant("t1"), "support.reply", 10)
			shared := cacheEntryOf(3, "demo", core.CacheSharedScope, "support.reply", 10) // source tenant t1
			for _, e := range []*core.CacheEntry{&own, &shared} {
				e.CreatedAt, e.ExpiresAt = filled, filled.Add(time.Hour)
			}
			if _, _, err := st.PurgeCacheEntries(ctx, "demo", c.filter, false, purgeAudit); err != nil {
				t.Fatal(err)
			}
			later := cacheEntryOf(5, "demo", core.CacheScopeOfTenant("t1"), "support.reply", 10)
			later.CreatedAt = time.Now().Add(time.Second)
			later.ExpiresAt = later.CreatedAt.Add(time.Hour)
			unselected := cacheEntryOf(7, "demo", core.CacheScopeOfTenant("t2"), "support.other", 10)
			unselected.SourceTenant = "t2"
			unselected.CreatedAt, unselected.ExpiresAt = filled, filled.Add(time.Hour)
			putEntries(t, st, own, shared, later, unselected)
			want := []byte{5}
			if !c.filter.All {
				want = []byte{5, 7}
			}
			if got := entryKeys(t, st); !bytes.Equal(got, want) {
				t.Fatalf("entries stored %v, want %v: only those filled after the purge or not selected by it", got, want)
			}
		})
	}
}
