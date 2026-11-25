// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The loose suggester: for an unmatched listed id, the identities a person may mean. A suggestion is never a
// link: only a person's accept writes one, as a map entry.

// stamp is one trailing date or version stamp: -2026-06-11, -20260611, -0611, -001, -v2.
var stamp = regexp.MustCompile(`-(\d{4}-\d{2}-\d{2}|\d{8}|\d{4}|\d{3}|v\d+)$`)

// looseKey is how the suggester compares ids: lower case, dots read as dashes, one trailing stamp dropped.
func looseKey(id string) string {
	return stamp.ReplaceAllString(strings.ReplaceAll(strings.ToLower(id), ".", "-"), "")
}

// suggestion is one identity the suggester may show.
type suggestion struct {
	ID       string // acme/swift-2
	Released string // its release date, YYYY-MM-DD, or ""
	Offered  bool   // the vendor's catalog provider has an offer of it
}

// maxSuggestions is the most identities one item suggests.
const maxSuggestions = 3

// rank orders candidates: offered by the vendor's provider first, then the newest release date, then the id; at most three.
func rank(c []suggestion) []string {
	c = slices.Clone(c)
	slices.SortFunc(c, func(a, b suggestion) int {
		switch {
		case a.Offered != b.Offered:
			if a.Offered {
				return -1
			}
			return 1
		case a.Released != b.Released:
			return strings.Compare(b.Released, a.Released) // newest first; no date last
		}
		return strings.Compare(a.ID, b.ID)
	})
	out := []string{}
	for _, s := range c[:min(len(c), maxSuggestions)] {
		out = append(out, s.ID)
	}
	return out
}

// suggester holds the catalog keyed by looseKey, built once per list read.
type suggester struct {
	s         *Service
	snap      *core.Snapshot
	byKey     map[string][]core.CatalogModel
	providers map[string][]string // identity to the providers that offer it, read once each
}

// newSuggester reads every identity of the catalog, page by page, and the project's snapshot.
func (s *Service) newSuggester(ctx context.Context, project string) (*suggester, error) {
	snap, err := s.registry.Snapshot(project)
	if err != nil {
		return nil, err
	}
	g := &suggester{s: s, snap: snap, byKey: map[string][]core.CatalogModel{}, providers: map[string][]string{}}
	q := core.CatalogQuery{Limit: 500}
	for {
		models, next, err := s.store.ListCatalogModels(ctx, q)
		if err != nil {
			return nil, err
		}
		for _, m := range models {
			_, name, _ := strings.Cut(m.ID, "/")
			key := looseKey(name)
			g.byKey[key] = append(g.byKey[key], m)
		}
		if next == "" {
			return g, nil
		}
		q.Cursor = next
	}
}

// suggest lists at most three identities for listedID on vendor.
func (g *suggester) suggest(ctx context.Context, vendor, listedID string) ([]string, error) {
	provider := ""
	if v, ok := g.snap.Vendors[vendor]; ok && v.Catalog != nil {
		provider = v.Catalog.Provider
	}
	var cands []suggestion
	for _, m := range g.byKey[looseKey(listedID)] {
		c := suggestion{ID: m.ID, Released: m.ReleaseDate}
		if provider != "" {
			providers, ok := g.providers[m.ID]
			if !ok {
				offers, err := g.s.store.OffersFor(ctx, "", m.ID)
				if err != nil {
					return nil, err
				}
				for _, o := range offers {
					providers = append(providers, o.Provider)
				}
				g.providers[m.ID] = providers
			}
			c.Offered = slices.Contains(providers, provider)
		}
		cands = append(cands, c)
	}
	return rank(cands), nil
}

// Suggest lists at most three identities for an unmatched listed id on vendor, in project's snapshot.
func (s *Service) Suggest(ctx context.Context, project, vendor, listedID string) ([]string, error) {
	g, err := s.newSuggester(ctx, project)
	if err != nil {
		return nil, err
	}
	return g.suggest(ctx, vendor, listedID)
}

// WithSuggestions returns items with details.suggestions filled on every open unmatched item that has none and
// is not a moving alias. It reads the catalog at most once, and only when such an item exists. Suggestions are
// never stored.
func (s *Service) WithSuggestions(ctx context.Context, project string, items []core.ReviewItem) ([]core.ReviewItem, error) {
	items = slices.Clone(items)
	var g *suggester
	for i, it := range items {
		if it.Kind != "unmatched" || it.Status != "open" {
			continue
		}
		var d map[string]json.RawMessage
		if err := json.Unmarshal(it.Details, &d); err != nil {
			continue // not an object: nothing to read the listed id from
		}
		var vendor, id, reason string
		_ = json.Unmarshal(d["vendor"], &vendor)
		_ = json.Unmarshal(d["id"], &id)
		_ = json.Unmarshal(d["reason"], &reason)
		if _, has := d["suggestions"]; has || reason == "moving alias" || id == "" {
			continue
		}
		if g == nil {
			var err error
			if g, err = s.newSuggester(ctx, project); err != nil {
				return nil, err
			}
		}
		list, err := g.suggest(ctx, vendor, id)
		if err != nil {
			return nil, err
		}
		if d["suggestions"], err = json.Marshal(list); err != nil {
			return nil, err
		}
		if items[i].Details, err = json.Marshal(d); err != nil {
			return nil, err
		}
	}
	return items, nil
}
