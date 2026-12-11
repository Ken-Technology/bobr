// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// TestListCacheSlots: the entries under one base key, pinned to project and scope, come back without their answers;
// slot 0's key is the base key itself.
func TestListCacheSlots(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	base := bytes.Repeat([]byte{0xb0}, 32)
	var want []core.CacheEntry
	for i := range 3 {
		e := testCacheEntry(byte(10 + 2*i))
		e.BaseKey = base
		e.VendorModel = "small-" + string(rune('1'+i))
		e.CreatedAt = e.CreatedAt.Add(time.Duration(i) * time.Minute)
		e.ExpiresAt = e.CreatedAt.Add(time.Hour)
		want = append(want, e)
	}
	want[0].Key = base // slot 0's key is the base key itself

	other := testCacheEntry(30) // another base key
	otherScope := testCacheEntry(40)
	otherScope.BaseKey, otherScope.Scope = base, core.CacheScopeOfTenant("t2")
	if err := st.PutCacheEntries(ctx, append(want[:3:3], other, otherScope)); err != nil {
		t.Fatal(err)
	}

	got, broken, err := st.ListCacheSlots(ctx, "demo", core.CacheScopeOfTenant("t1"), base)
	if err != nil {
		t.Fatal(err)
	}
	if len(broken) != 0 {
		t.Errorf("broken %+v, want none", broken)
	}
	if len(got) != 3 {
		t.Fatalf("%d slots, want 3: %+v", len(got), got)
	}
	byKey := map[string]core.CacheEntry{}
	for _, e := range got {
		byKey[string(e.Key)] = e
	}
	for _, w := range want {
		g, ok := byKey[string(w.Key)]
		if !ok {
			t.Errorf("slot %x missing", w.Key[:1])
			continue
		}
		if !bytes.Equal(g.BaseKey, base) || g.Project != "demo" || g.Scope != w.Scope || g.Operation != w.Operation ||
			g.Variant != w.Variant || g.Parts != w.Parts || g.SizeBytes != w.SizeBytes || g.SourceCallID != w.SourceCallID ||
			g.Vendor != w.Vendor || g.VendorModel != w.VendorModel || g.CostUSD != w.CostUSD || g.Tokens != w.Tokens ||
			g.LatencyMS != w.LatencyMS || !g.CreatedAt.Equal(w.CreatedAt) || !g.ExpiresAt.Equal(w.ExpiresAt) ||
			g.CreatedAt.Location() != time.UTC || g.Hits != 0 || g.LastHitAt != nil {
			t.Errorf("slot %x:\n got %+v\nwant %+v", w.Key[:1], g, w)
		}
		if g.Answer != nil {
			t.Errorf("slot %x carries its answer", w.Key[:1])
		}
	}

	// Another project, scope or base key sees none of them.
	for _, c := range []struct {
		project, scope string
		base           []byte
	}{{"other", core.CacheScopeOfTenant("t1"), base}, {"demo", core.CacheSharedScope, base}, {"demo", core.CacheScopeOfTenant("t1"), bytes.Repeat([]byte{0xb1}, 32)}} {
		got, broken, err := st.ListCacheSlots(ctx, c.project, c.scope, c.base)
		if err != nil || len(got) != 0 || len(broken) != 0 {
			t.Errorf("project %s scope %s base %x: %d slots, %v; want none", c.project, c.scope, c.base[:1], len(got), err)
		}
	}
	got, _, err = st.ListCacheSlots(ctx, "demo", core.CacheScopeOfTenant("t2"), base)
	if err != nil || len(got) != 1 || !bytes.Equal(got[0].Key, otherScope.Key) {
		t.Errorf("scope t2: %+v %v, want the one entry of that scope", got, err)
	}

	// A row whose component hashes do not decode is left out, so its slot reads as free, and comes back as broken
	// with its key and created_at, for a delete of that row only; the others still list.
	if _, err := st.Pool().Exec(ctx, `UPDATE response_cache SET parts = '\x01' WHERE key = $1`, want[1].Key); err != nil {
		t.Fatal(err)
	}
	got, broken, err = st.ListCacheSlots(ctx, "demo", core.CacheScopeOfTenant("t1"), base)
	if err != nil || len(got) != 2 {
		t.Fatalf("with one corrupt row: %d slots, %v; want 2", len(got), err)
	}
	if len(broken) != 1 || !bytes.Equal(broken[0].Key, want[1].Key) || !broken[0].CreatedAt.Equal(want[1].CreatedAt) {
		t.Errorf("broken %+v, want the corrupt row's key %x created at %v", broken, want[1].Key, want[1].CreatedAt)
	}
	for _, e := range got {
		if bytes.Equal(e.Key, want[1].Key) {
			t.Error("the corrupt row was listed")
		}
	}
}
