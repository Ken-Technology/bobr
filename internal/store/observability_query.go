// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The analytics query over the ledger and its rollups. Observability task 03 fills it.

// Query answers one analytics query.
func (s *PG) Query(ctx context.Context, project string, q core.QuerySpec) (*core.QueryResult, error) {
	return nil, ErrNotBuilt
}
