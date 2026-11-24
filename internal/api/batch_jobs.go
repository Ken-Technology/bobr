// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The native job routes. Each hands its body and query to Parts.Batch.Jobs, which checks and acts for the
// caller; a nil part answers not built.

// maxCancelBody is the largest body a cancel takes.
const maxCancelBody = 4 << 10

func (a *API) createBatchJob(w http.ResponseWriter, r *http.Request) {
	jobs := a.Parts().Batch.Jobs
	if jobs == nil {
		a.notBuilt(w, r)
		return
	}
	key := r.Header.Get(core.HeaderIdempotencyKey)
	if _, set := r.Header[http.CanonicalHeaderKey(core.HeaderIdempotencyKey)]; set &&
		(key == "" || len(key) > 256 || !utf8.ValidString(key) || strings.ContainsFunc(key, unicode.IsControl)) {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "Idempotency-Key must be 1 to 256 characters of text")
		return
	}
	var in core.BatchJobCreate
	if err := readBatchBody(w, r, core.BatchMaxAddBytes, false, &in); err != nil {
		a.writeBatchError(w, FormatAdmin, err)
		return
	}
	job, created, err := jobs.Create(r.Context(), principal(r), in, core.CreateOptions{IdempotencyKey: key, Source: core.JobSourceNative})
	if err != nil {
		a.writeBatchError(w, FormatAdmin, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, job)
}

func (a *API) listBatchJobs(w http.ResponseWriter, r *http.Request) { a.batchJobList(w, r) }

// listBatchJobsAdmin is the job list the web app reads with its session, which only admin routes take. It
// answers exactly what GET /v1/batch/jobs answers.
func (a *API) listBatchJobsAdmin(w http.ResponseWriter, r *http.Request) { a.batchJobList(w, r) }

// batchJobList is GET /v1/batch/jobs and GET /admin/v1/batch/jobs.
func (a *API) batchJobList(w http.ResponseWriter, r *http.Request) {
	jobs := a.Parts().Batch.Jobs
	if jobs == nil {
		a.notBuilt(w, r)
		return
	}
	q := r.URL.Query()
	f := core.JobFilter{State: core.BatchJobState(q.Get("state")), Operation: q.Get("operation"), Cursor: q.Get("cursor")}
	bad := func(msg string) { writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg) }
	switch f.State {
	case "", core.JobDraft, core.JobRunning, core.JobCanceling, core.JobCompleted, core.JobCanceled:
	default:
		bad("state must be draft, running, canceling, completed or canceled")
		return
	}
	n, ok := queryLimit(q.Get("limit"), 500)
	if !ok {
		bad("limit must be a whole number from 1 to 500")
		return
	}
	f.Limit = n
	page, err := jobs.List(r.Context(), principal(r), f)
	if err != nil {
		a.writeBatchError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (a *API) getBatchJob(w http.ResponseWriter, r *http.Request) {
	a.batchJobAct(w, r, func(jobs core.Jobs, p core.Principal, id string) (*core.BatchJob, error) {
		return jobs.Get(r.Context(), p, id)
	})
}

func (a *API) addBatchRows(w http.ResponseWriter, r *http.Request) {
	jobs := a.Parts().Batch.Jobs
	if jobs == nil {
		a.notBuilt(w, r)
		return
	}
	var in core.BatchRowsIn
	if err := readBatchBody(w, r, core.BatchMaxAddBytes, false, &in); err != nil {
		a.writeBatchError(w, FormatAdmin, err)
		return
	}
	added, err := jobs.AddRows(r.Context(), principal(r), r.PathValue("id"), in.Rows)
	if err != nil {
		a.writeBatchError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, added)
}

func (a *API) startBatchJob(w http.ResponseWriter, r *http.Request) {
	a.batchJobAct(w, r, func(jobs core.Jobs, p core.Principal, id string) (*core.BatchJob, error) {
		return jobs.Start(r.Context(), p, id)
	})
}

func (a *API) closeBatchJob(w http.ResponseWriter, r *http.Request) {
	a.batchJobAct(w, r, func(jobs core.Jobs, p core.Principal, id string) (*core.BatchJob, error) {
		return jobs.Close(r.Context(), p, id)
	})
}

func (a *API) cancelBatchJob(w http.ResponseWriter, r *http.Request) {
	a.batchJobAct(w, r, func(jobs core.Jobs, p core.Principal, id string) (*core.BatchJob, error) {
		var in core.BatchCancel
		if err := readBatchBody(w, r, maxCancelBody, true, &in); err != nil {
			return nil, err
		}
		return jobs.Cancel(r.Context(), p, id, in.Reason)
	})
}

// batchJobAct runs one act on the job of the path for the caller and answers 200 with the job.
func (a *API) batchJobAct(w http.ResponseWriter, r *http.Request, act func(jobs core.Jobs, p core.Principal, id string) (*core.BatchJob, error)) {
	jobs := a.Parts().Batch.Jobs
	if jobs == nil {
		a.notBuilt(w, r)
		return
	}
	job, err := act(jobs, principal(r), r.PathValue("id"))
	if err != nil {
		a.writeBatchError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (a *API) batchJobResults(w http.ResponseWriter, r *http.Request) {
	jobs := a.Parts().Batch.Jobs
	if jobs == nil {
		a.notBuilt(w, r)
		return
	}
	q := r.URL.Query()
	f := core.ResultFilter{State: core.RowState(q.Get("state")), After: q.Get("after")}
	bad := func(msg string) { writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg) }
	switch f.State {
	case "", core.RowQueued, core.RowRunning, core.RowSucceeded, core.RowFailed, core.RowCanceled:
	default:
		bad("state must be queued, running, succeeded, failed or canceled")
		return
	}
	n, ok := queryLimit(q.Get("limit"), core.BatchMaxResultsPage)
	if !ok {
		bad(fmt.Sprintf("limit must be a whole number from 1 to %d", core.BatchMaxResultsPage))
		return
	}
	f.Limit = n
	page, err := jobs.Results(r.Context(), principal(r), r.PathValue("id"), f)
	if err != nil {
		a.writeBatchError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

// queryLimit reads a limit query value: "" is 0 (the default), else a whole number from 1 to max.
func queryLimit(v string, max int) (int, bool) {
	if v == "" {
		return 0, true
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > max {
		return 0, false
	}
	return n, true
}

// readBatchBody decodes a JSON body of at most limit bytes into v, refusing unknown fields. A body over
// limit answers core.ErrTooLarge ("the body is larger than <limit> bytes"); other faults core.ErrInvalid.
// When optional is true an empty body leaves v as it is.
func readBatchBody(w http.ResponseWriter, r *http.Request, limit int64, optional bool, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	dec.DisallowUnknownFields()
	err := dec.Decode(v)
	var tooLarge *http.MaxBytesError
	switch {
	case err == nil:
	case errors.As(err, &tooLarge):
		return core.Errorf(core.ErrTooLarge, "the body is larger than %d bytes", limit)
	case errors.Is(err, io.EOF) && optional:
		return nil
	case errors.Is(err, io.EOF):
		return core.Errorf(core.ErrInvalid, "the body is empty; send a JSON object")
	default:
		return core.Errorf(core.ErrInvalid, "the body is not the JSON this route takes: %v", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		if errors.As(err, &tooLarge) {
			return core.Errorf(core.ErrTooLarge, "the body is larger than %d bytes", limit)
		}
		return core.Errorf(core.ErrInvalid, "the body has data after the JSON object")
	}
	return nil
}
