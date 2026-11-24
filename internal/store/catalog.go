// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Sources, runs, the shared catalog, listings and review items: the catalog store methods task 02 of the catalog workstream builds. Each answers ErrNotBuilt until then.

func (s *PG) GetSourceState(ctx context.Context, name string) (core.SourceState, error) {
	return core.SourceState{}, ErrNotBuilt
}

func (s *PG) PutSourceState(ctx context.Context, st core.SourceState) error {
	return ErrNotBuilt
}

func (s *PG) StartRun(ctx context.Context, source, project string, at time.Time) (core.CatalogRun, error) {
	return core.CatalogRun{}, ErrNotBuilt
}

func (s *PG) FinishRun(ctx context.Context, run core.CatalogRun) error {
	return ErrNotBuilt
}

func (s *PG) ListRuns(ctx context.Context, source, project string, beforeID int64, limit int) ([]core.CatalogRun, error) {
	return nil, ErrNotBuilt
}

func (s *PG) GetRun(ctx context.Context, id int64) (core.CatalogRun, error) {
	return core.CatalogRun{}, ErrNotBuilt
}

func (s *PG) OldestProject(ctx context.Context) (string, error) {
	return "", ErrNotBuilt
}

func (s *PG) ApplyBatch(ctx context.Context, run core.CatalogRun, b core.SourceBatch, check func(core.CatalogDiff) error) (core.CatalogDiff, error) {
	return core.CatalogDiff{}, ErrNotBuilt
}

func (s *PG) GetCatalogModel(ctx context.Context, id string) (core.CatalogModel, error) {
	return core.CatalogModel{}, ErrNotBuilt
}

func (s *PG) ListCatalogModels(ctx context.Context, q core.CatalogQuery) (models []core.CatalogModel, next string, err error) {
	return nil, "", ErrNotBuilt
}

func (s *PG) FamilyMembers(ctx context.Context, family string) ([]core.CatalogModel, error) {
	return nil, ErrNotBuilt
}

func (s *PG) OffersFor(ctx context.Context, provider, modelID string) ([]core.Offer, error) {
	return nil, ErrNotBuilt
}

func (s *PG) PutListings(ctx context.Context, project, vendor string, listed []core.Listing, at time.Time) (gone []core.Listing, err error) {
	return nil, ErrNotBuilt
}

func (s *PG) ListListings(ctx context.Context, project, vendor string) ([]core.Listing, error) {
	return nil, ErrNotBuilt
}

func (s *PG) AddReview(ctx context.Context, it core.ReviewItem) (core.ReviewItem, bool, error) {
	return core.ReviewItem{}, false, ErrNotBuilt
}
