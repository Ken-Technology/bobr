// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
)

// maxHoldVendor is the longest vendor name a release takes, as a vendor's name is at most 128 characters.
const maxHoldVendor = 128

// vendorCloser is a gate with a vendor circuit a release can end: the gate skips a vendor that answered
// billing for minutes on its own, which would otherwise refuse the call right after the release.
type vendorCloser interface {
	CloseVendor(project, vendor, credential string)
}

// releaseHold ends a billing hold early: the operator's key of the vendor, or one tenant key with key_id.
// It ends this process's gate circuit of that vendor key and refreshes its snapshot, so its next call sees
// the change and probes the vendor. Every other process ends its own gate circuit of the key when its
// budget.holds job finds the hold gone, within 10 seconds.
func (a *API) releaseHold(w http.ResponseWriter, r *http.Request) {
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	var body core.HoldRelease
	if err := readJSON(w, r, 4<<10, &body); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	switch {
	case body.Vendor == "":
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "vendor is required")
		return
	case utf8.RuneCountInString(body.Vendor) > maxHoldVendor:
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "vendor must be at most 128 characters")
		return
	case !core.ValidBucketValue(body.KeyID):
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid",
			"key_id must be at most 128 printable characters, with no comma")
		return
	}
	p := principal(r)
	ch, err := a.p.Store.ReleaseHold(r.Context(), p.Project, body,
		core.Audit{Reason: reason, Actor: p.Name, ActorKind: p.Kind, OnBehalfOf: onBehalfOf}, dryRun)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	var warnings []core.CheckResult
	if !dryRun {
		if g, ok := a.p.Gate.(vendorCloser); ok {
			g.CloseVendor(p.Project, body.Vendor, body.KeyID)
		}
		warnings = a.refresh(r, p.Project)
		a.p.Log.Info("billing hold released", "project", p.Project, "vendor", body.Vendor, "key_id", body.KeyID, "actor", p.Name)
	}
	writeJSON(w, http.StatusOK, struct {
		Change   *core.Change       `json:"change"`
		Warnings []core.CheckResult `json:"warnings,omitempty"`
	}{ch, warnings})
}
