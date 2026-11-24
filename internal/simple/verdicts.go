// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package simple

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Verdicts is the core.VerdictSink that keeps nothing: verdicts are dropped until the verdict writer is wired.
type Verdicts struct{}

func (Verdicts) Add(core.VerdictBatch)       {}
func (Verdicts) Close(context.Context) error { return nil }
