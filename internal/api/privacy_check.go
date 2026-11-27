// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"

	"github.com/Ken-Technology/bobr/internal/core"
)

// privacyCheck serves GET /admin/v1/privacy/check: the privacy requirements the operations and their variants
// set, the vendors that meet each, every pair no vendor meets, and the objects that do not decode (core.PrivacyCheck).
// Query operation keeps only that operation, tenant only the overrides of that tenant. It reads the snapshot for the
// registry and the override objects for their names, which the snapshot does not keep.
func (a *API) privacyCheck(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if msg := textFilters(q, "operation", "tenant"); msg != "" {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg)
		return
	}
	project := principal(r).Project
	snap, err := a.p.Registry.Snapshot(project)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	objs, err := a.p.Store.ListObjects(r.Context(), project, core.KindOverride)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	overrides := make(map[string]core.OverrideSpec, len(objs))
	for _, o := range objs {
		// One that does not decode is not in the snapshot either: the report names it in skipped, from the snapshot.
		if v, err := core.DecodeSpec(core.KindOverride, o.Spec); err == nil {
			overrides[o.Name] = *v.(*core.OverrideSpec)
		}
	}
	writeJSON(w, http.StatusOK, core.PrivacyCheck(snap, overrides, core.PrivacyCheckFilter{Operation: q.Get("operation"), Tenant: q.Get("tenant")}))
}
