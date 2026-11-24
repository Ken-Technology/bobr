// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// The OpenAI-compatible file routes. The batch OpenAI files task fills them.

func (a *API) uploadFile(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) getFile(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) getFileContent(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }

func (a *API) deleteFile(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) }
