// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The review queue: the catalog store methods task 07 of the catalog workstream builds. Each answers ErrNotBuilt until then.

func (s *PG) ListReview(ctx context.Context, q core.ReviewQuery) ([]core.ReviewItem, error) {
	return nil, ErrNotBuilt
}

func (s *PG) ResolveReview(ctx context.Context, project string, id int64, status, by, reason string, at time.Time) (core.ReviewItem, error) {
	return core.ReviewItem{}, ErrNotBuilt
}
