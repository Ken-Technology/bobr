// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strconv"
	"text/tabwriter"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The eval run commands: start a run, show it, list runs, list a run's results and stop a run.
// bobr eval run, which starts a run and waits for it, is a local command of the CLI.

// evalRunsPath is the admin path of the runs, or of one run with its id.
func evalRunsPath(id ...string) string {
	p := "/admin/v1/eval/runs"
	for _, s := range id {
		p += "/" + url.PathEscape(s)
	}
	return p
}

// evalListTenantOld is the error of an eval list by tenant whose answer holds a run of another tenant.
const evalListTenantOld = "the server ignored tenant and answered runs of other tenants: listing eval runs by tenant needs a bobr server of v0.2.8 or newer"

// checkEvalListTenant refuses an eval list by tenant whose answer holds a run of another tenant, or of none. A server
// older than v0.2.8 ignores the tenant query parameter and answers every run of the project, which must never pass
// for the tenant's runs. An answer it cannot read is the printer's to report.
func checkEvalListTenant(v Values, body []byte) error {
	tenant := v.String("tenant")
	if tenant == "" {
		return nil
	}
	var ans struct {
		Runs []struct {
			Tenant string `json:"tenant"`
		} `json:"runs"`
	}
	if json.Unmarshal(body, &ans) != nil {
		return nil
	}
	for _, r := range ans.Runs {
		if r.Tenant != tenant {
			return errors.New(evalListTenantOld)
		}
	}
	return nil
}

// evalListOperationOld is the error of an eval list by operation whose answer holds a run of another operation.
const evalListOperationOld = "the server ignored operation and answered runs of other operations: listing eval runs by operation needs a newer bobr server"

// checkEvalList refuses an eval list whose answer ignored the tenant or the operation it asked for: a server older
// than the filter answers every run, which must never pass for the filter's runs. A run with no operation in a list
// by operation is one such answer. An answer it cannot read is the printer's to report.
func checkEvalList(v Values, body []byte) error {
	if err := checkEvalListTenant(v, body); err != nil {
		return err
	}
	op := v.String("operation")
	if op == "" {
		return nil
	}
	var ans struct {
		Runs []struct {
			Operation string `json:"operation"`
		} `json:"runs"`
	}
	if json.Unmarshal(body, &ans) != nil {
		return nil
	}
	for _, r := range ans.Runs {
		if r.Operation != op {
			return errors.New(evalListOperationOld)
		}
	}
	return nil
}

// EvalStartArgs are the arguments of bobr eval start, which bobr eval run takes too.
var EvalStartArgs = []Arg{
	{Name: "suite", Kind: ArgString, Required: true, Help: "the suite to run, from bobr get suite"},
	{Name: "candidate", Kind: ArgList, Required: true, Help: "a way to produce the output: variant:<name>, stable, model:<model>, settings:<json>; repeat for more"},
	{Name: "baseline", Kind: ArgString, Help: "the candidate the others are compared with"},
	{Name: "split", Kind: ArgString, Help: "the cases to run: dev, holdout or all (default the split the suite's gate reads, or all when the dataset has no case on it)"},
	{Name: "dataset", Kind: ArgString, Help: "run on this cases dataset of the suite's operation in place of the suite's own (a run of kind run only)"},
	{Name: "repeat", Kind: ArgInt, Help: "how many times each case runs per candidate, 1 to 10 (default the suite's)"},
	{Name: "cap", Kind: ArgFloat, Help: "the most the run may spend, in USD (default the suite's, else the project's run cap)"},
	{Name: "sample", Kind: ArgInt, Help: "run only this many cases, picked by the seed"},
	{Name: "seed", Kind: ArgInt, Help: "the seed of the sample; the same seed picks the same cases"},
	{Name: "precision", Kind: ArgFloat, Help: "stop once every score's interval has a half-width of at most this"},
	{Name: "fresh", Kind: ArgBool, Help: "generate every output again, reusing none"},
}

// EvalStartRequest is the StartRun of bobr eval start's arguments.
func EvalStartRequest(v Values) core.StartRun {
	return core.StartRun{
		Suite: v.String("suite"), Candidates: v.List("candidate"), Baseline: v.String("baseline"), Split: v.String("split"),
		Dataset: v.String("dataset"), Repeats: v.Int("repeat"), CapUSD: v.Float("cap"), Sample: v.Int("sample"), Seed: int64(v.Int("seed")),
		Precision: v.Float("precision"), Fresh: v.Bool("fresh"),
	}
}

