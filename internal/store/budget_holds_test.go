// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// holdTime is now in the precision Postgres keeps, so a time read back compares equal.
func holdTime(d time.Duration) time.Time { return time.Now().Add(d).Truncate(time.Microsecond).UTC() }

func sameHold(a, b core.VendorHold) bool {
	return a.Project == b.Project && a.Vendor == b.Vendor && a.KeyID == b.KeyID && a.Reason == b.Reason &&
		a.HeldUntil.Equal(b.HeldUntil) && a.SetAt.Equal(b.SetAt)
}

func TestSetHoldAndHolds(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	newProject(t, st, "other")

	setAt := holdTime(0)
	other := core.VendorHold{Project: "other", Vendor: "fake-d", KeyID: "k1", Reason: "billing", HeldUntil: holdTime(10 * time.Minute), SetAt: setAt}
	demo := core.VendorHold{Project: "demo", Vendor: "fake-d", Reason: "billing", HeldUntil: holdTime(10 * time.Minute), SetAt: setAt}
	for _, h := range []core.VendorHold{other, demo} {
		if err := st.SetHold(ctx, h); err != nil {
			t.Fatal(err)
		}
	}
	got, err := st.Holds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !sameHold(got[0], demo) || !sameHold(got[1], other) {
		t.Fatalf("Holds = %+v, want demo's then other's", got)
	}

	// A second SetHold of the same key replaces it: one row, the new held_until.
	demo.HeldUntil = holdTime(20 * time.Minute)
	if err := st.SetHold(ctx, demo); err != nil {
		t.Fatal(err)
	}
	got, err = st.Holds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !sameHold(got[0], demo) {
		t.Fatalf("after the second SetHold, Holds = %+v, want %+v first", got, demo)
	}

	// A hold that has ended is not listed.
	ended := core.VendorHold{Project: "demo", Vendor: "fake-e", Reason: "billing", HeldUntil: holdTime(-time.Minute), SetAt: setAt}
	if err := st.SetHold(ctx, ended); err != nil {
		t.Fatal(err)
	}
	if got, err = st.Holds(ctx); err != nil || len(got) != 2 {
		t.Fatalf("an ended hold is listed: %+v %v", got, err)
	}

	// A zero SetAt is stored as now.
	fresh := core.VendorHold{Project: "demo", Vendor: "fake-f", Reason: "billing", HeldUntil: holdTime(10 * time.Minute)}
	if err := st.SetHold(ctx, fresh); err != nil {
		t.Fatal(err)
	}
	got, err = st.Holds(ctx)
	if err != nil || len(got) != 3 || got[1].Vendor != "fake-f" {
		t.Fatalf("Holds = %+v %v, want fake-f second", got, err)
	}
	if d := time.Since(got[1].SetAt); d < -5*time.Second || d > 5*time.Second {
		t.Errorf("a zero SetAt was stored as %v, want now", got[1].SetAt)
	}

	// What SetHold refuses.
	long := make([]byte, 129)
	for i := range long {
		long[i] = 'k'
	}
	for name, h := range map[string]core.VendorHold{
		"no project":   {Vendor: "fake-d", HeldUntil: holdTime(time.Minute)},
		"no vendor":    {Project: "demo", HeldUntil: holdTime(time.Minute)},
		"long key id":  {Project: "demo", Vendor: "fake-d", KeyID: string(long), HeldUntil: holdTime(time.Minute)},
		"no held time": {Project: "demo", Vendor: "fake-d"},
	} {
		if err := st.SetHold(ctx, h); !errors.Is(err, core.ErrInvalid) {
			t.Errorf("%s: want ErrInvalid, got %v", name, err)
		}
	}
}

func TestHoldsIsEmptyNotNil(t *testing.T) {
	st := testdb.Store(t)
	got, err := st.Holds(context.Background())
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("Holds = %#v %v, want an empty slice", got, err)
	}
}

