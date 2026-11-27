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

// bobr traces list: GET /admin/v1/traces. Observability task 46.

func init() {
	register(Command{
		Path:    []string{"traces", "list"},
		Summary: "List traces, newest first, filtered by the trace filter (status:error tool:refund env:staging ...)",
		Args: []Arg{
			{Name: "where", Kind: ArgString, Help: "the trace filter: name, user, session, tenant, env, release, tag, meta.<key>, status, operation, model, tool, agent, step, failed, type, cost, duration, steps, calls, tokens, trace_id, sensitive; text, input and output search the words of span and call text when the project turned on observability.traces.search_text"},
			{Name: "since", Kind: ArgString, Help: "only traces started at or after this time: RFC 3339, or a duration back from now like 1h or 7d"},
			{Name: "until", Kind: ArgString, Help: "only traces started before this time: RFC 3339, or a duration back from now"},
			{Name: "order", Kind: ArgString, Help: "-started_at (default), started_at, -cost_usd, -duration_ms or -errors"},
			{Name: "limit", Kind: ArgInt, Help: "traces per page, 1 to 200 (default 50)"},
			{Name: "cursor", Kind: ArgString, Help: "the next cursor a previous page printed"},
		},
		Build: func(v Values) (Request, error) {
			q := url.Values{}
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
			for _, k := range []string{"order", "cursor"} {
				if s := v.String(k); s != "" {
					q.Set(k, s)
				}
			}
			if v.Has("limit") {
				q.Set("limit", strconv.Itoa(v.Int("limit")))
			}
			return Request{Method: "GET", Path: "/admin/v1/traces", Query: q}, nil
		},
		Print: printTraces,
	})
}

// printTraces prints one line per trace, then the next cursor when there is one.
func printTraces(w io.Writer, body []byte) error {
	var ans struct {
		Traces     []core.TraceSummary `json:"traces"`
		NextCursor string              `json:"next_cursor"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "STARTED\tNAME\tSTATUS\tDURATION\tSPANS\tCALLS\tCOST\tERRORS\tUSER\tSESSION")
	for _, s := range ans.Traces {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%d\t%d\t%s\t%d\t%s\t%s\n", s.StartedAt.UTC().Format(time.RFC3339), s.Name, s.Status,
			time.Duration(s.DurationMS)*time.Millisecond, s.Spans, s.Calls, strconv.FormatFloat(s.CostUSD, 'f', -1, 64), s.Errors,
			s.UserID, s.SessionID)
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
