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

// msgUserID is the message of a user id that is not one; msgSessionID is the session id's.
const msgUserID = "user_id must be at most 256 bytes of valid UTF-8, with no control characters"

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
	if !plainText(id, maxSessionID) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msgSessionID)
		return
	}
	ctx, project := r.Context(), principal(r).Project
	sum, list, err := a.p.Store.GetSession(ctx, project, id)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	calls, err := a.sessionCalls(ctx, project, id)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	out := make([]sessionTrace, len(list))
	for i, tr := range list {
		out[i].TraceSummary = tr
	}
	a.rootTexts(ctx, project, out[:min(len(out), sessionTextTraces)])
	writeJSON(w, http.StatusOK, struct {
		Session *core.SessionSummary `json:"session"`
		Traces  []sessionTrace       `json:"traces"`
		Calls   []core.CallRow       `json:"calls"`
	}{sum, out, calls})
}

// sessionCalls answers the session's rows outside traces, newest first: rows with its session id, no parent span,
// and a trace with no summary, the rule the session's totals count by. It keeps at most 500 and reads at most 2,000.
func (a *API) sessionCalls(ctx context.Context, project, id string) ([]core.CallRow, error) {
	out := []core.CallRow{}
	f := core.CallFilter{Where: []core.Filter{{Key: "session_id", Op: core.FilterEq, Values: []string{id}}}, Limit: 500}
	for read := 0; read < sessionRowsRead; {
		rows, next, err := a.p.Store.ListCalls(ctx, project, f)
		if errors.Is(err, core.ErrInvalid) {
			// As in getUser: this list's only refusal is the statement timeout, whose list message says to narrow a
			// window or a filter this route does not take.
			err = core.Errorf(core.ErrInvalid, "session %s took more than 15 seconds to read", id)
		}
		if err != nil {
			return nil, err
		}
		var ids []string
		for _, row := range rows {
			if row.ParentSpanID == "" {
				ids = append(ids, row.TraceID)
			}
		}
		summarized, err := a.p.Store.SummarizedTraces(ctx, project, ids)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			if row.ParentSpanID == "" && !summarized[row.TraceID] {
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

// rootTexts sets each trace's root span text, each side cut to 2,000 characters, reading only the root spans, in
// one read. It leaves nil for a sensitive trace, a root with no text kept, and a capture that is not there or does
// not open. The text is a capture under the root span record's id, never its hex span id. It is never logged.
func (a *API) rootTexts(ctx context.Context, project string, list []sessionTrace) {
	rd, ok := a.p.Capturer.(captureReader)
	if !ok {
		return
	}
	var keys [][2]string
	for _, tr := range list {
		if !tr.Sensitive && tr.RootSpanID != "" {
			keys = append(keys, [2]string{tr.TraceID, tr.RootSpanID})
		}
	}
	roots, err := a.p.Store.SpanRefs(ctx, project, keys)
	if err != nil {
		return
	}
	for i, tr := range list {
		s, ok := roots[[2]string{tr.TraceID, tr.RootSpanID}]
		if !ok || tr.Sensitive || !s.HasText || s.Sensitive {
			continue
		}
		req, resp, _, err := rd.Read(ctx, project, s.ID)
		if err != nil {
			continue
		}
		list[i].Input, list[i].Output = cutText(req), cutText(resp)
	}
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
	if !plainText(id, maxSessionID) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msgUserID)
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
