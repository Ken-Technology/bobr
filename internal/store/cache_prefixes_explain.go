// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The fingerprint reads for explain (cache task 19). They reuse task 07's select list, join and scan, so the
// marks column has one decoder.

// explainPreviousDefault is PreviousPrefixCalls' limit of 0 or less.
const explainPreviousDefault = 2000

// explainPreviousMax is the most calls one PreviousPrefixCalls read gives. A var so a test can lower it.
var explainPreviousMax = 50000

// GetFingerprint reads one call's fingerprint joined to its last attempt. A call id that is not a UUID, a call
// with no fingerprint or no ledger row yet, and a fingerprint that does not decode are ErrNotFound.
func (s *PG) GetFingerprint(ctx context.Context, project, callID string) (*core.PrefixCall, error) {
	notFound := core.Errorf(core.ErrNotFound, "call %s has no fingerprint", callID)
	if !core.ValidID(callID) {
		return nil, notFound
	}
	pc, err := scanPrefixCall(s.pool.QueryRow(ctx, `SELECT `+prefixCallColumns+`
		FROM call_prefixes p `+lastAttempt+`
		WHERE p.project = $1 AND p.call_id = $2::uuid`, project, callID))
	if err == nil {
		return &pc, nil
	}
	if err = pgError(err, "", ""); errors.Is(err, errPrefixRow) || errors.Is(err, core.ErrNotFound) {
		return nil, notFound
	}
	return nil, err
}

// PreviousPrefixCalls reads up to limit fingerprinted calls of one operation started before a time, newest first,
// each joined to its last attempt: limit 0 or less is 2000, above 50000 is 50000. Only calls whose last attempt
// succeeded (status ok) count: a vendor caches nothing for a failed one. A fingerprint with no ledger row yet, or
// one that does not decode, is left out.
func (s *PG) PreviousPrefixCalls(ctx context.Context, project, operation string, before time.Time, limit int) ([]core.PrefixCall, error) {
	switch {
	case limit <= 0:
		limit = explainPreviousDefault
	case limit > explainPreviousMax:
		limit = explainPreviousMax
	}
	rows, err := s.pool.Query(ctx, `SELECT `+prefixCallColumns+`
		FROM call_prefixes p `+lastAttempt+`
		WHERE p.project = $1 AND p.operation = $2 AND p.started_at < $3 AND c.status = 'ok'
		ORDER BY p.started_at DESC, p.call_id DESC
		LIMIT $4`, project, operation, before, limit)
	if err != nil {
		return nil, pgError(err, "", "")
	}
	defer rows.Close()
	out := []core.PrefixCall{}
	for rows.Next() {
		pc, err := scanPrefixCall(rows)
		if errors.Is(err, errPrefixRow) {
			continue
		}
		if err != nil {
			return nil, pgError(err, "", "")
		}
		out = append(out, pc)
	}
	if err := rows.Err(); err != nil {
		return nil, pgError(err, "", "")
	}
	return out, nil
}
