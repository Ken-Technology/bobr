// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Datasets and their cases. A labels dataset is written only by the label queue and label import:
// these routes create cases datasets only and refuse to write a labels dataset's cases.

const (
	maxCasesBody     = 32 << 20 // the largest putCases body
	maxCaseLine      = 4 << 20  // the longest NDJSON line of a putCases body
	defaultCaseLimit = 100
	maxCaseLimit     = 5000
)

// datasetAudit reads the audited write's headers into a core.Audit. Its error answers 400 invalid.
func datasetAudit(r *http.Request) (core.Audit, bool, error) {
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		return core.Audit{}, false, err
	}
	p := principal(r)
	return core.Audit{Reason: reason, Actor: p.Name, ActorKind: p.Kind, OnBehalfOf: onBehalfOf}, dryRun, nil
}

// adminBadRequest answers 400 invalid with message, in the admin format.
func adminBadRequest(w http.ResponseWriter, message string) {
	writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", message)
}

// changeResult is the answer of a write that answers its change: null when nothing changed.
type changeResult struct {
	Change *core.Change `json:"change"`
}

func (a *API) listDatasets(w http.ResponseWriter, r *http.Request) {
	ds, err := a.p.Store.ListDatasets(r.Context(), principal(r).Project)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Datasets []core.Dataset `json:"datasets"`
	}{ds})
}

func (a *API) putDataset(w http.ResponseWriter, r *http.Request) {
	audit, dryRun, err := datasetAudit(r)
	if err != nil {
		adminBadRequest(w, err.Error())
		return
	}
	var body struct {
		Kind        string `json:"kind"`
		Subject     string `json:"subject"`
		Operation   string `json:"operation"`
		Rubric      string `json:"rubric"`
		Description string `json:"description"`
	}
	if err := readJSON(w, r, 64<<10, &body); err != nil {
		adminBadRequest(w, err.Error())
		return
	}
	switch {
	case body.Kind != "" && body.Kind != core.DatasetCases:
		adminBadRequest(w, "a labels dataset is written only by the label queue and label import")
		return
	case body.Subject != "" && !slices.Contains(core.EvalSubjects, body.Subject):
		adminBadRequest(w, "subject must be call, trace or session")
		return
	case body.Subject != "" && body.Subject != core.SubjectCall && body.Operation != "":
		adminBadRequest(w, fmt.Sprintf("a %s dataset names no operation", body.Subject))
		return
	}
	d, ch, err := a.createCasesDataset(r.Context(), principal(r).Project, core.Dataset{
		Name: r.PathValue("name"), Subject: body.Subject, Operation: body.Operation, Rubric: body.Rubric, Description: body.Description,
	}, audit, dryRun)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Dataset *core.Dataset `json:"dataset"`
		Change  *core.Change  `json:"change"`
	}{d, ch})
}

// createCasesDataset creates a cases dataset, after checking that the operation it names exists: the code putDataset
// and the A/B replay run. A missing operation is an error wrapping core.ErrInvalid.
func (a *API) createCasesDataset(ctx context.Context, project string, d core.Dataset, audit core.Audit, dryRun bool) (*core.Dataset, *core.Change, error) {
	if d.Operation != "" {
		if _, err := a.p.Store.GetObject(ctx, project, core.KindOperation, d.Operation); err != nil {
			if errors.Is(err, core.ErrNotFound) {
				return nil, nil, core.Errorf(core.ErrInvalid, "operation %s does not exist", d.Operation)
			}
			return nil, nil, err
		}
	}
	d.Kind = core.DatasetCases
	return a.p.Store.CreateDataset(ctx, project, d, audit, dryRun)
}

func (a *API) getDataset(w http.ResponseWriter, r *http.Request) {
	d, err := a.p.Store.GetDataset(r.Context(), principal(r).Project, r.PathValue("name"))
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (a *API) deleteDataset(w http.ResponseWriter, r *http.Request) {
	audit, dryRun, err := datasetAudit(r)
	if err != nil {
		adminBadRequest(w, err.Error())
		return
	}
	p, name := principal(r), r.PathValue("name")
	d, err := a.p.Store.GetDataset(r.Context(), p.Project, name)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	if d.Kind == core.DatasetLabels && p.Role != core.RoleAdmin {
		a.writeEvalError(w, core.Errorf(core.ErrForbidden, "deleting a labels dataset needs an admin key"))
		return
	}
	ch, err := a.p.Store.DeleteDataset(r.Context(), p.Project, name, audit, dryRun)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, changeResult{ch})
}

func (a *API) listCases(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var f core.CaseFilter
	if v := q.Get("as_of"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			adminBadRequest(w, "as_of must be an RFC 3339 time")
			return
		}
		f.AsOf = t
	}
	split := q.Get("split")
	switch split {
	case "", core.SplitDev, core.SplitHoldout, core.SplitAll:
	default:
		adminBadRequest(w, "split must be dev, holdout or all")
		return
	}
	includeHoldout := false
	if v := q.Get("include_holdout"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			adminBadRequest(w, "include_holdout must be true or false")
			return
		}
		includeHoldout = b
	}
	f.Cursor = q.Get("cursor")
	f.Limit = defaultCaseLimit
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxCaseLimit {
			adminBadRequest(w, "limit must be 1 to 5000")
			return
		}
		f.Limit = n
	}
	p := principal(r)
	switch {
	case !includeHoldout && split == core.SplitHoldout:
		adminBadRequest(w, "held-out cases need include_holdout=true")
		return
	case !includeHoldout:
		f.Split = core.SplitDev
	case !core.SeesHoldout(p):
		a.writeEvalError(w, core.Errorf(core.ErrForbidden, "held-out case"))
		return
	default:
		f.Split = split
	}
	cases, next, err := a.p.Store.ListCases(r.Context(), a.p.EvalKeys, p.Project, r.PathValue("name"), f)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Cases      []core.Case `json:"cases"`
		NextCursor string      `json:"next_cursor,omitempty"`
	}{cases, next})
}

