// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// The variant routes. Each answers "not built yet" until task 10 merges.
// Task 10 replaces each body; keep the method names, which Routes names.

// addVariant answers POST /admin/v1/operations/{name}/variants: adds a variant to an operation.
func (a *API) addVariant(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

// setVariant answers PATCH /admin/v1/operations/{name}/variants/{variant}: changes a variant's weight or settings.
func (a *API) setVariant(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

// removeVariant answers DELETE /admin/v1/operations/{name}/variants/{variant}: removes a variant.
func (a *API) removeVariant(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
