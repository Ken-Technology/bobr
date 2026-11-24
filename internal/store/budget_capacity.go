// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Process nodes and learned capacity: the budget store methods task 10 of the budgets workstream builds.
// Each answers ErrNotBuilt until then.

func (s *PG) Heartbeat(ctx context.Context, n core.NodeInfo) error {
	return ErrNotBuilt
}

func (s *PG) LeaveNode(ctx context.Context, node string) error {
	return ErrNotBuilt
}

func (s *PG) LiveNodes(ctx context.Context) ([]core.NodeInfo, error) {
	return nil, ErrNotBuilt
}

func (s *PG) SaveCapacity(ctx context.Context, node string, rows []core.VendorCapacity) error {
	return ErrNotBuilt
}

func (s *PG) LoadCapacity(ctx context.Context) ([]core.VendorCapacity, error) {
	return nil, ErrNotBuilt
}

func (s *PG) ResetCapacity(ctx context.Context, project string, r core.CapacityReset, a core.Audit, dryRun bool) (*core.Change, error) {
	return nil, ErrNotBuilt
}

func (s *PG) ListCapacity(ctx context.Context, project, vendor, vendorModel string) ([]core.VendorCapacity, error) {
	return nil, ErrNotBuilt
}

func (s *PG) CapacityUsage(ctx context.Context, project string, since time.Time) ([]core.CapacityUsage, error) {
	return nil, ErrNotBuilt
}
