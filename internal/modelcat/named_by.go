// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import "context"

// NamedBy answers the registry objects of project that name model directly, as Retiring's named_by lists them:
// operations, variants, overrides, groups, the project's defaults and families whose current model it is, in that
// kind order, then by name. Calls and SpendUSD are nil. Never nil. The inbox reads it for what an item touches.
func (s *Service) NamedBy(ctx context.Context, project, model string) ([]RetiringRef, error) {
	snap, err := s.registry.Snapshot(project)
	if err != nil {
		return nil, err
	}
	overrides, err := retiringOverrides(ctx, s.store, project)
	if err != nil {
		return nil, err
	}
	return retireNamedBy(snap, overrides, model), nil
}
