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
	"time"
)

// bobr judge disagreements: the labelled examples where a judge chose differently from people on its newest
// calibration run, with what was asked, the answer, both choices and the judge's reason. A judge demoted since keeps
// them: the demotion's copy has no run, so the list is the run's it copied.

// judgeDisagreements is what GET /admin/v1/eval/judges/{name}/disagreements answers (internal/api's
// JudgeDisagreements), as printed.
type judgeDisagreements struct {
	Judge          string     `json:"judge"`
	Version        int64      `json:"version"`
	CurrentVersion int64      `json:"current_version"` // 0 from a server older than the field
	Run            string     `json:"run"`
	CalibratedAt   *time.Time `json:"calibrated_at"`
	Compared       int        `json:"compared"`
	Agreed         int        `json:"agreed"`
	Hidden         int        `json:"hidden"`
	Examples       []struct {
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

// printJudgeDisagreements prints the counts, then each example with what was asked, the answer and the reason. It
// says "no calibration yet" only for a judge never calibrated, and says so when the list comes from a version older
// than the current one.
func printJudgeDisagreements(w io.Writer, body []byte) error {
	var d judgeDisagreements
	if err := json.Unmarshal(body, &d); err != nil {
		return err
	}
	if d.Run == "" {
		line := fmt.Sprintf("judge %s v%d has no calibration yet: bobr judge calibrate %s\n", d.Judge, d.Version, d.Judge)
		if d.CalibratedAt != nil {
			line = fmt.Sprintf("judge %s v%d was calibrated %s, but that calibration's run or labelled examples are gone: "+
				"bobr judge calibrate %s\n", d.Judge, d.Version, d.CalibratedAt.UTC().Format(time.RFC3339), d.Judge)
		}
		_, err := io.WriteString(w, line)
		return err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "judge %s v%d agreed with people on %d of %d compared (calibration run %s)\n",
		d.Judge, d.Version, d.Agreed, d.Compared, d.Run)
	if d.CurrentVersion > d.Version {
		fmt.Fprintf(&b, "these are from v%d, its newest calibration: v%d, its current version, has not been calibrated yet\n",
			d.Version, d.CurrentVersion)
	}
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
