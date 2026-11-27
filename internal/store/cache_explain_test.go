// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// explainT0 is whole microseconds, as Postgres keeps them.
var explainT0 = time.Date(2026, 11, 21, 9, 0, 0, 0, time.UTC)

// explainEntry is one entry of project demo with its own key and source call.
func explainEntry(key byte, scope, operation string, at time.Time, parts core.ComponentHashes) core.CacheEntry {
	return core.CacheEntry{
		Key: bytes.Repeat([]byte{key}, 32), BaseKey: bytes.Repeat([]byte{key}, 32),
		Project: "demo", Scope: scope, Operation: operation, Variant: "",
		Parts: parts, Answer: []byte("sealed"), SizeBytes: 6, SourceCallID: core.NewID(), Vendor: "fake-a", VendorModel: "small-1",
		CostUSD: 0.00001, Tokens: 9, LatencyMS: 80, CreatedAt: at, ExpiresAt: at.Add(time.Hour),
	}
}

func TestNearestCacheEntries(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	now := explainT0
	t1 := core.CacheScopeOfTenant("t1")
	e3 := explainEntry(1, t1, "support.reply", now.Add(-3*time.Minute), core.ComponentHashes{System: 1, Messages: 3})
	e2 := explainEntry(2, t1, "support.reply", now.Add(-2*time.Minute), core.ComponentHashes{System: 1, Messages: 2})
	e1 := explainEntry(3, t1, "support.reply", now.Add(-time.Minute), core.ComponentHashes{System: 1, Messages: 1})
	other := explainEntry(4, core.CacheScopeOfTenant("t2"), "support.reply", now, core.ComponentHashes{System: 9})
	long := explainEntry(5, t1, "support.long", now, core.ComponentHashes{System: 8})
	if err := st.PutCacheEntries(ctx, []core.CacheEntry{e3, e2, e1, other, long}); err != nil {
		t.Fatal(err)
	}

	got, err := st.NearestCacheEntries(ctx, "demo", t1, "support.reply", "", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("%d entries, want 2", len(got))
	}
	for i, want := range []core.CacheEntry{e1, e2} {
		g := got[i]
		if g.SourceCallID != want.SourceCallID || g.Parts != want.Parts || !g.CreatedAt.Equal(want.CreatedAt) ||
			!bytes.Equal(g.Key, want.Key) || g.Scope != want.Scope || g.Operation != want.Operation || len(g.Answer) != 0 {
			t.Errorf("entry %d: %+v, want source %s, parts %+v, created %v and no answer", i, g, want.SourceCallID, want.Parts, want.CreatedAt)
		}
	}

	// A limit of 0 means 50: every entry of the scope, operation and variant.
	if got, err := st.NearestCacheEntries(ctx, "demo", t1, "support.reply", "", 0); err != nil || len(got) != 3 {
		t.Errorf("limit 0: %d entries, %v; want 3", len(got), err)
	}
	// Another project has none.
	if got, err := st.NearestCacheEntries(ctx, "other", t1, "support.reply", "", 0); err != nil || got == nil || len(got) != 0 {
		t.Errorf("project other: %v, %v; want an empty list", got, err)
	}
	// A limit above 500 is 500.
	var many []core.CacheEntry
	for i := range 501 {
		e := explainEntry(0, core.CacheScopeOfTenant("t3"), "support.reply", now.Add(-time.Duration(i)*time.Second), core.ComponentHashes{System: 1})
		binary.BigEndian.PutUint64(e.Key, uint64(i)+1)
		e.BaseKey = e.Key
		many = append(many, e)
	}
	if err := st.PutCacheEntries(ctx, many); err != nil {
		t.Fatal(err)
	}
	if got, err := st.NearestCacheEntries(ctx, "demo", core.CacheScopeOfTenant("t3"), "support.reply", "", 1000); err != nil || len(got) != 500 {
		t.Errorf("limit 1000 of 501 entries: %d entries, %v; want 500", len(got), err)
	}
	// An entry whose parts do not decode is skipped.
	if _, err := st.Pool().Exec(ctx, `UPDATE response_cache SET parts = '\x01'::bytea WHERE key = $1`, e1.Key); err != nil {
		t.Fatal(err)
	}
	if got, err := st.NearestCacheEntries(ctx, "demo", t1, "support.reply", "", 0); err != nil || len(got) != 2 || got[0].SourceCallID != e2.SourceCallID {
		t.Errorf("after breaking one entry's parts: %d entries, %v; want e2 and e3", len(got), err)
	}
}

// explainRow is one attempt of a call of project demo.
func explainRow(callID string, attempt int, vendor string, at time.Time) core.CallRow {
	r := callRow(callID, attempt, "support.reply", at)
	r.Project, r.Vendor = "demo", vendor
	return r
}

// explainFingerprint is a fingerprint of support.reply in project demo.
func explainFingerprint(callID, operation string, at time.Time) core.Fingerprint {
	fp := fingerprintOf(callID, at)
	fp.Project, fp.Operation = "demo", operation
	return fp
}

