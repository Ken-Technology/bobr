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
// again; one bobr dismissed itself is refused. Every other kind's dismissed row is a frozen copy of a derived item:
// restoring it deletes the row, so the item shows again while its collector still finds it.
var storedKinds = []string{core.InboxPriceChange, core.InboxNewVersion, core.InboxNewModel, core.InboxLimitsChange}

const maxDismiss = 200

// Dismiss dismisses the project's items of ids, or with undo restores them, and answers them in ids order. A stored
// open item moves to dismissed; a derived open item is stored dismissed, a frozen copy that keeps its own
// created_at and hides it while its key lasts. Either way the dismissed item's updated_at is now and its
// resolved_by is by. Every id is checked before anything is written: an unknown id is core.ErrNotFound and an item
// in the wrong state core.ErrConflict, and so is restoring a stored item bobr dismissed itself (no resolver), which
// no longer applies, each naming the id, and then nothing changes. A restored item has no resolver.
//
// It holds the project's inbox lock, and writes in one transaction: a database error leaves every id as it was.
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
	unlock, err := s.lock(ctx, project)
	if err != nil {
		return nil, err
	}
	defer unlock()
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
		if undo && it.ResolvedBy == "" && slices.Contains(storedKinds, it.Kind) {
			return nil, core.Errorf(core.ErrConflict, "inbox item %q was closed by bobr, not dismissed by a person: it no longer applies, such as a price change a newer one replaced, so it cannot be restored", id)
		}
	}

	d := core.InboxDismissal{From: from, To: to, By: resolver, At: s.d.Clock.Now()}
	for _, id := range ids {
		r, isStored := stored[id]
		switch {
		case !isStored:
			it := derived[id]
			it.State, it.ResolvedBy = core.InboxDismissed, by
			d.Add = append(d.Add, it)
		case !undo || slices.Contains(storedKinds, r.Kind):
			d.Move = append(d.Move, id)
		default:
			d.Delete = append(d.Delete, id)
		}
	}
	written, err := s.d.Store.ApplyInboxDismissal(ctx, project, d)
	if err != nil {
		return nil, err
	}
	out := make(map[string]core.InboxItem, len(ids))
	for _, it := range written {
		out[it.ID] = it
	}
	for _, id := range d.Delete {
		// Open again as the collector answers it: a derived item's updated_at is its created_at.
		it := out[id]
		it.State, it.ResolvedBy, it.UpdatedAt = core.InboxOpen, "", it.CreatedAt
		out[id] = it
	}
	answer := make([]core.InboxItem, 0, len(ids))
	for _, id := range ids {
		answer = append(answer, present(out[id]))
	}
	return answer, nil
}
