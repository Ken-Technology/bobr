// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// bobr judge show: what a judge's page leads with - whether its scores count and why, what it judges and the
// suites that use it. bobr judge status has the numbers.

// judgeOverview is what GET /admin/v1/eval/judges/{name} answers (internal/api's JudgeOverview), as printed.
type judgeOverview struct {
	Judge   string `json:"judge"`
	Version int64  `json:"version"`
	Trust   struct {
		Counts        bool       `json:"counts"`
		Status        string     `json:"status"`
		Reason        string     `json:"reason"`
		Labels        int        `json:"labels"`
		Agreed        int        `json:"agreed"`
		MinLabels     int        `json:"min_labels"`
		Kappa         *float64   `json:"kappa"`
		KappaEstimate *float64   `json:"kappa_estimate"`
		MinKappa      float64    `json:"min_kappa"`
		LabelsNow     int        `json:"labels_now"`
		ToGo          int        `json:"to_go"`
		CalibratedAt  *time.Time `json:"calibrated_at"`
	} `json:"trust"`
	What struct {
		Rubric        string           `json:"rubric"`
		RubricVersion int64            `json:"rubric_version"`
		Criteria      []core.Criterion `json:"criteria"`
		Kind          string           `json:"kind"`
		Model         string           `json:"model"`
		Panel         []string         `json:"panel"`
		Runner        string           `json:"runner"`
		Thinking      string           `json:"thinking"`
	} `json:"what"`
	UsedBy []string `json:"used_by"`
}

func init() {
	register(Command{
		Path: []string{"judge", "show"},
		Summary: "Show whether a judge's scores count and why, what it judges (its rubric's questions and choices, " +
			"its model) and the suites that use it",
		Args: []Arg{judgeNameArg},
		Build: func(v Values) (Request, error) {
			return Request{Method: "GET", Path: "/admin/v1/eval/judges/" + url.PathEscape(v.String("name"))}, nil
		},
		Print: printJudgeShow,
	})
}

// printJudgeShow prints whether the judge counts, its labels, what it judges, who uses it and where the numbers are.
func printJudgeShow(w io.Writer, body []byte) error {
	var j judgeOverview
	if err := json.Unmarshal(body, &j); err != nil {
		return err
	}
	var b strings.Builder
	t, wh := j.Trust, j.What
	switch {
	case t.Counts:
		fmt.Fprintf(&b, "judge %s v%d: counts\n", j.Judge, j.Version)
	case t.Reason != "":
		fmt.Fprintf(&b, "judge %s v%d: does not count yet (%s: %s)\n", j.Judge, j.Version, t.Status, t.Reason)
	default:
		fmt.Fprintf(&b, "judge %s v%d: does not count yet (%s)\n", j.Judge, j.Version, t.Status)
	}
	if t.CalibratedAt == nil {
		// Never calibrated: the held-out labels people gave so far, and no agreement to show.
		fmt.Fprintf(&b, "labels: %s, %d to go (%d labelled in all)\n", heldOutOf(t.Labels, t.MinLabels), t.ToGo, t.LabelsNow)
	} else {
		fmt.Fprintf(&b, "labels: %s, %d agreed, %d to go (%d labelled in all)\n",
			heldOutOf(t.Labels, t.MinLabels), t.Agreed, t.ToGo, t.LabelsNow)
	}
	if !t.Counts && t.CalibratedAt == nil && t.LabelsNow > 0 && t.ToGo == 0 && wh.Runner == "" && wh.Kind != core.JudgePairwise {
		fmt.Fprintf(&b, "next: it has enough labels to calibrate: bobr judge calibrate %s\n", j.Judge)
	}
	switch {
	case t.Kappa != nil && t.KappaEstimate != nil:
		fmt.Fprintf(&b, "agreement: kappa %.2f, lower bound %.2f, needs %.2f\n", *t.KappaEstimate, *t.Kappa, t.MinKappa)
	case t.Kappa != nil:
		// An older server sends no kappa_estimate: the lower bound alone.
		fmt.Fprintf(&b, "agreement: kappa lower bound %.2f, needs %.2f\n", *t.Kappa, t.MinKappa)
	}
	on := "model " + wh.Model
	switch {
	case len(wh.Panel) > 0:
		on = "panel " + strings.Join(wh.Panel, ", ")
	case wh.Runner != "":
		on = "runner " + wh.Runner
	}
	fmt.Fprintf(&b, "judges: rubric %s v%d, %s", wh.Rubric, wh.RubricVersion, on)
	if wh.Thinking != "" {
		fmt.Fprintf(&b, ", thinking %s", wh.Thinking)
	}
	b.WriteString("\n")
	for _, c := range wh.Criteria {
		keys := make([]string, len(c.Choices))
		for i, ch := range c.Choices {
			keys[i] = ch.Key
		}
		fmt.Fprintf(&b, "  %s: %s (%s)\n", c.Name, c.Question, strings.Join(keys, ", "))
	}
	used := "no suite"
	if len(j.UsedBy) > 0 {
		used = strings.Join(j.UsedBy, ", ")
	}
	fmt.Fprintf(&b, "used by: %s\nnumbers: bobr judge status %s\n", used, j.Judge)
	_, err := io.WriteString(w, b.String())
	return err
}

// heldOutOf words held-out labels against the bar: "19 of 30 held-out labels" while short, "34 held-out labels (30
// needed)" at or past it, never "34 of 30"; with no bar, "19 held-out labels". One label reads singular, as the
// web's heldOutWords has it.
func heldOutOf(n, min int) string {
	if n < min {
		return fmt.Sprintf("%d of %d held-out labels", n, min)
	}
	labels := fmt.Sprintf("%d held-out labels", n)
	if n == 1 {
		labels = "1 held-out label"
	}
	if min <= 0 {
		return labels
	}
	return fmt.Sprintf("%s (%d needed)", labels, min)
}
