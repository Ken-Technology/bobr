// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// listKeys answers every key of the caller's project, revoked ones included, oldest first.
// core.APIKey holds neither the key nor its hash.
func (a *API) listKeys(w http.ResponseWriter, r *http.Request) {
	keys, err := a.p.Store.ListKeys(r.Context(), principal(r).Project)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, keys)
}

// createKey mints a key with one role, its client when one is given, and on a call or change key a tenant it is
// bound to and grants. The key is answered this once; only its SHA-256 is stored.
func (a *API) createKey(w http.ResponseWriter, r *http.Request) {
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	var body struct {
		Name   string        `json:"name"`
		Role   core.Role4Key `json:"role"`
		Client string        `json:"client"`
		Tenant string        `json:"tenant"`
		Grants []string      `json:"grants"`
	}
	if err := readJSON(w, r, 64<<10, &body); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	if !core.ValidName(body.Name) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", core.KeyNameRule)
		return
	}
	if core.OwnCaller(body.Name) {
		a.writeStoreError(w, FormatAdmin, core.OwnCallerError(body.Name))
		return
	}
	if roleRank(body.Role) == 0 {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "role must be call, read, change or admin")
		return
	}
	if !core.ValidKeyClient(body.Client) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", core.KeyClientRule)
		return
	}
	if msg := keyBindingProblem(body.Role, body.Tenant, body.Grants); msg != "" {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg)
		return
	}
	p := principal(r)
	audit := core.Audit{Reason: reason, Actor: p.Name, ActorKind: p.Kind, OnBehalfOf: onBehalfOf}

	if dryRun {
		ch, err := a.keyDryRun(r, p.Project, core.APIKey{Name: body.Name, Role: body.Role, Client: body.Client, Tenant: body.Tenant, Grants: body.Grants}, true, audit)
		if err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		writeJSON(w, http.StatusOK, struct {
			Change *core.Change `json:"change"`
		}{ch})
		return
	}

	plaintext, prefix, sha256Hex, err := newKey()
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	key := core.APIKey{ID: core.NewID(), Project: p.Project, Name: body.Name, Role: body.Role, Prefix: prefix,
		Client: body.Client, Tenant: body.Tenant, Grants: body.Grants}
	ch, err := a.p.Store.CreateKey(r.Context(), key, sha256Hex, audit)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	// The key is stored, so it is answered even when reading it back fails: a 500 would lose the only copy.
	// Its created_at is then its change row's, written in the same transaction.
	stored, err := a.p.Store.FindKey(r.Context(), sha256Hex)
	if err != nil {
		a.p.Log.Warn("key created, but reading it back failed", "project", p.Project, "name", body.Name, "err", err)
		key.CreatedAt = ch.CreatedAt
		stored = &key
	}
	attrs := []any{"project", p.Project, "name", body.Name, "role", body.Role}
	if body.Client != "" {
		attrs = append(attrs, "client", body.Client)
	}
	if body.Tenant != "" {
		attrs = append(attrs, "tenant", body.Tenant)
	}
	if len(body.Grants) > 0 {
		attrs = append(attrs, "grants", strings.Join(body.Grants, ","))
	}
	a.p.Log.Info("key created", attrs...)
	warnings := a.refresh(r, p.Project) // keys are served from memory: without it the new key answers 401 until the next poll
	writeJSON(w, http.StatusCreated, struct {
		Key      string             `json:"key"`
		APIKey   *core.APIKey       `json:"api_key"`
		Warnings []core.CheckResult `json:"warnings,omitempty"`
	}{plaintext, stored, warnings})
}

// revokeKey revokes a key of the caller's project. The store refuses the project's last live admin key.
func (a *API) revokeKey(w http.ResponseWriter, r *http.Request) {
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	p := principal(r)
	id := r.PathValue("id")
	keys, err := a.p.Store.ListKeys(r.Context(), p.Project)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	i := slices.IndexFunc(keys, func(k core.APIKey) bool { return k.ID == id })
	if i < 0 {
		writeError(w, FormatAdmin, http.StatusNotFound, "not_found", "key "+id+" does not exist")
		return
	}
	key := keys[i]
	if key.RevokedAt != nil {
		writeJSON(w, http.StatusOK, key)
		return
	}
	audit := core.Audit{Reason: reason, Actor: p.Name, ActorKind: p.Kind, OnBehalfOf: onBehalfOf}

	if dryRun {
		ch, err := a.keyDryRun(r, p.Project, key, false, audit)
		if err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		writeJSON(w, http.StatusOK, struct {
			Change *core.Change `json:"change"`
		}{ch})
		return
	}

	revoked, _, err := a.p.Store.RevokeKey(r.Context(), p.Project, id, audit)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	a.p.Log.Info("key revoked", "project", p.Project, "name", key.Name, "role", key.Role)
	// Every process's key check asks the database, so the key is refused everywhere already; the refresh drops it
	// from this process's memory too, which a request falls back on while the database does not answer.
	warnings := a.refresh(r, p.Project)
	writeJSON(w, http.StatusOK, struct {
		*core.APIKey
		Warnings []core.CheckResult `json:"warnings,omitempty"`
	}{revoked, warnings})
}

