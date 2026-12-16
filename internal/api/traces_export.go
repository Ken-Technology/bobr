// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/traces"
)

// Trace export, send and delete (observability task 52).

// sendMaxWindow is the longest window one traces send covers.
const sendMaxWindow = 31 * 24 * time.Hour

// pathTraceID answers the path's trace id, or writes 400 and answers false.
func pathTraceID(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := r.PathValue("trace_id")
	if !traces.ValidTraceID(id) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "trace_id must be 32 lowercase hex characters, not all zeros")
		return "", false
	}
	return id, true
}

// exportDeps is what trace export and send read; false when the span exporter has not the methods they need.
func (a *API) exportDeps() (traces.ExportDeps, bool) {
	ts, ok := a.spans().(traces.Spans)
	text, _ := a.p.Capturer.(traces.TextReader)
	return traces.ExportDeps{Store: a.p.Store, Keys: a.p.EvalKeys, Spans: ts, Text: text}, ok
}

// getTraceOTLP answers one trace as an OTLP ExportTraceServiceRequest in OTLP JSON.
func (a *API) getTraceOTLP(w http.ResponseWriter, r *http.Request) {
	id, ok := pathTraceID(w, r)
	if !ok {
		return
	}
	content := r.URL.Query().Get("content")
	switch content {
	case "":
		content = core.ContentRef
	case core.ContentNone, core.ContentRef, core.ContentFull:
	default:
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "content must be none, ref or full")
		return
	}
	d, ok := a.exportDeps()
	if !ok {
		a.notBuilt(w, r)
		return
	}
	req, err := traces.Build(r.Context(), d, principal(r).Project, id, content, false)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	body, err := d.Spans.JSON(req)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

// sendTraces sends a window of stored traces to one exporter. A dry run counts and answers 200. A run that
// sends is checked first (window, filter, exporter), then goes on after the answer, 202, on a context the
// request's end does not cancel, as otel replay does.
func (a *API) sendTraces(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Exporter string    `json:"exporter"`
		Since    time.Time `json:"since"`
		Until    time.Time `json:"until"`
		Where    string    `json:"where"`
		DryRun   bool      `json:"dry_run"`
	}
	bad := func(msg string) { writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg) }
	if err := readJSON(w, r, 64<<10, &in); err != nil {
		bad(err.Error())
		return
	}
	if in.Until.IsZero() {
		in.Until = a.p.Clock.Now()
	}
	switch {
	case in.Exporter == "":
		bad("exporter is required")
		return
	case in.Since.IsZero():
		bad("since is required")
		return
	case !in.Since.Before(in.Until):
		bad("since must be before until")
		return
	case in.Until.Sub(in.Since) > sendMaxWindow:
		bad(fmt.Sprintf("a send covers at most 31 days; this window is %.1f days", in.Until.Sub(in.Since).Hours()/24))
		return
	case len(in.Where) > maxTraceQ:
		bad("where takes at most 2048 bytes")
		return
	}
	where, err := traces.ParseWhere(in.Where)
	if err != nil {
		bad(err.Error())
		return
	}
	d, ok := a.exportDeps()
	if !ok {
		a.notBuilt(w, r)
		return
	}
	p := principal(r)
	content, legacy, err := d.Spans.Target(p.Project, in.Exporter)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	send := traces.SendInput{Exporter: in.Exporter, Content: content, Legacy: legacy, Where: where, Since: in.Since, Until: in.Until,
		DryRun: in.DryRun}
	if in.DryRun {
		res, err := traces.Send(r.Context(), d, a.p.Log, p.Project, send)
		if err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
		return
	}
	go func() {
		res, err := traces.Send(context.WithoutCancel(r.Context()), d, a.p.Log, p.Project, send)
		if err != nil {
			a.p.Log.Warn("traces send stopped", "project", p.Project, "exporter", in.Exporter, "err", err)
			return
		}
		a.p.Log.Info("traces send finished", "project", p.Project, "exporter", in.Exporter, "traces", res.Traces, "spans", res.Spans)
	}()
	writeJSON(w, http.StatusAccepted, traces.SendResult{Exporter: in.Exporter, Since: in.Since, Until: in.Until})
}

// deleteTrace deletes one trace and everything of it.
func (a *API) deleteTrace(w http.ResponseWriter, r *http.Request) {
	id, ok := pathTraceID(w, r)
	if !ok {
		return
	}
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	p := principal(r)
	d, err := a.p.Store.DeleteTrace(r.Context(), p.Project, id, dryRun,
		core.Audit{Reason: reason, Actor: p.Name, ActorKind: p.Kind, OnBehalfOf: onBehalfOf})
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

// deleteTraces deletes the traces a filter selects. The reason and the dry run come from the body or as every
// audited route takes them; the header's reason wins over the body's, and either dry run counts.
func (a *API) deleteTraces(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Where  string    `json:"where"`
		Since  time.Time `json:"since"`
		Until  time.Time `json:"until"`
		Reason string    `json:"reason"`
		DryRun bool      `json:"dry_run"`
	}
	bad := func(msg string) { writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg) }
	if err := readJSON(w, r, 64<<10, &in); err != nil {
		bad(err.Error())
		return
	}
	if strings.TrimSpace(r.Header.Get(core.HeaderReason)) == "" {
		r.Header.Set(core.HeaderReason, in.Reason) // so audited checks the body's reason as it checks the header
	}
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		bad(err.Error())
		return
	}
	switch {
	case len(in.Where) > maxTraceQ:
		bad("where takes at most 2048 bytes")
		return
	case !in.Until.IsZero() && !in.Since.Before(in.Until):
		bad("since must be before until")
		return
	}
	where, err := traces.ParseWhere(in.Where)
	if err != nil {
		bad(err.Error())
		return
	}
	p := principal(r)
	d, err := a.p.Store.DeleteTraces(r.Context(), p.Project, core.TraceFilter{Where: where, Since: in.Since, Until: in.Until},
		dryRun || in.DryRun, core.Audit{Reason: reason, Actor: p.Name, ActorKind: p.Kind, OnBehalfOf: onBehalfOf})
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}
