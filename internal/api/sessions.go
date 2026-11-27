// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/traces"
)

// Sessions and users. Observability task 48.

// The limits of a session's and a user's detail.
const (
	maxSessionID      = 256  // bytes of a session or user id in a path
	sessionCallCap    = 500  // calls outside traces a session answers
	sessionRowsRead   = 2000 // ledger rows of the session read to find them
	sessionTextTraces = 100  // traces whose root text a session answers
	sessionTextChars  = 2000 // characters of each side of a root text
	userSessionCap    = 200  // sessions a user answers
)

// sessionTrace is a SessionTrace: a summary with its root span's text, null when there is none.
type sessionTrace struct {
	core.TraceSummary
	Input  *string `json:"input"`
	Output *string `json:"output"`
}

// listSessions answers one page of sessions the session filter q selects: GET /admin/v1/sessions, SessionList.
func (a *API) listSessions(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	if len(q) > maxTraceQ {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "q takes at most 2048 bytes")
		return
	}
	where, err := traces.ParseSessionWhere(q)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	f, ok := listFilter(w, r)
	if !ok {
		return
	}
	f.Where = where
	list, next, err := a.p.Store.ListSessions(r.Context(), principal(r).Project, f)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if list == nil {
		list = []core.SessionSummary{}
	}
	writeJSON(w, http.StatusOK, struct {
		Sessions   []core.SessionSummary `json:"sessions"`
		NextCursor string                `json:"next_cursor,omitempty"` // absent on the last page
	}{list, next})
}

// getSession answers one session with its traces and the calls outside them: GET /admin/v1/sessions/{session_id},
// SessionDetail.
func (a *API) getSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("session_id")
	if len(id) > maxSessionID {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "session_id takes at most 256 bytes")
		return
	}
	ctx, project := r.Context(), principal(r).Project
	sum, list, err := a.p.Store.GetSession(ctx, project, id)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	calls, err := a.sessionCalls(ctx, project, id, list)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	out := make([]sessionTrace, len(list))
	for i, tr := range list {
		out[i].TraceSummary = tr
		if i < sessionTextTraces {
			out[i].Input, out[i].Output = a.rootText(ctx, project, tr)
		}
	}
	writeJSON(w, http.StatusOK, struct {
		Session *core.SessionSummary `json:"session"`
		Traces  []sessionTrace       `json:"traces"`
		Calls   []core.CallRow       `json:"calls"`
	}{sum, out, calls})
}

// sessionCalls answers the session's rows outside its traces, newest first: rows with its session id, no parent
// span, and a trace id none of list has. It keeps at most 500 and reads at most 2,000.
func (a *API) sessionCalls(ctx context.Context, project, id string, list []core.TraceSummary) ([]core.CallRow, error) {
	inTrace := make(map[string]bool, len(list))
	for _, tr := range list {
		inTrace[tr.TraceID] = true
	}
	out := []core.CallRow{}
	f := core.CallFilter{Where: []core.Filter{{Key: "session_id", Op: core.FilterEq, Values: []string{id}}}, Limit: 500}
	for read := 0; read < sessionRowsRead; {
		rows, next, err := a.p.Store.ListCalls(ctx, project, f)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			if row.ParentSpanID == "" && !inTrace[row.TraceID] {
				if out = append(out, row); len(out) == sessionCallCap {
					return out, nil
				}
			}
		}
		read += len(rows)
		if next == "" {
			break
		}
		f.Cursor = next
	}
	return out, nil
}

// rootText answers a trace's root span text, each side cut to 2,000 characters: nil for a sensitive trace, a
// root with no text kept, and a capture that is not there or does not open. The text is a capture under the root
// span record's id, never its hex span id. It is never logged.
func (a *API) rootText(ctx context.Context, project string, tr core.TraceSummary) (input, output *string) {
	rd, ok := a.p.Capturer.(captureReader)
	if !ok || tr.Sensitive || tr.RootSpanID == "" {
		return nil, nil
	}
	spans, err := a.p.Store.TraceSpans(ctx, project, tr.TraceID)
	if err != nil {
		return nil, nil
	}
	for _, s := range spans {
		if s.SpanID != tr.RootSpanID {
			continue
		}
		if !s.HasText || s.Sensitive {
			return nil, nil
		}
		req, resp, _, err := rd.Read(ctx, project, s.ID)
		if err != nil {
			return nil, nil
		}
		return cutText(req), cutText(resp)
	}
	return nil, nil
}

// cutText is b as a string of at most 2,000 characters, or nil when b is empty.
func cutText(b []byte) *string {
	if len(b) == 0 {
		return nil
	}
	s := string(b)
	n := 0
	for i := range s {
		if n == sessionTextChars {
			s = s[:i]
			break
		}
		n++
	}
	return &s
}

// listUsers answers one page of users: GET /admin/v1/users, UserList.
func (a *API) listUsers(w http.ResponseWriter, r *http.Request) {
	f, ok := listFilter(w, r)
	if !ok {
		return
	}
	list, next, err := a.p.Store.ListUsers(r.Context(), principal(r).Project, f)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if list == nil {
		list = []core.UserSummary{}
	}
	writeJSON(w, http.StatusOK, struct {
		Users      []core.UserSummary `json:"users"`
		NextCursor string             `json:"next_cursor,omitempty"` // absent on the last page
	}{list, next})
}

// getUser answers one user with the sessions whose user it is, while it was active, at most 200:
// GET /admin/v1/users/{user_id}, UserDetail.
func (a *API) getUser(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("user_id")
	if len(id) > maxSessionID {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "user_id takes at most 256 bytes")
		return
	}
	ctx, project := r.Context(), principal(r).Project
	u, err := a.p.Store.GetUser(ctx, project, id)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	sessions, _, err := a.p.Store.ListSessions(ctx, project, core.ListFilter{
		Where: []core.Filter{{Key: "user", Op: core.FilterEq, Values: []string{id}}},
		Since: u.FirstAt, Until: u.LastAt.Add(time.Millisecond), Limit: userSessionCap})
	if errors.Is(err, core.ErrInvalid) {
		// This list's only refusal is the statement timeout, whose list message says to narrow a window or a filter
		// this route does not take.
		err = core.Errorf(core.ErrInvalid, "user %s took more than 15 seconds to read", id)
	}
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if sessions == nil {
		sessions = []core.SessionSummary{}
	}
	writeJSON(w, http.StatusOK, struct {
		User     *core.UserSummary     `json:"user"`
		Sessions []core.SessionSummary `json:"sessions"`
	}{u, sessions})
}

// listFilter reads since, until, limit and cursor as the trace list does; on a bad one it writes the 400 and
// answers false.
func listFilter(w http.ResponseWriter, r *http.Request) (core.ListFilter, bool) {
	q := r.URL.Query()
	bad := func(msg string) { writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg) }
	f := core.ListFilter{Cursor: q.Get("cursor")}
	for _, p := range []struct {
		name string
		dst  *time.Time
	}{{"since", &f.Since}, {"until", &f.Until}} {
		if v := q.Get(p.name); v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				bad(p.name + " must be an RFC 3339 time, like 2026-01-02T15:04:05Z")
				return f, false
			}
			*p.dst = t
		}
	}
	if !f.Since.IsZero() && !f.Until.IsZero() && !f.Since.Before(f.Until) {
		bad("since must be before until")
		return f, false
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 200 {
			bad("limit must be from 1 to 200")
			return f, false
		}
		f.Limit = n
	}
	return f, true
}
