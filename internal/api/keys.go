// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"net/http"
	"slices"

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

// createKey mints a key with one role. The key is answered this once; only its SHA-256 is stored.
func (a *API) createKey(w http.ResponseWriter, r *http.Request) {
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	var body struct {
		Name string        `json:"name"`
		Role core.Role4Key `json:"role"`
	}
	if err := readJSON(w, r, 64<<10, &body); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	if !core.ValidName(body.Name) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid",
			"a key name is 1-128 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit")
		return
	}
	if roleRank(body.Role) == 0 {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "role must be call, read, change or admin")
		return
	}
	p := principal(r)
	audit := core.Audit{Reason: reason, Actor: p.Name, ActorKind: p.Kind, OnBehalfOf: onBehalfOf}

	if dryRun {
		ch, err := a.keyDryRun(r, p.Project, body.Name, body.Role, true, audit)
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
	key := core.APIKey{ID: core.NewID(), Project: p.Project, Name: body.Name, Role: body.Role, Prefix: prefix}
	if _, err := a.p.Store.CreateKey(r.Context(), key, sha256Hex, audit); err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	stored, err := a.p.Store.FindKey(r.Context(), sha256Hex)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	a.p.Log.Info("key created", "project", p.Project, "name", body.Name, "role", body.Role)
	a.refresh(r, p.Project) // keys are served from memory: without it the new key answers 401 until the next poll
	writeJSON(w, http.StatusCreated, struct {
		Key    string       `json:"key"`
		APIKey *core.APIKey `json:"api_key"`
	}{plaintext, stored})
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
		ch, err := a.keyDryRun(r, p.Project, key.Name, key.Role, false, audit)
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
	a.refresh(r, p.Project) // drops the key from memory, so its next request on this process is 401
	writeJSON(w, http.StatusOK, revoked)
}

// keyDryRun is the change CreateKey (create) or RevokeKey would write, with ID 0, and refuses what they
// would refuse: a taken name (ErrExists) or the project's last live admin key (ErrConflict). It writes nothing.
func (a *API) keyDryRun(r *http.Request, project, name string, role core.Role4Key, create bool, audit core.Audit) (*core.Change, error) {
	keys, err := a.p.Store.ListKeys(r.Context(), project)
	if err != nil {
		return nil, err
	}
	nameRole, _ := json.Marshal(struct {
		Name string        `json:"name"`
		Role core.Role4Key `json:"role"`
	}{name, role})
	ch := &core.Change{Project: project, Kind: core.KindKey, Name: name, Version: 1,
		Reason: audit.Reason, Actor: audit.Actor, ActorKind: audit.ActorKind, OnBehalfOf: audit.OnBehalfOf,
		CreatedAt: a.p.Clock.Now()}
	if create {
		if slices.ContainsFunc(keys, func(k core.APIKey) bool { return k.Name == name }) {
			return nil, core.Errorf(core.ErrExists, "key %s already exists", name)
		}
		ch.After = nameRole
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
	ch.Before = nameRole
	return ch, nil
}
