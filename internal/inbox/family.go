// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package inbox

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The family_move kind: a family set to follow the latest version that the catalog moved on its own in the last
// 30 days, and that nobody reverted. It shows as applied automatically, with undo.
func init() { addCollector(core.InboxFamilyMove, familyCollector) }

const moveWindow = 30 * 24 * time.Hour

func familyCollector(d Deps) Collector {
	return func(ctx context.Context, project string, now time.Time) ([]core.InboxItem, error) {
		moves, err := d.Store.ListMoves(ctx, project, "")
		if err != nil {
			return nil, err
		}
		var snap *core.Snapshot
		if d.Registry != nil {
			snap, _ = d.Registry.Snapshot(project) // no snapshot: the items touch nothing
		}
		return familyMoveItems(moves, snap, now), nil
	}
}

// familyMoveItems are the items of moves: each the catalog made in the 30 days before now and nobody reverted.
// Key family_move:<move id>.
func familyMoveItems(moves []core.Move, snap *core.Snapshot, now time.Time) []core.InboxItem {
	items := []core.InboxItem{}
	for _, m := range moves {
		if m.Status != "moved" || m.Trigger != "catalog" || m.CreatedAt.Before(now.Add(-moveWindow)) {
			continue
		}
		it := core.InboxItem{ID: fmt.Sprintf("%s:%d", core.InboxFamilyMove, m.ID), Kind: core.InboxFamilyMove, State: core.InboxAutoApplied,
			Title:   fmt.Sprintf("%s moved from %s to %s on its own.", m.Family, m.FromModel, m.ToModel),
			Subject: core.InboxRef{Kind: "family", Name: m.Family}, Touches: familyTouches(snap, m.Family),
			Actions: []string{core.InboxActUndo}, Model: m.ToModel, CreatedAt: m.CreatedAt}
		if m.ChangeID > 0 {
			it.ChangeIDs = []int64{m.ChangeID}
		}
		items = append(items, it)
	}
	return items
}

// familyTouches lists the operations that name family as their model, by name.
func familyTouches(snap *core.Snapshot, family string) []core.InboxRef {
	refs := []core.InboxRef{}
	if snap == nil {
		return refs
	}
	for _, name := range slices.Sorted(maps.Keys(snap.Operations)) {
		if snap.Operations[name].Settings.Model == family {
			refs = append(refs, core.InboxRef{Kind: "operation", Name: name})
		}
	}
	return refs
}