func TestGetFingerprint(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	call := core.NewID()
	a1 := explainRow(call, 1, "fake-a", explainT0)
	a1.Status, a1.ErrorKind, a1.HTTPStatus = "error", core.ErrServer, 500
	a2 := explainRow(call, 2, "fake-b", explainT0.Add(2*time.Second))
	a2.LatencyMS, a2.TTFTMS = 640, 90
	a2.Usage = core.Usage{InputTokens: 100, CacheReadTokens: 700, CacheWriteTokens: 20, CacheWriteLongTokens: 30, OutputTokens: 40}
	insertCalls(t, st, a1, a2)
	fp := explainFingerprint(call, "support.reply", explainT0)
	if err := st.PutFingerprints(ctx, []core.Fingerprint{fp}); err != nil {
		t.Fatal(err)
	}

	got, err := st.GetFingerprint(ctx, "demo", call)
	if err != nil {
		t.Fatal(err)
	}
	wantFingerprint(t, got.Fingerprint, fp)
	if got.Vendor != "fake-b" || got.LatencyMS != 640 || got.TTFTMS != 90 || !got.AttemptAt.Equal(a2.StartedAt) {
		t.Errorf("last attempt: vendor %s, latency %d, ttft %d, at %v; want attempt 2", got.Vendor, got.LatencyMS, got.TTFTMS, got.AttemptAt)
	}
	if !reflect.DeepEqual(got.Usage, a2.Usage) {
		t.Errorf("usage %+v, want attempt 2's %+v", got.Usage, a2.Usage)
	}

	for name, c := range map[string]struct{ project, id string }{
		"unknown call":  {"demo", core.NewID()},
		"other project": {"other", call},
		"not a uuid":    {"demo", "abc"},
	} {
		if _, err := st.GetFingerprint(ctx, c.project, c.id); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("%s: %v, want ErrNotFound", name, err)
		}
	}
}

func TestPreviousPrefixCalls(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	at := func(i int) time.Time { return explainT0.Add(time.Duration(i) * time.Minute) }
	ids := make([]string, 6)
	var rows []core.CallRow
	var fps []core.Fingerprint
	for i := 1; i <= 5; i++ {
		ids[i] = core.NewID()
		rows = append(rows, explainRow(ids[i], 1, "fake-a", at(i)))
		fps = append(fps, explainFingerprint(ids[i], "support.reply", at(i)))
	}
	// Call 2 fell back: its first attempt failed, its last is on fake-b.
	rows[1].Status, rows[1].ErrorKind, rows[1].HTTPStatus = "error", core.ErrServer, 500
	rows = append(rows, explainRow(ids[2], 2, "fake-b", at(2).Add(time.Second)))
	// A call whose last attempt failed, between t3 and t4: the vendor cached nothing for it.
	failed := core.NewID()
	f := explainRow(failed, 1, "fake-a", at(3).Add(30*time.Second))
	f.Status, f.ErrorKind, f.HTTPStatus = "error", core.ErrRateLimit, 429
	rows = append(rows, f)
	fps = append(fps, explainFingerprint(failed, "support.reply", at(3).Add(30*time.Second)))
	long := core.NewID()
	rows = append(rows, explainRow(long, 1, "fake-a", at(3)))
	fps = append(fps, explainFingerprint(long, "support.long", at(3)))
	insertCalls(t, st, rows...)
	if err := st.PutFingerprints(ctx, fps); err != nil {
		t.Fatal(err)
	}

	got, err := st.PreviousPrefixCalls(ctx, "demo", "support.reply", at(4), 2)
	if err != nil {
		t.Fatal(err)
	}
	if g := callIDs(got); !reflect.DeepEqual(g, []string{ids[3], ids[2]}) {
		t.Fatalf("calls %v, want t3 then t2 (the failed call left out)", g)
	}
	if got[1].Vendor != "fake-b" || !got[1].AttemptAt.Equal(at(2).Add(time.Second)) || got[0].Vendor != "fake-a" {
		t.Errorf("last attempts: %s at %v, %s; want t2 joined to its fake-b attempt", got[1].Vendor, got[1].AttemptAt, got[0].Vendor)
	}
	if got, err := st.PreviousPrefixCalls(ctx, "demo", "support.reply", at(1), 0); err != nil || got == nil || len(got) != 0 {
		t.Errorf("before t1: %v, %v; want an empty list", callIDs(got), err)
	}
	if got, err := st.PreviousPrefixCalls(ctx, "demo", "support.reply", at(6), 0); err != nil || len(got) != 5 {
		t.Errorf("limit 0: %d calls, %v; want all 5 that succeeded", len(got), err)
	}
	// A limit above the most one read gives is that most.
	store.SetExplainPreviousMax(t, 3)
	if got, err := st.PreviousPrefixCalls(ctx, "demo", "support.reply", at(6), 100); err != nil ||
		!reflect.DeepEqual(callIDs(got), []string{ids[5], ids[4], ids[3]}) {
		t.Errorf("limit 100 with a most of 3: %v, %v; want t5, t4, t3", callIDs(got), err)
	}
}
