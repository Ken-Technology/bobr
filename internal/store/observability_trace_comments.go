// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Trace comments. Observability task 51 fills them.

// PutComment stores a comment with its sealed text.
func (s *PG) PutComment(ctx context.Context, c core.TraceComment, sealed []byte) error {
	return ErrNotBuilt
}

// ListComments answers the comments on a trace, a span of it, or a session.
func (s *PG) ListComments(ctx context.Context, project, traceID, spanID, sessionID string) ([]core.TraceComment, error) {
	return nil, ErrNotBuilt
}

// DeleteComment deletes author's comment, or any author's with any.
func (s *PG) DeleteComment(ctx context.Context, project, id, author string, any bool) error {
	return ErrNotBuilt
}
