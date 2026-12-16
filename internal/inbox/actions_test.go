// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package inbox

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// raceStore runs between once, right after the first read of a model, as a write that lands between an undo's
// check and its own write would.
type raceStore struct {
	core.Store
	between func()
	once    sync.Once
}

func (s *raceStore) GetObject(ctx context.Context, project string, kind core.Kind, name string) (*core.Object, error) {
	obj, err := s.Store.GetObject(ctx, project, kind, name)
	if kind == core.KindModel {
		s.once.Do(s.between)
	}
	return obj, err
}

// TestUndoPinsToTheVersionItChecked: a write that lands after the undo checked the object is not undone with it. The
// undo's write is pinned to the version the check read, so it answers conflict, the later write stays, and the item
// stays applied.
func TestUndoPinsToTheVersionItChecked(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	clk := &testClock{now: time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)}
	put := func(spec string, version int64) *core.Change {
		t.Helper()
		_, ch, err := st.Put(ctx, core.PutObject{Project: "demo", Kind: core.KindModel, Name: "small-1", Spec: json.RawMessage(spec),
			Reason: "test", Actor: "catalog", ActorKind: "system", ExpectedVersion: &version})
		if err != nil || ch == nil {
			t.Fatalf("put at version %d: %v", version, err)
		}
		return ch
	}
	admin := core.APIKey{ID: core.NewID(), Project: "demo", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_demo"}
	if _, err := st.CreateProject(ctx, "demo", admin, "hash-demo", false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.Put(ctx, core.PutObject{Project: "demo", Kind: core.KindVendor, Name: "fake-a",
		Spec: json.RawMessage(`{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`), Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
		t.Fatal(err)
	}
	put(`{"types":["chat"],"price":{"input":2,"output":8},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"}]}]}`, 0)
	applied := put(`{"types":["chat"],"price":{"input":1,"output":4},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"}]}]}`, 1)
	item := core.InboxItem{ID: "price_change:small-1:fake-a:0000000000e1", Kind: core.InboxPriceChange, State: core.InboxAutoApplied,
		Title: "bobr applied the new fake-a price of small-1.", Subject: core.InboxRef{Kind: "model", Name: "small-1"},
		Actions: []string{core.InboxActUndo}, Model: "small-1", Vendor: "fake-a", ChangeIDs: []int64{applied.ID},
		CreatedAt: clk.Now().Add(-time.Hour)}
	if _, _, err := st.AddInboxItem(ctx, "demo", item); err != nil {
		t.Fatal(err)
	}
	later := `{"types":["chat"],"price":{"input":1,"output":5},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"}]}]}`
	s := New(Deps{Store: &raceStore{Store: st, between: func() { put(later, 2) }}, Clock: clk})
	_, err := s.Act(ctx, ActInput{Project: "demo", ID: item.ID, Action: core.InboxActUndo, Actor: "ana@example.com",
		ActorKind: "user", ActorRole: core.RoleChange})
	if !errors.Is(err, core.ErrVersionConflict) {
		t.Fatalf("undo over a write in between: %v, want a version conflict", err)
	}
	if obj, _ := st.GetObject(ctx, "demo", core.KindModel, "small-1"); obj == nil || obj.Version != 3 || !sameSpec(obj.Spec, json.RawMessage(later)) {
		t.Fatalf("the write in between was undone: %+v", obj)
	}
	if got, _ := s.Get(ctx, "demo", item.ID); got.State != core.InboxAutoApplied {
		t.Fatalf("the item moved: %s", got.State)
	}
}
