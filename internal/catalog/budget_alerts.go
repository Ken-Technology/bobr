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
		Path:    []string{"budget", "alerts"},
		Summary: "List budget alerts, newest first, with their delivery state",
		Args: []Arg{
			{Name: "budget", Kind: ArgString, Help: "only alerts of this budget"},
			{Name: "kind", Kind: ArgString, Help: "only alerts of this kind: threshold, exhausted, over, blocked, switched, forecast, vendor_billing or unbucketed"},
			{Name: "limit", Kind: ArgInt, Help: "how many, 1 to 1000 (default 100)"},
		},
		Build: func(v Values) (Request, error) {
			q := url.Values{}
			for _, k := range []string{"budget", "kind"} {
				if s := v.String(k); s != "" {
					q.Set(k, s)
				}
			}
			if v.Has("limit") {
				q.Set("limit", strconv.Itoa(v.Int("limit")))
			}
			return Request{Method: "GET", Path: "/admin/v1/budget-alerts", Query: q}, nil
		},
		Print: printBudgetAlerts,
	})
}

// printBudgetAlerts prints the alerts as a text/tabwriter table: ID, FIRED, BUDGET, BUCKET, KIND, FRACTION and
// DELIVERED, one line per alert. FIRED is the UTC time to the second, an empty budget is shown as (none) and an
// empty bucket as (all), FRACTION is shown only on a threshold alert, and DELIVERED is the delivery time, else
// the delivery error, else "kept" (no channel was named). No alerts prints "no budget alerts".
func printBudgetAlerts(w io.Writer, body []byte) error {
	var ans struct {
		Alerts []core.BudgetAlert `json:"alerts"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if len(ans.Alerts) == 0 {
		_, err := fmt.Fprintln(w, "no budget alerts")
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tFIRED\tBUDGET\tBUCKET\tKIND\tFRACTION\tDELIVERED")
	for _, a := range ans.Alerts {
		budget, bucket, fraction := a.Budget, a.Bucket, ""
		if budget == "" {
			budget = "(none)"
		}
		if bucket == "" {
			bucket = "(all)"
		}
		if a.Kind == core.BudgetAlertThreshold {
			fraction = strconv.FormatFloat(a.Fraction, 'f', -1, 64)
		}
		delivered := "kept"
		switch {
		case a.DeliveredAt != nil:
			delivered = a.DeliveredAt.UTC().Format(time.RFC3339)
		case a.DeliveryError != "":
			delivered = a.DeliveryError
		}
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\t%s\t%s\n", a.ID, a.FiredAt.UTC().Format(time.RFC3339), budget, bucket, a.Kind, fraction, delivered)
	}
	return tw.Flush()
}
