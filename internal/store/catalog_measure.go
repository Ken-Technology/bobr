// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The 7-day move measure: the catalog store methods task 20 of the catalog workstream builds. Each answers ErrNotBuilt until then.

func (s *PG) DueMeasures(ctx context.Context, createdBefore time.Time, limit int) ([]core.Move, error) {
	return nil, ErrNotBuilt
}
