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
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// bobr judge calibrate and bobr judge status: measure a judge against people's labels, and read its
// status. Only a judge at status gate decides a gate.

// judgePath is the admin path of one judge's calibration route.
func judgePath(name, sub string) string {
	return "/admin/v1/eval/judges/" + url.PathEscape(name) + "/" + sub
}

// judgeNameArg is the judge argument of both commands.
var judgeNameArg = Arg{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "the judge, from bobr list judge"}

// calibrationAnswer is what both routes answer about a judge (internal/api's CalibrationAnswer).
type calibrationAnswer struct {
	Judge       string             `json:"judge"`
	Version     int64              `json:"version"`
	Status      string             `json:"status"`
	Reason      string             `json:"reason"`
	MinLabels   int                `json:"min_labels"`
	Calibration *core.Calibration  `json:"calibration"`
	History     []core.Calibration `json:"history"`
}

func init() {
	register(Command{
		Path: []string{"judge", "calibrate"},
		Summary: "Measure a judge against people's labels on held-out examples and set its status (uncalibrated, advisory or gate); " +
			"only a judge at gate decides a gate",
		Args:    []Arg{judgeNameArg},
		Mutates: true,
		Build: func(v Values) (Request, error) {
			return Request{Method: "POST", Path: judgePath(v.String("name"), "calibrate")}, nil
		},
		Print: printCalibrate,
	})
	register(Command{
		Path:    []string{"judge", "status"},
		Summary: "Show a judge's status and its newest calibration: kappa per criterion on held-out labels, people's agreement and dev labels",
		Args:    []Arg{judgeNameArg},
		Build: func(v Values) (Request, error) {
			return Request{Method: "GET", Path: judgePath(v.String("name"), "calibration")}, nil
		},
		Print: printJudgeStatus,
	})
}

// printCalibrate prints a calibration answer as bobr judge status does, or a run that is still going
// (the route answers its run when the calibration takes longer than the request waits).
func printCalibrate(w io.Writer, body []byte) error {
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(body, &probe); err != nil {
		return err
	}
	if _, ok := probe["judge"]; ok {
		return printJudgeStatus(w, body)
	}
	var run core.EvalRun
	if err := json.Unmarshal(body, &run); err != nil {
		return err
	}
	judges := slices.Sorted(maps.Keys(run.Specs.Judges))
	var b strings.Builder
	fmt.Fprintf(&b, "calibration run %s is %s\n", run.ID, run.Status)
	if run.StopReason != "" {
		fmt.Fprintf(&b, "  stop reason: %s\n", run.StopReason)
	}
	fmt.Fprintf(&b, "next: bobr judge status %s\n", strings.Join(judges, " "))
	_, err := io.WriteString(w, b.String())
	return err
}

// printJudgeStatus prints a judge's status, each criterion's numbers of its newest calibration, the
// people's agreement, the dev labels, the reason and what to do next.
func printJudgeStatus(w io.Writer, body []byte) error {
	var a calibrationAnswer
	if err := json.Unmarshal(body, &a); err != nil {
		return err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "judge %s v%d: %s\n", a.Judge, a.Version, a.Status)
	if c := a.Calibration; c != nil {
		m := c.Metrics
		for _, cm := range m.Criteria {
			fmt.Fprintf(&b, "  %s: kappa %s [%s, %s], %d of %d held-out labels, accuracy %s\n", cm.Criterion,
				calNumber(cm.Kappa), calNumber(cm.KappaLower), calNumber(cm.KappaUpper), cm.HeldOut, a.MinLabels, calPercent(cm.Accuracy))
		}
		alpha := "not computed"
		if m.PeopleAlpha != nil {
			alpha = calNumber(m.PeopleAlpha)
		}
		fmt.Fprintf(&b, "  people alpha: %s\n", alpha)
		fmt.Fprintf(&b, "  dev labels: %d pairs, %d disagreements, %d grader errors\n", m.Dev.Pairs, m.Dev.Disagreements, m.Dev.GraderErrors)
	}
	if a.Reason != "" {
		fmt.Fprintf(&b, "  reason: %s\n", a.Reason)
	}
	if a.Status == core.JudgeGate {
		b.WriteString("next: bobr eval gate --suite <suite> --candidate <candidate>\n")
	} else {
		fmt.Fprintf(&b, "next: label more outputs in the app (Labels), then bobr judge calibrate %s\n", a.Judge)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// calNumber writes a number with 2 decimals, or "-" for null.
func calNumber(p *float64) string {
	if p == nil {
		return "-"
	}
	return fmt.Sprintf("%.2f", *p)
}

// calPercent writes a share as a whole percent, or "-" for null.
func calPercent(p *float64) string {
	if p == nil {
		return "-"
	}
	return fmt.Sprintf("%.0f%%", *p*100)
}
