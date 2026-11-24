// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The A/B store's sums of one phase: the per-arm sums, the calls per model and the latency samples.
// Each method answers ErrNotBuilt until its task merges. Task 03 replaces the body of ArmSums and
// task 05 those of ArmModels and LatencySample; keep the exported signatures.

// ArmSums answers the sums of q's metrics per arm for one phase (task 03).
func (s *PG) ArmSums(ctx context.Context, project string, q core.SumsQuery) ([]core.ArmSums, error) {
	return nil, ErrNotBuilt
}

// ArmModels answers calls per model per arm (task 05).
func (s *PG) ArmModels(ctx context.Context, project string, q core.SumsQuery) (map[string]map[string]int64, error) {
	return nil, ErrNotBuilt
}

// LatencySample answers per-unit latencies per arm, at most maxUnits units per arm (task 05).
func (s *PG) LatencySample(ctx context.Context, project string, q core.SumsQuery, maxUnits int) (map[string][]core.UnitSample, error) {
	return nil, ErrNotBuilt
}
