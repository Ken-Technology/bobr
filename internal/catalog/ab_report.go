// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"cmp"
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
		Summary: "Show the report of one phase of an experiment: its result, what each arm sent, the split check, each metric by arm, and the verdict",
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

// printReport prints a report: its result in one sentence, then one line per arm with what its calls sent, then
// one line with the phase, the split check and the verdict, such as
// "draft-concise phase 2 of 2, running: split ok (evidence 0.24), verdict better, winner concise", then one
// line per metric with each arm's value and n, and per treatment the change, its interval and verdict.
func printReport(w io.Writer, body []byte) error {
	var r core.Report
	if err := json.Unmarshal(body, &r); err != nil {
		return err
	}
	if r.Result != nil {
		if _, err := fmt.Fprintln(w, "result: "+r.Result.Sentence); err != nil {
			return err
		}
	}
	if err := printSent(w, r.Arms); err != nil {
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

// printSent writes one line per arm with what its calls sent, most calls first, such as
// "default sent: small-1 thinking low, prompt support-reply v4 - 1,204 calls; large-1 - 1 call". An arm with no
// calls says "no calls"; one with calls and no groups comes from a report stored before bobr recorded them:
// "not recorded".
func printSent(w io.Writer, arms []core.ArmSummary) error {
	for _, a := range arms {
		groups := make([]string, 0, len(a.Sent))
		for _, s := range a.Sent {
			g := cmp.Or(s.Model, "no model")
			if s.Thinking != "" {
				g += " thinking " + string(s.Thinking)
			}
			switch {
			case s.Prompt != "" && (s.PromptVersion == nil || *s.PromptVersion == 0):
				g += ", prompt " + s.Prompt + " draft" // an older server's stored report leaves a draft's 0 out
			case s.Prompt != "":
				g += fmt.Sprintf(", prompt %s v%d", s.Prompt, *s.PromptVersion)
			}
			groups = append(groups, g+" - "+callCount(s.Calls))
		}
		line := strings.Join(groups, "; ")
		switch {
		case len(groups) > 0:
		case a.Calls == 0:
			line = "no calls"
		default:
			line = "not recorded"
		}
		if _, err := fmt.Fprintf(w, "%s sent: %s\n", a.Variant, line); err != nil {
			return err
		}
	}
	return nil
}

// callCount writes n calls with a comma every three digits: "1 call", "1,204 calls".
func callCount(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0 && s[i-1] != '-'; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	if n == 1 {
		return s + " call"
	}
	return s + " calls"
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
