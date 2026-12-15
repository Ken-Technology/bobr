// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package inbox

import (
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestFamilyMoveItems(t *testing.T) {
	now := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	snap := &core.Snapshot{Operations: map[string]core.OperationSpec{
		"support.reply":    {Settings: core.Settings{Model: "small"}},
		"support.classify": {Settings: core.Settings{Model: "small-1"}},
		"agents.plan":      {Settings: core.Settings{Model: "small"}},
	}}
	moves := []core.Move{
		{ID: 4, Family: "small", ChangeID: 40, FromModel: "small-1", ToModel: "small-1-1214", Trigger: "catalog", Status: "moved", CreatedAt: now.Add(-time.Hour)},
		{ID: 3, Family: "small", ChangeID: 30, FromModel: "small-0", ToModel: "small-1", Trigger: "person", Status: "moved", CreatedAt: now.Add(-2 * time.Hour)},
		{ID: 2, Family: "small", ChangeID: 20, FromModel: "small-0", ToModel: "small-1", Trigger: "catalog", Status: "reverted", CreatedAt: now.Add(-3 * time.Hour)},
		{ID: 1, Family: "small", ChangeID: 10, FromModel: "small-0", ToModel: "small-1", Trigger: "catalog", Status: "moved", CreatedAt: now.Add(-31 * 24 * time.Hour)},
	}
	items := familyMoveItems(moves, snap, now)
	if len(items) != 1 {
		t.Fatalf("items: %+v", items)
	}
	it := items[0]
	if it.ID != "family_move:4" || it.State != core.InboxAutoApplied || it.Title != "small moved from small-1 to small-1-1214 on its own." ||
		len(it.Touches) != 2 || it.Touches[0] != (core.InboxRef{Kind: "operation", Name: "agents.plan"}) ||
		it.Touches[1] != (core.InboxRef{Kind: "operation", Name: "support.reply"}) || it.Model != "small-1-1214" ||
		len(it.ChangeIDs) != 1 || it.ChangeIDs[0] != 40 || !it.CreatedAt.Equal(now.Add(-time.Hour)) {
		t.Fatalf("item: %+v", it)
	}
	if got := familyMoveItems(moves[:1], nil, now); len(got) != 1 || len(got[0].Touches) != 0 {
		t.Fatalf("no snapshot: %+v", got)
	}
}
