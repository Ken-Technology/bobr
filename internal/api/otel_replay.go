// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Replaying stored calls to an exporter, POST /admin/v1/otel/replay.

// replayMaxWindow is the longest window one replay covers, as internal/otel checks it too.
const replayMaxWindow = 31 * 24 * time.Hour

// otelReplay exports a window of stored calls again to one exporter. A dry run counts and answers 200. A run
// that sends is checked first (window, exporter, filter), then goes on after the answer, 202, on a context the
// request's end does not cancel: a 31-day window at 1,000 calls a second outlasts any client's wait.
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
	}
	spans := a.spans()
	if in.DryRun {
		res, err := spans.Replay(r.Context(), p.Project, in)
		if err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
		return
	}
	// A dry run of a one-nanosecond window checks the exporter and the filter without paging the window.
	check := in
	check.DryRun, check.Until = true, in.Since.Add(time.Nanosecond)
	if _, err := spans.Replay(r.Context(), p.Project, check); err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	go func() {
		res, err := spans.Replay(context.WithoutCancel(r.Context()), p.Project, in)
		if err != nil {
			a.p.Log.Warn("otel replay stopped", "project", p.Project, "exporter", in.Exporter, "err", err)
			return
		}
		a.p.Log.Info("otel replay finished", "project", p.Project, "exporter", in.Exporter, "calls", res.Calls, "spans", res.Spans)
	}()
	writeJSON(w, http.StatusAccepted, core.ReplayResult{Exporter: in.Exporter, Since: in.Since, Until: in.Until})
}
