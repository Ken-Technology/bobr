// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package inbox

import (
	"cmp"
	"context"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
)

// storedKinds are the kinds the catalog stores when it detects them. Restoring a dismissed one opens its row
// again. Every other kind's dismissed row is a frozen copy of a derived item: restoring it deletes the row, so the
// item shows again while its collector still finds it.
var storedKinds = []string{core.InboxPriceChange, core.InboxNewVersion, core.InboxNewModel, core.InboxLimitsChange}

const maxDismiss = 200

// Dismiss dismisses the project's items of ids, or with undo restores them, and answers them in ids order. A stored
// open item moves to dismissed; a derived open item is stored dismissed, a frozen copy that keeps its own
// created_at and hides it while its key lasts. Either way the dismissed item's updated_at is now and its
// resolved_by is by. Every id is checked before anything is written: an unknown id is core.ErrNotFound and an item
// in the wrong state core.ErrConflict, each naming the id, and then nothing changes. A restored item has no
// resolver.
//
// The writes are several store calls: the moves of stored rows (one transaction), one per frozen copy, the copies'
// timestamp, and the deletes. A database error part way through leaves the ids written before it changed.
func (s *Service) Dismiss(ctx context.Context, project string, ids []string, undo bool, by string) ([]core.InboxItem, error) {
	if len(ids) == 0 || len(ids) > maxDismiss {
		return nil, core.Errorf(core.ErrInvalid, "ids must list 1 to 200 item ids")
	}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if id == "" {
			return nil, core.Errorf(core.ErrInvalid, "ids must not hold an empty id")
		}
		if seen[id] {
			return nil, core.Errorf(core.ErrInvalid, "ids lists %q twice", id)
		}
		seen[id] = true
	}
	defer s.Forget(project)
	from, to, resolver := core.InboxOpen, core.InboxDismissed, by
	if undo {
		from, to, resolver = core.InboxDismissed, core.InboxOpen, ""
	}

	rows, err := s.d.Store.ListInboxItems(ctx, core.InboxQuery{Project: project, Keys: ids})
	if err != nil {
		return nil, err
	}
	stored := make(map[string]core.InboxItem, len(rows))
	for _, r := range rows {
		stored[r.ID] = r
	}
	derived := map[string]core.InboxItem{}
	items, _ := s.derived(ctx, project)
	for _, it := range items {
		derived[it.ID] = it
	}
	for _, id := range ids {
		it, ok := stored[id]
		if !ok {
			it, ok = derived[id]
		}
		if !ok {
			return nil, core.Errorf(core.ErrNotFound, "no inbox item %q", id)
		}
		if st := cmp.Or(it.State, core.InboxOpen); st != from {
			return nil, core.Errorf(core.ErrConflict, "inbox item %q is %s, not %s", id, st, from)
		}
	}

	var move, add, del []string
	for _, id := range ids {
		r, isStored := stored[id]
		switch {
		case !isStored:
			add = append(add, id)
		case !undo || slices.Contains(storedKinds, r.Kind):
			move = append(move, id)
		default:
			del = append(del, id)
		}
	}
	now := s.d.Clock.Now()
	out := make(map[string]core.InboxItem, len(ids))
	if len(move) > 0 {
		moved, err := s.d.Store.MoveInboxItems(ctx, core.InboxMove{Project: project, Keys: move, From: []string{from}, To: to,
			By: resolver, At: now})
		if err != nil {
			return nil, err
		}
		for _, it := range moved {
			out[it.ID] = it
		}
	}
	if len(add) > 0 {
		for _, id := range add {
			it := derived[id]
			it.State, it.ResolvedBy = core.InboxDismissed, by
			if _, _, err := s.d.Store.AddInboxItem(ctx, project, it); err != nil {
				return nil, err
			}
		}
		// The store dates a new row's updated_at at its created_at, the item's own; stamp the copies with the
		// dismissal, as the moves above are, so the dismissed list reads newest dismissal first. A row another
		// dismissal stored meanwhile is dismissed too and moves; one in any other state is a conflict.
		frozen, err := s.d.Store.MoveInboxItems(ctx, core.InboxMove{Project: project, Keys: add, From: []string{core.InboxDismissed},
			To: core.InboxDismissed, By: by, At: now})
		if err != nil {
			return nil, err
		}
		for _, it := range frozen {
			out[it.ID] = it
		}
	}
	if len(del) > 0 {
		if err := s.d.Store.DeleteInboxItems(ctx, project, del); err != nil {
			return nil, err
		}
		for _, id := range del {
			// Open again as the collector answers it: a derived item's updated_at is its created_at.
			it := stored[id]
			it.State, it.ResolvedBy, it.UpdatedAt = core.InboxOpen, "", it.CreatedAt
			out[id] = it
		}
	}
	answer := make([]core.InboxItem, 0, len(ids))
	for _, id := range ids {
		answer = append(answer, present(out[id]))
	}
	return answer, nil
}
