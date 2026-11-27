// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// CurrentStatusForTest answers currentStatus, for the external calibration tests.
func CurrentStatusForTest(ctx context.Context, s *Service, project, judge string) (int64, *core.Calibration, string, string, error) {
	return currentStatus(ctx, s, project, judge)
}
