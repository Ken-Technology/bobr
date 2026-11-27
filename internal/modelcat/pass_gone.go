// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// Pass 40: a vendor that answers "model not found" again and again no longer serves the model. The pass marks
// its listing gone, reason ledger, and sends model.gone. It changes no route and moves nothing: a followed
// family whose current model is gone everywhere moves at the next run when a newer member is served. A vendor
// that answers a call on that model ok after the mark serves it again: the pass clears the mark first.

// goneWindow is how far back the pass reads the ledger.
const goneWindow = 24 * time.Hour

func init() {
	registerPass(40, "gone", gonePass)
}

// goneData is a model.gone notice's data.
type goneData struct {
	Vendor      string      `json:"vendor"`
	VendorModel string      `json:"vendor_model"`
	Attempts    int         `json:"attempts"`
	Calls       int         `json:"calls"`
	FirstAt     time.Time   `json:"first_at"`
	LastAt      time.Time   `json:"last_at"`
	Models      []goneModel `json:"models"` // the models whose route sends that vendor model to that vendor
}

// goneModel is one model routed to a gone listing, and what names it.
type goneModel struct {
	Model   string        `json:"model"`
	Catalog string        `json:"catalog"`
	NamedBy []RetiringRef `json:"named_by"`
}

// gonePass clears each ledger mark a later ok call answers, then marks the listing of each unavailable streak of
// the last 24 hours gone, and sends one model.gone for each listing it marked. Clearing first lets a streak after
// the ok call mark the listing again. A listing gone already, or none, is skipped. An error on one streak is
// logged, and the next goes on.
func gonePass(ctx context.Context, s *Service, project string, rr *RunResult, opts RunOptions) error {
	if opts.DryRun {
		return nil
	}
	cleared, err := s.store.ClearLedgerGone(ctx, project)
	switch {
	case errors.Is(err, store.ErrNotBuilt):
		return err
	case err != nil:
		s.log.Warn("ledger gone marks not cleared", "project", project, "err", err)
	}
	for _, l := range cleared {
		s.log.Info("listing back: a call answered ok after it was marked gone", "project", project, "vendor", l.Vendor,
			"vendor_model", l.VendorModel)
	}
	now := s.clock.Now().UTC()
	streaks, err := s.store.UnavailableStreaks(ctx, project, now.Add(-goneWindow))
	if err != nil || len(streaks) == 0 {
		return err
	}
	// Read before anything is marked: a listing marked without its notice would never get one.
	snap, err := s.registry.Snapshot(project)
	if err != nil {
		return err
	}
	overrides, err := retiringOverrides(ctx, s.store, project)
	if err != nil {
		return err
	}
	if rr == nil {
		rr = &RunResult{}
	}
	for _, st := range streaks {
		marked, err := s.store.MarkGone(ctx, project, st.Vendor, st.VendorModel, "ledger", now)
		switch {
		case errors.Is(err, store.ErrNotBuilt):
			return err
		case err != nil:
			s.log.Warn("listing not marked gone", "project", project, "vendor", st.Vendor, "vendor_model", st.VendorModel, "err", err)
			continue
		case !marked:
			continue
		}
		d := goneData{Vendor: st.Vendor, VendorModel: st.VendorModel, Attempts: st.Attempts, Calls: st.Calls,
			FirstAt: st.First.UTC(), LastAt: st.Last.UTC(), Models: goneModels(snap, overrides, st.Vendor, st.VendorModel)}
		if d.Models, err = goneCatalogs(ctx, s.store, project, st.Vendor, st.VendorModel, d.Models); err != nil {
			s.log.Warn("model.gone notice without identities", "project", project, "vendor", st.Vendor, "err", err)
		}
		data, err := json.Marshal(d)
		if err != nil {
			s.log.Warn("model.gone notice not sent", "project", project, "vendor", st.Vendor, "vendor_model", st.VendorModel, "err", err)
			continue
		}
		s.notify(ctx, rr, core.Notice{Project: project, Type: "model.gone", Subject: "listing:" + st.Vendor + "/" + st.VendorModel,
			Data: data})
	}
	return nil
}

// goneModels lists the models whose route sends vendorModel to vendor, by name, each with what names it.
func goneModels(snap *core.Snapshot, overrides map[string]core.OverrideSpec, vendor, vendorModel string) []goneModel {
	out := []goneModel{}
	for _, name := range slices.Sorted(maps.Keys(snap.Models)) {
		spec := snap.Models[name]
		routed := slices.ContainsFunc(spec.Route, func(t core.Tier) bool {
			return slices.ContainsFunc(t.Vendors, func(rv core.RouteVendor) bool { return rv.Vendor == vendor && rv.VendorModel == vendorModel })
		})
		if routed {
			out = append(out, goneModel{Model: name, Catalog: spec.Catalog, NamedBy: retireNamedBy(snap, overrides, name)})
		}
	}
	return out
}

// goneCatalogs fills the identity of each model that has no catalog with the one the gone listing matched.
func goneCatalogs(ctx context.Context, st core.Store, project, vendor, vendorModel string, models []goneModel) ([]goneModel, error) {
	if !slices.ContainsFunc(models, func(m goneModel) bool { return m.Catalog == "" }) {
		return models, nil
	}
	listings, err := st.ListListings(ctx, project, vendor)
	if err != nil {
		return models, err
	}
	for _, l := range listings {
		if l.VendorModel != vendorModel {
			continue
		}
		for i := range models {
			if models[i].Catalog == "" {
				models[i].Catalog = l.ModelID
			}
		}
	}
	return models, nil
}
