// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Newer versions: after a catalog run, each route entry of a model in use whose vendor lists a newer version of its
// id opens an inbox item (rule ask), or has that version added as a model of its own (rule auto). Nothing that uses
// the old model moves: switching is a person's decision.

// Order 20: after plan (10), which refreshes the snapshot and builds family models, and before the steps that read
// the new_version items (upstream.models at 25 skips the ids they name).
func init() { registerAfterRun(20, "upstream.versions", upstreamVersions) }

// newerFound is a newer id a vendor lists for a route entry of a model in use.
type newerFound struct {
	model, vendor, id string
	guess             bool // found by its name, not named by the vendor or the catalog
}

// upstreamVersions is the upstream.versions step: models in use (named by an operation, variant, override, group,
// the defaults or a family) by name, their route entries in route order. afterRun calls it only after an ok run
// that is not a dry run.
func upstreamVersions(ctx context.Context, s *Service, project string, _ *RunResult, _ RunOptions) error {
	snap, err := s.registry.Snapshot(project)
	if err != nil {
		return err
	}
	overrides, err := retiringOverrides(ctx, s.store, project)
	if err != nil {
		return err
	}
	listings, err := s.store.ListListings(ctx, project, "")
	if err != nil {
		return err
	}
	offers := map[string][]core.Offer{} // by catalog provider, read once
	for _, model := range slices.Sorted(maps.Keys(snap.Models)) {
		refs := retireNamedBy(snap, overrides, model)
		if len(refs) == 0 {
			continue // not in use
		}
		for _, tier := range snap.Models[model].Route {
			for _, rv := range tier.Vendors {
				if core.UpstreamRule(snap, core.InboxNewVersion, rv.Vendor) == core.UpstreamIgnore {
					continue
				}
				found, ok, err := s.newerVersion(ctx, snap, listings, offers, rv)
				if err != nil {
					return err
				}
				// An earlier entry's auto add may route the id by now: snap is the refreshed snapshot.
				if !ok || routedAt(snap, rv.Vendor, found.id) != "" {
					continue // none, or a route already sends it there
				}
				found.model = model
				if snap, err = s.addNewerVersion(ctx, project, snap, found, refs); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// newerVersion is the newer id rv's vendor lists now for rv's id. First the vendor's own word, the successor its
// listing of the id names; then the catalog's, the successor identity of the vendor's catalog provider's offer of
// the id (at the id or its base id, else of the identity the listing matched), as the vendor lists it
// (importListing). Else a guess from the name (newestByStamp). offers caches each provider's offers.
func (s *Service) newerVersion(ctx context.Context, snap *core.Snapshot, listings []core.Listing, offers map[string][]core.Offer,
	rv core.RouteVendor) (newerFound, bool, error) {
	own, listed := liveListing(listings, rv.Vendor, rv.VendorModel)
	if listed && len(own.Facts) > 0 {
		var facts struct {
			Successor string `json:"successor"`
		}
		if json.Unmarshal(own.Facts, &facts) == nil && facts.Successor != "" && facts.Successor != rv.VendorModel {
			if _, ok := liveListing(listings, rv.Vendor, facts.Successor); ok {
				return newerFound{vendor: rv.Vendor, id: facts.Successor}, true, nil
			}
		}
	}
	if vc := snap.Vendors[rv.Vendor].Catalog; vc != nil && vc.Provider != "" {
		list, read := offers[vc.Provider]
		if !read {
			var err error
			if list, err = s.store.OffersFor(ctx, vc.Provider, ""); err != nil {
				return newerFound{}, false, err
			}
			offers[vc.Provider] = list
		}
		for _, o := range list {
			at := o.ProviderModel == rv.VendorModel || own.BaseID != "" && o.ProviderModel == own.BaseID ||
				own.ModelID != "" && o.ModelID == own.ModelID
			if !at || o.Successor == "" || o.Successor == o.ModelID {
				continue
			}
			if l, ok := importListing(listings, list, vc, rv.Vendor, o.Successor); ok && l.VendorModel != rv.VendorModel {
				return newerFound{vendor: rv.Vendor, id: l.VendorModel}, true, nil
			}
		}
	}
	var ids []string
	for _, l := range listings {
		if l.Vendor == rv.Vendor && l.GoneSince.IsZero() {
			ids = append(ids, l.VendorModel)
		}
	}
	if id, ok := newestByStamp(rv.VendorModel, ids); ok {
		return newerFound{vendor: rv.Vendor, id: id, guess: true}, true, nil
	}
	return newerFound{}, false, nil
}

// versionStamp splits id into its looseKey stem and its trailing stamp (the suggester's stamp): the stamp's form,
// "date" (YYYY-MM-DD), "v" (v and a number) or "d" and its digit count ("d8", "d4", "d3"), and its value as a
// number (a date's digits, a v stamp's number). ok is false when id has no stamp.
func versionStamp(id string) (stem, form string, n uint64, ok bool) {
	m := stamp.FindStringSubmatch(strings.ReplaceAll(strings.ToLower(id), ".", "-"))
	if m == nil {
		return "", "", 0, false
	}
	digits := m[1]
	switch {
	case strings.HasPrefix(digits, "v"):
		form, digits = "v", digits[1:]
	case strings.Contains(digits, "-"):
		form, digits = "date", strings.ReplaceAll(digits, "-", "")
	default:
		form = "d" + strconv.Itoa(len(digits))
	}
	n, err := strconv.ParseUint(digits, 10, 64)
	if err != nil { // a v stamp too long for a number
		return "", "", 0, false
	}
	return looseKey(id), form, n, true
}

// newestByStamp is the id among ids with id's stem and stamp form and the greatest stamp above id's; of equal
// stamps, the first. false when there is none. A four-digit stamp may be a month and day, which cannot be ordered
// across a year end: it is compared as a number, and the caller marks every such find a guess.
func newestByStamp(id string, ids []string) (string, bool) {
	stem, form, n, ok := versionStamp(id)
	if !ok {
		return "", false
	}
	best, bestN := "", n
	for _, c := range ids {
		if cs, cf, cn, ok := versionStamp(c); ok && cs == stem && cf == form && cn > bestN {
			best, bestN = c, cn
		}
	}
	return best, best != ""
}

// addNewerVersion stores found's item, once per key: a key already stored, whatever its state, is skipped, so a
// dismissed item never comes back and an undone add is never redone. So is an item of another vendor of the model's
// route for the same id once that id was added (applied, auto applied or undone): an add sends the id at every vendor
// of the route that lists it, so a route that no longer sends it there lost it to a person. Rule auto first adds the
// newer version as a model copied from the model in use (ModelFromListing) and stores the item applied; when that
// fails, the item is stored open. It answers the snapshot after any write.
func (s *Service) addNewerVersion(ctx context.Context, project string, snap *core.Snapshot, found newerFound,
	refs []RetiringRef) (*core.Snapshot, error) {
	key := versionsKey(found.vendor, found.id, found.model)
	keys := []string{key}
	for _, tier := range snap.Models[found.model].Route {
		for _, rv := range tier.Vendors {
			if rv.Vendor != found.vendor {
				keys = append(keys, versionsKey(rv.Vendor, found.id, found.model))
			}
		}
	}
	stored, err := s.store.ListInboxItems(ctx, core.InboxQuery{Project: project, Keys: keys})
	if err != nil {
		return snap, err
	}
	for _, it := range stored {
		if it.ID == key || it.State == core.InboxApplied || it.State == core.InboxAutoApplied || it.State == core.InboxUndone {
			return snap, nil
		}
	}
	title := fmt.Sprintf("%s lists %s, a newer version of %s.", found.vendor, found.id, found.model)
	if found.guess {
		title = fmt.Sprintf("%s lists %s, which looks like a newer version of %s (a guess from its name).", found.vendor, found.id, found.model)
	}
	it := core.InboxItem{ID: key, Kind: core.InboxNewVersion, Title: title, Subject: core.InboxRef{Kind: "model", Name: found.model},
		Touches: versionsTouches(refs), Actions: []string{core.InboxActReviewSwitch, core.InboxActAddModel, core.InboxActDismiss},
		Guess: found.guess, Vendor: found.vendor, Model: found.model, VendorModel: found.id, CreatedAt: s.clock.Now()}
	b, err := s.ModelFromListing(ctx, project, ListingModel{Vendor: found.vendor, VendorModel: found.id, From: found.model})
	if err == nil {
		it.PriceConfirmed = &b.PriceConfirmed
	} else {
		s.log.Debug("newer version not built; its price is left unknown", "project", project, "key", key, "err", err)
	}
	if core.UpstreamRule(snap, core.InboxNewVersion, found.vendor) == core.UpstreamAuto {
		if err == nil {
			err = s.versionsAdd(ctx, project, b, strings.TrimSuffix(title, "."), &it)
		}
		if err != nil {
			s.log.Warn("newer version not added; the inbox item waits for a person", "project", project, "key", key, "err", err)
		} else if rerr := s.registry.Refresh(ctx, project); rerr != nil {
			s.log.Warn("snapshot not refreshed after adding a newer version", "project", project, "model", b.Name, "err", rerr)
		} else if fresh, serr := s.registry.Snapshot(project); serr == nil {
			snap = fresh
		}
	}
	_, _, err = s.store.AddInboxItem(ctx, project, it)
	return snap, err
}

// versionsKey is the key of the item about id at vendor, a newer version of model.
func versionsKey(vendor, id, model string) string {
	return fmt.Sprintf("%s:%s/%s:%s", core.InboxNewVersion, vendor, id, model)
}

// versionsAdd writes b create only as bobr's own change, with note, and marks it applied: the change, the new model,
// and the actions of an applied item.
func (s *Service) versionsAdd(ctx context.Context, project string, b BuiltModel, note string, it *core.InboxItem) error {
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
	it.State, it.NewModel, it.ChangeIDs = core.InboxAutoApplied, b.Name, []int64{change.ID}
	it.Actions = []string{core.InboxActReviewSwitch, core.InboxActUndo}
	return nil
}

// versionsTouches is refs as an item's touches.
func versionsTouches(refs []RetiringRef) []core.InboxRef {
	out := make([]core.InboxRef, 0, len(refs))
	for _, r := range refs {
		out = append(out, core.InboxRef{Kind: r.Kind, Name: r.Name})
	}
	return out
}
