// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/secretbox"
)

// putSecret stores a secret, sealed: a vendor key or the change webhook's signing secret. It is never readable back
// through the API.
func (a *API) putSecret(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !core.ValidName(name) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid",
			"a secret name is 1-128 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit")
		return
	}
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	var body struct {
		Value string `json:"value"`
	}
	if err := readJSON(w, r, 64<<10, &body); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	if body.Value == "" {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "value is required")
		return
	}
	// A key goes into a request header: a line break in it would let it add headers of its own.
	if strings.ContainsFunc(body.Value, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "value must not hold control characters, such as a line break at its end")
		return
	}
	p := principal(r)
	audit := core.Audit{Reason: reason, Actor: p.Name, ActorKind: p.Kind, OnBehalfOf: onBehalfOf}

	if dryRun {
		ch, err := a.secretDryRun(r, p.Project, name, audit)
		if err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		writeJSON(w, http.StatusOK, struct {
			Change *core.Change `json:"change"`
		}{ch})
		return
	}

	sealed, err := a.p.Box.Seal([]byte(body.Value), secretbox.SecretAAD(p.Project, name))
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if _, err := a.p.Store.PutSecret(r.Context(), p.Project, name, sealed, audit); err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	a.p.Log.Info("secret stored", "project", p.Project, "secret", name)
	a.refresh(r, p.Project)
	w.WriteHeader(http.StatusNoContent)
}

// secretDryRun is the change PutSecret would write, with ID 0. It writes nothing.
func (a *API) secretDryRun(r *http.Request, project, name string, audit core.Audit) (*core.Change, error) {
	nameOnly, _ := json.Marshal(struct {
		Name string `json:"name"`
	}{name})
	ch := &core.Change{Project: project, Kind: core.KindSecret, Name: name, Version: 1, After: nameOnly,
		Reason: audit.Reason, Actor: audit.Actor, ActorKind: audit.ActorKind, OnBehalfOf: audit.OnBehalfOf,
		CreatedAt: a.p.Clock.Now()}
	prev, err := a.p.Store.ListChanges(r.Context(), project, core.KindSecret, name, 0, 1)
	if err != nil {
		return nil, err
	}
	if len(prev) > 0 {
		ch.Version = prev[0].Version + 1
	}
	switch _, err := a.p.Store.GetSecret(r.Context(), project, name); {
	case err == nil:
		ch.Before = nameOnly
	case !errors.Is(err, core.ErrNotFound):
		return nil, err
	}
	return ch, nil
}

// listSecrets answers the project's secrets: names and times, never a value.
func (a *API) listSecrets(w http.ResponseWriter, r *http.Request) {
	secrets, err := a.p.Store.ListSecrets(r.Context(), principal(r).Project)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Secrets []core.SecretInfo `json:"secrets"`
	}{secrets})
}

// deleteSecret deletes a secret that nothing uses, and answers its change.
func (a *API) deleteSecret(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	p := principal(r)
	audit := core.Audit{Reason: reason, Actor: p.Name, ActorKind: p.Kind, OnBehalfOf: onBehalfOf}
	var ch *core.Change
	if dryRun {
		ch, err = a.secretDeleteDryRun(r, p.Project, name, audit)
	} else {
		ch, err = a.p.Store.DeleteSecret(r.Context(), p.Project, name, audit)
	}
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if !dryRun {
		a.p.Log.Info("secret deleted", "project", p.Project, "secret", name)
		a.refresh(r, p.Project)
	}
	writeJSON(w, http.StatusOK, struct {
		Change *core.Change `json:"change"`
	}{ch})
}

// secretDeleteDryRun is the change DeleteSecret would write, with ID 0, and refuses what it would refuse: a secret
// that does not exist (ErrNotFound) or one a vendor or the settings name (ErrConflict). It writes nothing.
func (a *API) secretDeleteDryRun(r *http.Request, project, name string, audit core.Audit) (*core.Change, error) {
	ch, err := a.secretDryRun(r, project, name, audit)
	if err != nil {
		return nil, err
	}
	if ch.Before == nil {
		return nil, core.Errorf(core.ErrNotFound, "secret %s does not exist", name)
	}
	ch.After = nil
	var users []string
	vendors, err := a.p.Store.ListObjects(r.Context(), project, core.KindVendor)
	if err != nil {
		return nil, err
	}
	for _, o := range vendors {
		var v core.VendorSpec
		if json.Unmarshal(o.Spec, &v) == nil && v.KeyRef == name {
			users = append(users, "vendor "+o.Name+" (key_ref)")
		}
	}
	switch settings, err := a.p.Store.GetObject(r.Context(), project, core.KindSettings, "project"); {
	case errors.Is(err, core.ErrNotFound):
	case err != nil:
		return nil, err
	default:
		var v core.SettingsSpec
		if json.Unmarshal(settings.Spec, &v) == nil && v.WebhookSecretRef == name {
			users = append(users, "settings project (webhook_secret_ref)")
		}
	}
	if len(users) > 0 {
		return nil, core.Errorf(core.ErrConflict, "secret %s is still used by %s", name, strings.Join(users, ", "))
	}
	return ch, nil
}
