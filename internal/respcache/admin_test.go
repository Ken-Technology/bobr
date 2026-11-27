// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package respcache

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"math"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// adminStore answers the stats and purge calls with fixed rows and records what it was asked.
type adminStore struct {
	core.ResponseCacheStore // the methods these tests do not call panic

	calls   []core.CacheCallStat
	entries []core.CacheEntryStat
	deleted int64
	change  *core.Change

	called         int
	project, op    string
	since, until   time.Time
	purgeFilter    core.CachePurgeFilter
	purgeDryRun    bool
	purgeAudit     core.Audit
	expired        int64
	expireErr      error
	held           map[string]int64
	evictErr       map[string]error
	evictedTargets map[string]int64
}

func (s *adminStore) CacheCallStats(_ context.Context, project, op string, since, until time.Time) ([]core.CacheCallStat, error) {
	s.called++
	s.project, s.op, s.since, s.until = project, op, since, until
	return s.calls, nil
}

func (s *adminStore) CacheEntryStats(_ context.Context, project, op string) ([]core.CacheEntryStat, error) {
	s.called++
	return s.entries, nil
}

func (s *adminStore) PurgeCacheEntries(_ context.Context, project string, f core.CachePurgeFilter, dryRun bool, a core.Audit) (int64, *core.Change, error) {
	s.called++
	s.project, s.purgeFilter, s.purgeDryRun, s.purgeAudit = project, f, dryRun, a
	if dryRun {
		return s.deleted, nil, nil
	}
	return s.deleted, s.change, nil
}

func (s *adminStore) DeleteExpiredCacheEntries(context.Context, time.Time) (int64, error) {
	s.called++
	return s.expired, s.expireErr
}

func (s *adminStore) CacheBytesByProject(context.Context) (map[string]int64, error) {
	return maps.Clone(s.held), nil
}

func (s *adminStore) EvictCacheEntries(_ context.Context, project string, target int64) (int64, error) {
	if err := s.evictErr[project]; err != nil {
		return 0, err
	}
	if s.evictedTargets == nil {
		s.evictedTargets = map[string]int64{}
	}
	s.evictedTargets[project] = target
	return 3, nil
}

// capsRegistry answers each project's cache_max_bytes; a project it does not know fails its snapshot.
type capsRegistry map[string]int64

func (r capsRegistry) Snapshot(project string) (*core.Snapshot, error) {
	limit, ok := r[project]
	if !ok {
		return nil, core.Errorf(core.ErrNotFound, "no project %s", project)
	}
	return &core.Snapshot{Project: project, Settings: core.SettingsSpec{CacheMaxBytes: limit}}, nil
}

var adminNow = time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC)

func newTestAdmin(st *adminStore) *Admin { return NewAdmin(st, &fakeClock{now: adminNow}, nil) }

