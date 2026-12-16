// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"net/http"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The tenant data delete: DELETE /admin/v1/tenants/{tenant}/data deletes everything one tenant owns, and
// DELETE /admin/v1/tenants/{tenant}/sessions/{session}/scores the scores of one of its sessions. Both need admin, take
// the reason and the dry run as every audited route does, and need a reason unless the run is dry. The store decides
// what is the tenant's (store/tenant_delete.go).

// tenantDeleteAnswer is the answer of a tenant data delete: what the store deleted, and the registry_reload warning when
// the reload after it failed.
type tenantDeleteAnswer struct {
	core.TenantDeleteResult
	Warnings []core.CheckResult `json:"warnings,omitempty"`
}

// tenantDeleteTarget reads the tenant of the path and the audit of the request, and writes the 400 itself when either
// is bad.
func tenantDeleteTarget(w http.ResponseWriter, r *http.Request) (tenant string, a core.Audit, dryRun, ok bool) {
	tenant = r.PathValue("tenant")
	if tenant == "" || !core.ValidTenant(tenant) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msgTenantPlain+", with no space at either end")
		return "", core.Audit{}, false, false
	}
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return "", core.Audit{}, false, false
	}
	p := principal(r)
	return tenant, core.Audit{Reason: reason, Actor: p.Name, ActorKind: p.Kind, OnBehalfOf: onBehalfOf}, dryRun, true
}

// deleteTenantData answers DELETE /admin/v1/tenants/{tenant}/data: deletes every row the tenant owns and answers the
// counts by kind. A real delete runs to its end even when the client goes away, so it never stops between batches
// for that; running it again finishes what an error left. Its first transaction deletes the tenant's keys, which
// every process's key check then reads as revoked; this process also drops them from memory, as a revoke does, even
// when a later batch fails, and reloads the registry, which holds the tenant's keys and picks.
func (a *API) deleteTenantData(w http.ResponseWriter, r *http.Request) {
	tenant, audit, dryRun, ok := tenantDeleteTarget(w, r)
	if !ok {
		return
	}
	project := principal(r).Project
	ctx := r.Context()
	if !dryRun {
		ctx = context.WithoutCancel(ctx)
	}
	res, err := a.p.Store.DeleteTenantData(ctx, project, tenant, dryRun, audit)
	if !dryRun && len(res.ForgottenKeys) > 0 {
		if snap, serr := a.p.Registry.Snapshot(project); serr == nil {
			gone := make(map[string]*core.TenantKey, len(res.ForgottenKeys))
			for _, id := range res.ForgottenKeys {
				gone[id] = nil
			}
			a.p.Registry.ForgetTenantKeys(snap, gone)
		}
	}
	if err != nil {
		if res.ChangeID != 0 {
			a.p.Log.Warn("tenant delete stopped part way; run it again to finish", "project", project, "tenant", tenant,
				"change", res.ChangeID, "err", err)
		}
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	ans := tenantDeleteAnswer{TenantDeleteResult: res}
	if !dryRun {
		if len(res.ForgottenKeys) > 0 || res.Counts.Picks > 0 {
			ans.Warnings = a.refresh(r, project)
		}
		a.p.Log.Info("tenant data deleted", "project", project, "tenant", tenant, "change", res.ChangeID,
			"calls", res.Counts.Calls, "traces", res.Counts.Traces, "scores", res.Counts.Scores)
	}
	writeJSON(w, http.StatusOK, ans)
}

// deleteSessionScores answers DELETE /admin/v1/tenants/{tenant}/sessions/{session}/scores: deletes the scores of one of
// the tenant's sessions and answers the count.
func (a *API) deleteSessionScores(w http.ResponseWriter, r *http.Request) {
	tenant, audit, dryRun, ok := tenantDeleteTarget(w, r)
	if !ok {
		return
	}
	session := r.PathValue("session")
	if session == "" || !plainText(session, maxSessionID) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "session must be 1 to 256 bytes of valid UTF-8, with no control characters")
		return
	}
	res, err := a.p.Store.DeleteSessionScores(r.Context(), principal(r).Project, tenant, session, dryRun, audit)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
