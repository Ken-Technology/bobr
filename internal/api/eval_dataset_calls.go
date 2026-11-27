// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"sync/atomic"
	"time"

	"github.com/Ken-Technology/bobr/internal/capture"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/fromcalls"
	"github.com/Ken-Technology/bobr/internal/traces"
)

// Cases from calls and the dataset revert.

// maxFromCallsSample is the most cases one addCasesFromCalls makes: a larger sample is refused, and sample 0
// takes at most that many, so one request never holds more captures in memory. fromCallsChunk is the most cases
// one PutCases takes; a larger set is written in several writes, each its own transaction. Variables so a test
// can lower them.
var maxFromCallsSample, fromCallsChunk = atomicInt(10_000), atomicInt(5000)

// maxFromTraces is the most traces one trace_where reads.
const maxFromTraces = 1000

func atomicInt(n int64) *atomic.Int64 {
	var v atomic.Int64
	v.Store(n)
	return &v
}

// fromCallsResult is addCasesFromCalls' answer: the case counts and the funnel.
type fromCallsResult struct {
	Added     int `json:"added"`
	Changed   int `json:"changed"`
	Unchanged int `json:"unchanged"`
	fromcalls.Funnel
}

func (a *API) addCasesFromCalls(w http.ResponseWriter, r *http.Request) {
	audit, dryRun, err := datasetAudit(r)
	if err != nil {
		adminBadRequest(w, err.Error())
		return
	}
	var body struct {
		Operation  string `json:"operation"`
		Variant    string `json:"variant"`
		Tenant     string `json:"tenant"`
		Status     string `json:"status"`
		Experiment string `json:"experiment"`
		Since      string `json:"since"`
		Until      string `json:"until"`
		Sample     int    `json:"sample"`
		Expected   string `json:"expected"`
		Trace      string `json:"trace,omitempty"`
		TraceWhere string `json:"trace_where,omitempty"`
	}
	if err := readJSON(w, r, 64<<10, &body); err != nil {
		adminBadRequest(w, err.Error())
		return
	}
	switch {
	case body.Trace != "" && body.TraceWhere != "":
		adminBadRequest(w, "set trace or trace_where, not both")
		return
	case body.Trace != "" && !traces.ValidTraceID(body.Trace):
		adminBadRequest(w, "trace must be 32 lowercase hex characters, not all zeros")
		return
	case body.Since == "" && body.Trace == "":
		adminBadRequest(w, "since is required")
		return
	}
	var since time.Time
	if body.Since != "" {
		if since, err = time.Parse(time.RFC3339, body.Since); err != nil {
			adminBadRequest(w, "since must be an RFC 3339 time")
			return
		}
	}
	var where []core.Filter
	if body.TraceWhere != "" {
		if where, err = traces.ParseWhere(body.TraceWhere); err != nil {
			adminBadRequest(w, err.Error())
			return
		}
	}
	until := time.Now()
	if body.Until != "" {
		if until, err = time.Parse(time.RFC3339, body.Until); err != nil {
			adminBadRequest(w, "until must be an RFC 3339 time")
			return
		}
	}
	out, err := a.casesFromCalls(r.Context(), principal(r).Project, r.PathValue("name"), fromCallsInput{
		Operation: body.Operation, Variant: body.Variant, Tenant: body.Tenant, Status: body.Status, Experiment: body.Experiment,
		Since: since, Until: until, Sample: body.Sample, Expected: body.Expected, Trace: body.Trace, TraceWhere: body.TraceWhere, Where: where,
	}, audit, dryRun)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// fromCallsInput is addCasesFromCalls's body with its times and trace filter parsed. TraceWhere is the filter as
// sent, Where the filter parsed from it.
type fromCallsInput struct {
	Operation, Variant, Tenant, Status, Experiment string
	Since, Until                                   time.Time
	Sample                                         int
	Expected                                       string
	Trace, TraceWhere                              string
	Where                                          []core.Filter
}

// casesFromCalls fills dataset name from captured production calls: the code addCasesFromCalls and the A/B replay
// run. Each refusal wraps core.ErrInvalid.
func (a *API) casesFromCalls(ctx context.Context, project, name string, in fromCallsInput, audit core.Audit, dryRun bool) (fromCallsResult, error) {
	maxSample := int(maxFromCallsSample.Load())
	switch {
	case !in.Since.Before(in.Until):
		return fromCallsResult{}, core.Errorf(core.ErrInvalid, "since must be before until")
	case in.Sample < 0:
		return fromCallsResult{}, core.Errorf(core.ErrInvalid, "sample is at least 0")
	case in.Sample > maxSample:
		return fromCallsResult{}, core.Errorf(core.ErrInvalid, "sample is at most %d", maxSample)
	case in.Expected != "" && in.Expected != "recorded":
		return fromCallsResult{}, core.Errorf(core.ErrInvalid, `expected must be "" or recorded`)
	}

	d, err := a.p.Store.GetDataset(ctx, project, name)
	if err != nil {
		return fromCallsResult{}, err
	}
	if d.Kind == core.DatasetLabels {
		return fromCallsResult{}, core.Errorf(core.ErrInvalid, "dataset %s holds labels; only the label queue writes it", name)
	}
	op := in.Operation
	switch {
	case op == "":
		op = d.Operation
	case d.Operation != "" && op != d.Operation:
		return fromCallsResult{}, core.Errorf(core.ErrInvalid, "dataset %s is for operation %s", name, d.Operation)
	}
	if op == "" {
		return fromCallsResult{}, core.Errorf(core.ErrInvalid, "operation is required: the dataset names none")
	}
	snap, err := a.p.Registry.Snapshot(project)
	if err != nil {
		return fromCallsResult{}, err
	}
	if spec, ok := snap.Operations[op]; ok && spec.Sensitive {
		return fromCallsResult{}, core.Errorf(core.ErrInvalid,
			"operation %s is sensitive: its calls are never stored, so no case can be made from them", op)
	}
	rd, ok := a.p.Capturer.(captureReader)
	if !ok {
		return fromCallsResult{}, core.Errorf(core.ErrInvalid, "captures are off on this server")
	}

	// A sensitive trace is never a source: trace naming one is refused, and trace_where skips them.
	var traceIDs []string
	var fromTraces fromcalls.Funnel
	switch {
	case in.Trace != "":
		sensitive, err := a.traceSensitive(ctx, project, in.Trace)
		if err != nil {
			return fromCallsResult{}, err
		}
		if sensitive {
			return fromCallsResult{}, core.Errorf(core.ErrInvalid, "trace %s is sensitive: no case can be made from it", in.Trace)
		}
		traceIDs = []string{in.Trace}
	case in.TraceWhere != "":
		if traceIDs, fromTraces, err = a.tracesWhere(ctx, project, in.Where, in.Since, in.Until); err != nil {
			return fromCallsResult{}, err
		}
		if len(traceIDs) == 0 { // no trace left: nothing to read or write
			return fromCallsResult{Funnel: fromTraces}, nil
		}
	}

	// Sample 0 takes every call found, up to the most a sample may be.
	sample := in.Sample
	if sample == 0 {
		sample = maxSample
	}
	cases, funnel, err := fromcalls.Collect(ctx, a.p.Store, openedCaptures{rd, a.p.Log}, fromcalls.Input{
		Project: project, Operation: op, Variant: in.Variant, Tenant: in.Tenant, Status: in.Status,
		Experiment: in.Experiment, Since: in.Since, Until: in.Until, TraceIDs: traceIDs, Sample: sample,
		ExpectedRecorded: in.Expected == "recorded",
	})
	if err != nil {
		return fromCallsResult{}, err
	}
	funnel.SkippedSensitiveTraces, funnel.Capped = fromTraces.SkippedSensitiveTraces, funnel.Capped || fromTraces.Capped
	// Chunks are not one transaction: when a later one fails, the earlier ones stay written. A rerun is safe,
	// since each write is an upsert by call id.
	out, chunk := fromCallsResult{Funnel: funnel}, int(fromCallsChunk.Load())
	for start := 0; start < len(cases); start += chunk {
		counts, _, err := a.p.Store.PutCases(ctx, a.p.EvalKeys, project, name,
			cases[start:min(start+chunk, len(cases))], audit, dryRun)
		if err != nil {
			return fromCallsResult{}, err
		}
		out.Added, out.Changed, out.Unchanged = out.Added+counts.Added, out.Changed+counts.Changed, out.Unchanged+counts.Unchanged
	}
	return out, nil
}

// traceSensitive reports whether a trace holds a sensitive span, a summary marked sensitive or a sensitive ledger
// row: the rows are read too, since a summary may not be built yet. A part not built yet reads as no data.
func (a *API) traceSensitive(ctx context.Context, project, traceID string) (bool, error) {
	spans, err := a.p.Store.TraceSpans(ctx, project, traceID)
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		return false, err
	}
	if slices.ContainsFunc(spans, func(s core.SpanRecord) bool { return s.Sensitive }) {
		return true, nil
	}
	sum, err := a.p.Store.GetTrace(ctx, project, traceID)
	switch {
	case err == nil && sum.Sensitive:
		return true, nil
	case err != nil && !errors.Is(err, core.ErrNotFound):
		return false, err
	}
	f := core.CallFilter{TraceID: traceID, Limit: 500}
	for range 200 { // 100,000 rows, the most fromcalls reads
		rows, next, err := a.p.Store.ListCalls(ctx, project, f)
		switch {
		case err != nil:
			return false, err
		case slices.ContainsFunc(rows, func(r core.CallRow) bool { return r.Sensitive }):
			return true, nil
		case next == "":
			return false, nil
		}
		f.Cursor = next
	}
	return false, nil
}

