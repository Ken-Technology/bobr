// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/Ken-Technology/bobr/internal/core"
)

// bobr judge verdicts: one judge version's newest scores across every run, a page at a time.

// jvCut is how many characters of a reason or an answer a row shows.
const jvCut = 60

func init() {
	register(Command{
		Path: []string{"judge", "verdicts"},
		Summary: "List a judge version's newest verdicts across every run, newest first: when, the run, the case, " +
			"the criterion, its choice, its reason and the answer it judged",
		Args: []Arg{judgeNameArg,
			{Name: "version", Kind: ArgInt, Help: "the judge version to read (default its current one)"},
			{Name: "limit", Kind: ArgInt, Help: "how many, 1 to 100 (default 20)"},
			{Name: "cursor", Kind: ArgString, Help: "the next page: the cursor the page before printed"}},
		Build: func(v Values) (Request, error) {
			q := url.Values{}
			if v.Has("version") {
				q.Set("version", strconv.Itoa(v.Int("version")))
			}
			if v.Has("limit") {
				q.Set("limit", strconv.Itoa(v.Int("limit")))
			}
			if v.Has("cursor") {
				q.Set("cursor", v.String("cursor"))
			}
			req := Request{Method: "GET", Path: judgePath(v.String("name"), "verdicts")}
			if len(q) > 0 {
				req.Query = q
			}
			return req, nil
		},
		Print: printJudgeVerdicts,
	})
}

// printJudgeVerdicts prints "judge <name> v<version>", then WHEN RUN CASE CRITERION CHOICE REASON ANSWER, newest
// first, then "more: --cursor <c>" when there is more. CRITERION shows only when a verdict on the page has one.
func printJudgeVerdicts(w io.Writer, body []byte) error {
	var p core.JudgeVerdicts
	if err := json.Unmarshal(body, &p); err != nil {
		return err
	}
	if len(p.Verdicts) == 0 {
		_, err := fmt.Fprintf(w, "judge %s v%d has no verdicts yet\n", p.Judge, p.Version)
		return err
	}
	criteria := slices.ContainsFunc(p.Verdicts, func(v core.JudgeVerdict) bool { return v.Criterion != "" })
	fmt.Fprintf(w, "judge %s v%d\n", p.Judge, p.Version)
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	head := []string{"WHEN", "RUN", "CASE", "CHOICE", "REASON", "ANSWER"}
	if criteria {
		head = slices.Insert(head, 3, "CRITERION")
	}
	fmt.Fprintln(tw, strings.Join(head, "\t"))
	for _, v := range p.Verdicts {
		row := []string{v.At.UTC().Format("2006-01-02 15:04"), cell(v.Run), jvCase(v), jvChoice(v), jvText(v.Reason), jvText(v.Answer)}
		if criteria {
			row = slices.Insert(row, 3, cell(v.Criterion))
		}
		fmt.Fprintln(tw, strings.Join(row, "\t"))
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	if p.NextCursor != "" {
		_, err := fmt.Fprintf(w, "more: --cursor %s\n", p.NextCursor)
		return err
	}
	return nil
}

// jvCase is the CASE cell: the case, marked when held out; "held out" alone when the case is hidden.
func jvCase(v core.JudgeVerdict) string {
	switch {
	case v.HeldOut && v.Case == "":
		return "held out"
	case v.HeldOut:
		return v.Case + " (held out)"
	}
	return cell(v.Case)
}

// jvChoice is the CHOICE cell: the choice, else the value, else the state.
func jvChoice(v core.JudgeVerdict) string {
	switch {
	case v.Choice != "":
		return v.Choice
	case v.Value != nil:
		return strconv.FormatFloat(*v.Value, 'f', -1, 64)
	}
	return cell(v.State)
}

// jvText is a REASON or ANSWER cell: its first line, cut to jvCut characters, with no tab to break the table.
func jvText(s string) string {
	return cell(strings.ReplaceAll(core.FirstLine(s, jvCut), "\t", " "))
}
