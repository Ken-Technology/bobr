// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"ab", "history"},
		Summary: "Show one metric's hourly values over a phase of an experiment, from the stored reports",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "experiment name"},
			{Name: "metric", Kind: ArgString, Required: true, Help: "the metric, such as cost_per_call or outcome:reply"},
			{Name: "phase", Kind: ArgInt, Help: "the phase; the current one when left out"},
		},
		Build: func(v Values) (Request, error) {
			q := url.Values{"metric": {v.String("metric")}}
			if v.Has("phase") {
				q.Set("phase", strconv.Itoa(v.Int("phase")))
			}
			return Request{Method: "GET", Path: experimentPath(v.String("name")) + "/history", Query: q}, nil
		},
		Print: printHistory,
	})
	register(Command{
		Path:    []string{"ab", "list"},
		Summary: "List the experiments with their current phase and the summary of their newest stored report",
		Args: []Arg{
			{Name: "op", Kind: ArgString, Help: "only the experiments of this operation"},
			{Name: "state", Kind: ArgString, Help: "only the experiments in this state: draft, running, stopped or concluded"},
		},
		Build: func(v Values) (Request, error) {
			req := Request{Method: "GET", Path: "/admin/v1/experiments"}
			q := url.Values{}
			if v.Has("op") {
				q.Set("operation", v.String("op"))
			}
			if v.Has("state") {
				q.Set("state", v.String("state"))
			}
			if len(q) > 0 {
				req.Query = q
			}
			return req, nil
		},
		Print: printExperiments,
	})
}

// printHistory prints one line per hourly point: the hour, the phase, each arm's value and n, and per treatment
// the change, its interval and verdict.
func printHistory(w io.Writer, body []byte) error {
	var out struct {
		Points []core.ReportPoint `json:"points"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return err
	}
	if len(out.Points) == 0 {
		_, err := fmt.Fprintln(w, "no hourly points yet")
		return err
	}
	for _, p := range out.Points {
		var arms []string
		for _, a := range p.Arms {
			arms = append(arms, fmt.Sprintf("%s %s (n %d)", a.Variant, historyNumber(a.Value), a.N))
		}
		line := fmt.Sprintf("%s phase %d %s: %s", p.Hour.UTC().Format(time.RFC3339), p.Phase, p.Metric, strings.Join(arms, ", "))
		for _, c := range p.Comparisons {
			line += fmt.Sprintf("; %s %s %s %s", c.Variant, historyNumber(c.Change), historyInterval(c.Low, c.High), c.Verdict)
		}
		if _, err := fmt.Fprintln(w, line); err != nil {
			return err
		}
	}
	return nil
}

// printExperiments prints the experiment list as a table, "-" for an empty cell. SPLIT, VERDICT and PRIMARY come
// from the newest stored report, so when that report is of an earlier phase, PHASE names it: "2 (report 1)".
func printExperiments(w io.Writer, body []byte) error {
	var out struct {
		Experiments []core.ExperimentSummary `json:"experiments"`
		Archived    int64                    `json:"archived"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return err
	}
	if len(out.Experiments) == 0 {
		if _, err := fmt.Fprintln(w, "no experiments"); err != nil {
			return err
		}
		return printArchivedCount(w, out.Archived)
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tOPERATION\tSTATE\tPHASE\tWEIGHTS\tSPLIT\tVERDICT\tPRIMARY")
	for _, e := range out.Experiments {
		phase, weights := "-", "-"
		if e.Phase != nil {
			phase = strconv.Itoa(e.Phase.Number)
			if e.ReportPhase > 0 && e.ReportPhase != e.Phase.Number {
				phase += fmt.Sprintf(" (report %d)", e.ReportPhase)
			}
			var ws []string
			for _, name := range slices.Sorted(maps.Keys(e.Phase.Weights)) {
				ws = append(ws, fmt.Sprintf("%s %d", name, e.Phase.Weights[name]))
			}
			weights = cell(strings.Join(ws, ", "))
		}
		verdict := "-"
		if e.Verdict != nil {
			verdict = cell(e.Verdict.Status)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", e.Name, cell(e.Spec.Operation), e.Spec.WithDefaults().State, phase, weights,
			cell(e.Split), verdict, primaryCell(e))
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	return printArchivedCount(w, out.Archived)
}

// printArchivedCount ends bobr ab list with a pointer to the A/B archive when it holds any experiment.
func printArchivedCount(w io.Writer, n int64) error {
	if n == 0 {
		return nil
	}
	_, err := fmt.Fprintf(w, "%d imported experiments: bobr ab archive list\n", n)
	return err
}

// primaryCell is the primary metric's comparison of the winner, or else of the first treatment: its change and
// interval, relative when the report has the relative change, such as "concise -91.5% [-92.0%, -91.0%]".
func primaryCell(e core.ExperimentSummary) string {
	if e.Primary == nil || len(e.Primary.Comparisons) == 0 {
		return "-"
	}
	c := e.Primary.Comparisons[0]
	if e.Verdict != nil && e.Verdict.Winner != "" {
		if i := slices.IndexFunc(e.Primary.Comparisons, func(c core.Comparison) bool { return c.Variant == e.Verdict.Winner }); i >= 0 {
			c = e.Primary.Comparisons[i]
		}
	}
	if c.Relative != nil {
		interval := "-"
		if c.RelativeLow != nil && c.RelativeHigh != nil {
			interval = fmt.Sprintf("[%s, %s]", percent(*c.RelativeLow), percent(*c.RelativeHigh))
		}
		return fmt.Sprintf("%s %s %s", c.Variant, percent(*c.Relative), interval)
	}
	return fmt.Sprintf("%s %s %s", c.Variant, historyNumber(c.Change), historyInterval(c.Low, c.High))
}

// cell is s, or "-" when it is empty.
func cell(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// percent is a share as a percentage with one decimal: -0.915 is "-91.5%".
func percent(v float64) string {
	return strconv.FormatFloat(v*100, 'f', 1, 64) + "%"
}

// historyNumber is v with eight significant digits, or "-" for none.
func historyNumber(v *float64) string {
	if v == nil {
		return "-"
	}
	return strconv.FormatFloat(*v, 'g', 8, 64)
}

// historyInterval is "[low, high]", or "-" when either bound is missing.
func historyInterval(low, high *float64) string {
	if low == nil || high == nil {
		return "-"
	}
	return fmt.Sprintf("[%s, %s]", historyNumber(low), historyNumber(high))
}
