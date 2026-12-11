// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Reading the prompt archive. These routes read prompt_archive only; nothing on the call path does.

// A page of versions holds at most promptArchiveVersionsMax of them and at most pageBytes of JSON beyond its first:
// the count alone does not bound it, since a version's spec and meta come from an import line of up to 1 MiB and
// writeJSON writes each '<', '>' or '&' in them as six bytes, so one version can answer about 6 MB. The store stops
// reading at promptArchiveMaxStored bytes of spec and meta as stored, which bounds what a read holds in memory;
// Postgres writes jsonb with a space after each ',' and ':', at most half again its JSON, so that cap never cuts a
// page shorter than pageBytes would.
const (
	promptArchiveListMax     = 500                                        // prompts per page of the list
	promptArchiveVersionsMax = 100                                        // versions per page, at most
	promptArchiveMaxStored   = 2 * pageBytes                              // bytes of spec and meta, as stored, a read holds
	promptArchiveNameBytes   = "abcdefghijklmnopqrstuvwxyz0123456789._-/" // the bytes of a prompt name, so of a prefix
)

// listPromptArchive is GET /admin/v1/prompts/archive: archived prompts, one per (tenant, name), by tenant and then
// name in byte order, a page at a time, with how many prompts and tenants the filter matches.
func (a *API) listPromptArchive(w http.ResponseWriter, r *http.Request) {
	bad := func(msg string) { writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg) }
	q := r.URL.Query()
	f := core.PromptArchiveFilter{Tenant: q.Get("tenant"), ByTenant: q.Has("tenant"), Prefix: q.Get("prefix")}
	limit, ok := queryLimit(q.Get("limit"), promptArchiveListMax)
	switch {
	case !ok:
		bad("limit must be a number from 1 to 500")
		return
	case !core.ValidTenant(f.Tenant):
		bad("tenant must be at most 256 bytes of plain text, with no space at either end")
		return
	case len(f.Prefix) > 256 || strings.Trim(f.Prefix, promptArchiveNameBytes) != "":
		bad("prefix must be at most 256 bytes of a-z, 0-9, '.', '_', '-' and '/'")
		return
	}
	if limit == 0 {
		limit = 50
	}
	if c := q.Get("cursor"); c != "" {
		key, ok := promptArchiveDecodeCursor(c)
		if !ok {
			bad("cursor is not one this route gave")
			return
		}
		f.After = &key
	}
	ctx, project := r.Context(), principal(r).Project
	count, err := a.p.Store.CountPromptArchive(ctx, project, f)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	f.Limit = limit + 1 // one more than the page tells whether another follows
	page, err := a.p.Store.ListPromptArchive(ctx, project, f)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	next := ""
	if len(page) > limit {
		page = page[:limit]
		next = promptArchiveCursor(page[limit-1].Tenant, page[limit-1].Name)
	}
	writeJSON(w, http.StatusOK, struct {
		Prompts    []core.ArchivedPromptSummary `json:"prompts"`
		Total      int64                        `json:"total"`
		Tenants    int64                        `json:"tenants"`
		NextCursor string                       `json:"next_cursor,omitempty"`
	}{page, count.Prompts, count.Tenants, next})
}

// listArchivedPromptVersions is GET /admin/v1/prompts/archive/{name}/versions: one archived prompt's versions, oldest
// first, a page at a time of at most limit versions and 16 MiB; tenant picks whose prompt (none by default). The MCP
// tool prompt_history runs this route in-process, so the same caps bound its answer.
func (a *API) listArchivedPromptVersions(w http.ResponseWriter, r *http.Request) {
	bad := func(msg string) { writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg) }
	name, err := promptName(r)
	if err != nil {
		bad(err.Error())
		return
	}
	q := r.URL.Query()
	tenant := q.Get("tenant")
	limit, ok := queryLimit(q.Get("limit"), promptArchiveVersionsMax)
	switch {
	case !core.ValidTenant(tenant):
		bad("tenant must be at most 256 bytes of plain text, with no space at either end")
		return
	case !ok:
		bad("limit must be a number from 1 to 100")
		return
	}
	if limit == 0 {
		limit = 50
	}
	var after int64
	if v := q.Get("after"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 {
			bad("after must be a version, a whole number above 0")
			return
		}
		after = n
	}
	vs, cut, err := a.p.Store.ListArchivedPromptVersions(r.Context(), principal(r).Project, tenant, name, after, limit+1,
		promptArchiveMaxStored)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if len(vs) == 0 && after == 0 {
		msg := "the archive holds no prompt " + name
		if tenant != "" {
			msg += " of tenant " + tenant
		}
		writeError(w, FormatAdmin, http.StatusNotFound, "not_found", msg)
		return
	}
	// The page stops at limit versions, at pageBytes of JSON or where the store stopped reading, whichever comes first;
	// either way the last version it keeps is where the next page starts.
	var next int64
	if n := fitPage(vs[:min(len(vs), limit)], pageBytes); n < len(vs) || cut {
		vs = vs[:n]
		next = vs[n-1].Version
	}
	writeJSON(w, http.StatusOK, struct {
		Tenant    string                       `json:"tenant"`
		Name      string                       `json:"name"`
		Versions  []core.ArchivedPromptVersion `json:"versions"`
		NextAfter int64                        `json:"next_after,omitempty"`
	}{tenant, name, vs, next})
}

// promptArchiveCursor is the cursor after (tenant, name): base64url of the JSON array [tenant, name].
func promptArchiveCursor(tenant, name string) string {
	b, _ := json.Marshal([2]string{tenant, name})
	return base64.RawURLEncoding.EncodeToString(b)
}

// promptArchiveDecodeCursor reads a cursor promptArchiveCursor wrote; a tenant or name no import could store is refused.
func promptArchiveDecodeCursor(c string) (core.PromptArchiveKey, bool) {
	var k [2]string
	b, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil || json.Unmarshal(b, &k) != nil || !core.ValidTenant(k[0]) || !core.ValidPromptName(k[1]) {
		return core.PromptArchiveKey{}, false
	}
	return core.PromptArchiveKey{Tenant: k[0], Name: k[1]}, true
}
