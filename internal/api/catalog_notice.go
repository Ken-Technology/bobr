// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"strconv"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// listNotices answers one page of the project's notices, newest first: GET /admin/v1/notices. The cursor is the id
// of the last notice of the previous page.
func (a *API) listNotices(w http.ResponseWriter, r *http.Request) {
	if a.catalogService(w, r) == nil {
		return
	}
	q := r.URL.Query()
	nq := core.NoticeQuery{Project: principal(r).Project, Type: q.Get("type"), Limit: 50}
	if v := q.Get("since"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "since must be an RFC 3339 time, like 2026-01-02T15:04:05Z")
			return
		}
		nq.Since = t
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 500 {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "limit must be a number from 1 to 500")
			return
		}
		nq.Limit = n
	}
	if v := q.Get("cursor"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "cursor is not valid")
			return
		}
		nq.BeforeID = n
	}
	notices, err := a.p.Store.ListNotices(r.Context(), nq)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if notices == nil {
		notices = []core.Notice{}
	}
	next := ""
	if len(notices) == nq.Limit {
		next = strconv.FormatInt(notices[len(notices)-1].ID, 10)
	}
	writeJSON(w, http.StatusOK, struct {
		Notices    []core.Notice `json:"notices"`
		NextCursor string        `json:"next_cursor"`
	}{notices, next})
}

// getNotice answers one notice of the project and its delivery: GET /admin/v1/notices/{id}.
func (a *API) getNotice(w http.ResponseWriter, r *http.Request) {
	if a.catalogService(w, r) == nil {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "id must be a positive integer")
		return
	}
	n, err := a.p.Store.GetNotice(r.Context(), principal(r).Project, id)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, n)
}
