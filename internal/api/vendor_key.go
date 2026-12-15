// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/secretbox"
)

// vendorKeyAnswer is the answer of POST /admin/v1/vendors/{name}/key: the change of the vendor's key secret
// (ID 0 on a dry run), whether the vendor took the key, the other vendors whose key_ref names the same secret,
// which send the new key too, and registry_reload in warnings when the reload after the write failed. It never
// holds the key.
type vendorKeyAnswer struct {
	Change     *core.Change       `json:"change"`
	Checked    bool               `json:"checked"`
	AlsoUsedBy []string           `json:"also_used_by"`
	Warnings   []core.CheckResult `json:"warnings,omitempty"`
}

// rotateVendorKey stores a new key for one vendor, in the secret its key_ref names. Unless the body says
// "check": false, it first lists the vendor's models with the new key (on a dry run too), and a vendor that
// refuses it, or cannot be reached, stores nothing. A vendor bobr cannot list is stored with checked false.
// The key never goes in an answer, a log line or the change row.
func (a *API) rotateVendorKey(w http.ResponseWriter, r *http.Request) {
	vendor := r.PathValue("name")
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	var body struct {
		Value string `json:"value"`
		Check *bool  `json:"check"`
	}
	if err := readJSON(w, r, 64<<10, &body); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	if body.Value == "" {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "value is required")
		return
	}
	p := principal(r)
	snap, err := a.p.Store.LoadSnapshot(r.Context(), p.Project)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	spec, ok := snap.Vendors[vendor]
	if !ok {
		writeError(w, FormatAdmin, http.StatusNotFound, "not_found", "vendor "+vendor+" does not exist")
		return
	}
	secret := spec.KeyRef
	if secret == "" {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "vendor "+vendor+
			" has no key_ref: set one first, like bobr set vendor "+vendor+` --patch '{"key_ref":"`+vendor+`"}'`)
		return
	}
	value, users, err := secretValue(snap.Vendors, secret, body.Value)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	// users is a fresh slice secretValue made, so removing the vendor from it in place is safe.
	answer := vendorKeyAnswer{AlsoUsedBy: slices.DeleteFunc(users, func(u string) bool { return u == vendor })}
	if (body.Check == nil || *body.Check) && a.p.Catalog != nil {
		if answer.Checked, err = a.p.Catalog.CheckKey(r.Context(), p.Project, vendor, spec, value); err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
	}
	audit := core.Audit{Reason: reason, Actor: p.Name, ActorKind: p.Kind, OnBehalfOf: onBehalfOf}
	if dryRun {
		if answer.Change, err = a.secretDryRun(r, p.Project, secret, audit); err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		writeJSON(w, http.StatusOK, answer)
		return
	}
	sealed, err := a.p.Box.Seal([]byte(value), secretbox.SecretAAD(p.Project, secret))
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if answer.Change, err = a.p.Store.PutSecret(r.Context(), p.Project, secret, sealed, audit); err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	a.p.Log.Info("vendor key stored", "project", p.Project, "vendor", vendor, "secret", secret, "checked", answer.Checked)
	answer.Warnings = a.refresh(r, p.Project)
	writeJSON(w, http.StatusOK, answer)
}