func TestReleaseHold(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	admin := core.Audit{Reason: "topped up", Actor: "admin", ActorKind: "key"}

	operator := core.VendorHold{Project: "demo", Vendor: "fake-d", Reason: "billing", HeldUntil: holdTime(10 * time.Minute), SetAt: holdTime(0)}
	tenant := operator
	tenant.KeyID = "k1"
	for _, h := range []core.VendorHold{operator, tenant} {
		if err := st.SetHold(ctx, h); err != nil {
			t.Fatal(err)
		}
	}
	held := func() []core.VendorHold {
		t.Helper()
		hs, err := st.Holds(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return hs
	}

	// A dry run answers the change with ID 0 and deletes nothing.
	before, err := st.LastChangeID(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	ch, err := st.ReleaseHold(ctx, "demo", core.HoldRelease{Vendor: "fake-d"}, admin, true)
	if err != nil {
		t.Fatal(err)
	}
	if ch.ID != 0 || ch.Kind != core.KindHold || ch.Name != "fake-d" {
		t.Errorf("dry run change = %+v, want ID 0, kind hold, name fake-d", ch)
	}
	if hs := held(); len(hs) != 2 {
		t.Fatalf("a dry run deleted a hold: %+v", hs)
	}
	if last, _ := st.LastChangeID(ctx, "demo"); last != before {
		t.Errorf("a dry run moved LastChangeID from %d to %d", before, last)
	}

	// {fake-d} releases the operator's key only.
	ch, err = st.ReleaseHold(ctx, "demo", core.HoldRelease{Vendor: "fake-d"}, admin, false)
	if err != nil {
		t.Fatal(err)
	}
	if ch.ID == 0 || ch.Kind != core.KindHold || ch.Name != "fake-d" || ch.Reason != "topped up" ||
		ch.Actor != "admin" || ch.ActorKind != "key" || ch.After != nil {
		t.Errorf("release change = %+v", ch)
	}
	var was core.VendorHold
	if err := json.Unmarshal(ch.Before, &was); err != nil || !sameHold(was, operator) {
		t.Errorf("release change before = %s (%v), want the operator's hold %+v", ch.Before, err, operator)
	}
	if hs := held(); len(hs) != 1 || hs[0].KeyID != "k1" {
		t.Fatalf("after the release, Holds = %+v, want only k1's", hs)
	}
	if last, _ := st.LastChangeID(ctx, "demo"); last <= before {
		t.Errorf("a release left LastChangeID at %d", last)
	}

	// Again: nothing is held.
	if _, err := st.ReleaseHold(ctx, "demo", core.HoldRelease{Vendor: "fake-d"}, admin, false); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("a second release: want ErrNotFound, got %v", err)
	}
	// A hold that has ended is not live.
	ended := core.VendorHold{Project: "demo", Vendor: "fake-e", Reason: "billing", HeldUntil: holdTime(-time.Minute)}
	if err := st.SetHold(ctx, ended); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ReleaseHold(ctx, "demo", core.HoldRelease{Vendor: "fake-e"}, admin, false); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("releasing an ended hold: want ErrNotFound, got %v", err)
	}

	// {fake-d, k1} releases the tenant key's hold.
	if _, err := st.ReleaseHold(ctx, "demo", core.HoldRelease{Vendor: "fake-d", KeyID: "k1"}, admin, false); err != nil {
		t.Fatal(err)
	}
	if hs := held(); len(hs) != 0 {
		t.Fatalf("after both releases, Holds = %+v", hs)
	}

	// What ReleaseHold refuses.
	if _, err := st.ReleaseHold(ctx, "demo", core.HoldRelease{Vendor: "fake-d"}, core.Audit{Actor: "admin", ActorKind: "key"}, false); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("no reason: want ErrInvalid, got %v", err)
	}
	if _, err := st.ReleaseHold(ctx, "demo", core.HoldRelease{}, admin, false); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("no vendor: want ErrInvalid, got %v", err)
	}
}
