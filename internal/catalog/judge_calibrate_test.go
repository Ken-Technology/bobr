// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// printed answers what c prints for body.
func printed(t *testing.T, c Command, body any) string {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := c.Print(&out, b); err != nil {
		t.Fatalf("print %s: %v", b, err)
	}
	return out.String()
}

func TestJudgeCalibrateBuild(t *testing.T) {
	calibrate, status := mustFind(t, "judge", "calibrate"), mustFind(t, "judge", "status")
	if ToolName(calibrate) != "judge_calibrate" || !calibrate.Mutates || calibrate.Write || calibrate.CLIOnly {
		t.Fatalf("judge calibrate: tool %q, mutates %v, write %v, CLI only %v", ToolName(calibrate), calibrate.Mutates, calibrate.Write, calibrate.CLIOnly)
	}
	if ToolName(status) != "judge_status" || status.Mutates || status.Write || status.CLIOnly {
		t.Fatalf("judge status: tool %q, mutates %v, write %v, CLI only %v", ToolName(status), status.Mutates, status.Write, status.CLIOnly)
	}
	req, err := calibrate.Prepare(Values{"name": "helpful"})
	if err != nil || req.Method != "POST" || req.Path != "/admin/v1/eval/judges/helpful/calibrate" || req.Body != nil {
		t.Fatalf("judge calibrate helpful: %+v %v", req, err)
	}
	req, err = status.Prepare(Values{"name": "helpful"})
	if err != nil || req.Method != "GET" || req.Path != "/admin/v1/eval/judges/helpful/calibration" || req.Body != nil {
		t.Fatalf("judge status helpful: %+v %v", req, err)
	}
	if _, err := status.Prepare(Values{}); err == nil {
		t.Fatal("judge status with no name built")
	}
}

func TestJudgeStatusPrint(t *testing.T) {
	one, zero := 1.0, 0.0
	cal := &core.Calibration{ID: core.NewID(), Judge: "helpful", JudgeVersion: 2, Status: core.JudgeGate, Metrics: core.CalibrationMetrics{
		Criteria: []core.CriterionMetrics{{Criterion: "helpful", HeldOut: 19, Kappa: &one, KappaLower: &one, KappaUpper: &one, Accuracy: &one}},
		Dev:      core.CalibrationDev{Pairs: 14, Disagreements: 1, GraderErrors: 1},
	}}
	gate := map[string]any{"judge": "helpful", "version": 2, "status": "gate", "min_labels": 10, "min_kappa": 0.6,
		"calibration": cal, "history": []*core.Calibration{cal}}
	want := "judge helpful v2: gate\n" +
		"  helpful: kappa 1.00 [1.00, 1.00], 19 held-out labels (10 needed), accuracy 100%\n" +
		"  people alpha: not computed\n" +
		"  dev labels: 14 pairs, 1 disagreements, 1 grader errors\n" +
		"next: bobr eval gate --suite <suite> --candidate <candidate>\n"
	for _, words := range [][]string{{"judge", "status"}, {"judge", "calibrate"}} {
		if got := printed(t, mustFind(t, words...), gate); got != want {
			t.Errorf("%v printed\n%s\nwant\n%s", words, got, want)
		}
	}

	advisory := *cal
	advisory.Status = core.JudgeAdvisory
	alpha := 0.734
	advisory.Metrics.PeopleAlpha = &alpha
	advisory.Metrics.Criteria = []core.CriterionMetrics{{Criterion: "helpful", HeldOut: 9, Kappa: &zero}}
	got := printed(t, mustFind(t, "judge", "status"), map[string]any{"judge": "helpful", "version": 3, "status": "advisory",
		"reason": "criterion helpful: 9 of 10 held-out labels", "min_labels": 10, "calibration": &advisory, "history": []any{}})
	want = "judge helpful v3: advisory\n" +
		"  helpful: kappa 0.00 [-, -], 9 of 10 held-out labels, accuracy -\n" +
		"  people alpha: 0.73\n" +
		"  dev labels: 14 pairs, 1 disagreements, 1 grader errors\n" +
		"  reason: criterion helpful: 9 of 10 held-out labels\n" +
		"next: label more outputs in the app (Labels), then bobr judge calibrate helpful\n"
	if got != want {
		t.Errorf("advisory printed\n%s\nwant\n%s", got, want)
	}

	got = printed(t, mustFind(t, "judge", "status"), map[string]any{"judge": "helpful", "version": 1, "status": "uncalibrated",
		"min_labels": 30, "calibration": nil, "history": []any{}})
	want = "judge helpful v1: uncalibrated\nnext: label more outputs in the app (Labels), then bobr judge calibrate helpful\n"
	if got != want {
		t.Errorf("uncalibrated printed\n%s\nwant\n%s", got, want)
	}
}

func TestJudgeCalibratePrintsARun(t *testing.T) {
	run := core.EvalRun{ID: core.NewID(), Kind: core.RunKindCalibration, Status: core.RunRunning,
		Specs: core.RunSpecs{Judges: map[string]core.RunJudge{"helpful": {Version: 2}}}}
	got := printed(t, mustFind(t, "judge", "calibrate"), run)
	if want := "calibration run " + run.ID + " is running\nnext: bobr judge status helpful\n"; got != want {
		t.Errorf("a run printed\n%s\nwant\n%s", got, want)
	}

	// A run that stopped says why: bobr judge status shows nothing new for it.
	run.Status, run.StopReason = core.RunStopped, core.StopBudget
	got = printed(t, mustFind(t, "judge", "calibrate"), run)
	if want := "calibration run " + run.ID + " is stopped\n  stop reason: budget\nnext: bobr judge status helpful\n"; got != want {
		t.Errorf("a stopped run printed\n%s\nwant\n%s", got, want)
	}
}
