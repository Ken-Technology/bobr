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

// CloseRoutedItems dismisses, as bobr (no resolved_by), each open new_version and new_model item of project whose
// vendor id a model already sends at its vendor: the id got a model another way (a vendor's page, Replace, an edit),
// so the item asks nothing any more, and its Add model would make a second model sending the same id. It answers the
// ids it closed, newest first. It holds the project's inbox lock, and closes nothing when an inbox write holds it:
// the next run does.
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
	items, err := s.store.ListInboxItems(ctx, core.InboxQuery{Project: project, States: []string{core.InboxOpen},
		Kinds: []string{core.InboxNewVersion, core.InboxNewModel}})
	if err != nil || len(items) == 0 {
		return nil, err
	}
	snap, err := s.registry.Snapshot(project)
	if err != nil {
		return nil, err
	}
	var closed []string
	for _, it := range items {
		if it.Vendor == "" || it.VendorModel == "" || routedAt(snap, it.Vendor, it.VendorModel) == "" {
			continue
		}
		if _, err := s.store.MoveInboxItems(ctx, core.InboxMove{Project: project, Keys: []string{it.ID},
			From: []string{core.InboxOpen}, To: core.InboxDismissed, At: s.clock.Now()}); err != nil {
			return closed, err
		}
		closed = append(closed, it.ID)
	}
	return closed, nil
}
