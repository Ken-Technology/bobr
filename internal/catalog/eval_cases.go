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
		Path:    []string{"eval", "cases"},
		Summary: "List an eval run's cases: each candidate's pass or fail, score and first line of its answer, and the judges' reasons",
		Args: []Arg{
			{Name: "run", Kind: ArgString, Positional: true, Required: true, Help: "the run id, from bobr eval list"},
			{Name: "show", Kind: ArgString, Help: "which cases: all (the default), changed (a candidate's pass or fail differs from the baseline's), failed or errors"},
			{Name: "limit", Kind: ArgInt, Help: "at most this many cases, 1 to 200 (default 50)"},
			{Name: "cursor", Kind: ArgString, Help: "the cursor a page printed after next:, for the page after it"},
		},
		Build: func(v Values) (Request, error) {
			q := url.Values{}
			for _, k := range []string{"show", "cursor"} {
				if s := v.String(k); s != "" {
					q.Set(k, s)
				}
			}
			if v.Has("limit") {
				q.Set("limit", strconv.Itoa(v.Int("limit")))
			}
			return Request{Method: "GET", Path: evalRunsPath(v.String("run"), "cases"), Query: q}, nil
		},
		PrintArgs: printEvalCases,
	})
}

// printEvalCases writes the counts, and that pass and fail read the code checks when they do, then each case: its
// question, its expected answer, each side's result with the checks it failed and those that could not grade it, and
// the judges' reasons under it; then the next page's command when there is one.
func printEvalCases(w io.Writer, v Values, body []byte) error {
	var page core.RunCasePage
	if err := json.Unmarshal(body, &page); err != nil {
		return err
	}
	var b strings.Builder
	c := page.Counts
	fmt.Fprintf(&b, "all %d  changed %d  failed %d  errors %d", c.All, c.Changed, c.Failed, c.Errors)
	if c.Hidden > 0 {
		fmt.Fprintf(&b, "  hidden %d", c.Hidden)
	}
	if page.Measure == core.MeasureCodeScore {
		b.WriteString("  on the code checks")
	}
	b.WriteString("\n")
	for _, row := range page.Cases {
		fmt.Fprintf(&b, "%s  %s  %s\n", row.Case, row.Split, dash(row.Input))
		if row.Expected != "" {
			fmt.Fprintf(&b, "  expected: %s\n", row.Expected)
		}
		for _, a := range row.Answers {
			verdict := "fail"
			switch {
			case a.Status == core.ResultError:
				fmt.Fprintf(&b, "  %s: error %s\n", a.Candidate, dash(a.Error))
				continue
			case a.Passed == nil:
				verdict = "unscored"
			case *a.Passed:
				verdict = "pass"
			}
			fmt.Fprintf(&b, "  %s: %s %s  %s", a.Candidate, verdict, scoreText(a.Score), dash(a.FirstLine))
			if len(a.Failed) > 0 {
				b.WriteString("  (failed: " + strings.Join(a.Failed, ", ") + ")")
			}
			if len(a.GraderErrors) > 0 {
				b.WriteString("  (could not grade: " + strings.Join(a.GraderErrors, ", ") + ")")
			}
			b.WriteString("\n")
			for _, r := range a.Reasons {
				who := "judge " + r.Judge
				if r.Criterion != "" && r.Criterion != r.Judge {
					who += " (" + r.Criterion + ")"
				}
				if r.Choice != "" {
					who += " chose " + r.Choice
				}
				fmt.Fprintf(&b, "    %s: %s\n", who, r.Reason)
			}
		}
	}
	if page.NextCursor != "" {
		b.WriteString("next: bobr eval cases " + v.String("run"))
		if s := v.String("show"); s != "" {
			b.WriteString(" --show " + s)
		}
		if v.Has("limit") {
			b.WriteString(" --limit " + strconv.Itoa(v.Int("limit")))
		}
		b.WriteString(" --cursor " + page.NextCursor + "\n")
	}
	_, err := io.WriteString(w, b.String())
	return err
}
