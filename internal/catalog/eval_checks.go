// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"eval", "checks"},
		Summary: "Show an eval run's results by check: for each check and candidate, the cases that passed of those scored, the mean and the grader errors",
		Args:    []Arg{{Name: "run", Kind: ArgString, Positional: true, Required: true, Help: "the run id, from bobr eval list"}},
		Build: func(v Values) (Request, error) {
			return Request{Method: "GET", Path: evalRunsPath(v.String("run"), "checks")}, nil
		},
		Print: printEvalChecks,
	})
}

// printEvalChecks writes one row per check and one column per candidate.
func printEvalChecks(w io.Writer, body []byte) error {
	var ans core.RunCheckResults
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if len(ans.Checks) == 0 {
		_, err := fmt.Fprintln(w, "no check has scored this run yet")
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	head := []string{"CHECK", "KIND"}
	for _, s := range ans.Checks[0].Sides {
		head = append(head, s.Candidate)
	}
	fmt.Fprintln(tw, strings.Join(head, "\t"))
	for _, c := range ans.Checks {
		name := c.Name
		if c.Criterion != "" {
			name += "/" + c.Criterion
		}
		cells := []string{name, c.Kind}
		for _, s := range c.Sides {
			cells = append(cells, checkCell(s))
		}
		fmt.Fprintln(tw, strings.Join(cells, "\t"))
	}
	return tw.Flush()
}

// checkCell is one candidate's numbers on one check: "2/3 (mean 0.667)", with ", 1 grader error" when it had any,
// or "-" when no case scored and none erred.
func checkCell(s core.RunCheckSide) string {
	if s.Cases == 0 && s.Errors == 0 {
		return "-"
	}
	cell := fmt.Sprintf("%d/%d (mean %s", s.Passed, s.Cases, scoreText(s.Mean))
	if s.Errors > 0 {
		cell += ", " + plural(s.Errors, "grader error")
	}
	return cell + ")"
}
