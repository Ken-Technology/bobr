// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Order 27: after upstream.versions (20) and upstream.models (25), whose automatic adds may send an id an open item
// names.
func init() {
	registerAfterRun(27, "upstream.close", func(ctx context.Context, s *Service, project string, _ *RunResult, _ RunOptions) error {
		_, err := s.CloseRoutedItems(ctx, project)
		return err
	})
}

// RoutedAt is the first model of snap, by name, whose route sends id at vendor; "" when none.
func RoutedAt(snap *core.Snapshot, vendor, id string) string { return routedAt(snap, vendor, id) }

// RoutedAtOther is the first model of snap other than except, by name, whose route sends id at vendor; "" when none.
func RoutedAtOther(snap *core.Snapshot, vendor, id, except string) string {
	return routedAtOther(snap, vendor, id, except)
}

// CloseRoutedItems dismisses, as bobr (no resolved_by), each open new_version and new_model item of project whose
// vendor id a model already sends at its vendor: the id got a model another way (a vendor's page, Replace, an edit),
// so the item asks nothing any more, and its Add model would make a second model sending the same id. It answers the
// ids it closed, newest first. An item bobr closed opens again once no model sends its id while the vendor still
// lists it (and, for a new_version, the model it names is still there), as after an undo of the write that added
// the model: the item asks again, as it did before. A person's dismissal stays. It holds the project's inbox lock,
// and moves nothing when an inbox write holds it: the next run does.
func (s *Service) CloseRoutedItems(ctx context.Context, project string) ([]string, error) {
	unlock, ok, err := s.store.TryLock(ctx, core.InboxLock(project))
	if err != nil {
		return nil, err
	}
	if !ok {
		s.log.Info("inbox items for ids in use left for the next run: the inbox is busy", "project", project)
		return nil, nil
	}
	defer unlock()
	kinds := []string{core.InboxNewVersion, core.InboxNewModel}
	open, err := s.store.ListInboxItems(ctx, core.InboxQuery{Project: project, States: []string{core.InboxOpen}, Kinds: kinds})
	if err != nil {
		return nil, err
	}
	shut, err := s.store.ListInboxItems(ctx, core.InboxQuery{Project: project, States: []string{core.InboxDismissed}, Kinds: kinds})
	if err != nil || len(open)+len(shut) == 0 {
		return nil, err
	}
	snap, err := s.registry.Snapshot(project)
	if err != nil {
		return nil, err
	}
	move := func(key, from, to string) error {
		_, err := s.store.MoveInboxItems(ctx, core.InboxMove{Project: project, Keys: []string{key},
			From: []string{from}, To: to, At: s.clock.Now()})
		return err
	}
	var closed []string
	for _, it := range open {
		if it.Vendor == "" || it.VendorModel == "" || routedAt(snap, it.Vendor, it.VendorModel) == "" {
			continue
		}
		if err := move(it.ID, core.InboxOpen, core.InboxDismissed); err != nil {
			return closed, err
		}
		closed = append(closed, it.ID)
	}
	var listings []core.Listing // read once, when an item bobr closed may open again
	read := false
	for _, it := range shut {
		if it.ResolvedBy != "" || it.Vendor == "" || it.VendorModel == "" || routedAt(snap, it.Vendor, it.VendorModel) != "" {
			continue // a person's dismissal, or a model still sends the id
		}
		if _, ok := snap.Models[it.Model]; it.Kind == core.InboxNewVersion && !ok {
			continue // the model it is a newer version of is gone
		}
		if !read {
			if listings, err = s.store.ListListings(ctx, project, ""); err != nil {
				return closed, err
			}
			read = true
		}
		if _, ok := liveListing(listings, it.Vendor, it.VendorModel); !ok {
			continue // the vendor no longer lists the id
		}
		if err := move(it.ID, core.InboxDismissed, core.InboxOpen); err != nil {
			return closed, err
		}
		s.log.Info("inbox item opened again: no model sends its id any more", "project", project, "item", it.ID)
	}
	return closed, nil
}
