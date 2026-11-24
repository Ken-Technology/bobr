// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// GetObjectVersions is not built yet: prompts task 02 replaces this file.
func (s *PG) GetObjectVersions(ctx context.Context, project string, kind core.Kind, refs []core.ObjectVersionRef) ([]core.Change, error) {
	return nil, ErrNotBuilt
}
