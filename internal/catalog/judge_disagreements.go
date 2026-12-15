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
)

// bobr judge disagreements: the labelled examples where a judge chose differently from people on its newest
// calibration, with what was asked, the answer, both choices and the judge's reason.

// judgeDisagreements is what GET /admin/v1/eval/judges/{name}/disagreements answers (internal/api's
// JudgeDisagreements), as printed.
type judgeDisagreements struct {
	Judge    string `json:"judge"`
	Version  int64  `json:"version"`
	Run      string `json:"run"`
	Compared int    `json:"compared"`
	Agreed   int    `json:"agreed"`
	Hidden   int    `json:"hidden"`
	Examples []struct {
		Case         string `json:"case"`
		Split        string `json:"split"`
		Criterion    string `json:"criterion"`
		Input        string `json:"input"`
		Answer       string `json:"answer"`
		PeopleChoice string `json:"people_choice"`
		JudgeChoice  string `json:"judge_choice"`
		Reason       string `json:"reason"`
	} `json:"examples"`
}

func init() {
	register(Command{
		Path: []string{"judge", "disagreements"},
		Summary: "List the labelled examples where a judge chose differently from people on its newest calibration: " +
			"what was asked, the answer, both choices and the judge's reason",
		Args: []Arg{judgeNameArg,
			{Name: "limit", Kind: ArgInt, Help: "at most this many examples, 1 to 200 (default 20)"}},
		Build: func(v Values) (Request, error) {
			req := Request{Method: "GET", Path: judgePath(v.String("name"), "disagreements")}
			if v.Has("limit") {
				req.Query = url.Values{"limit": {strconv.Itoa(v.Int("limit"))}}
			}
			return req, nil
		},
		Print: printJudgeDisagreements,
	})
}

// printJudgeDisagreements prints the counts, then each example with what was asked, the answer and the reason.
func printJudgeDisagreements(w io.Writer, body []byte) error {
	var d judgeDisagreements
	if err := json.Unmarshal(body, &d); err != nil {
		return err
	}
	var b strings.Builder
	if d.Run == "" {
		fmt.Fprintf(&b, "judge %s v%d has no calibration yet: bobr judge calibrate %s\n", d.Judge, d.Version, d.Judge)
		_, err := io.WriteString(w, b.String())
		return err
	}
	fmt.Fprintf(&b, "judge %s v%d agreed with people on %d of %d compared (calibration run %s)\n",
		d.Judge, d.Version, d.Agreed, d.Compared, d.Run)
	if d.Compared == d.Agreed {
		b.WriteString("no disagreement\n")
	}
	for _, e := range d.Examples {
		fmt.Fprintf(&b, "%s (criterion %s, %s): people %s, judge %s\n", e.Case, e.Criterion, e.Split, e.PeopleChoice, e.JudgeChoice)
		fmt.Fprintf(&b, "  asked: %s\n  answer: %s\n", e.Input, e.Answer)
		if e.Reason != "" {
			fmt.Fprintf(&b, "  judge's reason: %s\n", e.Reason)
		}
	}
	if more := d.Compared - d.Agreed - d.Hidden - len(d.Examples); more > 0 {
		fmt.Fprintf(&b, "%d more not listed: raise --limit\n", more)
	}
	switch {
	case d.Hidden == 1:
		b.WriteString("1 held-out disagreement hidden: it needs an admin key or a signed-in person\n")
	case d.Hidden > 1:
		fmt.Fprintf(&b, "%d held-out disagreements hidden: they need an admin key or a signed-in person\n", d.Hidden)
	}
	_, err := io.WriteString(w, b.String())
	return err
}
