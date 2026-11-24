// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Saved views. Observability task 15 fills them.

// ListViews returns the project's shared views and owner's own.
func (s *PG) ListViews(ctx context.Context, project, owner string) ([]core.View, error) {
	return nil, ErrNotBuilt
}

// PutView creates or replaces a view.
func (s *PG) PutView(ctx context.Context, v core.View) error {
	return ErrNotBuilt
}

// DeleteView deletes a view; owner "" is a shared one.
func (s *PG) DeleteView(ctx context.Context, project, owner, name string) error {
	return ErrNotBuilt
}
