// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"
)

// The Langfuse reads' lookup of a trace by observation id. Observability task 77 fills it.

// ObservationTrace answers the trace of an observation id: a span id, else a call node id among the ledger rows
// since callsSince.
func (s *PG) ObservationTrace(ctx context.Context, project, observationID string, callsSince time.Time) (string, error) {
	return "", ErrNotBuilt
}
