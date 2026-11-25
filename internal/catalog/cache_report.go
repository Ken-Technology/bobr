// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"text/tabwriter"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// cacheReportWhen is the help of a --since or --until of the prediction commands.
const cacheReportWhen = "a duration back from now (10m, 24h, 7d), a date (2026-11-01, midnight UTC) or an RFC 3339 time"

func init() {
	register(Command{
		Path:    []string{"cache", "report"},
		Summary: "Show the predicted, modeled and achieved prompt cache shares per operation, variant and vendor, with tiers and the 30-day error",
		Args: []Arg{
			{Name: "op", Kind: ArgString, Help: "only this operation"},
			{Name: "since", Kind: ArgString, Help: "the days from this one: " + cacheReportWhen + " (default 7 days back)"},
			{Name: "until", Kind: ArgString, Help: "the days before this: " + cacheReportWhen + " (default now)"},
		},
		Build: func(v Values) (Request, error) {
			q := url.Values{}
			if s := v.String("op"); s != "" {
				q.Set("operation", s)
			}
			now := time.Now().UTC()
			for _, k := range []string{"since", "until"} {
				if s := v.String(k); s != "" {
					t, err := cacheTime(k, s, now)
					if err != nil {
						return Request{}, err
					}
					q.Set(k, t)
				}
			}
			return Request{Method: "GET", Path: "/admin/v1/cache/report", Query: q}, nil
		},
		Print: printCacheReport,
	})
	register(Command{
		Path:    []string{"cache", "refresh"},
		Summary: "Recompute the prompt cache prediction rows of a window now and raise their alerts",
		Args: []Arg{
			{Name: "op", Kind: ArgString, Help: "only this operation (default every operation)"},
			{Name: "since", Kind: ArgString, Help: "the window starts here: " + cacheReportWhen + " (default 24 hours back)"},
		},
		Mutates: true,
		Build: func(v Values) (Request, error) {
			body := map[string]any{}
			if s := v.String("op"); s != "" {
				body["operation"] = s
			}
			if s := v.String("since"); s != "" {
				t, err := cacheTime("since", s, time.Now().UTC())
				if err != nil {
					return Request{}, err
				}
				body["since"] = t
			}
			return Request{Method: "POST", Path: "/admin/v1/cache/refresh", Body: body}, nil
		},
		Print: func(w io.Writer, body []byte) error {
			var ans core.CacheRefreshResult
			if err := json.Unmarshal(body, &ans); err != nil {
				return err
			}
			_, err := fmt.Fprintf(w, "Wrote %d prediction rows; raised %d alerts.\n", ans.Rows, ans.Alerts)
			return err
		},
	})
}

// cacheReportShare is a share as a percentage with one decimal, or "-" for null.
func cacheReportShare(p *float64) string {
	if p == nil {
		return "-"
	}
	return fmt.Sprintf("%.1f%%", *p*100)
}

// printCacheReport prints core.CacheReport as a text/tabwriter table, one line per row in the answer's order:
// OPERATION, VARIANT, VENDOR, CALLS, PREDICTED, MODELED, ACHIEVED (the read shares), TIER and ERROR 30D, each share
// a percentage with one decimal or "-" for null. No rows prints "no prediction rows in this period".
func printCacheReport(w io.Writer, body []byte) error {
	var ans core.CacheReport
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if len(ans.Rows) == 0 {
		_, err := fmt.Fprintln(w, "no prediction rows in this period")
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "OPERATION\tVARIANT\tVENDOR\tCALLS\tPREDICTED\tMODELED\tACHIEVED\tTIER\tERROR 30D")
	for _, r := range ans.Rows {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%s\t%s\t%s\t%s\t%s\n", r.Operation, r.Variant, r.Vendor, r.Calls,
			cacheReportShare(r.PredictedRead), cacheReportShare(r.ModeledRead), cacheReportShare(r.AchievedRead), r.Tier,
			cacheReportShare(r.Error30d))
	}
	return tw.Flush()
}
