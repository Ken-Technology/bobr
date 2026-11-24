// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// vendorTest is POST /admin/v1/vendors/{name}/test. Task 07 builds it; until then it answers 404 not built yet.
func (a *API) vendorTest(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