func init() {
	register(Command{
		Path:    []string{"eval", "start"},
		Summary: "Start an eval run of a suite's dataset on one or more candidates; it runs in the server",
		// Only eval start previews: bobr eval run shares EvalStartArgs and always runs.
		Args: append(slices.Clone(EvalStartArgs),
			Arg{Name: "dry-run", Kind: ArgBool, Help: "show what the run would test and run, and start nothing"}),
		Mutates: true,
		Build: func(v Values) (Request, error) {
			req := Request{Method: "POST", Path: evalRunsPath(), Body: EvalStartRequest(v)}
			if v.Bool("dry-run") {
				req.Query = url.Values{"dry_run": {"true"}}
			}
			return req, nil
		},
		PrintArgs: func(w io.Writer, v Values, body []byte) error {
			if v.Bool("dry-run") {
				return printEvalPreview(w, body)
			}
			return printEvalRunNext(w, body, "next: bobr eval show %s\n")
		},
	})
	register(Command{
		Path:    []string{"eval", "show"},
		Summary: "Show an eval run: its status and each candidate's score, counts and cost",
		Args:    []Arg{{Name: "run", Kind: ArgString, Positional: true, Required: true, Help: "the run id, from bobr eval list"}},
		Build: func(v Values) (Request, error) {
			return Request{Method: "GET", Path: evalRunsPath(v.String("run"))}, nil
		},
		Print: func(w io.Writer, body []byte) error {
			return printEvalRunNext(w, body, "next: bobr eval results %s\n")
		},
	})
	register(Command{
		Path:    []string{"eval", "list"},
		Summary: "List eval runs, newest first, a page at a time",
		Args: []Arg{
			{Name: "suite", Kind: ArgString, Help: "only runs of this suite"},
			{Name: "operation", Kind: ArgString, Help: "only runs whose suite tests this operation"},
			{Name: "kind", Kind: ArgString, Help: "only runs of this kind: run, calibration, backfill, online, rescore, import, trace_backfill or trace_online"},
			{Name: "status", Kind: ArgString, Help: "only runs with this status: running, paused, done, stopped or failed"},
			{Name: "tenant", Kind: ArgString, Help: "only runs of this tenant"},
			{Name: "limit", Kind: ArgInt, Help: "runs per page, 1 to 200 (default 50)"},
			{Name: "cursor", Kind: ArgString, Help: "the next page: the cursor the page before printed"},
		},
		Build: func(v Values) (Request, error) {
			q := url.Values{}
			for _, k := range []string{"suite", "operation", "kind", "status", "tenant", "cursor"} {
				if s := v.String(k); s != "" {
					q.Set(k, s)
				}
			}
			if v.Has("limit") {
				q.Set("limit", strconv.Itoa(v.Int("limit")))
			}
			return Request{Method: "GET", Path: evalRunsPath(), Query: q}, nil
		},
		Check: checkEvalList,
		Print: func(w io.Writer, body []byte) error {
			var ans struct {
				Runs       []core.RunListItem `json:"runs"`
				NextCursor string             `json:"next_cursor"`
			}
			if err := json.Unmarshal(body, &ans); err != nil {
				return err
			}
			tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "ID\tKIND\tSUITE\tOPERATION\tSTATUS\tRESULT\tCOST\tCREATED")
			for _, r := range ans.Runs {
				result := "-"
				if r.Verdict != nil {
					result = r.Verdict.Result
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", r.ID, r.Kind, dash(r.Suite), dash(r.Operation), r.Status, result,
					usd(r.SpentUSD), r.CreatedAt.UTC().Format(time.RFC3339))
			}
			if err := tw.Flush(); err != nil {
				return err
			}
			if ans.NextCursor != "" {
				_, err := fmt.Fprintf(w, "more: --cursor %s\n", ans.NextCursor)
				return err
			}
			return nil
		},
	})
	register(Command{
		Path:    []string{"eval", "results"},
		Summary: "List an eval run's results, by case, candidate and repeat",
		Args: []Arg{
			{Name: "run", Kind: ArgString, Positional: true, Required: true, Help: "the run id, from bobr eval list"},
			{Name: "candidate", Kind: ArgString, Help: "only this candidate's results"},
			{Name: "split", Kind: ArgString, Help: "only results of this split: dev or holdout"},
			{Name: "status", Kind: ArgString, Help: "only results with this status: ok, error, reused or skipped"},
		},
		Build: func(v Values) (Request, error) {
			q := url.Values{"limit": {"1000"}}
			for _, k := range []string{"candidate", "split", "status"} {
				if s := v.String(k); s != "" {
					q.Set(k, s)
				}
			}
			return Request{Method: "GET", Path: evalRunsPath(v.String("run"), "results"), Query: q}, nil
		},
		Print: func(w io.Writer, body []byte) error {
			var ans struct {
				Results []core.EvalResult `json:"results"`
			}
			if err := json.Unmarshal(body, &ans); err != nil {
				return err
			}
			tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "CASE\tCANDIDATE\tREPEAT\tSTATUS\tSTATE\tSCORE\tDECIDED_BY\tCOST")
			for _, r := range ans.Results {
				fmt.Fprintf(tw, "%s\t%s\t%d\t%s\t%s\t%s\t%s\t%s\n", r.CaseID, r.Candidate, r.Repeat, r.Status, dash(r.State),
					scoreText(r.Score), dash(r.DecidedBy), usd(r.CostUSD))
			}
			return tw.Flush()
		},
	})
	register(Command{
		Path:    []string{"eval", "stop"},
		Summary: "Stop a running or paused eval run; its unrun items are skipped",
		Args:    []Arg{{Name: "run", Kind: ArgString, Positional: true, Required: true, Help: "the run id, from bobr eval list"}},
		// It skips the unrun items for good, so its MCP tool is destructive.
		Destructive: true,
		Build: func(v Values) (Request, error) {
			return Request{Method: "POST", Path: evalRunsPath(v.String("run"), "stop")}, nil
		},
		Print: func(w io.Writer, body []byte) error {
			var r core.EvalRun
			if err := json.Unmarshal(body, &r); err != nil {
				return err
			}
			_, err := fmt.Fprintf(w, "run %s stopped\n", r.ID)
			return err
		},
	})
}

