// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Vendor bills: an admin imports what each vendor billed per day, and anyone who can read compares those
// bills with the ledger.

// putBills upserts the bills of a CSV file: PUT /admin/v1/bills. It answers {"imported": N, "change": {...}},
// N the bills written (or with dry_run=true, that would be), and {"imported": 0} when nothing changed.
func (a *API) putBills(w http.ResponseWriter, r *http.Request) {
	reason, onBehalfOf, dryRun, err := audited(r)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	var body core.BillsImport
	if err := readJSON(w, r, 4<<20, &body); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	rows, err := parseBills(body.CSV)
	if err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	p := principal(r)
	audit := core.Audit{Reason: reason, Actor: p.Name, ActorKind: p.Kind, OnBehalfOf: onBehalfOf}
	ch, err := a.p.Store.PutBills(r.Context(), p.Project, rows, audit, dryRun)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	ans := struct {
		Imported int          `json:"imported"`
		Change   *core.Change `json:"change,omitempty"`
	}{Change: ch}
	if ch != nil {
		var after []json.RawMessage
		if err := json.Unmarshal(ch.After, &after); err != nil {
			a.writeStoreError(w, FormatAdmin, err)
			return
		}
		ans.Imported = len(after)
	}
	var vendors []string
	for _, b := range rows {
		vendors = append(vendors, b.Vendor)
	}
	slices.Sort(vendors)
	vendors = slices.Compact(vendors)
	msg := "bills imported"
	switch {
	case dryRun:
		msg = "bills import dry run"
	case ch == nil:
		msg = "bills import changed nothing"
	}
	a.p.Log.Info(msg, "project", p.Project, "rows", len(rows), "vendor_count", len(vendors),
		"vendors", vendors[:min(len(vendors), maxLoggedVendors)], "written", ans.Imported, "dry_run", dryRun)
	writeJSON(w, http.StatusOK, ans)
}

// maxLoggedVendors is how many vendors, by name, the bills import log line lists: an import may name 10,000.
const maxLoggedVendors = 20

// parseBills reads a bills file: the header vendor,day,amount_usd (trimmed, any case), then one row per
// vendor and day. Blank lines are skipped and fields are trimmed. An error names the line of the file.
// The store checks the vendor, the day and the amount.
func parseBills(content string) ([]core.VendorBill, error) {
	cr := csv.NewReader(strings.NewReader(strings.TrimPrefix(content, "\ufeff")))
	cr.FieldsPerRecord = -1
	cr.TrimLeadingSpace = true
	// next returns the next record that is not blank, and its line.
	next := func() ([]string, int, error) {
		for {
			rec, err := cr.Read()
			if err != nil {
				return nil, 0, err
			}
			if len(rec) == 1 && strings.TrimSpace(rec[0]) == "" {
				continue
			}
			line, _ := cr.FieldPos(0)
			return rec, line, nil
		}
	}
	header, _, err := next()
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, csvError(err)
	}
	want := []string{"vendor", "day", "amount_usd"}
	if !slices.EqualFunc(header, want, func(h, w string) bool { return strings.EqualFold(strings.TrimSpace(h), w) }) {
		return nil, errors.New("the first line must be vendor,day,amount_usd")
	}
	var bills []core.VendorBill
	for {
		rec, line, err := next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, csvError(err)
		}
		if len(rec) != 3 {
			return nil, fmt.Errorf("line %d: a row has 3 fields, vendor,day,amount_usd, not %d", line, len(rec))
		}
		amount := strings.TrimSpace(rec[2])
		f, err := strconv.ParseFloat(amount, 64)
		if err != nil {
			return nil, fmt.Errorf("line %d: amount_usd %q is not a number", line, amount)
		}
		bills = append(bills, core.VendorBill{Vendor: strings.TrimSpace(rec[0]), Day: strings.TrimSpace(rec[1]), AmountUSD: f})
	}
	if len(bills) == 0 {
		return nil, errors.New("the file has no bills")
	}
	return bills, nil
}

// csvError is a CSV syntax error as "line N: ...".
func csvError(err error) error {
	var pe *csv.ParseError
	if errors.As(err, &pe) {
		return fmt.Errorf("line %d: %v", pe.Line, pe.Err)
	}
	return err
}

// reconcileBills compares the bills with the ledger: GET /admin/v1/bills/reconcile. since and until are
// YYYY-MM-DD; until defaults to tomorrow (UTC), so today is in, and since to 31 days before until.
// tolerance defaults to 0.05. The answer is {"rows": [...], "tolerance": t}, t the tolerance applied.
func (a *API) reconcileBills(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	y, m, d := time.Now().UTC().Date()
	until := time.Date(y, m, d+1, 0, 0, 0, 0, time.UTC)
	if v := q.Get("until"); v != "" {
		t, err := time.Parse(time.DateOnly, v)
		if err != nil {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "until must be YYYY-MM-DD")
			return
		}
		until = t
	}
	since := until.AddDate(0, 0, -31)
	if v := q.Get("since"); v != "" {
		t, err := time.Parse(time.DateOnly, v)
		if err != nil {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "since must be YYYY-MM-DD")
			return
		}
		since = t
	}
	tolerance := 0.05
	if v := q.Get("tolerance"); v != "" {
		t, err := strconv.ParseFloat(v, 64)
		if err != nil {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "tolerance must be a number from 0 to 1")
			return
		}
		tolerance = t
	}
	p := principal(r)
	rows, err := a.p.Store.ReconcileBills(r.Context(), core.BillFilter{Project: p.Project, Vendor: q.Get("vendor"),
		Since: since, Until: until, Tolerance: tolerance})
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if rows == nil {
		rows = []core.BillReconcileRow{}
	}
	if tolerance == 0 {
		tolerance = 0.05 // what the store applies for 0
	}
	writeJSON(w, http.StatusOK, struct {
		Rows      []core.BillReconcileRow `json:"rows"`
		Tolerance float64                 `json:"tolerance"`
	}{rows, tolerance})
}
