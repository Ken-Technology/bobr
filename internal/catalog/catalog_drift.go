// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"text/tabwriter"
)

func init() {
	register(Command{
		Path:    []string{"catalog", "drift"},
		Summary: "Compare the cost vendors report for calls with the cost at bobr's price, per vendor and model",
		Args:    []Arg{{Name: "days", Kind: ArgInt, Help: "the days to look back, 1 to 90 (default 7)"}},
		Build: func(v Values) (Request, error) {
			q := url.Values{}
			if v.Has("days") {
				q.Set("days", strconv.Itoa(v.Int("days")))
			}
			return Request{Method: "GET", Path: "/admin/v1/catalog/drift", Query: q}, nil
		},
		Print: printDrift,
	})
}

// driftAnswer is the answer of GET /admin/v1/catalog/drift.
type driftAnswer struct {
	Rows []struct {
		Vendor       string  `json:"vendor"`
		Model        string  `json:"model"`
		ModelVersion int64   `json:"model_version"`
		Calls        int64   `json:"calls"`
		ReportedUSD  float64 `json:"reported_usd"`
		ListUSD      float64 `json:"list_usd"`
		Ratio        float64 `json:"ratio"`
		Drifting     bool    `json:"drifting"`
	} `json:"rows"`
	UnpricedCalls int64  `json:"unpriced_calls"`
	Note          string `json:"note"`
}

// printDrift prints one line per vendor, model and model version, then the calls that had no price; with no rows,
// the note.
func printDrift(w io.Writer, body []byte) error {
	var ans driftAnswer
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if len(ans.Rows) == 0 {
		fmt.Fprintln(w, ans.Note)
	} else {
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "VENDOR\tMODEL\tVERSION\tCALLS\tREPORTED\tLIST\tRATIO\tDRIFT")
		for _, r := range ans.Rows {
			drift := "no"
			if r.Drifting {
				drift = "yes"
			}
			fmt.Fprintf(tw, "%s\t%s\t%d\t%d\t%s\t%s\t%.2f\t%s\n", r.Vendor, r.Model, r.ModelVersion, r.Calls,
				estimateUSD(r.ReportedUSD), estimateUSD(r.ListUSD), r.Ratio, drift)
		}
		if err := tw.Flush(); err != nil {
			return err
		}
	}
	if ans.UnpricedCalls > 0 {
		calls := "calls"
		if ans.UnpricedCalls == 1 {
			calls = "call"
		}
		_, err := fmt.Fprintf(w, "%d %s had no price\n", ans.UnpricedCalls, calls)
		return err
	}
	return nil
}
