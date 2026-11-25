// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Sessions and users. Observability task 48 fills them.

// ListSessions answers one page of sessions and the next page's cursor.
func (s *PG) ListSessions(ctx context.Context, project string, f core.ListFilter) ([]core.SessionSummary, string, error) {
	return nil, "", ErrNotBuilt
}

// GetSession answers a session and its traces.
func (s *PG) GetSession(ctx context.Context, project, sessionID string) (*core.SessionSummary, []core.TraceSummary, error) {
	return nil, nil, ErrNotBuilt
}

// ListUsers answers one page of users and the next page's cursor.
func (s *PG) ListUsers(ctx context.Context, project string, f core.ListFilter) ([]core.UserSummary, string, error) {
	return nil, "", ErrNotBuilt
}

// GetUser answers one user.
func (s *PG) GetUser(ctx context.Context, project, userID string) (*core.UserSummary, error) {
	return nil, ErrNotBuilt
}
