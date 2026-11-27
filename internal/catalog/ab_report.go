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

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"ab", "report"},
		Summary: "Show the report of one phase of an experiment: the split check, each metric by arm, and the verdict",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "experiment name"},
			{Name: "phase", Kind: ArgInt, Help: "the phase; the current one when left out"},
			{Name: "fresh", Kind: ArgBool, Help: "compute the report now instead of reading the newest stored one"},
		},
		Build: func(v Values) (Request, error) {
			req := Request{Method: "GET", Path: experimentPath(v.String("name")) + "/report"}
			q := url.Values{}
			if v.Has("phase") {
				q.Set("phase", strconv.Itoa(v.Int("phase")))
			}
			if v.Has("fresh") {
				q.Set("fresh", strconv.FormatBool(v.Bool("fresh")))
			}
			if len(q) > 0 {
				req.Query = q
			}
			return req, nil
		},
		Print: printReport,
		// The route stores the report it computes (--fresh, or a phase with no stored report yet).
		Mutates: true,
	})
}

// printReport prints a report: one line with the phase, the split check and the verdict, such as
// "draft-concise phase 2 of 2, running: split ok (evidence 0.24), verdict better, winner concise", then one
// line per metric with each arm's value and n, and per treatment the change, its interval and verdict.
func printReport(w io.Writer, body []byte) error {
	var r core.Report
	if err := json.Unmarshal(body, &r); err != nil {
		return err
	}
	split := "split " + r.SplitCheck.Status
	if e := r.SplitCheck.Evidence; e != nil {
		split += " (evidence " + reportEvidence(*e) + ")"
	}
	head := fmt.Sprintf("%s phase %d of %d, %s: %s, verdict %s", r.Experiment, r.Phase, r.Phases, r.State, split, r.Verdict.Status)
	if r.Verdict.Winner != "" {
		head += ", winner " + r.Verdict.Winner
	}
	if _, err := fmt.Fprintln(w, head); err != nil {
		return err
	}
	for _, m := range r.Metrics {
		var arms []string
		for _, a := range m.Arms {
			arms = append(arms, fmt.Sprintf("%s %s (n %d)", a.Variant, reportNumber(a.Value), a.N))
		}
		line := m.Metric + ": " + strings.Join(arms, ", ")
		if len(arms) == 0 {
			line = m.Metric + ":"
		}
		for _, c := range m.Comparisons {
			line += fmt.Sprintf("; %s %s", c.Variant, reportNumber(c.Change))
			if c.Low != nil && c.High != nil {
				line += fmt.Sprintf(" [%s, %s]", reportNumber(c.Low), reportNumber(c.High))
			}
			if c.Relative != nil {
				line += fmt.Sprintf(" (%+.1f%%)", *c.Relative*100)
			}
			line += " " + c.Verdict
		}
		if m.Note != "" {
			line += " (" + m.Note + ")"
		}
		if _, err := fmt.Fprintln(w, line); err != nil {
			return err
		}
	}
	return nil
}

// reportEvidence is a Bayes factor with two decimals under 100, whole up to a million, else with four
// significant digits: 0.24, 1920, 1.798e+308.
func reportEvidence(bf float64) string {
	switch {
	case bf < 100:
		return strconv.FormatFloat(bf, 'f', 2, 64)
	case bf <= 1e6:
		return strconv.FormatFloat(bf, 'f', 0, 64)
	}
	return strconv.FormatFloat(bf, 'g', 4, 64)
}

// reportNumber is v with five significant digits, or "-" for none.
func reportNumber(v *float64) string {
	if v == nil {
		return "-"
	}
	return strconv.FormatFloat(*v, 'g', 5, 64)
}
