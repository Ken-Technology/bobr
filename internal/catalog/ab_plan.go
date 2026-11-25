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

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"ab", "plan"},
		Summary: "Show how many units and days a 50/50 test on an operation needs to find a relative change in a call metric",
		Args: []Arg{
			{Name: "op", Kind: ArgString, Required: true, Help: "the operation"},
			{Name: "metric", Kind: ArgString, Required: true, Help: "a call metric, such as cost_per_call"},
			{Name: "mde", Kind: ArgFloat, Required: true, Help: "the smallest relative change worth finding, above 0 and below 1, such as 0.05"},
			{Name: "alpha", Kind: ArgFloat, Help: "the false positive rate, above 0 and at most 0.2 (default 0.05)"},
			{Name: "power", Kind: ArgFloat, Help: "the chance to find the change when it is there, from 0.5 to 0.99 (default 0.8)"},
			{Name: "share", Kind: ArgFloat, Help: "the share of the operation's traffic the test gets, both arms together, above 0 and at most 1 (default 1)"},
			{Name: "since", Kind: ArgString, Help: "read calls from this RFC 3339 time, or this far back like 14d or 36h (default 14d)"},
			{Name: "variant", Kind: ArgString, Help: "read only this variant's calls, such as the control's (default every variant)"},
			{Name: "unit", Kind: ArgString, Help: "what the test randomizes: unit, tenant, entity or call (default unit)"},
		},
		Build: func(v Values) (Request, error) {
			q := url.Values{}
			for _, name := range []string{"metric", "since", "variant", "unit"} {
				if v.Has(name) {
					q.Set(name, v.String(name))
				}
			}
			for _, name := range []string{"mde", "alpha", "power", "share"} {
				if v.Has(name) {
					q.Set(name, strconv.FormatFloat(v.Float(name), 'f', -1, 64))
				}
			}
			return Request{Method: "GET", Path: "/admin/v1/operations/" + url.PathEscape(v.String("op")) + "/plan", Query: q}, nil
		},
		Print: printPlan,
	})
}

// printPlan prints a plan in three lines, such as:
//
//	support.draft, cost_per_call, since 2026-11-11: 200 units, 200 a day
//	baseline 0.0041976, per-unit variance 1.907e-07
//	to find a 5% change: 207 units per arm sequential (3 days at 100% traffic), 68 fixed (1 day)
func printPlan(w io.Writer, body []byte) error {
	var p core.Plan
	if err := json.Unmarshal(body, &p); err != nil {
		return err
	}
	_, err := fmt.Fprintf(w, "%s, %s, since %s: %d units, %s a day\nbaseline %s, per-unit variance %s\n"+
		"to find a %s%% change: %d units per arm sequential (%s at %s%% traffic), %d fixed (%s)\n",
		p.Operation, p.Metric, p.Since.UTC().Format("2006-01-02"), p.Units, strconv.FormatFloat(math.Round(p.UnitsPerDay*10)/10, 'f', -1, 64),
		strconv.FormatFloat(p.Baseline, 'g', 5, 64), strconv.FormatFloat(p.UnitVariance, 'g', 4, 64),
		strconv.FormatFloat(p.MDE*100, 'g', 4, 64), p.UnitsPerArm.Sequential, planDays(p.Days), strconv.FormatFloat(p.Share*100, 'g', 4, 64),
		p.UnitsPerArm.Fixed, planDays(p.DaysFixed))
	return err
}

// planDays is "1 day" or "<n> days".
func planDays(n int64) string {
	if n == 1 {
		return "1 day"
	}
	return strconv.FormatInt(n, 10) + " days"
}
