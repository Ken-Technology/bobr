// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"

	"github.com/Ken-Technology/bobr/internal/core"
)

// writeEvalError answers an eval handler's error: one wrapping core.ErrForbidden is 403 forbidden with
// err.Error(), and any other goes to writeStoreError in the admin format. Every eval handler answers its
// errors through it. An eval error names run ids and case ids only, never eval text.
func (a *API) writeEvalError(w http.ResponseWriter, err error) {
	if errors.Is(err, core.ErrForbidden) {
		writeError(w, FormatAdmin, http.StatusForbidden, "forbidden", err.Error())
		return
	}
	a.writeStoreError(w, FormatAdmin, err)
}
