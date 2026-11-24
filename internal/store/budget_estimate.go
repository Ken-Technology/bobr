// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Hold estimates: the budget store method task 04 of the budgets workstream builds. It answers ErrNotBuilt
// until then.

func (s *PG) RecentTryCosts(ctx context.Context, since time.Time, perKey int) ([]core.TryCost, error) {
	return nil, ErrNotBuilt
}
