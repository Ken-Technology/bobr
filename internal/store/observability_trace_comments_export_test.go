// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

// CommentTargetSQL is the check PutComment runs on a trace (col "trace_id") or a session (col "session_id").
func CommentTargetSQL(col string) string { return commentTarget(col) }

// StaleSessionCommentsSQL selects the session comments DeleteTracesBefore deletes: $1 project, $2 cutoff, $3 limit.
const StaleSessionCommentsSQL = staleSessionComments