// tracesWhere answers the ids of the traces the trace filter matches that started from since to until, at most
// maxFromTraces read, and a funnel counting the sensitive ones skipped and whether more were left. A summary can
// trail its spans by a few seconds: a trace that holds more spans than its summary counted is checked in full.
func (a *API) tracesWhere(ctx context.Context, project string, where []core.Filter, since, until time.Time) ([]string, fromcalls.Funnel, error) {
	var plain []core.TraceSummary
	var f fromcalls.Funnel
	read, filter := 0, core.TraceFilter{Where: where, Since: since, Until: until, Limit: 200}
	for {
		page, next, err := a.p.Store.ListTraces(ctx, project, filter)
		if err != nil {
			return nil, fromcalls.Funnel{}, err
		}
		if room := maxFromTraces - read; len(page) >= room {
			f.Capped = len(page) > room || next != ""
			page, next = page[:room], ""
		}
		read += len(page)
		for _, t := range page {
			if t.Sensitive {
				f.SkippedSensitiveTraces++
				continue
			}
			plain = append(plain, t)
		}
		if next == "" {
			break
		}
		filter.Cursor = next
	}
	ids := make([]string, len(plain))
	for i, t := range plain {
		ids[i] = t.TraceID
	}
	counts, err := a.p.Store.SpanCounts(ctx, project, ids)
	if err != nil {
		return nil, fromcalls.Funnel{}, err
	}
	ids = ids[:0]
	for _, t := range plain {
		if int64(counts[t.TraceID]) != t.Spans {
			sensitive, err := a.traceSensitive(ctx, project, t.TraceID)
			if err != nil {
				return nil, fromcalls.Funnel{}, err
			}
			if sensitive {
				f.SkippedSensitiveTraces++
				continue
			}
		}
		ids = append(ids, t.TraceID)
	}
	return ids, f, nil
}

