// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"text/tabwriter"

	"github.com/Ken-Technology/bobr/internal/core"
)

// budget check: what a tenant has left on the budgets an operation would add to, before an app queues work.

func init() {
	register(Command{
		Path: []string{"budget", "check"},
		Summary: "Show the budgets one call of an operation would add to now, what each has left, and whether a call would be " +
			"admitted; it reads the counted spend, not money in flight",
		Args: []Arg{
			{Name: "op", Kind: ArgString, Required: true, Help: "the operation"},
			{Name: "tenant", Kind: ArgString, Help: "the tenant the call is for, as X-Bobr-Tenant gives it"},
			{Name: "entity", Kind: ArgString, Help: "the entity the call is for, as X-Bobr-Entity gives it"},
		},
		Build: func(v Values) (Request, error) {
			q := url.Values{"operation": {v.String("op")}}
			for _, k := range []string{"tenant", "entity"} {
				if s := v.String(k); s != "" {
					q.Set(k, s)
				}
			}
			return Request{Method: "GET", Path: "/admin/v1/budget-check", Query: q}, nil
		},
		Print: printBudgetCheck,
	})
}

// printBudgetCheck prints "would admit: yes" or "no", the model a switch moves the call to when one
// applies, then one line per budget bucket: BUDGET BUCKET SPENT LIMIT REMAINING HARD MODE ADMIT, with the
// bucket of a budget not split shown as (all). No budget prints "no budget applies".
func printBudgetCheck(w io.Writer, body []byte) error {
	var c core.BudgetCheck
	if err := json.Unmarshal(body, &c); err != nil {
		return err
	}
	yesNo := func(b bool) string {
		if b {
			return "yes"
		}
		return "no"
	}
	if _, err := fmt.Fprintf(w, "would admit: %s\n", yesNo(c.WouldAdmit)); err != nil {
		return err
	}
	if c.SwitchTo != "" {
		if _, err := fmt.Fprintf(w, "switch to: %s\n", c.SwitchTo); err != nil {
			return err
		}
	}
	if len(c.Budgets) == 0 {
		_, err := fmt.Fprintln(w, "no budget applies")
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "BUDGET\tBUCKET\tSPENT\tLIMIT\tREMAINING\tHARD\tMODE\tADMIT")
	for _, r := range c.Budgets {
		bucket := r.Bucket
		if bucket == "" {
			bucket = "(all)"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", r.Budget, bucket, budgetNumber(r.Spent), budgetNumber(r.Limit),
			budgetNumber(r.Remaining), yesNo(r.Hard), r.Mode, yesNo(r.WouldAdmit))
	}
	return tw.Flush()
}
