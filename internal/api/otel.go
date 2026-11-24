// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// The span exporter's admin routes.

// testExporter sends one bobr.test span to an exporter: POST /admin/v1/otel/exporters/{name}/test (admin).
// A failed send is still 200 with ok false: the route worked, the exporter did not.
func (a *API) testExporter(w http.ResponseWriter, r *http.Request) {
	res, err := a.spans().Test(r.Context(), principal(r).Project, r.PathValue("name"))
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
