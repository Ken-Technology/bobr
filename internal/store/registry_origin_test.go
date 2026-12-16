// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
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
	audit := core.Audit{Reason: "set the origin", Actor: "k-admin", ActorKind: "key"}
	if _, err := st.SetChangeOrigin(ctx, "demo", second.ID, later, "git:bob", core.Audit{Reason: "set the origin", ActorKind: "key"}); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("a stamp with no actor: %v, want invalid", err)
	}
	stamped, err := st.SetChangeOrigin(ctx, "demo", second.ID, later, "git:bob", audit)
	if err != nil || stamped.OriginAt == nil || !stamped.OriginAt.Equal(later) || stamped.OriginBy != "git:bob" || stamped.ID != second.ID {
		t.Fatalf("stamp %+v %v", stamped, err)
	}
	if _, err := st.SetChangeOrigin(ctx, "demo", second.ID, later, "git:carol", audit); !errors.Is(err, core.ErrConflict) ||
		err.Error() == "" {
		t.Fatalf("second stamp: %v, want a conflict", err)
	}
	if _, err := st.SetChangeOrigin(ctx, "demo", 999999, later, "", audit); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("unknown change: %v, want not found", err)
	}
	list, err := st.ListChanges(ctx, "demo", core.KindPrompt, "greeting", 0, 10)
	if err != nil || len(list) != 2 || list[0].OriginBy != "git:bob" || list[1].OriginBy != "git:alice" {
		t.Fatalf("list %+v %v", list, err)
	}

	// The one stamp that took left one audit change; the refused ones left none.
	stamps, err := st.ListChanges(ctx, "demo", core.KindOrigin, "", 0, 10)
	if err != nil || len(stamps) != 1 {
		t.Fatalf("origin changes %+v %v, want one", stamps, err)
	}
	s := stamps[0]
	if s.Name != strconv.FormatInt(second.ID, 10) || s.Version != 1 || s.Actor != "k-admin" || s.ActorKind != "key" ||
		s.Reason != "set the origin" || s.Before != nil || s.OriginAt != nil {
		t.Fatalf("origin change %+v", s)
	}
	var after struct {
		ChangeID int64     `json:"change_id"`
		Kind     string    `json:"kind"`
		Name     string    `json:"name"`
		Version  int64     `json:"version"`
		OriginAt time.Time `json:"origin_at"`
		OriginBy string    `json:"origin_by"`
	}
	if err := json.Unmarshal(s.After, &after); err != nil || after.ChangeID != second.ID || after.Kind != "prompt" ||
		after.Name != "greeting" || after.Version != second.Version || !after.OriginAt.Equal(later) || after.OriginBy != "git:bob" {
		t.Fatalf("origin change after %s %v", s.After, err)
	}
}

// TestChangeOriginChangeOnlyKinds: a change of a kind that lives only in the change log, such as the origin change a
// stamp writes or a key change, has no version to date, so a stamp on one is invalid and writes nothing.
func TestChangeOriginChangeOnlyKinds(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	audit := core.Audit{Reason: "set the origin", Actor: "k-admin", ActorKind: "key"}
	at := time.Date(2025, 3, 1, 10, 0, 0, 0, time.UTC)
	_, ch, err := st.Put(ctx, core.PutObject{Project: "demo", Kind: core.KindPrompt, Name: "greeting",
		Spec: json.RawMessage(`{"type":"text","text":"Hello."}`), Reason: "import", Actor: "k-admin",
		ActorKind: "key", ActorRole: core.RoleAdmin})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetChangeOrigin(ctx, "demo", ch.ID, at, "git:alice", audit); err != nil {
		t.Fatalf("stamp of a prompt change: %v", err)
	}
	stamps, err := st.ListChanges(ctx, "demo", core.KindOrigin, "", 0, 10)
	if err != nil || len(stamps) != 1 {
		t.Fatalf("origin changes %+v %v, want one", stamps, err)
	}
	keys, err := st.ListChanges(ctx, "demo", core.KindKey, "", 0, 10)
	if err != nil || len(keys) == 0 {
		t.Fatalf("key changes %+v %v, want the admin key's", keys, err)
	}
	for _, c := range []struct {
		id   int64
		want string
	}{{stamps[0].ID, "an origin change has no origin"}, {keys[0].ID, "a key change has no origin"}} {
		_, err := st.SetChangeOrigin(ctx, "demo", c.id, at, "git:bob", audit)
		if !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("stamp of change %d: %v, want invalid %q", c.id, err, c.want)
		}
		got, err := st.GetChange(ctx, "demo", c.id)
		if err != nil || got.OriginAt != nil || got.OriginBy != "" {
			t.Errorf("change %d after a refused stamp: %+v %v", c.id, got, err)
		}
	}
	if stamps, err := st.ListChanges(ctx, "demo", core.KindOrigin, "", 0, 10); err != nil || len(stamps) != 1 {
		t.Fatalf("origin changes after refused stamps %+v %v, want one", stamps, err)
	}
}
