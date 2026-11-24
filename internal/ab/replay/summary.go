// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package replay reads and starts the replays of an experiment's phase.
package replay

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Latest is the newest replay of a phase with its paired diff and gate answer; nil when none.
// Task 18 replaces the body; keep the exported signature.
func Latest(ctx context.Context, st core.Store, project, experiment string, phase int) (*core.ReplaySummary, error) {
	return nil, nil
}
