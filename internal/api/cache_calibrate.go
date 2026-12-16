// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// cacheCalibrateMaxBody is the largest body POST /admin/v1/cache/calibrate reads.
const cacheCalibrateMaxBody = 4 << 10

// cacheCalibrations serves GET /admin/v1/cache/calibrations: the newest fit per vendor and vendor model of the
// project, sorted by vendor and vendor model. Not built while CacheCalibrator is nil.
func (a *API) cacheCalibrations(w http.ResponseWriter, r *http.Request) {
	if a.p.CacheCalibrator == nil {
		a.notBuilt(w, r)
		return
	}
	fits, err := a.p.CacheCalibrator.List(r.Context(), principal(r).Project)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if fits == nil {
		fits = []core.CacheCalibration{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"calibrations": fits})
}

// cacheCalibrate serves POST /admin/v1/cache/calibrate: it fits the project's vendor models (or one vendor's)
// over a window of recorded calls now, and answers the fits, stored unless dry_run=true. It takes an optional
// note in X-Bobr-Reason, like every route with a dry run; a fit is derived state, so it writes no change row and
// the note is logged.
// An empty body is {}. Not built while CacheCalibrator is nil.
func (a *API) cacheCalibrate(w http.ResponseWriter, r *http.Request) {
	if a.p.CacheCalibrator == nil {
		a.notBuilt(w, r)
		return
	}
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	var body struct {
		Vendor string `json:"vendor"`
		Since  string `json:"since"`
		Until  string `json:"until"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, cacheCalibrateMaxBody))
	if err != nil {
		msg := "the body could not be read"
		if tooLarge := (*http.MaxBytesError)(nil); errors.As(err, &tooLarge) {
			msg = fmt.Sprintf("the body is larger than %d bytes", cacheCalibrateMaxBody)
		}
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg)
		return
	}
	if len(bytes.TrimSpace(raw)) > 0 {
		r.Body = io.NopCloser(bytes.NewReader(raw))
		if err := readJSON(w, r, cacheCalibrateMaxBody, &body); err != nil {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
			return
		}
	}
	p := principal(r)
	in := core.CacheCalibrateInput{Project: p.Project, Vendor: body.Vendor, DryRun: dryRun}
	for _, f := range []struct {
		name, value string
		dst         *time.Time
	}{{"since", body.Since, &in.Since}, {"until", body.Until, &in.Until}} {
		if f.value == "" {
			continue
		}
		t, err := time.Parse(time.RFC3339, f.value)
		if err != nil {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", f.name+" must be an RFC 3339 time, like 2026-01-02T15:04:05Z")
			return
		}
		*f.dst = t
	}
	if !in.Since.IsZero() && !in.Until.IsZero() && !in.Until.After(in.Since) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "until must be after since")
		return
	}
	fits, err := a.p.CacheCalibrator.Calibrate(r.Context(), in)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if fits == nil {
		fits = []core.CacheCalibration{}
	}
	a.p.Log.Info("cache calibrate", "project", p.Project, "reason", reason, "on_behalf_of", onBehalfOf, "dry_run", dryRun,
		"vendor", in.Vendor, "fits", len(fits))
	writeJSON(w, http.StatusOK, map[string]any{"calibrations": fits})
}
