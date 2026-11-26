// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/Ken-Technology/bobr/internal/capture"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/fromcalls"
)

// Cases from calls and the dataset revert.

// maxFromCallsSample is the most cases one addCasesFromCalls makes: a larger sample is refused, and sample 0
// takes at most that many, so one request never holds more captures in memory. fromCallsChunk is the most cases
// one PutCases takes; a larger set is written in several writes, each its own transaction. Variables so a test
// can lower them.
var maxFromCallsSample, fromCallsChunk = atomicInt(10_000), atomicInt(5000)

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
		badRequest(w, err.Error())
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
	}
	if err := readJSON(w, r, 64<<10, &body); err != nil {
		badRequest(w, err.Error())
		return
	}
	if body.Since == "" {
		badRequest(w, "since is required")
		return
	}
	since, err := time.Parse(time.RFC3339, body.Since)
	if err != nil {
		badRequest(w, "since must be an RFC 3339 time")
		return
	}
	until := time.Now()
	if body.Until != "" {
		if until, err = time.Parse(time.RFC3339, body.Until); err != nil {
			badRequest(w, "until must be an RFC 3339 time")
			return
		}
	}
	maxSample := int(maxFromCallsSample.Load())
	switch {
	case !since.Before(until):
		badRequest(w, "since must be before until")
		return
	case body.Sample < 0:
		badRequest(w, "sample is at least 0")
		return
	case body.Sample > maxSample:
		badRequest(w, fmt.Sprintf("sample is at most %d", maxSample))
		return
	case body.Expected != "" && body.Expected != "recorded":
		badRequest(w, `expected must be "" or recorded`)
		return
	}

	project, name := principal(r).Project, r.PathValue("name")
	d, err := a.p.Store.GetDataset(r.Context(), project, name)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	if d.Kind == core.DatasetLabels {
		badRequest(w, fmt.Sprintf("dataset %s holds labels; only the label queue writes it", name))
		return
	}
	op := body.Operation
	switch {
	case op == "":
		op = d.Operation
	case d.Operation != "" && op != d.Operation:
		badRequest(w, fmt.Sprintf("dataset %s is for operation %s", name, d.Operation))
		return
	}
	if op == "" {
		badRequest(w, "operation is required: the dataset names none")
		return
	}
	snap, err := a.p.Registry.Snapshot(project)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	if spec, ok := snap.Operations[op]; ok && spec.Sensitive {
		badRequest(w, fmt.Sprintf("operation %s is sensitive: its calls are never stored, so no case can be made from them", op))
		return
	}
	rd, ok := a.p.Capturer.(captureReader)
	if !ok {
		badRequest(w, "captures are off on this server")
		return
	}

	// Sample 0 takes every call found, up to the most a sample may be.
	sample := body.Sample
	if sample == 0 {
		sample = maxSample
	}
	cases, funnel, err := fromcalls.Collect(r.Context(), a.p.Store, openedCaptures{rd, a.p.Log}, fromcalls.Input{
		Project: project, Operation: op, Variant: body.Variant, Tenant: body.Tenant, Status: body.Status,
		Experiment: body.Experiment, Since: since, Until: until, Sample: sample, ExpectedRecorded: body.Expected == "recorded",
	})
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	// Chunks are not one transaction: when a later one fails, the earlier ones stay written. A rerun is safe,
	// since each write is an upsert by call id.
	out, chunk := fromCallsResult{Funnel: funnel}, int(fromCallsChunk.Load())
	for start := 0; start < len(cases); start += chunk {
		counts, _, err := a.p.Store.PutCases(r.Context(), a.p.EvalKeys, project, name,
			cases[start:min(start+chunk, len(cases))], audit, dryRun)
		if err != nil {
			a.writeEvalError(w, err)
			return
		}
		out.Added, out.Changed, out.Unchanged = out.Added+counts.Added, out.Changed+counts.Changed, out.Unchanged+counts.Unchanged
	}
	writeJSON(w, http.StatusOK, out)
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
		badRequest(w, err.Error())
		return
	}
	var body struct {
		To string `json:"to"`
	}
	if err := readJSON(w, r, 64<<10, &body); err != nil {
		badRequest(w, err.Error())
		return
	}
	var to time.Time
	if body.To != "" {
		if to, err = time.Parse(time.RFC3339, body.To); err != nil {
			badRequest(w, "to must be an RFC 3339 time")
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
