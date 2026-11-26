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
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"cache", "plan", "show"},
		Summary: "Show the prompt-cache plans in force",
		Args: []Arg{
			{Name: "op", Kind: ArgString, Help: "only this operation's plans"},
		},
		Build: func(v Values) (Request, error) {
			req := Request{Method: "GET", Path: "/admin/v1/cache/plans"}
			if op := v.String("op"); op != "" {
				req.Query = url.Values{"operation": {op}}
			}
			return req, nil
		},
		Print: printCachePlans,
	})
	register(Command{
		Path:    []string{"cache", "plan", "history"},
		Summary: "Show an operation's past and present prompt-cache plans, newest first, with how each ended",
		Args: []Arg{
			{Name: "op", Kind: ArgString, Required: true, Help: "the operation"},
			{Name: "variant", Kind: ArgString, Help: "only this variant's plans"},
		},
		Build: func(v Values) (Request, error) {
			q := url.Values{"operation": {v.String("op")}}
			if s := v.String("variant"); s != "" {
				q.Set("variant", s)
			}
			return Request{Method: "GET", Path: "/admin/v1/cache/plans/history", Query: q}, nil
		},
		Print: printCachePlans,
	})
	register(Command{
		Path: []string{"cache", "plan", "compute"},
		Summary: "Choose the prompt-cache plan of an operation's variants now, as the hourly job does, " +
			"even within 7 days of a revert",
		Args: []Arg{
			{Name: "op", Kind: ArgString, Required: true, Help: "the operation"},
			{Name: "variant", Kind: ArgString, Help: "only this variant (default: each variant of the operation)"},
		},
		// A plan is derived state, not config: no reason, no dry run and no change row. It stores plans, so its
		// MCP tool is not read-only.
		Mutates: true,
		Build: func(v Values) (Request, error) {
			body := struct {
				Operation string `json:"operation"`
				Variant   string `json:"variant,omitempty"`
			}{v.String("op"), v.String("variant")}
			return Request{Method: "POST", Path: "/admin/v1/cache/plans/compute", Body: body}, nil
		},
		Print: printCachePlans,
	})
}

// printCachePlans prints {"plans": [...]} as a table: id, operation, variant, the plan's levers, the expected read
// share, the saving a day, when it was created, and "active" or when and how it ended.
func printCachePlans(w io.Writer, body []byte) error {
	var ans struct {
		Plans []core.CachePlanRecord `json:"plans"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if len(ans.Plans) == 0 {
		_, err := fmt.Fprintln(w, "no plans")
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tOPERATION\tVARIANT\tPLAN\tEXPECTED\tSAVING/DAY\tCREATED\tENDED")
	for _, p := range ans.Plans {
		ended := "active"
		if !p.Active {
			ended = "-"
			if p.EndedAt != nil {
				ended = fmt.Sprintf("%s (%s)", p.EndedAt.UTC().Format(time.RFC3339), p.EndReason)
			}
		}
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%.0f%%\t$%.2f\t%s\t%s\n", p.ID, p.Operation, p.Variant, cachePlanLevers(p.Plan),
			100*p.ExpectedReadShare, p.SavingUSDDay, p.CreatedAt.UTC().Format(time.RFC3339), ended)
	}
	return tw.Flush()
}

// cachePlanLevers is a plan in words: "ttl long, bp system, affinity signature, split 2, warm first", only the
// levers it sets; "-" for none. Breakpoints are joined with "+".
func cachePlanLevers(p core.CachePlan) string {
	var parts []string
	if p.TTL != "" {
		parts = append(parts, "ttl "+p.TTL)
	}
	if len(p.Breakpoints) > 0 {
		parts = append(parts, "bp "+strings.Join(p.Breakpoints, "+"))
	}
	if p.Affinity != "" && p.Affinity != "none" {
		parts = append(parts, "affinity "+p.Affinity)
	}
	if p.AffinitySplit > 1 {
		parts = append(parts, "split "+strconv.Itoa(p.AffinitySplit))
	}
	if p.WarmFirst {
		parts = append(parts, "warm first")
	}
	if len(parts) == 0 {
		return "-"
	}
	return strings.Join(parts, ", ")
}
