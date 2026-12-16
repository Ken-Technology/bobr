// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"fmt"
	"net/http"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// cacheStats serves GET /admin/v1/cache/stats: the response cache's numbers per operation over a window of
// call start times (the service's default when since or until is left out). Not built while CacheAdmin is nil.
func (a *API) cacheStats(w http.ResponseWriter, r *http.Request) {
	if a.p.CacheAdmin == nil {
		a.notBuilt(w, r)
		return
	}
	q := r.URL.Query()
	in := core.CacheStatsInput{Project: principal(r).Project, Operation: q.Get("operation")}
	if in.Operation != "" && !core.ValidName(in.Operation) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid",
			"operation must be an operation name: 1-128 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit")
		return
	}
	for _, p := range []struct {
		name string
		dst  *time.Time
	}{{"since", &in.Since}, {"until", &in.Until}} {
		if v := q.Get(p.name); v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", p.name+" must be an RFC 3339 time, like 2026-01-02T15:04:05Z")
				return
			}
			*p.dst = t
		}
	}
	if !in.Since.IsZero() && !in.Until.IsZero() && !in.Until.After(in.Since) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "until must be after since")
		return
	}
	stats, err := a.p.CacheAdmin.Stats(r.Context(), in)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, stats)
}

// cachePurge serves POST /admin/v1/cache/purge: it deletes the entries of one operation, one tenant or the
// whole project, or with dry_run=true counts them, and answers {deleted, change_id}. It takes an optional
// note in X-Bobr-Reason.
// Not built while CacheAdmin is nil.
func (a *API) cachePurge(w http.ResponseWriter, r *http.Request) {
	if a.p.CacheAdmin == nil {
		a.notBuilt(w, r)
		return
	}
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	var f core.CachePurgeFilter
	if err := readJSON(w, r, 4<<10, &f); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	if !plainText(f.Tenant, maxCallField) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid",
			fmt.Sprintf("tenant must be at most %d bytes of valid UTF-8, with no control characters", maxCallField))
		return
	}
	p := principal(r)
	res, err := a.p.CacheAdmin.Purge(r.Context(), core.CachePurgeInput{Project: p.Project, Filter: f, DryRun: dryRun,
		Audit: core.Audit{Reason: reason, Actor: p.Name, ActorKind: p.Kind, OnBehalfOf: onBehalfOf}})
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if !dryRun {
		a.p.Log.Info("response cache purged", "project", p.Project, "deleted", res.Deleted, "change", res.ChangeID)
	}
	writeJSON(w, http.StatusOK, res)
}
