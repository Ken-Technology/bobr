// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The outcome routes: the business results an app reports per unit after its calls, and their list.

const (
	outcomesMaxBody = 1 << 20 // POST /v1/outcomes
	outcomesMaxRows = 500     // outcomes per POST /v1/outcomes
	// outcomesFlushWait bounds how long POST /v1/outcomes waits for the ledger to write the calls its
	// outcomes name.
	outcomesFlushWait = 2 * time.Second
)

// outcomeInput is one outcome of POST /v1/outcomes, as the OpenAPI file's OutcomeInput.
type outcomeInput struct {
	Name       string   `json:"name"`
	Unit       string   `json:"unit"`
	Tenant     string   `json:"tenant"`
	Entity     string   `json:"entity"`
	CallID     string   `json:"call_id"`
	Value      *float64 `json:"value"`
	At         *string  `json:"at"` // parsed by check, so a bad one is refused without being repeated
	ExternalID string   `json:"external_id"`
}

// check returns o's time (zero when o has none) and the first problem of o as text that names the field and
// never its value, or "".
func (o outcomeInput) check() (time.Time, string) {
	if !core.ValidName(o.Name) {
		return time.Time{}, "name must be 1 to 128 of a-z, 0-9, '.', '_' and '-'"
	}
	set := 0
	for _, f := range []struct{ name, v string }{
		{"unit", o.Unit}, {"tenant", o.Tenant}, {"entity", o.Entity}, {"call_id", o.CallID}, {"external_id", o.ExternalID},
	} {
		if !plainText(f.v, maxCallField) {
			return time.Time{}, fmt.Sprintf("%s must be at most %d bytes of plain text", f.name, maxCallField)
		}
		if f.v != "" && f.name != "external_id" {
			set++
		}
	}
	if set != 1 {
		return time.Time{}, "set exactly one of unit, tenant, entity and call_id"
	}
	if o.Value != nil && (math.IsNaN(*o.Value) || math.IsInf(*o.Value, 0)) {
		return time.Time{}, "value must be a finite number"
	}
	var at time.Time
	if o.At != nil {
		if err := at.UnmarshalText([]byte(*o.At)); err != nil {
			return time.Time{}, "at must be an RFC 3339 time, like 2026-11-24T10:03:00Z"
		}
	}
	return at.UTC(), ""
}

// postOutcomes answers POST /v1/outcomes: stores the business outcomes an app reports. Every outcome is
// checked before any is stored. A store failure answers 503 unavailable, so the app retries later; its
// external ids make the retry safe.
func (a *API) postOutcomes(w http.ResponseWriter, r *http.Request) {
	bad := func(msg string) { writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg) }
	var body struct {
		Outcomes []outcomeInput `json:"outcomes"`
	}
	if err := readJSON(w, r, outcomesMaxBody, &body); err != nil {
		bad(err.Error())
		return
	}
	if len(body.Outcomes) == 0 || len(body.Outcomes) > outcomesMaxRows {
		bad("outcomes must hold 1 to 500 outcomes")
		return
	}
	now := a.p.Clock.Now().UTC()
	outs := make([]core.Outcome, len(body.Outcomes))
	byCall := false
	for i, in := range body.Outcomes {
		at, msg := in.check()
		if msg != "" {
			bad(fmt.Sprintf("outcomes[%d]: %s", i, msg))
			return
		}
		o := core.Outcome{Name: in.Name, Unit: in.Unit, Tenant: in.Tenant, Entity: in.Entity, CallID: in.CallID,
			Value: 1, At: now, ExternalID: in.ExternalID}
		if in.Value != nil {
			o.Value = *in.Value
		}
		if in.At != nil {
			o.At = at
		}
		byCall = byCall || core.ValidID(in.CallID)
		outs[i] = o
	}
	// A call's ledger row is written up to 200 ms after the call answers. Flush first, so an outcome posted
	// right after its call finds that row and takes its unit, tenant and entity. Best effort: when the ledger
	// is slower than outcomesFlushWait, the outcome is stored with only its call id.
	if f, ok := a.p.Ledger.(interface{ Flush(context.Context) error }); ok && byCall {
		ctx, cancel := context.WithTimeout(r.Context(), outcomesFlushWait)
		_ = f.Flush(ctx)
		cancel()
	}
	project := principal(r).Project
	inserted, duplicates, err := a.p.Store.InsertOutcomes(r.Context(), project, outs)
	switch {
	case errors.Is(err, core.ErrInvalid):
		a.writeStoreError(w, FormatAdmin, err)
		return
	case err != nil:
		a.p.Log.Warn("outcomes not stored", "project", project, "err", err)
		writeError(w, FormatAdmin, http.StatusServiceUnavailable, "unavailable", "bobr cannot store outcomes right now; try again")
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Inserted   int64 `json:"inserted"`
		Duplicates int64 `json:"duplicates"`
	}{inserted, duplicates})
}

// listOutcomes answers GET /admin/v1/outcomes: one page of outcomes, newest first.
func (a *API) listOutcomes(w http.ResponseWriter, r *http.Request) {
	bad := func(msg string) { writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg) }
	q := r.URL.Query()
	if msg := textFilters(q, "name", "unit", "tenant", "entity"); msg != "" {
		bad(msg)
		return
	}
	f := core.OutcomeFilter{Name: q.Get("name"), Unit: q.Get("unit"), Tenant: q.Get("tenant"), Entity: q.Get("entity"),
		Cursor: q.Get("cursor")}
	if v := q.Get("since"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			bad("since must be an RFC 3339 time, like 2026-01-02T15:04:05Z")
			return
		}
		f.Since = t
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 500 {
			bad("limit must be a whole number from 1 to 500")
			return
		}
		f.Limit = n
	}
	outs, next, err := a.p.Store.ListOutcomes(r.Context(), principal(r).Project, f)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if outs == nil {
		outs = []core.Outcome{}
	}
	writeJSON(w, http.StatusOK, struct {
		Outcomes   []core.Outcome `json:"outcomes"`
		NextCursor string         `json:"next_cursor"`
	}{outs, next})
}
