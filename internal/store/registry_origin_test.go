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

// TestChangeOrigin: a write keeps the origin it was given next to its own time, and a change written with none
// takes one once.
func TestChangeOrigin(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	at := time.Date(2025, 3, 1, 10, 0, 0, 123456000, time.UTC)
	put := func(text string, origin *time.Time, by string) *core.Change {
		t.Helper()
		_, ch, err := st.Put(ctx, core.PutObject{Project: "demo", Kind: core.KindPrompt, Name: "greeting",
			Spec: json.RawMessage(`{"type":"text","text":"` + text + `"}`), Reason: "import", Actor: "k-admin",
			ActorKind: "key", ActorRole: core.RoleAdmin, OriginAt: origin, OriginBy: by})
		if err != nil {
			t.Fatal(err)
		}
		return ch
	}
	first := put("Hello.", &at, "git:alice")
	if first.OriginAt == nil || !first.OriginAt.Equal(at) || first.OriginBy != "git:alice" || time.Since(first.CreatedAt) > time.Minute {
		t.Fatalf("written change %+v, want origin %s by git:alice and a created_at of now", first, at)
	}
	got, err := st.GetChange(ctx, "demo", first.ID)
	if err != nil || got.OriginAt == nil || !got.OriginAt.Equal(at) || got.OriginBy != "git:alice" {
		t.Fatalf("read change %+v %v", got, err)
	}

	second := put("Hello again.", nil, "")
	if second.OriginAt != nil || second.OriginBy != "" {
		t.Fatalf("a write with no origin has %v %q", second.OriginAt, second.OriginBy)
	}
	later := at.Add(time.Hour)
	stamped, err := st.SetChangeOrigin(ctx, "demo", second.ID, later, "git:bob")
	if err != nil || stamped.OriginAt == nil || !stamped.OriginAt.Equal(later) || stamped.OriginBy != "git:bob" || stamped.ID != second.ID {
		t.Fatalf("stamp %+v %v", stamped, err)
	}
	if _, err := st.SetChangeOrigin(ctx, "demo", second.ID, later, "git:carol"); !errors.Is(err, core.ErrConflict) ||
		err.Error() == "" {
		t.Fatalf("second stamp: %v, want a conflict", err)
	}
	if _, err := st.SetChangeOrigin(ctx, "demo", 999999, later, ""); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("unknown change: %v, want not found", err)
	}
	list, err := st.ListChanges(ctx, "demo", core.KindPrompt, "greeting", 0, 10)
	if err != nil || len(list) != 2 || list[0].OriginBy != "git:bob" || list[1].OriginBy != "git:alice" {
		t.Fatalf("list %+v %v", list, err)
	}
}
