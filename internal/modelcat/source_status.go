// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"errors"

	"github.com/Ken-Technology/bobr/internal/store"
)

// CatalogStatus is whether the catalog is ready, its size and each source's state: the contract's CatalogStatus.
type CatalogStatus struct {
	Ready   bool         `json:"ready"`  // the catalog holds a model
	Models  int64        `json:"models"` // identities in the shared catalog
	Offers  int64        `json:"offers"` // offers in the shared catalog
	Sources []SourceInfo `json:"sources"`
}

// Status is the catalog's status as project sees it: its model and offer counts, ready once it holds a model, and
// each source as Sources lists it for project (its settings, its fetch state and why it is skipped). A part whose
// store method is not built yet is left zero or empty.
func (s *Service) Status(ctx context.Context, project string) (CatalogStatus, error) {
	out := CatalogStatus{Sources: []SourceInfo{}}
	models, offers, err := s.store.CatalogCounts(ctx)
	switch {
	case errors.Is(err, store.ErrNotBuilt):
		s.log.Debug("catalog status: the catalog counts are not built yet")
	case err != nil:
		return CatalogStatus{}, err
	default:
		out.Models, out.Offers = models, offers
	}
	out.Ready = out.Models > 0
	sources, err := s.Sources(ctx, project)
	switch {
	case errors.Is(err, store.ErrNotBuilt):
		s.log.Debug("catalog status: the sources are not built yet")
	case err != nil:
		return CatalogStatus{}, err
	case sources != nil:
		out.Sources = sources
	}
	return out, nil
}
