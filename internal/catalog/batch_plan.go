// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"text/tabwriter"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// batch plan shows the plan bobr would make for rows as a batch job started now, and stores nothing: so it is no
// audited write and has no dry run, and over MCP (batch_plan) it is a read-only tool that takes the rows inline.
func init() {
	register(Command{
		Path:    []string{"batch", "plan"},
		Summary: "Show the lane, vendor, cost and finish bobr would plan for rows as a batch job, without storing anything",
		Args: []Arg{
			{Name: "rows", Kind: ArgString, Required: true, File: true, Help: batchRowsHelp + "; at most 10000"},
			{Name: "op", Kind: ArgString, Required: true, Help: "the operation every row runs, like support.summarize"},
			{Name: "within", Kind: ArgString, Help: "the deadline, counted from now: a duration from 5m to 168h, like 4h (default 24h); not with --deadline"},
			{Name: "deadline", Kind: ArgString, Help: "the deadline as an RFC 3339 time, 5 minutes to 168 hours ahead; not with --within"},
			{Name: "lanes", Kind: ArgString, Help: "the lanes rows may run on, comma-separated: batch,flex,sync (default all three)"},
			{Name: "escalate", Kind: ArgString, Help: "never or auto: auto keeps room to move the rows of a late vendor batch to a faster lane, within --max-cost (default never)"},
			{Name: "max-cost", Kind: ArgFloat, Help: "the most the job may spend, in USD; --escalate auto needs it"},
			{Name: "confidence", Kind: ArgFloat, Help: "the quantile a vendor's turnaround is read at, 0.5 to 0.999 (default 0.95)"},
			{Name: "max-concurrency", Kind: ArgInt, Help: "the job's sync and flex rows at once (default 8)"},
		},
		Build: buildBatchPlan,
		Print: printBatchPlan,
	})
}

// buildBatchPlan is POST /v1/batch/plan with a job create's body: the spec batch create builds from the same
// flags, and the rows of --rows.
func buildBatchPlan(v Values) (Request, error) {
	flags := maps.Clone(v)
	delete(flags, "rows")
	create, err := buildBatchCreate(flags)
	if err != nil {
		return Request{}, err
	}
	body, ok := create.Body.(map[string]any)
	if !ok {
		return Request{}, errors.New("batch plan: the spec did not build")
	}
	rows, err := batchRows(v, core.BatchMaxPlanRows)
	if err != nil {
		return Request{}, err
	}
	body["rows"] = rows
	return Request{Method: "POST", Path: "/v1/batch/plan", Body: body}, nil
}

// printBatchPlan writes one line per target the plan uses, in the plan's order, then the totals with the all-sync
// cost beside the estimate, then one line per note.
func printBatchPlan(w io.Writer, body []byte) error {
	var p core.BatchPlan
	if err := json.Unmarshal(body, &p); err != nil {
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "TARGET\tROWS\tAT_RISK\tEST_USD\tEST_FINISH\tSTATS")
	for _, t := range p.Targets {
		fmt.Fprintf(tw, "%s\t%d\t%d\t%s\t%s\t%s\n", t.Target, t.Rows, t.AtRisk, estimateUSD(t.EstUSD), planTime(&t.EstFinish), t.StatsSource)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "\ntotal: %d rows, %d at risk, %s (all on sync: %s), finish %s, stats %s\n",
		p.Rows, p.AtRisk, estimateUSD(p.EstUSD), estimateUSD(p.SyncEquivalentUSD), planTime(p.EstFinish), p.StatsSource); err != nil {
		return err
	}
	if len(p.Notes) == 0 {
		return nil
	}
	fmt.Fprintln(w)
	tw = tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "TARGET\tNOTE\tROWS")
	for _, n := range p.Notes {
		target := "-"
		if n.Target != nil {
			target = n.Target.String()
		}
		fmt.Fprintf(tw, "%s\t%s\t%d\n", target, n.Code, n.Rows)
	}
	return tw.Flush()
}

// planTime is a plan's time in UTC as RFC 3339, or "-" when there is none.
func planTime(at *time.Time) string {
	if at == nil || at.IsZero() {
		return "-"
	}
	return at.UTC().Format(time.RFC3339)
}
