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
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"spend"},
		Summary: "Show calls, cost and tokens, summed by group, operation, model, vendor, tier, status, day, run, lane, experiment, source, payer, tenant, variant or caller",
		Args: []Arg{
			{Name: "by", Kind: ArgString, Default: "group", Help: "what each row sums: group, operation, model, vendor, tier, status, day, run, lane, experiment, source, payer, tenant, variant or caller"},
			{Name: "interval", Kind: ArgString, Help: "day: split every row by UTC day (not with --by day)"},
			{Name: "since", Kind: ArgString, Help: "only calls started at or after this date (2026-10-01, midnight UTC) or RFC 3339 time"},
			{Name: "until", Kind: ArgString, Help: "only calls started before this date (2026-11-01, midnight UTC) or RFC 3339 time"},
			{Name: "group", Kind: ArgString, Help: "only calls of this group"},
			{Name: "op", Kind: ArgString, Help: "only calls of this operation"},
			{Name: "payer", Kind: ArgString, Help: "only calls paid by: operator or tenant"},
			{Name: "tenant", Kind: ArgString, Help: "only calls for this tenant"},
			{Name: "caller", Kind: ArgString, Help: "only calls of this caller: a key's name or a person's email"},
			{Name: "run", Kind: ArgString, Help: "only calls of this eval run or climb (X-Bobr-Run)"},
			{Name: "source", Kind: ArgString, Help: "only rows from this source: gateway, ingest, import, playground, eval or otel"},
			{Name: "tagged", Kind: ArgBool, Help: "true: only calls with a run tag; false: only calls without one"},
			{Name: "trusted", Kind: ArgString, Help: "true: only rows bobr wrote or an admin imported; false: only rows apps posted"},
			{Name: "limit", Kind: ArgInt, Help: "the costliest keys kept, 1 to 1000 (default 10); the rest is one (others) row"},
		},
		Build: func(v Values) (Request, error) {
			q := url.Values{}
			q.Set("by", v.String("by"))
			if s := v.String("interval"); s != "" {
				q.Set("interval", s)
			}
			for _, k := range []string{"since", "until"} {
				if s := v.String(k); s != "" {
					t, err := spendTime(k, s)
					if err != nil {
						return Request{}, err
					}
					q.Set(k, t)
				}
			}
			if s := v.String("group"); s != "" {
				q.Set("group", s)
			}
			if s := v.String("op"); s != "" {
				q.Set("operation", s)
			}
			for _, k := range []string{"run", "source", "payer", "tenant", "caller"} {
				if s := v.String(k); s != "" {
					q.Set(k, s)
				}
			}
			if v.Has("tagged") {
				q.Set("tagged", strconv.FormatBool(v.Bool("tagged")))
			}
			if s := v.String("trusted"); s != "" {
				if s != "true" && s != "false" {
					return Request{}, fmt.Errorf("--trusted must be true or false, not %q", s)
				}
				q.Set("trusted", s)
			}
			if v.Has("limit") {
				q.Set("limit", strconv.Itoa(v.Int("limit")))
			}
			return Request{Method: "GET", Path: "/admin/v1/spend", Query: q}, nil
		},
		Print: printSpend,
	})
}

// spendTime turns a --since or --until value into RFC 3339: a date (2026-10-01) is midnight UTC
// that day; an RFC 3339 time is kept. Anything else is an error naming the flag.
func spendTime(flag, value string) (string, error) {
	if t, err := time.Parse(time.DateOnly, value); err == nil {
		return t.UTC().Format(time.RFC3339), nil
	}
	if _, err := time.Parse(time.RFC3339, value); err == nil {
		return value, nil
	}
	return "", fmt.Errorf("--%s must be a date like 2026-10-01 or an RFC 3339 time like 2026-10-01T15:04:05Z, not %q", flag, value)
}

// printSpend prints a SpendReport as a text/tabwriter table: the columns DAY (only when a row has one),
// KEY, CALLS, COST_USD, WASTED_USD, UNPRICED, IN, CACHE_READ, CACHE_WRITE, CACHE_WRITE_LONG, REASONING,
// OUT, ERRORS, one line per row with an empty key shown as (none), the others row's key as (others),
// and the costs as %.6f, then a TOTAL line with the answer's total, which counts each call once, so its
// CALLS and UNPRICED can be less than the sum of the rows. No rows prints "no calls in this period".
func printSpend(w io.Writer, body []byte) error {
	var ans struct {
		Rows  []core.SpendRow `json:"rows"`
		Total core.SpendRow   `json:"total"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if len(ans.Rows) == 0 {
		_, err := fmt.Fprintln(w, "no calls in this period")
		return err
	}
	withDay := false
	for _, r := range ans.Rows {
		withDay = withDay || r.Day != ""
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	line := func(day, key string, r core.SpendRow) {
		if withDay {
			fmt.Fprintf(tw, "%s\t", day)
		}
		fmt.Fprintf(tw, "%s\t%d\t%.6f\t%.6f\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\n", key, r.Calls, r.CostUSD, r.WastedCostUSD,
			r.UnpricedCalls, r.InputTokens, r.CacheReadTokens, r.CacheWriteTokens, r.CacheWriteLongTokens,
			r.ReasoningTokens, r.OutputTokens, r.Errors)
	}
	if withDay {
		fmt.Fprint(tw, "DAY\t")
	}
	fmt.Fprintln(tw, "KEY\tCALLS\tCOST_USD\tWASTED_USD\tUNPRICED\tIN\tCACHE_READ\tCACHE_WRITE\tCACHE_WRITE_LONG\tREASONING\tOUT\tERRORS")
	for _, r := range ans.Rows {
		key := r.Key
		switch {
		case r.Others:
			key = "(others)"
		case key == "":
			key = "(none)"
		}
		line(r.Day, key, r)
	}
	if withDay {
		line("TOTAL", "", ans.Total)
	} else {
		line("", "TOTAL", ans.Total)
	}
	return tw.Flush()
}
