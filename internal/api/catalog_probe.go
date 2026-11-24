// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// Probe sends one probe call for the catalog. Task 15 of the catalog workstream builds it.
func (a *API) Probe(ctx context.Context, project, model, vendor string) (core.CallRow, error) {
	return core.CallRow{}, store.ErrNotBuilt
}
