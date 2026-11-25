// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "net/http"

// Comments on traces, spans and sessions. Observability task 51 fills them.

// listComments answers the comments on a trace, a span or a session.
func (a *API) listComments(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) } // task 51

// postComment stores a comment.
func (a *API) postComment(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) } // task 51

// deleteComment deletes the caller's own comment; admin deletes any.
func (a *API) deleteComment(w http.ResponseWriter, r *http.Request) { a.notBuilt(w, r) } // task 51
