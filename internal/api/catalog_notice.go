// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// Notices: the catalog routes task 04 of the catalog workstream builds. Each answers 404 not built yet until then.

func (a *API) listNotices(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) getNotice(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
