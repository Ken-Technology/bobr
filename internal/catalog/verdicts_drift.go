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
	"text/tabwriter"
)

func init() {
	register(Command{
		Path:    []string{"verdicts", "drift"},
		Summary: "Show how each vendor's evaluation answers moved: per question and day, against the 14 days before and against the other vendors",
		Args: []Arg{
			{Name: "op", Kind: ArgString, Required: true, Help: "the operation"},
			{Name: "question", Kind: ArgString, Help: "one question id; default every question"},
			{Name: "days", Kind: ArgInt, Default: "14", Help: "days shown, 1 to 90"},
			{Name: "min", Kind: ArgInt, Default: "50", Help: "answers both sides need for a flag"},
			{Name: "threshold", Kind: ArgFloat, Default: "0.15",
				Help: "how far a value must move to be flagged; a score question's value is its mean level index, not 0 to 1"},
		},
		Build: func(v Values) (Request, error) {
			q := url.Values{}
			q.Set("operation", v.String("op"))
			if s := v.String("question"); s != "" {
				q.Set("question", s)
			}
			q.Set("days", strconv.Itoa(v.Int("days")))
			q.Set("min", strconv.Itoa(v.Int("min")))
			q.Set("threshold", strconv.FormatFloat(v.Float("threshold"), 'f', -1, 64))
			return Request{Method: "GET", Path: "/admin/v1/verdicts/drift", Query: q}, nil
		},
		Print: printVerdictsDrift,
	})
}

// verdictDriftRow is the part of a drift report row the table shows.
type verdictDriftRow struct {
	Question     string   `json:"question"`
	Vendor       string   `json:"vendor"`
	Day          string   `json:"day"`
	N            int64    `json:"n"`
	Value        *float64 `json:"value"`
	Baseline     *float64 `json:"baseline"`
	Flags        []string `json:"flags"`
	DisagreeWith []string `json:"disagree_with"`
}

// printVerdictsDrift prints the drift report as a text/tabwriter table: DAY, QUESTION, VENDOR, N, VALUE, BASELINE
// and FLAGS, one line per row. Values have 3 decimals, a null one prints "-", and the flags are joined with ",",
// disagree followed by the vendors it names; no flag prints "-". No rows prints
// "no verdicts for this operation in these days".
func printVerdictsDrift(w io.Writer, body []byte) error {
	var ans struct {
		Rows []verdictDriftRow `json:"rows"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if len(ans.Rows) == 0 {
		_, err := fmt.Fprintln(w, "no verdicts for this operation in these days")
		return err
	}
	num := func(f *float64) string {
		if f == nil {
			return "-"
		}
		return strconv.FormatFloat(*f, 'f', 3, 64)
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "DAY\tQUESTION\tVENDOR\tN\tVALUE\tBASELINE\tFLAGS")
	for _, r := range ans.Rows {
		flags := make([]string, 0, len(r.Flags))
		for _, f := range r.Flags {
			if f == "disagree" && len(r.DisagreeWith) > 0 {
				f += " (with " + strings.Join(r.DisagreeWith, ", ") + ")"
			}
			flags = append(flags, f)
		}
		shown := strings.Join(flags, ",")
		if shown == "" {
			shown = "-"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%s\t%s\t%s\n", verdictCell(r.Day), verdictCell(r.Question), verdictCell(r.Vendor), r.N,
			num(r.Value), num(r.Baseline), verdictCell(shown))
	}
	return tw.Flush()
}
