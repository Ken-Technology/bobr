// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Calibrations, built by evals task 15.

// PutCalibration is built by evals task 15.
func (s *PG) PutCalibration(ctx context.Context, c core.Calibration, statusChange *core.Change) error {
	return ErrNotBuilt
}

// LatestCalibration is built by evals task 15.
func (s *PG) LatestCalibration(ctx context.Context, project, judge string, version int64) (*core.Calibration, error) {
	return nil, ErrNotBuilt
}

// ListCalibrations is built by evals task 15.
func (s *PG) ListCalibrations(ctx context.Context, project, judge string, limit int) ([]core.Calibration, error) {
	return nil, ErrNotBuilt
}
