// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Alert states and events. Observability task 16 fills them.

// AlertStates returns the state of each series of an alert; alert "" means every alert.
func (s *PG) AlertStates(ctx context.Context, project, alert string) ([]core.AlertState, error) {
	return nil, ErrNotBuilt
}

// PutAlertStates writes states and events in one transaction.
func (s *PG) PutAlertStates(ctx context.Context, states []core.AlertState, events []core.AlertEvent) error {
	return ErrNotBuilt
}

// ListAlertEvents returns an alert's events, newest first, before beforeID when it is not 0.
func (s *PG) ListAlertEvents(ctx context.Context, project, alert string, beforeID int64, limit int) ([]core.AlertEvent, error) {
	return nil, ErrNotBuilt
}
