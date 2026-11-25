// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// A span's text and media. Observability task 44 fills them.

// getSpan answers one span with its text, unless it is sensitive.
func (a *API) getSpan(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) } // task 44

// getMedia answers a media item's bytes.
func (a *API) getMedia(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) } // task 44
