// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/langfuse"
)

// Trace media: the sealed media items of spans' text (observability task 44), one copy per project by SHA-256.

// PutMedia stores a media item, or answers the project's copy with the same SHA-256: that copy keeps its id,
// takes sealed when it had no bytes yet, and keeps the later of the two expiries. m.ID "" gets a new id; sealed
// nil leaves the bytes null until an upload. Media of a trace that is capture off is refused (mediaCaptureOff),
// whatever capture said when the app sent it.
func (s *PG) PutMedia(ctx context.Context, m core.TraceMedia, sealed []byte) (id string, existed bool, err error) {
	if m.ID == "" {
		m.ID = core.NewID()
	}
	err = s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		if err := mediaCaptureOff(ctx, tx, m.Project, m.TraceID); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, `
			INSERT INTO trace_media (id, project, trace_id, span_id, content_type, size, sha256, source, data, uploaded_at, expires_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
			ON CONFLICT (project, sha256) DO NOTHING
			RETURNING id::text`,
			m.ID, m.Project, m.TraceID, m.SpanID, m.ContentType, m.Size, m.SHA256, m.Source, sealed, m.UploadedAt, m.ExpiresAt).Scan(&id)
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		existed = true
		return tx.QueryRow(ctx, `
			UPDATE trace_media SET data = COALESCE(data, $3), expires_at = GREATEST(expires_at, $4)
			WHERE project = $1 AND sha256 = $2
			RETURNING id::text`,
			m.Project, m.SHA256, sealed, m.ExpiresAt).Scan(&id)
	})
	if err != nil {
		return "", false, err
	}
	return id, existed, nil
}

// GetMedia answers a media item of the project that has not expired, and its sealed bytes (nil before its
// upload). id is the item's UUID or its Langfuse media id (langfuse.MediaID of its SHA-256, task 53). Another
// project's item, an expired one and an id that is neither are core.ErrNotFound.
func (s *PG) GetMedia(ctx context.Context, project, id string) (core.TraceMedia, []byte, error) {
	notFound := "media " + id + " does not exist"
	where, args := "id = $2", []any{project, id}
	if !core.ValidID(id) {
		prefix, err := langfuse.MediaIDPrefix(id)
		if err != nil {
			return core.TraceMedia{}, nil, core.Errorf(core.ErrNotFound, "%s", notFound)
		}
		// The rows whose hex SHA-256 starts with the id's 16 bytes, as a range the (project, sha256) index serves.
		p := hex.EncodeToString(prefix)
		where, args = "sha256 >= $2 AND sha256 <= $3", []any{project, p + strings.Repeat("0", 32), p + strings.Repeat("f", 32)}
	}
	m := core.TraceMedia{Project: project}
	var sealed []byte
	err := s.pool.QueryRow(ctx, `
		SELECT id::text, trace_id, span_id, content_type, size, sha256, source, data, created_at, uploaded_at, expires_at
		FROM trace_media WHERE project = $1 AND `+where+` AND expires_at > now() LIMIT 1`, args...).
		Scan(&m.ID, &m.TraceID, &m.SpanID, &m.ContentType, &m.Size, &m.SHA256, &m.Source, &sealed, &m.CreatedAt,
			&m.UploadedAt, &m.ExpiresAt)
	if err != nil {
		return core.TraceMedia{}, nil, pgError(err, notFound, "")
	}
	if !core.ValidID(id) { // the whole id, past its first 16 bytes
		sum, err := hex.DecodeString(m.SHA256)
		if err != nil || len(sum) != 32 || langfuse.MediaID([32]byte(sum)) != id {
			return core.TraceMedia{}, nil, core.Errorf(core.ErrNotFound, "%s", notFound)
		}
	}
	return m, sealed, nil
}

// MarkMediaUploaded stores an uploaded media item's sealed bytes and upload time. An item that has its bytes
// keeps the first ones and the first time; an unknown id is core.ErrNotFound. The bytes of an item whose trace is
// capture off are refused (mediaCaptureOff): the trace turned capture off after the upload's start.
func (s *PG) MarkMediaUploaded(ctx context.Context, project, id string, sealed []byte, at time.Time) error {
	notFound := core.Errorf(core.ErrNotFound, "media %s does not exist", id)
	if !core.ValidID(id) {
		return notFound
	}
	return s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		var trace string
		err := tx.QueryRow(ctx, `SELECT trace_id FROM trace_media WHERE project = $1 AND id = $2`, project, id).Scan(&trace)
		if errors.Is(err, pgx.ErrNoRows) {
			return notFound
		}
		if err != nil {
			return err
		}
		if err := mediaCaptureOff(ctx, tx, project, trace); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `
			UPDATE trace_media SET data = COALESCE(data, $3), uploaded_at = COALESCE(uploaded_at, $4)
			WHERE project = $1 AND id = $2`, project, id, sealed, at)
		if err == nil && tag.RowsAffected() == 0 {
			return notFound
		}
		return err
	})
}

// mediaCaptureOff takes the trace's lock for a text write and answers ErrInvalid when the trace is capture off: with
// capture off, bobr keeps no media of a trace. A media item with no trace is not checked.
func mediaCaptureOff(ctx context.Context, tx pgx.Tx, project, traceID string) error {
	if traceID == "" {
		return nil
	}
	off, err := textOff(ctx, tx, project, []string{traceID})
	if err != nil {
		return err
	}
	if off[traceID] {
		return core.Errorf(core.ErrInvalid, "capture is off for trace %s: bobr keeps no media of it", traceID)
	}
	return nil
}
