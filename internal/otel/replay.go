// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otel

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// replay exports a window of stored calls again to one exporter. Not built yet (task 07).
func (e *Exporter) replay(ctx context.Context, project string, in core.ReplayInput) (core.ReplayResult, error) {
	return core.ReplayResult{}, core.Errorf(core.ErrNotFound, "otel replay is not built yet")
}
