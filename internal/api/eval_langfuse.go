// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// The Langfuse import: the eval handlers evals task 21 builds. Each answers a.notBuilt until then.

func (a *API) importLangfuse(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
