// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"text/tabwriter"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path: []string{"cache", "calibrate"},
		Summary: "Fit each vendor model's replicas and affinity stickiness from the recorded calls, " +
			"for those with 500 calls in the window, and store the fits",
		Args: []Arg{
			{Name: "vendor", Kind: ArgString, Help: "only this vendor's models"},
			{Name: "since", Kind: ArgString, Help: "fit on calls started at or after this: a duration back from now (10m, 24h, 7d), " +
				"a date (2026-11-01, midnight UTC) or an RFC 3339 time (default 7 days back; the window is at most 31 days)"},
		},
		Write: true,
		Build: func(v Values) (Request, error) {
			var body struct {
				Vendor string `json:"vendor,omitempty"`
				Since  string `json:"since,omitempty"`
			}
			body.Vendor = v.String("vendor")
			if s := v.String("since"); s != "" {
				t, err := cacheTime("since", s, time.Now().UTC())
				if err != nil {
					return Request{}, err
				}
				body.Since = t
			}
			return Request{Method: "POST", Path: "/admin/v1/cache/calibrate", Body: body}, nil
		},
		Print: printCacheCalibrations,
	})
}

// printCacheCalibrations prints {"calibrations": [...]} as a table: vendor, model, replicas, stickiness, the error in
// percentage points with one decimal, and calls. A dry run's fits (id 0) end with a line saying nothing was stored.
func printCacheCalibrations(w io.Writer, body []byte) error {
	var ans struct {
		Calibrations []core.CacheCalibration `json:"calibrations"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if len(ans.Calibrations) == 0 {
		_, err := fmt.Fprintln(w, "No vendor model has 500 calls in the window.")
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "VENDOR\tMODEL\tREPLICAS\tSTICKINESS\tERROR\tCALLS")
	stored := false
	for _, c := range ans.Calibrations {
		fmt.Fprintf(tw, "%s\t%s\t%d\t%g\t%.1f pp\t%d\n", c.Vendor, c.VendorModel, c.Replicas, c.Stickiness, c.Error*100, c.Calls)
		stored = stored || c.ID != 0
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	if !stored {
		_, err := fmt.Fprintln(w, "(dry run: nothing was stored)")
		return err
	}
	return nil
}
