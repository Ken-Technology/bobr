// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// TouchKeys keeps the later of the stored time and the given one, skips an id no key has, and writes nothing for
// an empty map. ListKeys answers the time in UTC, and nil for a key never touched.
func TestTouchKeysKeepsTheLaterTime(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	a := core.APIKey{ID: core.NewID(), Project: "demo", Name: "support-bot", Role: core.RoleCall, Prefix: "bobr_suppbot"}
	b := core.APIKey{ID: core.NewID(), Project: "demo", Name: "search-bot", Role: core.RoleCall, Prefix: "bobr_srchbot"}
	for _, k := range []core.APIKey{a, b} {
		if _, err := st.CreateKey(ctx, k, "hash-"+k.Name, audit); err != nil {
			t.Fatal(err)
		}
	}
	t1 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Hour)
	if err := st.TouchKeys(ctx, map[string]time.Time{a.ID: t2.In(time.FixedZone("east", 3*3600)), "no-such-key": t2}); err != nil {
		t.Fatal(err)
	}
	if err := st.TouchKeys(ctx, map[string]time.Time{a.ID: t1}); err != nil { // older: kept out
		t.Fatal(err)
	}
	if err := st.TouchKeys(ctx, map[string]time.Time{}); err != nil { // nothing to write
		t.Fatal(err)
	}
	if err := st.TouchKeys(ctx, nil); err != nil {
		t.Fatal(err)
	}
	used := lastUsed(t, st, "demo")
	if got := used["support-bot"]; got == nil || !got.Equal(t2) || got.Location() != time.UTC {
		t.Errorf("support-bot last used %v, want %v in UTC", got, t2)
	}
	if got := used["search-bot"]; got != nil {
		t.Errorf("search-bot last used %v, want none", got)
	}

	// A later time replaces the stored one.
	t3 := t2.Add(time.Minute)
	if err := st.TouchKeys(ctx, map[string]time.Time{a.ID: t3, b.ID: t1}); err != nil {
		t.Fatal(err)
	}
	used = lastUsed(t, st, "demo")
	if got := used["support-bot"]; got == nil || !got.Equal(t3) {
		t.Errorf("support-bot last used %v, want %v", got, t3)
	}
	if got := used["search-bot"]; got == nil || !got.Equal(t1) {
		t.Errorf("search-bot last used %v, want %v", got, t1)
	}

	// The key check's reads stay as they were: they never read the column.
	found, err := st.FindKey(ctx, "hash-support-bot")
	if err != nil || found.LastUsedAt != nil {
		t.Errorf("FindKey: %+v %v, want no last use", found, err)
	}
}

// lastUsed is each key of the project's LastUsedAt from ListKeys, by name.
func lastUsed(t *testing.T, st *store.PG, project string) map[string]*time.Time {
	t.Helper()
	keys, err := st.ListKeys(context.Background(), project)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]*time.Time{}
	for _, k := range keys {
		out[k.Name] = k.LastUsedAt
	}
	return out
}
