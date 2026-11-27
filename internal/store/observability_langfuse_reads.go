// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The Langfuse reads' lookup of a trace by observation id (observability task 77).

// ObservationTrace answers the trace of an observation id: a span id (index spans_span), else a call node id among
// the ledger rows since callsSince. A node id is the first 8 bytes of sha256("call:<call id>:<attempt>") in hex, as
// otel.CallSpanID writes it; call_id::text prints the lowercase hyphenated form the rows carry. None wraps
// core.ErrNotFound.
func (s *PG) ObservationTrace(ctx context.Context, project, observationID string, callsSince time.Time) (string, error) {
	var traceID string
	err := s.pool.QueryRow(ctx, `SELECT trace_id FROM spans WHERE project = $1 AND span_id = $2 LIMIT 1`,
		project, observationID).Scan(&traceID)
	if !errors.Is(err, pgx.ErrNoRows) {
		return traceID, err
	}
	err = s.pool.QueryRow(ctx, `SELECT trace_id FROM calls
		WHERE project = $1 AND trace_id <> '' AND started_at >= $3
		  AND substr(encode(sha256(convert_to('call:' || call_id::text || ':' || attempt::text, 'UTF8')), 'hex'), 1, 16) = $2
		LIMIT 1`, project, observationID, callsSince).Scan(&traceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", core.Errorf(core.ErrNotFound, "observation %s is not stored", observationID)
	}
	return traceID, err
}
