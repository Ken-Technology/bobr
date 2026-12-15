// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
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
			"labels": 19, "agreed": 19, "min_labels": 30, "kappa": 1.0, "min_kappa": 0.6, "labels_now": 34, "to_go": 11},
		"what": map[string]any{"rubric": "helpful", "rubric_version": 3, "criteria": criteria, "kind": "classify",
			"model": "judge-1", "thinking": "low", "reasoning": true},
		"used_by": []string{"judged", "support-quality"}}
	want := "judge helpful v2: does not count yet (advisory: criterion helpful: 19 of 30 held-out labels)\n" +
		"labels: 19 of 30 held-out labels, 19 agreed, 11 to go (34 labelled in all)\n" +
		"agreement: kappa lower bound 1.00, needs 0.60\n" +
		"judges: rubric helpful v3, model judge-1, thinking low\n" +
		"  helpful: Does the reply answer what the customer asked? (yes, no)\n" +
		"used by: judged, support-quality\n" +
		"numbers: bobr judge status helpful\n"
	if got := printed(t, show, advisory); got != want {
		t.Errorf("advisory printed\n%s\nwant\n%s", got, want)
	}

	gate := map[string]any{"judge": "helpful", "version": 4,
		"trust": map[string]any{"counts": true, "status": "gate", "labels": 31, "agreed": 30, "min_labels": 30,
			"kappa": nil, "min_kappa": 0.6, "labels_now": 62, "to_go": 0},
		"what": map[string]any{"rubric": "helpful", "rubric_version": 3, "criteria": criteria, "kind": "classify",
			"panel": []string{"judge-1", "judge-2"}, "reasoning": false},
		"used_by": []string{}}
	want = "judge helpful v4: counts\n" +
		"labels: 31 of 30 held-out labels, 30 agreed, 0 to go (62 labelled in all)\n" +
		"judges: rubric helpful v3, panel judge-1, judge-2\n" +
		"  helpful: Does the reply answer what the customer asked? (yes, no)\n" +
		"used by: no suite\n" +
		"numbers: bobr judge status helpful\n"
	if got := printed(t, show, gate); got != want {
		t.Errorf("gate printed\n%s\nwant\n%s", got, want)
	}
}
