// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// New models at a vendor: after a vendors run, each id a vendor listed for the first time since the last ok vendors
// run opens an inbox item (rule ask), or is added as a model (rule auto). A vendor's first list is its baseline:
// nothing on it is new, so adding a vendor, or binding one to the catalog, floods nothing.

func init() { registerAfterRun(25, "upstream.models", upstreamModels) }

// upstreamModels is the upstream.models step. It runs after upstream.versions (20): an id a new_version item names
// is a newer version, not a new model. Ids a route already sends at the vendor are left out too.
func upstreamModels(ctx context.Context, s *Service, project string, rr *RunResult, _ RunOptions) error {
	if rr.Run.Project != project {
		return nil // only a vendors run lists ids, and it runs for its own project
	}
	snap, err := s.registry.Snapshot(project)
	if err != nil {
		return err
	}
	listings, err := s.store.ListListings(ctx, project, "")
	if err != nil {
		return err
	}
	versions, err := s.store.ListInboxItems(ctx, core.InboxQuery{Project: project, Kinds: []string{core.InboxNewVersion}})
	if err != nil {
		return err
	}
	newer := map[string]bool{} // vendor/id of each newer version an item names
	for _, it := range versions {
		newer[it.Vendor+"/"+it.VendorModel] = true
	}
	since, err := s.newModelsSince(ctx, rr)
	if err != nil {
		return err
	}
	first := map[string]time.Time{} // when each vendor's first list was stored: its baseline
	for _, l := range listings {
		if f, ok := first[l.Vendor]; !ok || l.FirstSeen.Before(f) {
			first[l.Vendor] = l.FirstSeen
		}
	}
	for _, l := range listings {
		if !l.FirstSeen.After(first[l.Vendor]) || l.FirstSeen.Before(since) || !l.GoneSince.IsZero() || newer[l.Vendor+"/"+l.VendorModel] ||
			routedAt(snap, l.Vendor, l.VendorModel) != "" || core.UpstreamRule(snap, core.InboxNewModel, l.Vendor) == core.UpstreamIgnore {
			continue
		}
		if snap, err = s.addVendorNewModel(ctx, project, snap, l); err != nil {
			return err
		}
	}
	return nil
}

// newModelsSince is where the window of new ids starts: the start of the source's last ok run before rr, so an id
// first stored by a run that failed, or by a run whose steps never ran, is new at the next ok run. With no earlier
// ok run, or when that run is not found, it is rr's own start. An id the window sees twice is stored once:
// addVendorNewModel skips a key stored in any state.
func (s *Service) newModelsSince(ctx context.Context, rr *RunResult) (time.Time, error) {
	if rr.prevOK == 0 {
		return rr.Run.StartedAt, nil
	}
	prev, err := s.store.GetRun(ctx, rr.prevOK)
	switch {
	case errors.Is(err, core.ErrNotFound):
		return rr.Run.StartedAt, nil
	case err != nil:
		return time.Time{}, err
	}
	return prev.StartedAt, nil
}

// addVendorNewModel stores l's item, once per key: a key already stored, whatever its state, is skipped. Rule auto
// first adds the id as a model built from the catalog (ModelFromListing) and stores the item applied; when that
// fails, the item is stored open. It answers the snapshot after any write.
func (s *Service) addVendorNewModel(ctx context.Context, project string, snap *core.Snapshot, l core.Listing) (*core.Snapshot, error) {
	key := fmt.Sprintf("new_model:%s/%s", l.Vendor, l.VendorModel)
	stored, err := s.store.ListInboxItems(ctx, core.InboxQuery{Project: project, Keys: []string{key}})
	if err != nil || len(stored) > 0 {
		return snap, err
	}
	it := core.InboxItem{ID: key, Kind: core.InboxNewModel, Title: fmt.Sprintf("%s lists %s, a model this project does not use yet.", l.Vendor, l.VendorModel),
		Subject: core.InboxRef{Kind: "vendor", Name: l.Vendor}, Actions: []string{core.InboxActAddModel, core.InboxActDismiss},
		Vendor: l.Vendor, VendorModel: l.VendorModel, CreatedAt: s.clock.Now()}
	b, err := s.ModelFromListing(ctx, project, ListingModel{Vendor: l.Vendor, VendorModel: l.VendorModel})
	if err == nil {
		it.PriceConfirmed = &b.PriceConfirmed
	}
	if core.UpstreamRule(snap, core.InboxNewModel, l.Vendor) == core.UpstreamAuto {
		if err == nil {
			err = s.newModelsAdd(ctx, project, b, fmt.Sprintf("add %s from %s", b.Name, l.Vendor), &it)
		}
		if err != nil {
			s.log.Warn("new model not added; the inbox item waits for a person", "project", project, "key", key, "err", err)
		} else if rerr := s.registry.Refresh(ctx, project); rerr != nil {
			s.log.Warn("snapshot not refreshed after adding a new model", "project", project, "model", b.Name, "err", rerr)
		} else if fresh, serr := s.registry.Snapshot(project); serr == nil {
			snap = fresh
		}
	}
	_, _, err = s.store.AddInboxItem(ctx, project, it)
	return snap, err
}

// newModelsAdd writes b create only as bobr's own change, with note, and marks it applied: the change, the new
// model, and undo as its only action.
func (s *Service) newModelsAdd(ctx context.Context, project string, b BuiltModel, note string, it *core.InboxItem) error {
	raw, err := json.Marshal(b.Spec)
	if err != nil {
		return err
	}
	create := int64(0)
	_, change, err := s.store.Put(ctx, core.PutObject{Project: project, Kind: core.KindModel, Name: b.Name, Spec: raw, Reason: note,
		Actor: "catalog", ActorKind: "system", ExpectedVersion: &create})
	if err != nil {
		return err
	}
	it.State, it.NewModel, it.ChangeIDs, it.Actions = core.InboxAutoApplied, b.Name, []int64{change.ID}, []string{core.InboxActUndo}
	return nil
}
