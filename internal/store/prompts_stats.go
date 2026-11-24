// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// PromptStats is not built yet: prompts task 09 replaces this file.
func (s *PG) PromptStats(ctx context.Context, project, name string, since time.Time) ([]core.PromptVersionStats, error) {
	return nil, ErrNotBuilt
}
