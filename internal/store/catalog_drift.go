// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Price drift: the catalog store methods task 23 of the catalog workstream builds. Each answers ErrNotBuilt until then.

func (s *PG) DriftSums(ctx context.Context, project string, since time.Time) ([]core.UsageSum, error) {
	return nil, ErrNotBuilt
}
