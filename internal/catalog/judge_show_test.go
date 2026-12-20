// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestJudgeShow(t *testing.T) {
	show := mustFind(t, "judge", "show")
	if ToolName(show) != "judge_show" || show.Mutates || show.Write || show.CLIOnly {
		t.Fatalf("judge show: tool %q, mutates %v, write %v, CLI only %v", ToolName(show), show.Mutates, show.Write, show.CLIOnly)
	}
	req, err := show.Prepare(Values{"name": "help ful"})
	if err != nil || req.Method != "GET" || req.Path != "/admin/v1/eval/judges/help%20ful" || req.Body != nil {
		t.Fatalf("judge show: %+v %v", req, err)
	}

	criteria := []core.Criterion{{Name: "helpful", Question: "Does the reply answer what the customer asked?",
		Choices: []core.Choice{{Key: "yes", Score: 1}, {Key: "no", Score: 0}}}}
	advisory := map[string]any{"judge": "helpful", "version": 2,
		"trust": map[string]any{"counts": false, "status": "advisory", "reason": "criterion helpful: 19 of 30 held-out labels",
			"labels": 19, "agreed": 19, "min_labels": 30, "kappa": 1.0, "kappa_estimate": 1.0, "min_kappa": 0.6, "labels_now": 34, "to_go": 11,
			"calibrated_at": "2026-12-10T09:00:00Z", "run": "r1"},
		"what": map[string]any{"rubric": "helpful", "rubric_version": 3, "criteria": criteria, "kind": "classify",
			"model": "judge-1", "thinking": "low", "reasoning": true},
		"used_by": []string{"judged", "support-quality"}}
	want := "judge helpful v2: does not count yet (advisory: criterion helpful: 19 of 30 held-out labels)\n" +
		"labels: 19 of 30 held-out labels, 19 agreed, 11 to go (34 labelled in all)\n" +
		"agreement: kappa 1.00, lower bound 1.00, needs 0.60\n" +
		"judges: rubric helpful v3, model judge-1, thinking low\n" +
		"  helpful: Does the reply answer what the customer asked? (yes, no)\n" +
		"used by: judged, support-quality\n" +
		"numbers: bobr judge status helpful\n"
	if got := printed(t, show, advisory); got != want {
		t.Errorf("advisory printed\n%s\nwant\n%s", got, want)
	}
	// An older server sends no kappa_estimate: the lower bound alone, as before.
	delete(advisory["trust"].(map[string]any), "kappa_estimate")
	if got := printed(t, show, advisory); !strings.Contains(got, "\nagreement: kappa lower bound 1.00, needs 0.60\n") {
		t.Errorf("no kappa estimate printed\n%s", got)
	}

	gate := map[string]any{"judge": "helpful", "version": 4,
		"trust": map[string]any{"counts": true, "status": "gate", "labels": 31, "agreed": 30, "min_labels": 30,
			"kappa": nil, "min_kappa": 0.6, "labels_now": 62, "to_go": 0, "calibrated_at": "2026-12-10T09:00:00Z", "run": "r2"},
		"what": map[string]any{"rubric": "helpful", "rubric_version": 3, "criteria": criteria, "kind": "classify",
			"panel": []string{"judge-1", "judge-2"}, "reasoning": false},
		"used_by": []string{}}
	want = "judge helpful v4: counts\n" +
		"labels: 31 held-out labels (30 needed), 30 agreed, 0 to go (62 labelled in all)\n" +
		"judges: rubric helpful v3, panel judge-1, judge-2\n" +
		"  helpful: Does the reply answer what the customer asked? (yes, no)\n" +
		"used by: no suite\n" +
		"numbers: bobr judge status helpful\n"
	if got := printed(t, show, gate); got != want {
		t.Errorf("gate printed\n%s\nwant\n%s", got, want)
	}

	// Never calibrated: the held-out labels given so far count toward to_go, with no agreement to show, and with
	// enough of them the next step is to calibrate.
	never := func(labels, toGo int) map[string]any {
		return map[string]any{"judge": "helpful", "version": 1,
			"trust": map[string]any{"counts": false, "status": "uncalibrated", "labels": labels, "agreed": 0, "min_labels": 10,
				"kappa": nil, "min_kappa": 0.6, "labels_now": 34, "to_go": toGo},
			"what": map[string]any{"rubric": "helpful", "rubric_version": 3, "criteria": criteria, "kind": "classify",
				"model": "judge-1", "reasoning": false},
			"used_by": []string{}}
	}
	want = "judge helpful v1: does not count yet (uncalibrated)\n" +
		"labels: 19 held-out labels (10 needed), 0 to go (34 labelled in all)\n" +
		"next: it has enough labels to calibrate: bobr judge calibrate helpful\n" +
		"judges: rubric helpful v3, model judge-1\n"
	if got := printed(t, show, never(19, 0)); !strings.HasPrefix(got, want) {
		t.Errorf("never calibrated, enough labels, printed\n%s\nwant it to start\n%s", got, want)
	}
	want = "judge helpful v1: does not count yet (uncalibrated)\n" +
		"labels: 4 of 10 held-out labels, 6 to go (34 labelled in all)\n" +
		"judges: rubric helpful v3, model judge-1\n"
	if got := printed(t, show, never(4, 6)); !strings.HasPrefix(got, want) {
		t.Errorf("never calibrated, short of labels, printed\n%s\nwant it to start\n%s", got, want)
	}
}

// TestHeldOutOf: "19 of 30" while short of the bar, the count with the bar beside it at or past it, and one label in
// the singular, as the web's heldOutWords words them.
func TestHeldOutOf(t *testing.T) {
	for _, c := range []struct {
		n, min int
		want   string
	}{
		{19, 30, "19 of 30 held-out labels"},
		{30, 30, "30 held-out labels (30 needed)"},
		{32, 20, "32 held-out labels (20 needed)"},
		{1, 1, "1 held-out label (1 needed)"},
		{19, 0, "19 held-out labels"},
		{1, 0, "1 held-out label"},
		{0, 30, "0 of 30 held-out labels"},
	} {
		if got := heldOutOf(c.n, c.min); got != c.want {
			t.Errorf("heldOutOf(%d, %d) = %q, want %q", c.n, c.min, got, c.want)
		}
	}
}
