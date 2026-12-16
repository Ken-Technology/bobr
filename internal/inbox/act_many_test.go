// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package inbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// meanwhile is a store whose PutMany first lands another write on model name, as a request that writes between
// ActMany's plan and its set does.
type meanwhile struct {
	core.Store
	name, spec string
}

func (s meanwhile) PutMany(ctx context.Context, puts []core.PutObject) ([]core.Object, []core.Change, error) {
	if _, _, err := s.Store.Put(ctx, core.PutObject{Project: "demo", Kind: core.KindModel, Name: s.name, Spec: json.RawMessage(s.spec),
		Reason: "meanwhile", Actor: "admin", ActorKind: "key"}); err != nil {
		return nil, nil, err
	}
	return s.Store.PutMany(ctx, puts)
}

// A write that lands between the plan and the set refuses the whole set: the other model keeps its price, no set
// is written and no item moves.
func TestActManyAllOrNone(t *testing.T) {
	e := newCatEnv(t)
	ctx := context.Background()
	e.put(t, core.KindVendor, "fake-a", catVendor)
	spec := func(name string, input float64) string {
		return fmt.Sprintf(`{"types":["chat"],"price":{"input":%g,"output":2},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":%q}]}]}`,
			input, name)
	}
	e.put(t, core.KindModel, "small-1", spec("small-1", 1))
	e.put(t, core.KindModel, "large-1", spec("large-1", 3))
	ids := []string{"price_change:small-1:fake-a:00000000000a", "price_change:large-1:fake-a:00000000000b"}
	for i, model := range []string{"small-1", "large-1"} {
		it := core.InboxItem{ID: ids[i], Kind: core.InboxPriceChange, Title: "fake-a lowered the price of " + model + ".",
			Subject: core.InboxRef{Kind: "model", Name: model}, Actions: []string{core.InboxActApplyPrice, core.InboxActDismiss},
			Vendor: "fake-a", Model: model, PriceBefore: &core.Price{Input: 1, Output: 2}, PriceAfter: &core.Price{Input: 0.5, Output: 1}}
		if _, added, err := e.st.AddInboxItem(ctx, "demo", it); err != nil || !added {
			t.Fatalf("add %s: %v %v", it.ID, added, err)
		}
	}
	d := e.d
	d.Store = meanwhile{Store: e.st, name: "small-1", spec: spec("small-1", 9)}
	s := New(d)

	_, err := s.ActMany(ctx, ActManyInput{Project: "demo", Actor: "ana", ActorKind: "user", ActorRole: core.RoleAdmin,
		Picks: []ActPick{{ID: ids[0], Action: core.InboxActApplyPrice}, {ID: ids[1], Action: core.InboxActApplyPrice}}})
	if !errors.Is(err, core.ErrVersionConflict) {
		t.Fatalf("act-many over a write in between: %v, want a version conflict", err)
	}
	if obj, err := e.st.GetObject(ctx, "demo", core.KindModel, "large-1"); err != nil || obj.Version != 1 {
		t.Fatalf("large-1 was written: %+v %v", obj, err)
	}
	if obj, err := e.st.GetObject(ctx, "demo", core.KindModel, "small-1"); err != nil || obj.Version != 2 || obj.Spec == nil {
		t.Fatalf("small-1 holds more than the write in between: %+v %v", obj, err)
	}
	sets, err := e.st.ListChangeSets(ctx, "demo", core.ChangeSetFilter{})
	if err != nil || len(sets) != 0 {
		t.Fatalf("change sets: %+v %v", sets, err)
	}
	for _, id := range ids {
		if it, err := s.Get(ctx, "demo", id); err != nil || it.State != core.InboxOpen || len(it.ChangeIDs) != 0 {
			t.Fatalf("item %s after the refusal: %+v %v", id, it, err)
		}
	}
}
