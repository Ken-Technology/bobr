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
		Path:    []string{"calls", "list"},
		Summary: "List ledger rows, one per vendor attempt, newest first",
		Args: []Arg{
			{Name: "op", Kind: ArgString, Help: "only calls of this operation"},
			{Name: "group", Kind: ArgString, Help: "only calls of this group"},
			{Name: "model", Kind: ArgString, Help: "only calls of this model"},
			{Name: "vendor", Kind: ArgString, Help: "only calls to this vendor"},
			{Name: "status", Kind: ArgString, Help: "only rows with this status: ok, error or refused"},
			{Name: "tenant", Kind: ArgString, Help: "only calls for this tenant"},
			{Name: "payer", Kind: ArgString, Help: "only rows paid by: operator (the project's vendor key) or tenant (a key the tenant stored)"},
			{Name: "run", Kind: ArgString, Help: "only calls of this eval run or climb (X-Bobr-Run)"},
			{Name: "source", Kind: ArgString, Help: "only rows from this source: gateway, ingest, import, playground, eval or otel"},
			{Name: "experiment", Kind: ArgString, Help: "only calls drawn for this A/B experiment"},
			{Name: "lane", Kind: ArgString, Help: "only rows of this lane: sync, flex or batch"},
			{Name: "job", Kind: ArgString, Help: "only rows of this batch job"},
			{Name: "trace", Kind: ArgString, Help: "only calls of this trace id"},
			{Name: "tagged", Kind: ArgBool, Help: "true: only calls with a run tag; false: only calls without one"},
			{Name: "tier", Kind: ArgInt, Help: "only attempts at this tier of the route (0 is the first)"},
			{Name: "since", Kind: ArgString, Help: "only calls started at or after this time: an RFC 3339 time or a duration back from now like 1h or 7d"},
			{Name: "until", Kind: ArgString, Help: "only calls started before this time: an RFC 3339 time or a duration back from now like 1h or 7d"},
			{Name: "where", Kind: ArgString, Help: "only rows that match this filter, in the filter grammar: vendor:fake-a -status:ok"},
			{Name: "limit", Kind: ArgInt, Help: "rows per page, 1 to 500 (default 50)"},
			{Name: "cursor", Kind: ArgString, Help: "the next cursor a previous page printed"},
		},
		Build: func(v Values) (Request, error) {
			q := url.Values{}
			if op := v.String("op"); op != "" {
				q.Set("operation", op)
			}
			for _, k := range []string{"group", "model", "vendor", "status", "tenant", "run", "source", "experiment", "lane",
				"cursor", "payer"} {
				if s := v.String(k); s != "" {
					q.Set(k, s)
				}
			}
			// observability: --where is sent as q; --since and --until take a duration back from now too, sent as RFC 3339.
			if s := v.String("where"); s != "" {
				q.Set("q", s)
			}
			now := time.Now()
			for _, k := range []string{"since", "until"} {
				if s := v.String(k); s != "" {
					t, err := queryTime(k, s, now)
					if err != nil {
						return Request{}, err
					}
					q.Set(k, t)
				}
			}
			if s := v.String("job"); s != "" {
				q.Set("job_id", s)
			}
			if s := v.String("trace"); s != "" {
				q.Set("trace_id", s)
			}
			if v.Has("tagged") {
				q.Set("tagged", strconv.FormatBool(v.Bool("tagged")))
			}
			for _, k := range []string{"tier", "limit"} {
				if v.Has(k) {
					q.Set(k, strconv.Itoa(v.Int(k)))
				}
			}
			return Request{Method: "GET", Path: "/admin/v1/calls", Query: q}, nil
		},
		Print: printCalls,
	})
}

// printCalls prints one line per row, then the next cursor when there is one.
func printCalls(w io.Writer, body []byte) error {
	var ans struct {
		Calls      []core.CallRow `json:"calls"`
		NextCursor string         `json:"next_cursor"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "STARTED\tOPERATION\tMODEL\tVENDOR\tSTATUS\tIN\tOUT\tCOST")
	for _, c := range ans.Calls {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%d\t%d\t%s\n", c.StartedAt.UTC().Format(time.RFC3339), c.Operation, c.Model,
			c.Vendor, c.Status, c.Usage.InputTokens, c.Usage.OutputTokens, strconv.FormatFloat(c.CostUSD, 'f', -1, 64))
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	if ans.NextCursor != "" {
		_, err := fmt.Fprintf(w, "next cursor: %s\n", ans.NextCursor)
		return err
	}
	return nil
}
