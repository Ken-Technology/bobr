// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The spend report. A later task replaces this file whole.

// Spend is not built yet.
func (s *PG) Spend(ctx context.Context, project string, f core.SpendFilter) ([]core.SpendRow, error) {
	return nil, ErrNotBuilt
}
