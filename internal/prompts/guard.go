// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package prompts

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The write guard is not built yet: prompts task 03 replaces this file. The signatures stay.

// guard checks a batch and returns the batch to write: the same puts in the same order, each that had no
// ExpectedVersion pinned to the version the check read. Stub: returns puts as they are.
func (w *store) guard(ctx context.Context, puts []core.PutObject) ([]core.PutObject, error) {
	return puts, nil
}

// CheckMove runs the configured checks on moving label of prompt name to version, through st, writing nothing.
// Stub: no results.
func CheckMove(ctx context.Context, st core.Store, project, name, label string, version int64) ([]core.CheckResult, error) {
	return nil, nil
}
