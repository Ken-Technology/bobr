// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"text/tabwriter"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"quota", "list"},
		Summary: "List quotas: budgets limited to one caller or one tenant, each with what it spent in its current window",
		Build: func(v Values) (Request, error) {
			return Request{Method: "GET", Path: "/admin/v1/quotas"}, nil
		},
		Print: printQuotaList,
	})
	register(Command{
		Path: []string{"quota", "set"},
		Summary: "Set a quota on callers and tenants: one budget limited to each, written together in one change set; " +
			"at the limit it blocks calls, switches them to a cheaper model, or only alerts",
		Args: []Arg{
			{Name: "caller", Kind: ArgList, Help: "a key's name or a person's email; repeat for more"},
			{Name: "tenant", Kind: ArgList, Help: "a tenant; repeat for more"},
			{Name: "limit-usd", Kind: ArgFloat, Required: true, Help: "the quota in dollars, per window"},
			{Name: "window", Kind: ArgString, Default: "month", Help: "day or month"},
			{Name: "at-limit", Kind: ArgString, Required: true, Help: "block, switch (to --switch-to) or alert"},
			{Name: "switch-to", Kind: ArgString, Help: "the cheaper model calls run on, with --at-limit switch"},
			{Name: "alert-at", Kind: ArgFloat, Help: "the share of the quota that alerts, above 0 and below 1 (default 0.8)"},
		},
		Write: true,
		Build: func(v Values) (Request, error) {
			callers, tenants := v.List("caller"), v.List("tenant")
			if len(callers)+len(tenants) == 0 {
				return Request{}, fmt.Errorf("name at least one --caller or --tenant")
			}
			body := map[string]any{"limit_usd": v.Float("limit-usd"), "window": v.String("window"), "at_limit": v.String("at-limit")}
			if len(callers) > 0 {
				body["callers"] = callers
			}
			if len(tenants) > 0 {
				body["tenants"] = tenants
			}
			if s := v.String("switch-to"); s != "" {
				body["switch_to"] = s
			}
			if v.Has("alert-at") {
				body["alert_at"] = v.Float("alert-at")
			}
			return Request{Method: "PUT", Path: "/admin/v1/quotas", Body: body}, nil
		},
		Print: printQuotaSet,
	})
}

// quotaFor is "caller ci-bot" or "tenant t-acme".
func quotaFor(q core.Quota) string {
	if q.Tenant != "" {
		return "tenant " + q.Tenant
	}
	return "caller " + q.Caller
}

func printQuotaList(w io.Writer, body []byte) error {
	var ans struct {
		Quotas []core.Quota `json:"quotas"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if len(ans.Quotas) == 0 {
		_, err := fmt.Fprintln(w, "no quotas")
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "BUDGET\tFOR\tLIMIT_USD\tWINDOW\tAT_LIMIT\tSPENT_USD\tUSED")
	for _, q := range ans.Quotas {
		at := string(q.AtLimit)
		if q.SwitchTo != "" {
			at += " to " + q.SwitchTo
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", q.Budget, quotaFor(q), budgetNum(q.LimitUSD), q.Window, at,
			budgetNum(q.SpentUSD), budgetPct(q.Share))
	}
	return tw.Flush()
}

func printQuotaSet(w io.Writer, body []byte) error {
	var ans struct {
		ChangeSet *core.ChangeSet `json:"change_set"`
		Quotas    []core.Quota    `json:"quotas"`
		Changes   []core.Change   `json:"changes"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	for _, q := range ans.Quotas {
		at := string(q.AtLimit)
		if q.SwitchTo != "" {
			at += " to " + q.SwitchTo
		}
		if _, err := fmt.Fprintf(w, "%s: %s, %s usd a %s, %s at the limit; spent %s so far (%s)\n", q.Budget, quotaFor(q),
			budgetNum(q.LimitUSD), q.Window, at, budgetNum(q.SpentUSD), budgetPct(q.Share)); err != nil {
			return err
		}
	}
	var err error
	switch {
	case len(ans.Changes) == 0:
		_, err = fmt.Fprintln(w, "nothing changed")
	case ans.Changes[0].ID == 0: // a dry run: no change has an id yet
		_, err = fmt.Fprintln(w, "dry run: nothing was written")
	case ans.ChangeSet != nil:
		_, err = fmt.Fprintf(w, "change set %d: %s\n", ans.ChangeSet.ID, ans.ChangeSet.Title)
	}
	return err
}
