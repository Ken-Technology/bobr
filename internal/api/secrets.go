// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/secretbox"
)

// putSecret stores a secret, sealed: a vendor key or the change webhook's signing secret. It is never readable back
// through the API. It answers the vendors that send it as their key, and warns when a vendor of its name sends none.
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
	// adapters: each vendor whose key_ref is this secret checks the value for its auth mode, from a snapshot
	// loaded fresh so a vendor written a moment ago counts. A JSON mode stores it compact, so a pretty-printed
	// file passes the control-character check below. The value never goes in a message.
	snap, err := a.p.Store.LoadSnapshot(r.Context(), principal(r).Project)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	value, vendors, err := secretValue(snap.Vendors, name, body.Value)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	body.Value = value
	answer := putSecretAnswer{Vendors: vendors, Warning: keyRefWarning(snap.Vendors, name, vendors)}
	p := principal(r)
	audit := core.Audit{Reason: reason, Actor: p.Name, ActorKind: p.Kind, OnBehalfOf: onBehalfOf}

	if dryRun {
		if answer.Change, err = a.secretDryRun(r, p.Project, name, audit); err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		writeJSON(w, http.StatusOK, answer)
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
	answer.Warnings = a.refresh(r, p.Project)
	writeJSON(w, http.StatusOK, answer)
}

// secretValue is value as secret stores it, and the vendors whose key_ref is secret, sorted ([] when none).
// Each of those vendors checks the value for its auth mode; a JSON mode stores it compact, so a pretty-printed
// file passes the control-character rule. A key goes into a request header: a control character in it, such
// as a line break, would let it add headers of its own, so it is refused. The value never goes in a message.
func secretValue(vendors map[string]core.VendorSpec, secret, value string) (string, []string, error) {
	v := []byte(value)
	users := []string{}
	for _, vendor := range slices.Sorted(maps.Keys(vendors)) {
		if spec := vendors[vendor]; spec.KeyRef == secret {
			var err error
			if v, err = core.CheckSecret(spec, v); err != nil {
				return "", nil, errors.New("vendor " + vendor + ": " + err.Error())
			}
			users = append(users, vendor)
		}
	}
	if strings.ContainsFunc(string(v), func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return "", nil, errors.New("value must not hold control characters, such as a line break at its end")
	}
	return string(v), users, nil
}

// putSecretAnswer is the answer of a secret write: the vendors whose key_ref names the secret, a warning when a
// vendor of the secret's name reads no key or another one, on a dry run the change the write would make, and
// registry_reload in warnings when the reload after the write failed.
type putSecretAnswer struct {
	Change   *core.Change       `json:"change,omitempty"`
	Vendors  []string           `json:"vendors"`
	Warning  string             `json:"warning,omitempty"`
	Warnings []core.CheckResult `json:"warnings,omitempty"`
}

// keyRefWarning is the warning of a write of secret name that no vendor's key_ref names (users is empty) while a
// vendor of that name exists: its key_ref is empty, so it sends no key, or names another secret. "" otherwise.
func keyRefWarning(vendors map[string]core.VendorSpec, name string, users []string) string {
	spec, ok := vendors[name]
	switch {
	case len(users) > 0 || !ok:
		return ""
	case spec.KeyRef == "":
		return "vendor " + name + " has no key_ref, so it sends no key: set its key_ref to " + name + " to send this secret"
	default:
		return "vendor " + name + " sends secret " + spec.KeyRef + " as its key, not " + name + ": set its key_ref to " + name + " to send this secret"
	}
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
	var warnings []core.CheckResult
	if !dryRun {
		a.p.Log.Info("secret deleted", "project", p.Project, "secret", name)
		warnings = a.refresh(r, p.Project)
	}
	writeJSON(w, http.StatusOK, struct {
		Change   *core.Change       `json:"change"`
		Warnings []core.CheckResult `json:"warnings,omitempty"`
	}{ch, warnings})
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
	users, err := a.p.Store.SecretUsers(r.Context(), project, name)
	if err != nil {
		return nil, err
	}
	if len(users) > 0 {
		return nil, core.Errorf(core.ErrConflict, "secret %s is still used by %s", name, strings.Join(users, ", "))
	}
	return ch, nil
}
