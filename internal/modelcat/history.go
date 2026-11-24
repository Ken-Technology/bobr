// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// recordHistory keeps a written run's changes as catalog history. It records nothing yet: a later task fills it.
func (s *Service) recordHistory(ctx context.Context, run core.CatalogRun, diff core.CatalogDiff) error {
	return nil
}