// openedCaptures reads captures for fromcalls: one that does not open is a capture it cannot read,
// like a missing one, so the next call takes its place.
type openedCaptures struct {
	rd  captureReader
	log *slog.Logger
}

func (c openedCaptures) Read(ctx context.Context, project, callID string) ([]byte, []byte, bool, error) {
	req, resp, truncated, err := c.rd.Read(ctx, project, callID)
	if errors.Is(err, capture.ErrCannotOpen) {
		c.log.Warn("capture cannot be decrypted", "call_id", callID)
		return nil, nil, false, core.Errorf(core.ErrNotFound, "the capture of call %s does not open", callID)
	}
	return req, resp, truncated, err
}

func (a *API) revertDataset(w http.ResponseWriter, r *http.Request) {
	audit, dryRun, err := datasetAudit(r)
	if err != nil {
		adminBadRequest(w, err.Error())
		return
	}
	var body struct {
		To string `json:"to"`
	}
	if err := readJSON(w, r, 64<<10, &body); err != nil {
		adminBadRequest(w, err.Error())
		return
	}
	var to time.Time
	if body.To != "" {
		if to, err = time.Parse(time.RFC3339, body.To); err != nil {
			adminBadRequest(w, "to must be an RFC 3339 time")
			return
		}
	}
	c, _, err := a.p.Store.RevertDataset(r.Context(), principal(r).Project, r.PathValue("name"), to, audit, dryRun)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	// The four counts, removed too when it is 0.
	writeJSON(w, http.StatusOK, struct {
		Added     int `json:"added"`
		Changed   int `json:"changed"`
		Removed   int `json:"removed"`
		Unchanged int `json:"unchanged"`
	}{c.Added, c.Changed, c.Removed, c.Unchanged})
}
