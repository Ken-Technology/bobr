// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Gone models: the catalog store methods task 21 of the catalog workstream builds. Each answers ErrNotBuilt until then.

func (s *PG) UnavailableStreaks(ctx context.Context, project string, since time.Time) ([]core.UnavailableStreak, error) {
	return nil, ErrNotBuilt
}

func (s *PG) MarkGone(ctx context.Context, project, vendor, vendorModel, reason string, at time.Time) (bool, error) {
	return false, ErrNotBuilt
}
