// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"fmt"
	"net/http"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Replaying stored calls to an exporter, POST /admin/v1/otel/replay.

// replayMaxWindow is the longest window one replay covers, as internal/otel checks it too.
const replayMaxWindow = 31 * 24 * time.Hour

// otelReplay exports a window of stored calls again to one exporter. A dry run counts and answers 200. A run
// that sends is checked (window, exporter, filter), then answers 202 and goes on in the span exporter, under its
// lifetime rather than the request's: a 31-day window at 1,000 calls a second outlasts any client's wait. While
// one sends to an exporter of the project, another to the same exporter answers 409.
func (a *API) otelReplay(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	var in core.ReplayInput
	if err := readJSON(w, r, 64<<10, &in); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	if in.Until.IsZero() {
		in.Until = a.p.Clock.Now()
	}
	switch {
	case in.Since.IsZero():
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "since is required")
		return
	case !in.Since.Before(in.Until):
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "since must be before until")
		return
	case in.Until.Sub(in.Since) > replayMaxWindow:
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid",
			fmt.Sprintf("a replay covers at most 31 days; this window is %.1f days", in.Until.Sub(in.Since).Hours()/24))
		return
	case len(in.Where) > maxCallQ:
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", fmt.Sprintf("where takes at most %d bytes", maxCallQ))
		return
	}
	res, err := a.spans().Replay(r.Context(), p.Project, in)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	status := http.StatusAccepted
	if in.DryRun {
		status = http.StatusOK
	}
	writeJSON(w, status, res)
}
