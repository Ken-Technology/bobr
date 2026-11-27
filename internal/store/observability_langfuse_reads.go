// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/analytics"
	"github.com/Ken-Technology/bobr/internal/core"
)

// The Langfuse reads' lookup of a trace by observation id (observability task 77).

// errObservationSlow is what the call node lookup answers when the statement timeout cancelled it.
var errObservationSlow = core.Errorf(core.ErrInvalid, "the observation lookup ran past 15 seconds")

// ObservationTrace answers the trace of an observation id: a span id (index spans_span), else a call node id among
// the ledger rows since callsSince. A node id is the first 8 bytes of sha256("call:<call id>:<attempt>") in hex, as
// otel.CallSpanID writes it; call_id::text prints the lowercase hyphenated form the rows carry. None wraps
// core.ErrNotFound. The node lookup hashes the window's rows, so it runs as an analytics read: behind the project's
// query gate (analytics.ErrBusy) and in a read-only transaction with the queries' statement timeout.
func (s *PG) ObservationTrace(ctx context.Context, project, observationID string, callsSince time.Time) (string, error) {
	var traceID string
	err := s.pool.QueryRow(ctx, `SELECT trace_id FROM spans WHERE project = $1 AND span_id = $2 LIMIT 1`,
		project, observationID).Scan(&traceID)
	if !errors.Is(err, pgx.ErrNoRows) {
		return traceID, err
	}
	leave, ok := s.queryGate().Enter(project)
	if !ok {
		return "", analytics.ErrBusy
	}
	defer leave()
	err = s.inReadTx(ctx, queryTimeout, errObservationSlow, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT trace_id FROM calls
			WHERE project = $1 AND trace_id <> '' AND started_at >= $3
			  AND substr(encode(sha256(convert_to('call:' || call_id::text || ':' || attempt::text, 'UTF8')), 'hex'), 1, 16) = $2
			LIMIT 1`, project, observationID, callsSince).Scan(&traceID)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", core.Errorf(core.ErrNotFound, "observation %s is not stored", observationID)
	}
	return traceID, err
}
