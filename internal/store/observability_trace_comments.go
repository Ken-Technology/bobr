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

// Trace comments: a person's note on a trace, a span of it, or a session. The body is sealed by the caller;
// the store never sees the text.

// zdrPrivacy matches a privacy value, such as "zdr, region=eu", that asks for zero retention.
const zdrPrivacy = `'(^|,)\s*zdr\s*(,|$)'`

// commentTarget is the SQL that answers whether a trace (col "trace_id") or a session (col "session_id") holds
// anything, whether the span is stored, and whether anything of it is sensitive: $1 project, $2 the trace or
// session id, $3 the span id (traces only). Every read goes through an index.
func commentTarget(col string) string {
	if col == "session_id" {
		return sessionTarget
	}
	return `SELECT EXISTS (SELECT 1 FROM spans WHERE project = $1 AND trace_id = $2)
		OR EXISTS (SELECT 1 FROM calls WHERE project = $1 AND trace_id = $2),
	  $3 = '' OR EXISTS (SELECT 1 FROM spans WHERE project = $1 AND trace_id = $2 AND span_id = $3),
	  EXISTS (SELECT 1 FROM spans WHERE project = $1 AND trace_id = $2 AND sensitive)
		OR EXISTS (SELECT 1 FROM calls WHERE project = $1 AND trace_id = $2 AND (sensitive OR privacy ~ ` + zdrPrivacy + `))`
}

// sessionTarget is commentTarget for a session. The session's traces are those whose summary or ledger rows
// carry its id, and those not summarized yet (traces_dirty) with a span that carries it; the sensitive test reads
// every span and row of those traces, since an app often sets the session on the root span only. spans has no
// session index, so it is never read by session id alone. A trace whose dirty mark the summary job has taken but
// whose summary it has not written yet (at most its settle wait) is seen by neither, unless its summary or rows
// already carried the session.
const sessionTarget = `WITH t AS (
		SELECT trace_id FROM traces WHERE project = $1 AND session_id = $2
		UNION SELECT trace_id FROM calls WHERE project = $1 AND session_id = $2 AND trace_id <> ''
		UNION SELECT d.trace_id FROM traces_dirty d WHERE d.project = $1 AND EXISTS (
			SELECT 1 FROM spans s WHERE s.project = $1 AND s.trace_id = d.trace_id AND s.session_id = $2))
	SELECT EXISTS (SELECT 1 FROM t) OR EXISTS (SELECT 1 FROM calls WHERE project = $1 AND session_id = $2),
	  $3 = '',
	  EXISTS (SELECT 1 FROM traces WHERE project = $1 AND session_id = $2 AND sensitive)
		OR EXISTS (SELECT 1 FROM t JOIN spans s ON s.project = $1 AND s.trace_id = t.trace_id WHERE s.sensitive)
		OR EXISTS (SELECT 1 FROM calls WHERE project = $1 AND session_id = $2 AND (sensitive OR privacy ~ ` + zdrPrivacy + `))
		OR EXISTS (SELECT 1 FROM t JOIN calls c ON c.project = $1 AND c.trace_id = t.trace_id
			WHERE c.sensitive OR c.privacy ~ ` + zdrPrivacy + `)`

// PutComment stores a comment with its sealed text, after checking its target holds something and nothing
// sensitive. A zero c.CreatedAt is the database's now. It takes no project lock: a comment writes no change row.
func (s *PG) PutComment(ctx context.Context, c core.TraceComment, sealed []byte) error {
	return s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		col, id, what := "trace_id", c.TraceID, "trace"
		if c.TraceID == "" {
			col, id, what = "session_id", c.SessionID, "session"
		}
		var known, spanKnown, sensitive bool
		if err := tx.QueryRow(ctx, commentTarget(col), c.Project, id, c.SpanID).Scan(&known, &spanKnown, &sensitive); err != nil {
			return err
		}
		switch {
		case !known:
			return core.Errorf(core.ErrNotFound, "%s %s does not exist", what, id)
		case !spanKnown:
			return core.Errorf(core.ErrNotFound, "span %s is not in trace %s", c.SpanID, c.TraceID)
		case sensitive:
			return core.Errorf(core.ErrInvalid, "comments are not kept on a sensitive %s", what)
		}
		var at *time.Time
		if !c.CreatedAt.IsZero() {
			at = &c.CreatedAt
		}
		_, err := tx.Exec(ctx, `INSERT INTO trace_comments (id, project, trace_id, span_id, session_id, author, body, created_at,
			posted_by) VALUES ($1, $2, $3, $4, $5, $6, $7, COALESCE($8, now()), $9)`,
			c.ID, c.Project, c.TraceID, c.SpanID, c.SessionID, c.Author, sealed, at, nullText(c.PostedBy))
		return err
	})
}

// ListComments answers the comments on a trace (with spanID, on that span only; without, on the trace and its
// spans) or a session, oldest first, at most 500, each with Sealed and PostedBy set ("" for a comment from before
// posted_by was kept).
func (s *PG) ListComments(ctx context.Context, project, traceID, spanID, sessionID string) ([]core.TraceComment, error) {
	const cols = `SELECT id::text, trace_id, span_id, session_id, author, body, created_at, COALESCE(posted_by, '') FROM trace_comments`
	const order = ` ORDER BY created_at, id LIMIT 500` // the most one list answers
	var rows pgx.Rows
	var err error
	switch {
	case traceID != "":
		rows, err = s.pool.Query(ctx, cols+` WHERE project = $1 AND trace_id = $2 AND ($3 = '' OR span_id = $3)`+order,
			project, traceID, spanID)
	case sessionID != "":
		rows, err = s.pool.Query(ctx, cols+` WHERE project = $1 AND session_id = $2`+order, project, sessionID)
	default:
		return nil, core.Errorf(core.ErrInvalid, "name a trace or a session")
	}
	if err != nil {
		return nil, err
	}
	out := make([]core.TraceComment, 0)
	for rows.Next() {
		c := core.TraceComment{Project: project}
		if err := rows.Scan(&c.ID, &c.TraceID, &c.SpanID, &c.SessionID, &c.Author, &c.Sealed, &c.CreatedAt, &c.PostedBy); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// DeleteComment deletes the comment the key named postedBy posted, or any comment with any. Its author does not
// count: an admin key can post a comment in another's name. A comment another key posted, or one from before
// posted_by was kept, is ErrConflict.
func (s *PG) DeleteComment(ctx context.Context, project, id, postedBy string, any bool) error {
	if !core.ValidID(id) {
		return core.Errorf(core.ErrNotFound, "comment %s does not exist", id)
	}
	tag, err := s.pool.Exec(ctx, `DELETE FROM trace_comments WHERE project = $1 AND id = $2 AND ($4 OR posted_by = $3)`,
		project, id, postedBy, any)
	if err != nil || tag.RowsAffected() > 0 {
		return err
	}
	var exists bool
	err = s.pool.QueryRow(ctx, `SELECT true FROM trace_comments WHERE project = $1 AND id = $2`, project, id).Scan(&exists)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return core.Errorf(core.ErrNotFound, "comment %s does not exist", id)
	case err != nil:
		return err
	}
	return core.Errorf(core.ErrConflict, "comment %s was posted by another key; only that key or an admin key can delete it", id)
}
