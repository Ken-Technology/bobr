// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Stored picks: the core.PickStore methods task 06 of the tenancy workstream builds. Each answers ErrNotBuilt until then.

func (s *PG) PutPick(ctx context.Context, p core.Pick, a core.Audit) (*core.Pick, *core.Change, error) {
	return nil, nil, ErrNotBuilt
}

func (s *PG) DeletePick(ctx context.Context, p core.Pick, a core.Audit) (*core.Pick, *core.Change, error) {
	return nil, nil, ErrNotBuilt
}

func (s *PG) ListPicks(ctx context.Context, project string, f core.PickFilter) ([]core.Pick, string, error) {
	return nil, "", ErrNotBuilt
}
