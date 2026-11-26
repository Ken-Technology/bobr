// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"text/tabwriter"
)

func init() {
	register(Command{
		Path:    []string{"catalog", "retiring"},
		Summary: "List the models that retire soon, what names each, its spend and the newest served member to move to",
		Args: []Arg{
			{Name: "within-days", Kind: ArgInt, Help: "models that retire within this many days, 1 to 3650 (default 90)"},
		},
		Build: func(v Values) (Request, error) {
			var q url.Values
			if v.Has("within-days") {
				q = url.Values{"within_days": {strconv.Itoa(v.Int("within-days"))}}
			}
			return Request{Method: "GET", Path: "/admin/v1/catalog/retiring", Query: q}, nil
		},
		Print: printRetiring,
	})
}

// retiringAnswer is what GET /admin/v1/catalog/retiring answers, as far as the table shows it.
type retiringAnswer struct {
	WithinDays int `json:"within_days"`
	Models     []struct {
		Model     string  `json:"model"`
		Catalog   string  `json:"catalog"`
		RetiresAt string  `json:"retires_at"`
		DaysLeft  int     `json:"days_left"`
		Calls     int64   `json:"calls"`
		SpendUSD  float64 `json:"spend_usd"`
		NamedBy   []struct {
			Kind string `json:"kind"`
			Name string `json:"name"`
		} `json:"named_by"`
		Successor *struct {
			Identity        string   `json:"identity"`
			Model           string   `json:"model"`
			DeltaMonthlyUSD *float64 `json:"delta_monthly_usd"`
		} `json:"successor"`
	} `json:"models"`
}

// printRetiring prints the retirement map as a table: MODEL, CATALOG, RETIRES, DAYS, CALLS, SPEND (in the last 30
// days), NAMED BY ("kind name", joined by ", ") and SUCCESSOR ("<model or identity> (+$x/month)", "(unknown)" when
// the change is unknown, "-" when there is none). With no model it prints "no model retires within <n> days".
func printRetiring(w io.Writer, body []byte) error {
	var ans retiringAnswer
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if len(ans.Models) == 0 {
		_, err := fmt.Fprintf(w, "no model retires within %d days\n", ans.WithinDays)
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "MODEL\tCATALOG\tRETIRES\tDAYS\tCALLS\tSPEND\tNAMED BY\tSUCCESSOR")
	for _, m := range ans.Models {
		refs := make([]string, len(m.NamedBy))
		for i, r := range m.NamedBy {
			refs[i] = r.Kind + " " + r.Name
		}
		successor := "-"
		if s := m.Successor; s != nil {
			name := s.Model
			if name == "" {
				name = s.Identity
			}
			change := "unknown"
			if s.DeltaMonthlyUSD != nil {
				change = estimateDelta(*s.DeltaMonthlyUSD) + "/month"
			}
			successor = name + " (" + change + ")"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%d\t%s\t%s\t%s\n", m.Model, retiringDash(m.Catalog), m.RetiresAt, m.DaysLeft, m.Calls,
			estimateUSD(m.SpendUSD), retiringDash(strings.Join(refs, ", ")), successor)
	}
	return tw.Flush()
}

// retiringDash is s, or "-" when it is empty.
func retiringDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
