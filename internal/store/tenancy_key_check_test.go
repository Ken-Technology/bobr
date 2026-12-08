// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// TenantKeyStates reads, in one query, whether each key is live, and for a key a replace revoked, the key that
// replaced it, sealed value included, as the snapshot holds it. A revoked key with no successor has none, and an id no
// key has is left out.
func TestTenantKeyStates(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	box := tkBox(t)
	live := tkKey(t, box, "demo", "beta", "fake-a", "beta-1")
	tkPut(t, st, live)
	replaced := tkKey(t, box, "demo", "acme", "fake-a", "acme-1")
	tkPut(t, st, replaced)
	next := tkKey(t, box, "demo", "acme", "fake-a", "acme-2")
	next.Mode = core.KeyModeExclusive
	next.Privacy = &core.VendorPrivacy{ZDR: core.PrivacyAccount, Evidence: "acme's contract"}
	tkPut(t, st, next)
	revoked := tkKey(t, box, "demo", "gamma", "fake-a", "gamma-1")
	tkPut(t, st, revoked)
	if _, _, err := st.RevokeTenantKey(ctx, "demo", "gamma", "fake-a", tkAudit); err != nil {
		t.Fatal(err)
	}

	states, err := st.TenantKeyStates(ctx, []string{live.ID, replaced.ID, revoked.ID, "tk_nosuchkeynosuchkeynosuchk"})
	if err != nil {
		t.Fatal(err)
	}
	if len(states) != 3 {
		t.Fatalf("%d states, want 3 (the unknown id left out): %+v", len(states), states)
	}
	if s := states[live.ID]; !s.Live || s.Next != nil {
		t.Errorf("a live key: %+v", s)
	}
	if s := states[revoked.ID]; s.Live || s.Next != nil {
		t.Errorf("a revoked key with no successor: %+v", s)
	}
	s := states[replaced.ID]
	if s.Live || s.Next == nil {
		t.Fatalf("a replaced key: %+v", s)
	}
	n := *s.Next
	if n.ID != next.ID || n.Project != "demo" || n.Tenant != "acme" || n.Vendor != "fake-a" || n.Hint != "me-2" ||
		n.Verified != "ok" || n.Mode != core.KeyModeExclusive || n.CreatedBy != "admin" || n.CreatedAt.IsZero() ||
		n.RevokedAt != nil || n.Privacy == nil || n.Privacy.ZDR != core.PrivacyAccount || !bytes.Equal(n.Sealed, next.Sealed) {
		t.Errorf("the successor = %+v", n)
	}
	// The successor is the key the snapshot holds for the slot, field for field.
	snap, err := st.LoadSnapshot(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if held := snap.TenantKeys[next.ID]; held.ID != n.ID || held.Mode != n.Mode || !bytes.Equal(held.Sealed, n.Sealed) ||
		!held.CreatedAt.Equal(n.CreatedAt) || held.Hint != n.Hint || held.Verified != n.Verified || held.CreatedBy != n.CreatedBy {
		t.Errorf("the snapshot holds %+v, the check read %+v", held, n)
	}

	if states, err := st.TenantKeyStates(ctx, nil); err != nil || len(states) != 0 {
		t.Errorf("no ids: %+v %v", states, err)
	}
}
