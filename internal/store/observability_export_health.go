// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Each exporter's health as each process sees it. Observability task 05 fills it.

// PutExportHealth writes the health of exporters.
func (s *PG) PutExportHealth(ctx context.Context, h []core.ExportHealth) error {
	return ErrNotBuilt
}

// ExportHealth returns the project's exporter health, one row per exporter and process.
func (s *PG) ExportHealth(ctx context.Context, project string) ([]core.ExportHealth, error) {
	return nil, ErrNotBuilt
}
