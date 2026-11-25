// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The messages on a span. Observability task 10 fills it.

// captureText stores the span's messages as the row's capture and reports whether a sensitive
// operation's text was dropped. This stub stores nothing; task 10 fills it.
func (in *Ingester) captureText(ctx context.Context, snap *core.Snapshot, m *mapped, row *core.CallRow) (dropped bool) {
	return false
}
