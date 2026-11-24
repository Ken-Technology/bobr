// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// The notification channels. Observability task 17 fills it.

// testChannel sends one test notification to a channel of the settings.
func (a *API) testChannel(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
