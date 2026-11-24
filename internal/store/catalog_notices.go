// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Notice delivery: the catalog store methods task 19 of the catalog workstream builds. Each answers ErrNotBuilt until then.

func (s *PG) NextNotices(ctx context.Context, now time.Time, limit int) ([]core.Notice, error) {
	return nil, ErrNotBuilt
}

func (s *PG) MarkNotice(ctx context.Context, n core.Notice) error {
	return ErrNotBuilt
}