// writableCases reads the dataset of a case write and answers false, having answered the request,
// when it is missing or a labels dataset.
func (a *API) writableCases(w http.ResponseWriter, r *http.Request) bool {
	name := r.PathValue("name")
	d, err := a.p.Store.GetDataset(r.Context(), principal(r).Project, name)
	if err != nil {
		a.writeEvalError(w, err)
		return false
	}
	if d.Kind == core.DatasetLabels {
		adminBadRequest(w, fmt.Sprintf("dataset %s is written only by the label queue and label import", name))
		return false
	}
	return true
}

func (a *API) putCases(w http.ResponseWriter, r *http.Request) {
	audit, dryRun, err := datasetAudit(r)
	if err != nil {
		adminBadRequest(w, err.Error())
		return
	}
	at, ok := a.casesAt(w, r)
	if !ok {
		return
	}
	if !a.writableCases(w, r) {
		return
	}
	var cases []core.Case
	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt == "application/x-ndjson" {
		if cases, err = readCaseLines(w, r); err != nil {
			adminBadRequest(w, err.Error())
			return
		}
	} else if err := readJSON(w, r, maxCasesBody, &cases); err != nil {
		adminBadRequest(w, err.Error())
		return
	}
	p := principal(r)
	var counts core.CaseCounts
	if at.IsZero() {
		counts, _, err = a.p.Store.PutCases(r.Context(), a.p.EvalKeys, p.Project, r.PathValue("name"), cases, audit, dryRun)
	} else {
		counts, _, err = a.p.Store.PutCasesAt(r.Context(), a.p.EvalKeys, p.Project, r.PathValue("name"), cases, at, audit, dryRun)
	}
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, counts)
}

// casesAt reads putCases' ?at, the time the write is dated: admin keys only, an RFC 3339 time after
// 2000-01-01T00:00:00Z and not after now. Zero when absent. When it answers false it has answered the request.
func (a *API) casesAt(w http.ResponseWriter, r *http.Request) (time.Time, bool) {
	raw := r.URL.Query().Get("at")
	if raw == "" {
		return time.Time{}, true
	}
	if !RoleAtLeast(principal(r).Role, core.RoleAdmin) {
		writeError(w, FormatAdmin, http.StatusForbidden, "forbidden", "at needs an admin key")
		return time.Time{}, false
	}
	at, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		adminBadRequest(w, "at must be an RFC 3339 time, like 2025-03-01T10:00:00Z")
		return time.Time{}, false
	}
	if !pastTime(at, a.p.Clock.Now()) {
		adminBadRequest(w, "at must be after 2000-01-01T00:00:00Z and not after now")
		return time.Time{}, false
	}
	return at.UTC().Truncate(time.Microsecond), true
}

// readCaseLines reads an NDJSON body: one case per non-blank line, unknown fields refused. Its
// error names the line and is safe to answer.
func readCaseLines(w http.ResponseWriter, r *http.Request) ([]core.Case, error) {
	sc := bufio.NewScanner(http.MaxBytesReader(w, r.Body, maxCasesBody))
	sc.Buffer(make([]byte, 0, 64<<10), maxCaseLine)
	cases := []core.Case{}
	n := 0 // the number of the line being read, blank lines counted
	for sc.Scan() {
		n++
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		dec := json.NewDecoder(bytes.NewReader(line))
		dec.DisallowUnknownFields()
		var c core.Case
		if err := dec.Decode(&c); err != nil {
			// The body limit cuts the line it falls in, and the scanner answers that cut line before its error.
			var tooLarge *http.MaxBytesError
			if errors.As(sc.Err(), &tooLarge) {
				return nil, fmt.Errorf("the body is larger than %d bytes", maxCasesBody)
			}
			return nil, fmt.Errorf("line %d: %v", n, err)
		}
		if _, err := dec.Token(); err != io.EOF {
			return nil, fmt.Errorf("line %d: more than one JSON value", n)
		}
		cases = append(cases, c)
	}
	if err := sc.Err(); err != nil {
		var tooLarge *http.MaxBytesError
		switch {
		case errors.As(err, &tooLarge):
			return nil, fmt.Errorf("the body is larger than %d bytes", maxCasesBody)
		case errors.Is(err, bufio.ErrTooLong):
			return nil, fmt.Errorf("line %d: longer than 4 MiB", n+1)
		}
		return nil, err
	}
	return cases, nil
}

func (a *API) deleteCase(w http.ResponseWriter, r *http.Request) {
	audit, dryRun, err := datasetAudit(r)
	if err != nil {
		adminBadRequest(w, err.Error())
		return
	}
	if !a.writableCases(w, r) {
		return
	}
	ch, err := a.p.Store.DeleteCase(r.Context(), principal(r).Project, r.PathValue("name"), r.PathValue("case"), audit, dryRun)
	if err != nil {
		a.writeEvalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, changeResult{ch})
}
