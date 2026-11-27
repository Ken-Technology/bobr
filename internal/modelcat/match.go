// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// matchInput is one listed id to match.
type matchInput struct {
	Vendor    string
	Catalog   core.VendorCatalog    // the vendor's binding
	ID        string                // BaseID when the lister gave one, else ID
	Canonical string                // the vendor's own canonical id of the entry, an identity; "" when it gave none
	Offers    map[string]core.Offer // the vendor's provider's offers, by provider_model
}

// matchRule is one exact rule that turns a listed id into an identity.
type matchRule struct {
	order int
	name  string
	match func(ctx context.Context, s *Service, in matchInput) (identity string, err error)
}

// matchRules are the registered rules, by order.
var matchRules []matchRule

// registerMatchRule adds a rule; rules run by order, the first identity wins. person is 10, offer 20. Call it
// from init(); a second rule with one name or one order panics. A rule answers "" when it does not match, and a
// *matchRefused error to stop every later rule with a reason.
func registerMatchRule(order int, name string, match func(ctx context.Context, s *Service, in matchInput) (identity string, err error)) {
	for _, r := range matchRules {
		if r.name == name || r.order == order {
			panic("modelcat: registerMatchRule: a rule named " + r.name + " has this name or order")
		}
	}
	matchRules = append(matchRules, matchRule{order: order, name: name, match: match})
	slices.SortFunc(matchRules, func(a, b matchRule) int { return a.order - b.order })
}

// matchRefused is a rule's answer that the id has no identity, with the reason; no later rule runs.
type matchRefused struct{ reason string }

func (e *matchRefused) Error() string { return e.reason }

func init() {
	registerMatchRule(10, "person", matchPerson)
	registerMatchRule(20, "offer", matchOffer)
}

// matchPerson is the person rule: the identity an admin mapped the id to in the vendor's catalog.map. A map
// entry naming an identity the catalog does not have matches nothing.
func matchPerson(ctx context.Context, s *Service, in matchInput) (string, error) {
	identity, ok := in.Catalog.Map[in.ID]
	if !ok {
		return "", nil
	}
	if _, err := s.store.GetCatalogModel(ctx, identity); errors.Is(err, core.ErrNotFound) {
		return "", &matchRefused{"map names " + identity + ", which is not in the catalog"}
	} else if err != nil {
		return "", err
	}
	return identity, nil
}

// matchOffer is the offer rule: an offer of the vendor's provider with exactly this id, linked to an identity.
// The vendor's own canonical id links the id too, but it ranks below every stored link (a person's, a catalog
// file's, models.dev's): it counts only when no stored offer links the id, and only for an identity the catalog
// has.
func matchOffer(ctx context.Context, s *Service, in matchInput) (string, error) {
	if identity := in.Offers[in.ID].ModelID; identity != "" || in.Canonical == "" {
		return identity, nil
	}
	if _, err := s.store.GetCatalogModel(ctx, in.Canonical); errors.Is(err, core.ErrNotFound) {
		return "", nil
	} else if err != nil {
		return "", err
	}
	return in.Canonical, nil
}

// match finds the identity of one listed id: the moving-alias refusal first, then each rule by order. The id
// is compared byte for byte: no case folding, no trimming, no other change. With no identity, reason says why.
func (s *Service) match(ctx context.Context, vendor string, vc core.VendorCatalog, l core.ListedModel, offers map[string]core.Offer) (identity, matchedBy, reason string, err error) {
	id := l.ID
	if l.BaseID != "" {
		id = l.BaseID
	}
	if strings.HasSuffix(strings.ToLower(id), "-latest") {
		return "", "", "moving alias", nil
	}
	in := matchInput{Vendor: vendor, Catalog: vc, ID: id, Canonical: l.Canonical, Offers: offers}
	for _, r := range matchRules {
		identity, err := r.match(ctx, s, in)
		var refused *matchRefused
		if errors.As(err, &refused) {
			return "", "", refused.reason, nil
		}
		if err != nil {
			return "", "", "", err
		}
		if identity != "" {
			return identity, r.name, "", nil
		}
	}
	return "", "", "no rule matched", nil
}
