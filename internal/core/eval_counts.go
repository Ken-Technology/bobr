// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"context"
	"time"
)

// EvalCaseCounter counts a run's cases and a dataset's. It is embedded in EvalStore, so every Store has it.
type EvalCaseCounter interface {
	// CountRunCases answers how many distinct cases have a result in the run; 0 for an id that is not a UUID.
	CountRunCases(ctx context.Context, project, runID string) (int, error)
	// CountDatasetCases answers how many of the dataset's cases were live at asOf (nil or zero means now) on split:
	// "" or SplitAll counts every split, SplitDev and SplitHoldout one. A dataset that does not exist or is
	// deleted is an error wrapping ErrNotFound; any other split is ErrInvalid.
	CountDatasetCases(ctx context.Context, project, dataset, split string, asOf *time.Time) (int, error)
}
