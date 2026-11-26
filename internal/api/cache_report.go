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

// cacheReportMaxBody is the largest body of POST /admin/v1/cache/refresh.
const cacheReportMaxBody = 4 << 10

// cacheReportOperationMsg is the answer to an operation that is not an operation name.
const cacheReportOperationMsg = "operation must be an operation name: 1-128 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit"

// cacheReportWindow reads since and until as RFC 3339 times (a zero time when empty) and checks that until is
// after since when both are set. msg is the 400 answer, "" when both are fine.
func cacheReportWindow(since, until string) (s, u time.Time, msg string) {
	for _, p := range []struct {
		name, value string
		dst         *time.Time
	}{{"since", since, &s}, {"until", until, &u}} {
		if p.value == "" {
			continue
		}
		t, err := time.Parse(time.RFC3339, p.value)
		if err != nil {
			return s, u, p.name + " must be an RFC 3339 time, like 2026-01-02T15:04:05Z"
		}
		*p.dst = t
	}
	if !s.IsZero() && !u.IsZero() && !u.After(s) {
		return s, u, "until must be after since"
	}
	return s, u, ""
}

// cacheReport serves GET /admin/v1/cache/report: per operation, variant and vendor, the predicted, modeled and
// achieved shares of the vendor's prompt cache over the window (the service's default when since or until is
// left out). Not built while CacheReporter is nil.
func (a *API) cacheReport(w http.ResponseWriter, r *http.Request) {
	if a.p.CacheReporter == nil {
		a.notBuilt(w, r)
		return
	}
	q := r.URL.Query()
	in := core.CacheReportInput{Project: principal(r).Project, Operation: q.Get("operation")}
	if in.Operation != "" && !core.ValidName(in.Operation) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", cacheReportOperationMsg)
		return
	}
	var msg string
	if in.Since, in.Until, msg = cacheReportWindow(q.Get("since"), q.Get("until")); msg != "" {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg)
		return
	}
	rep, err := a.p.CacheReporter.Report(r.Context(), in)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if rep.Rows == nil {
		rep.Rows = []core.CacheReportRow{}
	}
	writeJSON(w, http.StatusOK, rep)
}

// cacheRefresh serves POST /admin/v1/cache/refresh: it recomputes the prediction rows of a window now, for one
// operation or every one, and raises their alerts. The rows are derived state, not config: no reason, no dry run,
// no change row. An empty body is {}. Not built while CacheReporter is nil.
func (a *API) cacheRefresh(w http.ResponseWriter, r *http.Request) {
	if a.p.CacheReporter == nil {
		a.notBuilt(w, r)
		return
	}
	var body struct {
		Operation string `json:"operation"`
		Since     string `json:"since"`
		Until     string `json:"until"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, cacheReportMaxBody))
	if err != nil {
		msg := "the body could not be read"
		if tooLarge := (*http.MaxBytesError)(nil); errors.As(err, &tooLarge) {
			msg = fmt.Sprintf("the body is larger than %d bytes", cacheReportMaxBody)
		}
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg)
		return
	}
	if len(bytes.TrimSpace(raw)) > 0 {
		r.Body = io.NopCloser(bytes.NewReader(raw))
		if err := readJSON(w, r, cacheReportMaxBody, &body); err != nil {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
			return
		}
	}
	in := core.CacheRefreshInput{Project: principal(r).Project, Operation: body.Operation}
	if in.Operation != "" && !core.ValidName(in.Operation) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", cacheReportOperationMsg)
		return
	}
	var msg string
	if in.Since, in.Until, msg = cacheReportWindow(body.Since, body.Until); msg != "" {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg)
		return
	}
	res, err := a.p.CacheReporter.Refresh(r.Context(), in)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}
