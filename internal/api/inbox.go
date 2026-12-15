// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"strconv"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/inbox"
)

// listInbox answers one page of the project's inbox: GET /admin/v1/inbox. The service checks state, kind and cursor.
func (a *API) listInbox(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	lq := inbox.ListQuery{State: q.Get("state"), Kinds: q["kind"], Cursor: q.Get("cursor")}
	if v := q.Get("since"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "since must be an RFC 3339 time, like 2026-01-02T15:04:05Z")
			return
		}
		lq.Since = t
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 500 {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "limit must be a number from 1 to 500")
			return
		}
		lq.Limit = n
	}
	page, err := a.Inbox().List(r.Context(), principal(r).Project, lq)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

// dismissInbox dismisses inbox items, or with undo restores them, all or none: POST /admin/v1/inbox/dismiss. A
// dismissal changes no config, so it takes no X-Bobr-Reason and writes no change row.
func (a *API) dismissInbox(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IDs  []string `json:"ids"`
		Undo bool     `json:"undo"`
	}
	if err := readJSON(w, r, 64<<10, &in); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	if len(in.IDs) == 0 || len(in.IDs) > 200 {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "ids must list 1 to 200 item ids")
		return
	}
	p := principal(r)
	items, err := a.Inbox().Dismiss(r.Context(), p.Project, in.IDs, in.Undo, p.Name)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Items []core.InboxItem `json:"items"`
	}{items})
}
