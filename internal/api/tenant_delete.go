// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"net/http"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The tenant data delete: DELETE /admin/v1/tenants/{tenant}/data deletes everything one tenant owns, and
// DELETE /admin/v1/tenants/{tenant}/sessions/{session}/scores the scores of one of its sessions. Both are open to call
// and need admin or the tenant_data grant (tenantDataDeleter), so a backend never needs an admin key; a key bound to a
// tenant reaches neither, as neither is in tenantBoundPatterns. Both take the reason and the dry run as every audited
// route does, and need a reason unless the run is dry. The store decides what is the tenant's (store/tenant_delete.go).

const msgTenantDataDeleter = "deleting a tenant's data needs the admin role or the tenant_data grant"

// tenantDataDeleter answers whether p may delete tenant's data or its sessions' scores, and if not, the 403 message:
// admin, or the tenant_data grant, and never for a tenant other than the one p's key is bound to. checkRole already
// refuses a bound key on both routes; a bound key cannot carry the grant either (keyBindingProblem).
func tenantDataDeleter(p core.Principal, tenant string) (bool, string) {
	if !tenantAllowed(p, tenant) {
		return false, errTenantBound.Error()
	}
	if p.Role != core.RoleAdmin && !core.HasGrant(p, core.GrantTenantData) {
		return false, msgTenantDataDeleter
	}
	return true, ""
}

// tenantDeleteAnswer is the answer of a tenant data delete: what the store deleted, and the registry_reload warning when
// the reload after it failed.
type tenantDeleteAnswer struct {
	core.TenantDeleteResult
	Warnings []core.CheckResult `json:"warnings,omitempty"`
}

// tenantDeleteTarget checks the caller's right to delete the tenant's data, then reads the tenant of the path and the
// audit of the request, and writes the 403 or the 400 itself.
func tenantDeleteTarget(w http.ResponseWriter, r *http.Request) (tenant string, a core.Audit, dryRun, ok bool) {
	p := principal(r)
	tenant = r.PathValue("tenant")
	if allowed, msg := tenantDataDeleter(p, tenant); !allowed {
		writeError(w, FormatAdmin, http.StatusForbidden, "forbidden", msg)
		return "", core.Audit{}, false, false
	}
	if tenant == "" || !core.ValidTenant(tenant) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msgTenantPlain+", with no space at either end")
		return "", core.Audit{}, false, false
	}
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return "", core.Audit{}, false, false
	}
	return tenant, core.Audit{Reason: reason, Actor: p.Name, ActorKind: p.Kind, OnBehalfOf: onBehalfOf}, dryRun, true
}

// msgTenantKeep is the 400 of a keep the tenant data delete does not take.
const msgTenantKeep = "keep must be usage, given once: keep=usage keeps the tenant's ledger rows as usage records"

// tenantKeep reads the keep query parameter of a tenant data delete: "" when the request sends none, else it must be
// sent once, as core.TenantKeepUsage.
func tenantKeep(r *http.Request) (string, bool) {
	vals, sent := r.URL.Query()["keep"]
	if !sent {
		return "", true
	}
	if len(vals) != 1 || vals[0] != core.TenantKeepUsage {
		return "", false
	}
	return vals[0], true
}

// deleteTenantData answers DELETE /admin/v1/tenants/{tenant}/data: deletes every row the tenant owns and answers the
// counts by kind, and on a real run whether its last step found anything of the tenant left. With keep=usage the
// tenant's ledger rows stay as usage records with their content cleared, and the answer says "keep": "usage". A real
// delete runs to its end even when the client goes away, so it never stops between batches for that; running it again
// finishes what an error left. Its first transaction deletes the tenant's keys, which every process's key check then
// reads as revoked; this process also drops them from memory, as a revoke does, even when a later batch fails, and
// reloads the registry, which holds the tenant's keys and picks.
func (a *API) deleteTenantData(w http.ResponseWriter, r *http.Request) {
	tenant, audit, dryRun, ok := tenantDeleteTarget(w, r)
	if !ok {
		return
	}
	keep, ok := tenantKeep(r)
	if !ok {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msgTenantKeep)
		return
	}
	project := principal(r).Project
	ctx := r.Context()
	if !dryRun {
		ctx = context.WithoutCancel(ctx)
	}
	res, err := a.p.Store.DeleteTenantData(ctx, project, tenant, keep, dryRun, audit)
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
		a.p.Log.Info("tenant data deleted", "project", project, "tenant", tenant, "keep", keep, "change", res.ChangeID,
			"calls", res.Counts.Calls, "usage_kept", res.Counts.UsageKept, "traces", res.Counts.Traces, "scores", res.Counts.Scores,
			"complete", *res.Complete)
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