// printEvalRunNext prints a run, then the next line, formatted with the run's id.
func printEvalRunNext(w io.Writer, body []byte, next string) error {
	if err := PrintEvalRun(w, body); err != nil {
		return err
	}
	var r struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return err
	}
	_, err := fmt.Fprintf(w, next, r.ID)
	return err
}

// printEvalPreview writes what bobr eval start --dry-run answered: how much the run would run and its cap, whether it
// would start paused, its notes, then what it would test.
func printEvalPreview(w io.Writer, body []byte) error {
	var pv core.EvalRunPreview
	if err := json.Unmarshal(body, &pv); err != nil {
		return err
	}
	r := pv.Run
	if _, err := fmt.Fprintf(w, "would run %s x %s x %s = %s, cap %s\n", plural(pv.Tested.Cases, "case"),
		plural(len(r.Candidates), "candidate"), plural(r.Repeats, "repeat"), plural(pv.Items, "item"), usd(r.CapUSD)); err != nil {
		return err
	}
	if r.Status == core.RunPaused && r.ResumeAt != nil {
		if _, err := fmt.Fprintf(w, "it would start paused until %s: the day's test spend has reached the daily cap\n",
			r.ResumeAt.UTC().Format(time.RFC3339)); err != nil {
			return err
		}
	}
	for _, n := range pv.Notes {
		if _, err := fmt.Fprintf(w, "note: %s\n", n); err != nil {
			return err
		}
	}
	if err := printTested(w, &pv.Tested); err != nil {
		return err
	}
	_, err := fmt.Fprintln(w, "nothing was started")
	return err
}

// PrintEvalRun writes the human form of an EvalRunDetail answer (an EvalRun reads as one with neither part);
// bobr eval run prints with it too.
func PrintEvalRun(w io.Writer, body []byte) error {
	var r core.EvalRunDetail
	if err := json.Unmarshal(body, &r); err != nil {
		return err
	}
	status := r.Status
	switch {
	case r.StopReason != "" && r.ResumeAt != nil:
		status += fmt.Sprintf(" (%s, resumes at %s)", r.StopReason, r.ResumeAt.UTC().Format(time.RFC3339))
	case r.StopReason != "":
		status += " (" + r.StopReason + ")"
	case r.ResumeAt != nil:
		status += " (resumes at " + r.ResumeAt.UTC().Format(time.RFC3339) + ")"
	}
	if _, err := fmt.Fprintf(w, "run %s  kind %s  suite %s  status %s\n", r.ID, r.Kind, dash(r.Suite), status); err != nil {
		return err
	}
	if err := printVerdicts(w, r.Verdicts); err != nil {
		return err
	}
	if err := printTested(w, r.Tested); err != nil {
		return err
	}
	if r.Summary != nil {
		for _, c := range r.Summary.Candidates {
			score := "score " + scoreText(c.Score)
			if c.Low != nil && c.High != nil {
				score += fmt.Sprintf(" [%.3f, %.3f]", *c.Low, *c.High)
			}
			// The code score is what the gate reads while a judge does not count; a suite of judges alone has none.
			if c.CodeScore != nil {
				score += "  code score " + scoreText(c.CodeScore)
				if c.CodeLow != nil && c.CodeHigh != nil {
					score += fmt.Sprintf(" [%.3f, %.3f]", *c.CodeLow, *c.CodeHigh)
				}
			}
			if _, err := fmt.Fprintf(w, "%s  %s  scored %d/%d  passed %d  grader errors %d  errors %d  skipped %d  reused %d  %s\n",
				c.Candidate, score, c.Scored, c.N, c.Passed, c.GraderErrors, c.Errors, c.Skipped, c.Reused, usd(c.CostUSD)); err != nil {
				return err
			}
		}
	}
	_, err := fmt.Fprintf(w, "spent %s of %s\n", usd(r.SpentUSD), usd(r.CapUSD))
	return err
}

// scoreText is a score with 3 places, or - for none.
func scoreText(v *float64) string {
	if v == nil {
		return "-"
	}
	return strconv.FormatFloat(*v, 'f', 3, 64)
}

// usd is an amount in dollars with 6 places, as bobr calls list prints a cost, so a sub-cent item cost
// such as $0.000022 does not print as $0.0000.
func usd(v float64) string { return "$" + strconv.FormatFloat(v, 'f', 6, 64) }
