// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// privacyCheck serves GET /admin/v1/privacy/check: the privacy requirements in force for an operation and a
// tenant, the vendors that meet each, and the overrides no vendor meets. Task 04 of the tenancy workstream builds
// it; until then it answers 404 not built yet.
func (a *API) privacyCheck(w http.ResponseWriter, r *http.Request) {
	a.notBuilt(w, r)
}
