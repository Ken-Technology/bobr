// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/url"
	"strconv"
	"text/tabwriter"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Vendor bills: import what each vendor billed per day, and compare those bills with the ledger.

func init() {
	register(Command{
		Path:    []string{"bills", "import"},
		Summary: "Import what each vendor billed per day from a CSV file with the header vendor,day,amount_usd, and record the change",
		Args: []Arg{
			{Name: "file", Kind: ArgString, Positional: true, Required: true, File: true,
				Help: "the CSV file: a header vendor,day,amount_usd, then one row per vendor and UTC day; on the CLI, - reads standard input"},
		},
		Write:       true,
		NeedsReason: true,
		Build: func(v Values) (Request, error) {
			// The server parses and checks the file.
			return Request{Method: "PUT", Path: "/admin/v1/bills", Body: core.BillsImport{CSV: v.String("file")}}, nil
		},
		Print: printBillsImport,
	})
	register(Command{
		Path:    []string{"bills", "reconcile"},
		Summary: "Compare each vendor's imported bills with the ledger, per UTC day, and flag a difference over the tolerance",
		Args: []Arg{
			{Name: "since", Kind: ArgString, Help: "only days from this date, YYYY-MM-DD (default: 31 days before --until)"},
			{Name: "until", Kind: ArgString, Help: "only days before this date, YYYY-MM-DD (default: tomorrow, so today is in)"},
			{Name: "vendor", Kind: ArgString, Help: "only this vendor"},
			{Name: "tolerance", Kind: ArgFloat, Default: "0.05",
				Help: "the share of the bill a difference may be before it is flagged"},
		},
		Build: func(v Values) (Request, error) {
			q := url.Values{}
			for _, name := range []string{"since", "until"} {
				if !v.Has(name) {
					continue
				}
				s := v.String(name)
				if _, err := time.Parse(time.DateOnly, s); err != nil {
					return Request{}, fmt.Errorf("--%s must be a date like 2026-11-20, not %q", name, s)
				}
				q.Set(name, s)
			}
			if s := v.String("vendor"); s != "" {
				q.Set("vendor", s)
			}
			q.Set("tolerance", strconv.FormatFloat(v.Float("tolerance"), 'f', -1, 64))
			return Request{Method: "GET", Path: "/admin/v1/bills/reconcile", Query: q}, nil
		},
		Print: printBillsReconcile,
	})
}

// printBillsImport prints "imported N bills (change 12)", or on a dry run "would import N bills" and then
// "dry run: nothing was written", or "no changes" when the answer has no change.
func printBillsImport(w io.Writer, body []byte) error {
	var ans struct {
		Imported int          `json:"imported"`
		Change   *core.Change `json:"change"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	var err error
	switch {
	case ans.Change == nil:
		_, err = fmt.Fprintln(w, "no changes")
	case ans.Change.ID == 0:
		_, err = fmt.Fprintf(w, "would import %d bills\ndry run: nothing was written\n", ans.Imported)
	default:
		_, err = fmt.Fprintf(w, "imported %d bills (change %d)\n", ans.Imported, ans.Change.ID)
	}
	return err
}

// printBillsReconcile prints the rows as a text/tabwriter table, money with 6 decimals, "-" for a day with
// no bill and "!" in FLAG for a flagged day, then "N of M days differ by more than 5%", M the days with a
// bill and 5% the tolerance the answer applied. No rows prints "no ledger rows and no bills in this period".
func printBillsReconcile(w io.Writer, body []byte) error {
	var ans struct {
		Rows      []core.BillReconcileRow `json:"rows"`
		Tolerance *float64                `json:"tolerance"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	tolerance := 0.05
	if ans.Tolerance != nil {
		tolerance = *ans.Tolerance
	}
	if len(ans.Rows) == 0 {
		_, err := fmt.Fprintln(w, "no ledger rows and no bills in this period")
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "VENDOR\tDAY\tLEDGER (TRUSTED)\tLEDGER\tBILLED\tDIFF\tDIFF %\tFLAG")
	billed, flagged := 0, 0
	for _, r := range ans.Rows {
		bill, diff, pct, flag := "-", "-", "-", ""
		if r.BilledUSD != nil {
			billed++
			bill = fmt.Sprintf("%.6f", *r.BilledUSD)
			diff = fmt.Sprintf("%.6f", r.Diff)
			pct = strconv.FormatFloat(r.DiffPct*100, 'f', 2, 64) + "%"
		}
		if r.Flag {
			flagged++
			flag = "!"
		}
		fmt.Fprintf(tw, "%s\t%s\t%.6f\t%.6f\t%s\t%s\t%s\t%s\n", r.Vendor, r.Day, r.LedgerTrustedUSD, r.LedgerUSD, bill, diff, pct, flag)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	_, err := fmt.Fprintf(w, "%d of %d days differ by more than %s%%\n", flagged, billed,
		strconv.FormatFloat(math.Round(tolerance*1e4)/100, 'f', -1, 64))
	return err
}
