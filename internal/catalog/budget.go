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
	"strings"
	"text/tabwriter"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"budget", "list"},
		Summary: "List every budget with its state, spend and how many buckets are in each state, in its current window",
		Build: func(v Values) (Request, error) {
			return Request{Method: "GET", Path: "/admin/v1/budgets"}, nil
		},
		Print: printBudgetList,
	})
	register(Command{
		Path:    []string{"budget", "show"},
		Summary: "Show one budget: its state, a page of its buckets, its forecast, its bounds and its untrusted spend",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "the budget's name"},
			{Name: "bucket", Kind: ArgString, Help: "only this bucket, such as tenant=t1"},
			{Name: "limit", Kind: ArgInt, Help: "buckets per page, 1 to 1000 (default 100)"},
			{Name: "cursor", Kind: ArgString, Help: "the page after the one that printed this cursor"},
		},
		Build: func(v Values) (Request, error) {
			q := url.Values{}
			for _, k := range []string{"bucket", "cursor"} {
				if s := v.String(k); s != "" {
					q.Set(k, s)
				}
			}
			if v.Has("limit") {
				q.Set("limit", strconv.Itoa(v.Int("limit")))
			}
			return Request{Method: "GET", Path: "/admin/v1/budgets/" + url.PathEscape(v.String("name")), Query: q}, nil
		},
		Print: printBudgetShow,
	})
}

// budgetNum writes an amount with at most six decimals and no trailing zeros: 4, 0.000022, 1.5.
func budgetNum(v float64) string {
	return strconv.FormatFloat(math.Round(v*1e6)/1e6, 'f', -1, 64)
}

// budgetPct writes a used share as a percentage with at most one decimal: 80%, 133.3%.
func budgetPct(v float64) string {
	return strconv.FormatFloat(math.Round(v*1000)/10, 'f', -1, 64) + "%"
}

// budgetBucketName shows the one bucket of an unsplit budget, named "", as (all).
func budgetBucketName(b string) string {
	if b == "" {
		return "(all)"
	}
	return b
}

// budgetBucketCounts writes the number of buckets, then how many are in each state but ok, worst first:
// "3 (1 over, 1 exhausted)", or "3" when all are ok.
func budgetBucketCounts(counts map[core.BudgetLevel]int) string {
	total := 0
	for _, n := range counts {
		total += n
	}
	var parts []string
	for _, l := range []core.BudgetLevel{core.BudgetLevelOver, core.BudgetLevelExhausted, core.BudgetLevelAlert} {
		if n := counts[l]; n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, l))
		}
	}
	if len(parts) == 0 {
		return strconv.Itoa(total)
	}
	return fmt.Sprintf("%d (%s)", total, strings.Join(parts, ", "))
}

// printBudgetList prints the budgets as a table: NAME STATE SPENT LIMIT METRIC WINDOW MODE BUCKETS, with
// "hard" after the mode of a hard budget. No budgets prints "no budgets".
func printBudgetList(w io.Writer, body []byte) error {
	var ans struct {
		Budgets []core.BudgetStatus `json:"budgets"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if len(ans.Budgets) == 0 {
		_, err := fmt.Fprintln(w, "no budgets")
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tSTATE\tSPENT\tLIMIT\tMETRIC\tWINDOW\tMODE\tBUCKETS")
	for _, b := range ans.Budgets {
		mode := string(b.Spec.Mode)
		if b.Spec.Hard {
			mode += " hard"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", b.Name, b.State, budgetNum(b.Spent), budgetNum(b.Limit), b.Spec.Metric,
			b.Spec.Window, mode, budgetBucketCounts(b.BucketCounts))
	}
	return tw.Flush()
}

// printBudgetShow prints one budget: its state; spent of limit with the metric (for a split budget, the spend
// of every bucket and the limit per bucket, or one bucket's numbers when the top holds them); the window's
// start and reset; its buckets as a table (BUCKET SPENT LIMIT USED STATE); then, when the answer holds them,
// the forecast's run-out time, the bounds and the untrusted spend; and the command for the next page of buckets.
func printBudgetShow(w io.Writer, body []byte) error {
	var b core.BudgetStatus
	if err := json.Unmarshal(body, &b); err != nil {
		return err
	}
	fmt.Fprintf(w, "budget %s: %s\n", b.Name, b.State)
	switch {
	case len(b.Spec.SplitBy) == 0:
		fmt.Fprintf(w, "spent %s of %s %s (%s)\n", budgetNum(b.Spent), budgetNum(b.Limit), b.Spec.Metric, budgetPct(b.Used))
	case len(b.Buckets) == 1 && b.Buckets[0].Spent == b.Spent && b.Buckets[0].Limit == b.Limit && b.Buckets[0].Used == b.Used:
		// The top holds one bucket's numbers: the bucket asked for with --bucket, or the budget's only bucket.
		k := b.Buckets[0]
		fmt.Fprintf(w, "bucket %s: spent %s of %s %s (%s)\n", k.Bucket, budgetNum(k.Spent), budgetNum(k.Limit), b.Spec.Metric, budgetPct(k.Used))
	default:
		// A split budget: the spend of every bucket, the limit each bucket has, and the fullest bucket's share.
		fmt.Fprintf(w, "spent %s, limit %s %s per bucket (fullest bucket at %s)\n", budgetNum(b.Spent), budgetNum(b.Limit), b.Spec.Metric,
			budgetPct(b.Used))
	}
	if b.ResetsAt != nil {
		fmt.Fprintf(w, "window %s from %s, resets %s\n", b.Spec.Window, b.WindowStart.UTC().Format(time.RFC3339), b.ResetsAt.UTC().Format(time.RFC3339))
	} else {
		fmt.Fprintf(w, "window %s from %s, never resets\n", b.Spec.Window, b.WindowStart.UTC().Format(time.RFC3339))
	}
	fmt.Fprintln(w)
	if len(b.Buckets) == 0 {
		fmt.Fprintln(w, "no buckets with spend in this window")
	} else {
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "BUCKET\tSPENT\tLIMIT\tUSED\tSTATE")
		for _, k := range b.Buckets {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", budgetBucketName(k.Bucket), budgetNum(k.Spent), budgetNum(k.Limit), budgetPct(k.Used), k.State)
		}
		if err := tw.Flush(); err != nil {
			return err
		}
	}
	if f := b.Forecast; f != nil {
		if f.RunsOutAt != nil {
			fmt.Fprintf(w, "\nforecast: bucket %s runs out %s, at %s %s a day\n", budgetBucketName(f.Bucket),
				f.RunsOutAt.UTC().Format(time.RFC3339), budgetNum(f.RatePerDay), b.Spec.Metric)
		} else {
			fmt.Fprintf(w, "\nforecast: bucket %s does not run out at its recent rate\n", budgetBucketName(f.Bucket))
		}
	}
	if x := b.Bounds; x != nil {
		fmt.Fprintf(w, "bounds: %d tries in flight, may go over by about %s, may refuse up to %s early\n", x.InFlight,
			budgetNum(x.OvershootEstimate), budgetNum(x.EarlyRefusalMax))
	}
	if b.UntrustedSpent != nil {
		fmt.Fprintf(w, "untrusted spend: %s %s from rows apps posted, which never count\n", budgetNum(*b.UntrustedSpent), b.Spec.Metric)
	}
	if b.NextCursor != "" {
		fmt.Fprintf(w, "more buckets: bobr budget show %s --cursor %s\n", b.Name, b.NextCursor)
	}
	return nil
}
