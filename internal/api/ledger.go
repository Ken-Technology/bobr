// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/ledger"
)

// Ledger rows from outside the gateway: POST /v1/ledger/calls takes rows another app posts and
// stores them untrusted, priced by bobr; POST /admin/v1/ledger/import takes an admin's NDJSON file
// and stores them trusted, with their own cost. Every row of a request is checked before any is stored.

const (
	ingestMaxBody = 8 << 20  // POST /v1/ledger/calls
	ingestMaxRows = 1000     // rows per POST /v1/ledger/calls
	importMaxBody = 64 << 20 // POST /admin/v1/ledger/import
	importMaxLine = 1 << 20  // one line of an import, its line end not counted
	importChunk   = 1000     // rows per InsertCalls of an import
)

// ingestResult is the answer of both routes.
type ingestResult struct {
	Inserted int64 `json:"inserted"`
	Skipped  int64 `json:"skipped"`
}

// ingestCalls is POST /v1/ledger/calls.
func (a *API) ingestCalls(w http.ResponseWriter, r *http.Request) {
	bad := func(msg string) { writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg) }
	var body struct {
		Calls []core.CallRow `json:"calls"`
	}
	if err := readJSON(w, r, ingestMaxBody, &body); err != nil {
		bad(err.Error())
		return
	}
	switch {
	case len(body.Calls) == 0:
		bad("calls is empty")
		return
	case len(body.Calls) > ingestMaxRows:
		bad(fmt.Sprintf("calls has %d rows; at most 1,000 per request", len(body.Calls)))
		return
	}
	p, now := principal(r), a.p.Clock.Now()
	snap := a.ingestSnapshot(p.Project)
	for i := range body.Calls {
		if err := ledger.Normalize(&body.Calls[i], snap.Operations, snap.Models, p.Project, p.Name, false, "ingest", now); err != nil {
			bad(fmt.Sprintf("calls[%d]: %v", i, err))
			return
		}
	}
	n, err := a.p.Store.InsertCalls(r.Context(), body.Calls)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, ingestResult{Inserted: n, Skipped: int64(len(body.Calls)) - n})
}

// importCalls is POST /admin/v1/ledger/import.
func (a *API) importCalls(w http.ResponseWriter, r *http.Request) {
	bad := func(msg string) { writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg) }
	p, now := principal(r), a.p.Clock.Now()
	snap := a.ingestSnapshot(p.Project)
	sc := bufio.NewScanner(http.MaxBytesReader(w, r.Body, importMaxBody))
	// ScanLines drops the line end; the buffer holds the longest line allowed and its CRLF.
	sc.Buffer(make([]byte, 0, 64<<10), importMaxLine+2)
	var rows []core.CallRow
	k := 0 // the number of the line being read, blank lines counted
	for sc.Scan() {
		k++
		line := sc.Bytes()
		if len(line) > importMaxLine {
			bad(fmt.Sprintf("line %d: longer than 1 MiB", k))
			return
		}
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		dec := json.NewDecoder(bytes.NewReader(line))
		dec.DisallowUnknownFields()
		var row core.CallRow
		if err := dec.Decode(&row); err != nil {
			bad(fmt.Sprintf("line %d: %v", k, err))
			return
		}
		if _, err := dec.Token(); err != io.EOF {
			bad(fmt.Sprintf("line %d: more than one JSON value", k))
			return
		}
		if row.ExternalID == "" {
			bad(fmt.Sprintf("line %d: external_id is required", k))
			return
		}
		if err := ledger.Normalize(&row, snap.Operations, snap.Models, p.Project, p.Name, true, "import", now); err != nil {
			bad(fmt.Sprintf("line %d: %v", k, err))
			return
		}
		rows = append(rows, row)
	}
	if err := sc.Err(); err != nil {
		var tooLarge *http.MaxBytesError
		switch {
		case errors.As(err, &tooLarge):
			bad("the body is over 64 MiB; bobr ledger import sends a file in batches")
		case errors.Is(err, bufio.ErrTooLong):
			bad(fmt.Sprintf("line %d: longer than 1 MiB", k+1))
		default:
			bad("the body could not be read")
		}
		return
	}
	if len(rows) == 0 {
		bad("the body has no rows")
		return
	}
	// Chunks stored before a failed one stay; their rows are skipped by external_id when the import runs again.
	var inserted int64
	for chunk := range slices.Chunk(rows, importChunk) {
		n, err := a.p.Store.InsertCalls(r.Context(), chunk)
		if err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		inserted += n
	}
	writeJSON(w, http.StatusOK, ingestResult{Inserted: inserted, Skipped: int64(len(rows)) - inserted})
}

// normalizeRow checks one posted row and fills what the server owns: the project, caller,
// trusted and source, the ids and defaults a row may leave out, the group and type from the
// registry, the cost of an untrusted row from bobr's price table, and an empty error_message on a
// sensitive row. It returns the first problem as an error whose text names the field, safe to
// answer as a 400 invalid message.
//
// It reads the project's registry snapshot for the row's group, type and price. The two ledger
// routes read the snapshot once per request and call ledger.Normalize, which holds the rules.
func (a *API) normalizeRow(row *core.CallRow, project, caller string, trusted bool, source string, now time.Time) error {
	snap := a.ingestSnapshot(project)
	return ledger.Normalize(row, snap.Operations, snap.Models, project, caller, trusted, source, now)
}

// ingestSnapshot returns the project's registry snapshot, or an empty one when it cannot be read:
// a row then gets group unsorted and type external, and an untrusted row costs 0 with source none.
func (a *API) ingestSnapshot(project string) *core.Snapshot {
	if snap, ok := a.readSnapshot(project); ok {
		return snap
	}
	return &core.Snapshot{}
}

// readSnapshot returns the project's registry snapshot, false when there is no registry or it cannot be
// read. A rule that keeps text only when no operation is sensitive reads it, and keeps no text on false.
func (a *API) readSnapshot(project string) (*core.Snapshot, bool) {
	if a.p.Registry == nil {
		return nil, false
	}
	snap, err := a.p.Registry.Snapshot(project)
	return snap, err == nil && snap != nil
}
