// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Usage sums and notice reads: the catalog store methods task 04 of the catalog workstream builds. Each answers ErrNotBuilt until then.

func (s *PG) UsageSums(ctx context.Context, q core.UsageQuery) ([]core.UsageSum, error) {
	return nil, ErrNotBuilt
}

func (s *PG) ListNotices(ctx context.Context, q core.NoticeQuery) ([]core.Notice, error) {
	return nil, ErrNotBuilt
}

func (s *PG) GetNotice(ctx context.Context, project string, id int64) (core.Notice, error) {
	return core.Notice{}, ErrNotBuilt
}
