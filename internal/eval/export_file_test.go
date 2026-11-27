// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// FileSnapshotForTest answers the file snapshot of a file: candidate's path for the execution x, as its items read it.
func FileSnapshotForTest(ctx context.Context, x *Exec, path string) (*core.Snapshot, error) {
	return fileSnapshot(ctx, x, path)
}