// keyBindingProblem is the message refusing a tenant or grants a key of role may not carry, or "": the tenant must
// be one a call can carry (core.ValidTenant), each grant one core.ValidGrant knows, given once, only call and change
// keys carry either, and a key bound to a tenant never carries tenant_data. The store's CreateKey checks the same
// rules with the same messages.
func keyBindingProblem(role core.Role4Key, tenant string, grants []string) string {
	if !core.ValidTenant(tenant) {
		return "tenant must be at most 256 bytes of plain text, with no space at either end"
	}
	for i, g := range grants {
		if !core.ValidGrant(g) {
			return fmt.Sprintf("grant must be tenant_keys, tenant_data, budget-limits:<budget>, rate-limits:<rate limit> or prompts:<prompt or prefix/>, not %q", g)
		}
		if slices.Contains(grants[:i], g) {
			return fmt.Sprintf("grant %s is given twice", g)
		}
	}
	if (tenant != "" || len(grants) > 0) && role != core.RoleCall && role != core.RoleChange {
		return "tenant and grants are allowed only on call and change keys"
	}
	if tenant != "" && slices.Contains(grants, core.GrantTenantData) {
		return "a key bound to a tenant cannot carry tenant_data"
	}
	return ""
}

// keyDryRun is the change CreateKey (create) or RevokeKey would write for key, with ID 0, and refuses what they
// would refuse: a taken name (ErrExists) or the project's last live admin key (ErrConflict). It writes nothing.
// The change holds the key's name and role, and its client, tenant and grants when it has them, as the store writes
// it.
func (a *API) keyDryRun(r *http.Request, project string, key core.APIKey, create bool, audit core.Audit) (*core.Change, error) {
	keys, err := a.p.Store.ListKeys(r.Context(), project)
	if err != nil {
		return nil, err
	}
	name, role := key.Name, key.Role
	keyFields, _ := json.Marshal(struct {
		Name   string        `json:"name"`
		Role   core.Role4Key `json:"role"`
		Client string        `json:"client,omitempty"`
		Tenant string        `json:"tenant,omitempty"`
		Grants []string      `json:"grants,omitempty"`
	}{name, role, key.Client, key.Tenant, key.Grants})
	ch := &core.Change{Project: project, Kind: core.KindKey, Name: name, Version: 1,
		Reason: audit.Reason, Actor: audit.Actor, ActorKind: audit.ActorKind, OnBehalfOf: audit.OnBehalfOf,
		CreatedAt: a.p.Clock.Now()}
	if create {
		if slices.ContainsFunc(keys, func(k core.APIKey) bool { return k.Name == name }) {
			return nil, core.Errorf(core.ErrExists, "key %s already exists", name)
		}
		// The store refuses a renamed key's former name; this process's snapshot holds the former names.
		if snap, err := a.p.Registry.Snapshot(project); err == nil {
			if cur, renamed := snap.FormerNames.Current(core.KindKey, name); renamed {
				return nil, core.FormerKeyNameError(name, cur)
			}
		}
		ch.After = keyFields
		return ch, nil
	}
	otherAdmin := slices.ContainsFunc(keys, func(k core.APIKey) bool {
		return k.Name != name && k.Role == core.RoleAdmin && k.RevokedAt == nil
	})
	if role == core.RoleAdmin && !otherAdmin {
		return nil, core.Errorf(core.ErrConflict, "this is the project's last admin key")
	}
	prev, err := a.p.Store.ListChanges(r.Context(), project, core.KindKey, name, 0, 1)
	if err != nil {
		return nil, err
	}
	if len(prev) > 0 {
		ch.Version = prev[0].Version + 1
	}
	ch.Before = keyFields
	return ch, nil
}
