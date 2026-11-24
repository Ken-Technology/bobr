// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"
)

// The input token percentile: the catalog store methods task 16 of the catalog workstream builds. Each answers ErrNotBuilt until then.

func (s *PG) InputTokenP99(ctx context.Context, project, family string, since time.Time) (int64, error) {
	return 0, ErrNotBuilt
}
