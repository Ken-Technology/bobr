// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Ken-Technology/bobr/internal/core"
)

// captureBatch is the most captures one DELETE of DeleteExpiredCaptures removes.
const captureBatch = 5000

// PutCapture stores the two sealed texts of one call with c's CallID, Project,
// Operation, CreatedAt and ExpiresAt. It never writes c.Request or c.Response, the
// plaintext. A second capture of the same call keeps the first and is not an error.
// A capture of an operation the store holds as sensitive now is not stored, and
// is no error either: the flag was set while the call ran, or after the snapshot
// the call was resolved on. Nor is the text of a span, of the model call a span
// stands for, or of any call of a trace that is capture off: the writer queues text,
// so it can come after a request turned capture off for its trace.
//
// The check holds the project's text lock and the trace's lock shared (textOff), so a
// registry write or a span write that turns the trace capture off at the same time
// either comes first and is seen, or comes after and deletes the text. It waits for
// each lock captureLockWait at most: the capture writer stores one capture at a time,
// and a capture that waited out a big trace's span write would hold back every capture
// queued behind it, of every trace. A lock another write holds longer answers
// core.ErrBusy, and the writer tries the capture again after the others. A wait, not a
// try: a capture that waits is granted the lock as soon as the write ends, ahead of a
// write that comes after it, so writes that come back to back, such as the batches of
// a trace deletion, cannot keep it out. A capture the store already finds skipped, such
// as one of a trace recorded capture off, needs no lock.
func (s *PG) PutCapture(ctx context.Context, c core.Capture, ciphertextRequest, ciphertextResponse []byte) error {
	if !core.ValidID(c.CallID) {
		return core.Errorf(core.ErrInvalid, "call id %q is not a UUID", c.CallID)
	}
	err := s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		// Skipping is always safe, so a capture found skipped without the locks is: a trace stays capture off.
		if skip, err := skipCapture(ctx, tx, c); err != nil || skip {
			return err
		}
		if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout = '`+captureLockWait+`'`); err != nil {
			return err
		}
		// The project's lock, then the trace's, as a trace deletion takes them.
		if err := lockTextWrites(ctx, tx, []string{c.Project}); err != nil {
			return err
		}
		if err := lockTraces(ctx, tx, c.Project, []string{c.TraceID}, true); err != nil {
			return err
		}
		if skip, err := skipCapture(ctx, tx, c); err != nil || skip {
			return err
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO captures (call_id, project, operation, created_at, expires_at, request, response)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
			ON CONFLICT (call_id) DO NOTHING`,
			c.CallID, c.Project, c.Operation, c.CreatedAt, c.ExpiresAt, ciphertextRequest, ciphertextResponse)
		return err
	})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "55P03" { // lock_not_available: a wait passed captureLockWait
		return core.Errorf(core.ErrBusy, "a write of project %s or trace %s holds a lock the capture waits for", c.Project, c.TraceID)
	}
	return err
}

// captureLockWait is the longest PutCapture waits for a lock: the project's, the trace's, or a row's.
const captureLockWait = "200ms"

// skipCapture reports whether c is not stored: its operation is sensitive now, the span it is the text of (by its id
// or its call id) is stored with capture off, or its trace is capture off.
func skipCapture(ctx context.Context, tx pgx.Tx, c core.Capture) (bool, error) {
	var skip bool
	err := tx.QueryRow(ctx, `SELECT `+sensitiveIn("$1", "$2")+`
		OR EXISTS (SELECT 1 FROM spans s WHERE s.id = $3::uuid AND s.project = $1 AND s.capture_off)
		OR EXISTS (SELECT 1 FROM spans s WHERE s.call_id = $3::uuid AND s.project = $1 AND s.capture_off)
		OR ($4 <> '' AND `+offTrace("$1", "$4")+`)`, c.Project, c.Operation, c.CallID, c.TraceID).Scan(&skip)
	return skip, err
}

// GetCapture returns the two sealed texts of a capture of the project that has
// not expired. Another project's capture, an expired one, a call id that is not
// a UUID and no capture at all are core.ErrNotFound.
func (s *PG) GetCapture(ctx context.Context, project, callID string) ([]byte, []byte, error) {
	if !core.ValidID(callID) {
		return nil, nil, core.Errorf(core.ErrNotFound, "no capture for call %s", callID)
	}
	var req, resp []byte
	err := s.pool.QueryRow(ctx,
		`SELECT request, response FROM captures WHERE call_id = $1 AND project = $2 AND expires_at > now()`,
		callID, project).Scan(&req, &resp)
	if err != nil {
		return nil, nil, pgError(err, "no capture for call "+callID, "")
	}
	return req, resp, nil
}

// DeleteExpiredCaptures deletes every capture whose expires_at is at or before
// now, 5,000 per statement until one deletes fewer, and returns how many it
// deleted. It stops with ctx.Err() when ctx ends between statements.
func (s *PG) DeleteExpiredCaptures(ctx context.Context, now time.Time) (int64, error) {
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		var n int64
		err := s.writeTx(ctx, nil, func(tx pgx.Tx) error {
			tag, err := tx.Exec(ctx, `
				DELETE FROM captures WHERE call_id IN (
					SELECT call_id FROM captures WHERE expires_at <= $1 LIMIT $2)`,
				now, captureBatch)
			n = tag.RowsAffected()
			return err
		})
		if err != nil {
			return total, err
		}
		total += n
		if n < captureBatch {
			return total, nil
		}
	}
}