func TestStatsMerge(t *testing.T) {
	st := &adminStore{
		calls: []core.CacheCallStat{
			{Operation: "support.reply", Status: "hit", Calls: 3, SavedUSD: 0.5, SavedMS: 900},
			{Operation: "support.reply", Status: "miss", Reason: "not_found", Calls: 1},
			{Operation: "support.reply", Status: "refresh", Reason: "no_cache", Calls: 1},
			{Operation: "support.reply", Status: "bypass", Reason: "tools", Calls: 1},
			{Operation: "support.reply", Status: "bypass", Reason: "no_tenant", Calls: 1},
			{Operation: "billing.ask", Status: "bypass", Reason: "tools", Calls: 4},
			{Operation: "billing.ask", Status: "off", Reason: "operation_off", Calls: 2},
		},
		entries: []core.CacheEntryStat{
			{Operation: "support.reply", Entries: 2, Bytes: 300},
			{Operation: "zeta.op", Entries: 1, Bytes: 10},
			{Operation: "billing.ask", Entries: 0, Bytes: 0},
		},
	}
	got, err := newTestAdmin(st).Stats(context.Background(), core.CacheStatsInput{Project: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	ops := got.Operations
	if len(ops) != 3 || ops[0].Operation != "support.reply" || ops[1].Operation != "billing.ask" || ops[2].Operation != "zeta.op" {
		t.Fatalf("operations %+v, want support.reply (saved 0.5), then billing.ask and zeta.op by name", ops)
	}
	for _, r := range ops {
		if len(r.Statuses) != 6 {
			t.Errorf("%s: statuses %v, want all six", r.Operation, r.Statuses)
		}
		for _, s := range cacheStatuses {
			if _, ok := r.Statuses[string(s)]; !ok {
				t.Errorf("%s: no status %s", r.Operation, s)
			}
		}
		if r.BypassReasons == nil {
			t.Errorf("%s: bypass reasons nil, want a map", r.Operation)
		}
	}
	reply := ops[0]
	if reply.Calls != 7 || reply.Statuses["hit"] != 3 || reply.Statuses["miss"] != 1 || reply.Statuses["refresh"] != 1 ||
		reply.Statuses["bypass"] != 2 || reply.Statuses["off"] != 0 || reply.Statuses["partial"] != 0 {
		t.Errorf("support.reply counts %d %v", reply.Calls, reply.Statuses)
	}
	if math.Abs(reply.HitRate-3.0/5.0) > 1e-12 {
		t.Errorf("support.reply hit rate %v, want 3/5", reply.HitRate)
	}
	if len(reply.BypassReasons) != 2 || reply.BypassReasons["tools"] != 1 || reply.BypassReasons["no_tenant"] != 1 {
		t.Errorf("support.reply bypass reasons %v", reply.BypassReasons)
	}
	if reply.SavedUSD != 0.5 || reply.SavedMS != 900 || reply.Entries != 2 || reply.Bytes != 300 {
		t.Errorf("support.reply saved %v %d, entries %d bytes %d", reply.SavedUSD, reply.SavedMS, reply.Entries, reply.Bytes)
	}
	billing := ops[1]
	if billing.Calls != 6 || billing.HitRate != 0 || billing.BypassReasons["tools"] != 4 || billing.Statuses["off"] != 2 {
		t.Errorf("billing.ask %+v", billing)
	}
	if z := ops[2]; z.Calls != 0 || z.HitRate != 0 || z.Entries != 1 || z.Bytes != 10 {
		t.Errorf("zeta.op %+v", z)
	}
}

func TestStatsWindow(t *testing.T) {
	st := &adminStore{}
	a := newTestAdmin(st)
	got, err := a.Stats(context.Background(), core.CacheStatsInput{Project: "demo", Operation: "support.reply"})
	if err != nil {
		t.Fatal(err)
	}
	if !st.until.Equal(adminNow) || !st.since.Equal(adminNow.Add(-7*24*time.Hour)) || !got.Until.Equal(adminNow) ||
		!got.Since.Equal(adminNow.Add(-DefaultStatsWindow)) || st.project != "demo" || st.op != "support.reply" {
		t.Fatalf("window %v to %v (answer %v to %v), project %s, operation %s", st.since, st.until, got.Since, got.Until, st.project, st.op)
	}
	since := adminNow.Add(-time.Hour)
	if _, err := a.Stats(context.Background(), core.CacheStatsInput{Project: "demo", Since: since}); err != nil ||
		!st.since.Equal(since) || !st.until.Equal(adminNow) {
		t.Fatalf("since only: %v to %v, %v", st.since, st.until, err)
	}

	st.called = 0
	for _, in := range []core.CacheStatsInput{
		{Project: "demo", Since: adminNow, Until: adminNow.Add(-time.Hour)},
		{Project: "demo", Since: adminNow, Until: adminNow},
		{Project: "demo", Operation: "Not A Name"},
	} {
		if _, err := a.Stats(context.Background(), in); !errors.Is(err, core.ErrInvalid) {
			t.Errorf("%+v: %v, want ErrInvalid", in, err)
		}
	}
	if st.called != 0 {
		t.Errorf("the store was called %d times on refused input", st.called)
	}
}

func TestStatsNamedOperation(t *testing.T) {
	got, err := newTestAdmin(&adminStore{}).Stats(context.Background(), core.CacheStatsInput{Project: "demo", Operation: "support.none"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Operations) != 1 {
		t.Fatalf("operations %+v, want one row", got.Operations)
	}
	r := got.Operations[0]
	if r.Operation != "support.none" || r.Calls != 0 || r.HitRate != 0 || r.SavedUSD != 0 || r.SavedMS != 0 || r.Entries != 0 ||
		r.Bytes != 0 || len(r.Statuses) != 6 || len(r.BypassReasons) != 0 {
		t.Fatalf("row %+v, want zeros", r)
	}
	for s, n := range r.Statuses {
		if n != 0 {
			t.Errorf("status %s: %d", s, n)
		}
	}
	// With no operation named and nothing anywhere, there are no rows, and the list is empty, not nil.
	got, err = newTestAdmin(&adminStore{}).Stats(context.Background(), core.CacheStatsInput{Project: "demo"})
	if err != nil || got.Operations == nil || len(got.Operations) != 0 {
		t.Fatalf("no operation: %+v, %v", got, err)
	}
}

func TestPurgeValidates(t *testing.T) {
	st := &adminStore{}
	a := newTestAdmin(st)
	audit := core.Audit{Reason: "test", Actor: "admin", ActorKind: "key"}
	for _, f := range []core.CachePurgeFilter{
		{},
		{Operation: "support.reply", All: true},
		{Operation: "support.reply", Tenant: "t1"},
		{Tenant: "t1", All: true},
		{Operation: "Not A Name"},
		{Tenant: ""},
	} {
		if _, err := a.Purge(context.Background(), core.CachePurgeInput{Project: "demo", Filter: f, Audit: audit}); !errors.Is(err, core.ErrInvalid) {
			t.Errorf("filter %+v: %v, want ErrInvalid", f, err)
		}
	}
	if st.called != 0 {
		t.Errorf("the store was called %d times", st.called)
	}
}

func TestPurgeResult(t *testing.T) {
	st := &adminStore{deleted: 4, change: &core.Change{ID: 12, Kind: core.KindCache, Name: "tenant:t1"}}
	a := newTestAdmin(st)
	audit := core.Audit{Reason: "test", Actor: "admin", ActorKind: "key", OnBehalfOf: "issue-7"}
	in := core.CachePurgeInput{Project: "demo", Filter: core.CachePurgeFilter{Tenant: "t1"}, Audit: audit}
	got, err := a.Purge(context.Background(), in)
	if err != nil || got.Deleted != 4 || got.ChangeID != 12 {
		t.Fatalf("purge: %+v, %v; want 4 deleted and change 12", got, err)
	}
	if st.project != "demo" || st.purgeFilter != in.Filter || st.purgeDryRun || st.purgeAudit != audit {
		t.Fatalf("store got project %s, filter %+v, dry run %v, audit %+v", st.project, st.purgeFilter, st.purgeDryRun, st.purgeAudit)
	}
	in.DryRun = true
	got, err = a.Purge(context.Background(), in)
	if err != nil || got.Deleted != 4 || got.ChangeID != 0 || !st.purgeDryRun {
		t.Fatalf("dry run: %+v, %v; want 4 and change 0", got, err)
	}
}

// TestPurgeClearsTheBuffer: a purge that comes while the writer holds a batch waits for it, deletes, then drops what
// it selects from the queue and the buffer. Nothing filled before it is served or written after it: not the tenant's
// own answer the writer held, nor a project-scope answer its call wrote. Another tenant's stays.
func TestPurgeClearsTheBuffer(t *testing.T) {
	h := newHarness(t, nil)
	a := NewAdmin(h.st, h.clock, h.c)
	release := h.blockPuts()
	own := cacheQuery("own answer")
	h.fill(t, own, "own")
	<-h.st.putStarted // the writer holds own's batch
	sharedOfT1, sharedOfT2 := cacheQuery("shared answer of t1"), cacheQuery("shared answer of t2")
	sharedOfT1.Resolved.Settings.Cache.Scope = core.CacheScopeProject
	sharedOfT2.Resolved.Settings.Cache.Scope = core.CacheScopeProject
	sharedOfT2.Tenant = "t2"
	h.fill(t, sharedOfT1, "shared t1")
	h.fill(t, sharedOfT2, "shared t2")

	done := make(chan error, 1)
	go func() {
		_, err := a.Purge(context.Background(), core.CachePurgeInput{Project: "demo", Filter: core.CachePurgeFilter{Tenant: "t1"},
			Audit: core.Audit{Reason: "test", Actor: "admin", ActorKind: "key"}})
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("the purge ended (%v) while the writer held a batch", err)
	case <-time.After(50 * time.Millisecond):
	}
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	h.written(t)
	h.wantMiss(t, again(own), ReasonNotFound)
	h.wantMiss(t, again(sharedOfT1), ReasonNotFound)
	h.wantHit(t, again(sharedOfT2), "shared t2")
	h.st.mu.Lock()
	defer h.st.mu.Unlock()
	if len(h.st.entries) != 1 {
		t.Fatalf("%d entries stored, want only t2's", len(h.st.entries))
	}
}

// A dry run counts and never waits for the writer.
func TestPurgeDryRunLeavesTheBuffer(t *testing.T) {
	h := newHarness(t, nil)
	a := NewAdmin(h.st, h.clock, h.c)
	release := h.blockPuts()
	defer release()
	q := cacheQuery("held")
	h.fill(t, q, "held")
	<-h.st.putStarted
	queued := cacheQuery("queued")
	h.fill(t, queued, "queued")
	got, err := a.Purge(context.Background(), core.CachePurgeInput{Project: "demo", Filter: core.CachePurgeFilter{All: true}, DryRun: true,
		Audit: core.Audit{Reason: "test", Actor: "admin", ActorKind: "key"}})
	if err != nil || got.Deleted != 0 || got.ChangeID != 0 {
		t.Fatalf("dry run: %+v, %v", got, err)
	}
	h.wantHit(t, again(queued), "queued")
}

func TestSweep(t *testing.T) {
	rec := &logRecorder{}
	st := &adminStore{expired: 5, held: map[string]int64{"a": 1200, "b": 1200, "c": 2000, "d": 50, "e": 1500}}
	// a: a cap of 1,000, so it holds too much; b: the default 1 GiB; c: a cap of 1,000 but its eviction fails;
	// d: no snapshot, so the default, and it is under it; e: a cap of 1,200 and over it, after the failing c.
	reg := capsRegistry{"a": 1000, "b": 0, "c": 1000, "e": 1200}
	st.evictErr = map[string]error{"c": errors.New("store down")}
	expired, evicted, err := Sweep(context.Background(), st, reg, adminNow, slog.New(rec))
	if err != nil || expired != 5 || evicted != 6 {
		t.Fatalf("Sweep: expired %d, evicted %d, %v; want 5, 6 and no error", expired, evicted, err)
	}
	if len(st.evictedTargets) != 2 || st.evictedTargets["a"] != 900 || st.evictedTargets["e"] != 1080 {
		t.Fatalf("evicted %v, want project a to 900 and project e, after the failing c, to 1080", st.evictedTargets)
	}
	warns := rec.warnings("response cache: eviction failed")
	if len(warns) != 1 || warns[0]["project"] != "c" {
		t.Fatalf("warnings %v, want one naming project c", warns)
	}
	var swept []slog.Record
	for _, r := range rec.records {
		if r.Level == slog.LevelInfo && r.Message == "response cache swept" {
			swept = append(swept, r)
		}
	}
	if len(swept) != 1 {
		t.Fatalf("%d info lines, want one", len(swept))
	}

	// A failed expiry delete ends the round with its error, before any eviction.
	st = &adminStore{expireErr: errors.New("store down"), held: map[string]int64{"a": 5000}}
	if _, _, err := Sweep(context.Background(), st, reg, adminNow, nil); err == nil || st.evictedTargets != nil {
		t.Fatalf("Sweep with a failing expiry: %v, evicted %v; want the error and no eviction", err, st.evictedTargets)
	}
	// Nothing deleted logs nothing.
	rec = &logRecorder{}
	if _, _, err := Sweep(context.Background(), &adminStore{held: map[string]int64{"a": 10}}, reg, adminNow, slog.New(rec)); err != nil || len(rec.records) != 0 {
		t.Fatalf("an empty sweep: %v, logged %d records", err, len(rec.records))
	}
}

func TestNinetyPercent(t *testing.T) {
	for n, want := range map[int64]int64{1000: 900, 1005: 904, 9: 8, 0: 0, core.DefaultCacheMaxBytes: core.DefaultCacheMaxBytes * 9 / 10,
		math.MaxInt64: 8301034833169298226} {
		if got := ninetyPercent(n); got != want {
			t.Errorf("ninetyPercent(%d) = %d, want %d", n, got, want)
		}
	}
}

func TestSweepJob(t *testing.T) {
	j := SweepJob()
	if j.Name != "cache.sweep" || j.Every != time.Minute || j.PerProcess || j.Run == nil {
		t.Fatalf("job %+v", j)
	}
}
