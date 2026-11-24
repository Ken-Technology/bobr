// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Billing holds: the budget store methods task 12 of the budgets workstream builds. Each answers
// ErrNotBuilt until then.

func (s *PG) SetHold(ctx context.Context, h core.VendorHold) error {
	return ErrNotBuilt
}

func (s *PG) Holds(ctx context.Context) ([]core.VendorHold, error) {
	return nil, ErrNotBuilt
}

func (s *PG) ReleaseHold(ctx context.Context, project string, r core.HoldRelease, a core.Audit, dryRun bool) (*core.Change, error) {
	return nil, ErrNotBuilt
}
