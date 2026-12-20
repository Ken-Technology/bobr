// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import "testing"

func TestJudgeDisagreementsCommand(t *testing.T) {
	c := mustFind(t, "judge", "disagreements")
	if ToolName(c) != "judge_disagreements" || c.Mutates || c.Write || c.CLIOnly {
		t.Fatalf("judge disagreements: tool %q, mutates %v, write %v, CLI only %v", ToolName(c), c.Mutates, c.Write, c.CLIOnly)
	}
	req, err := c.Prepare(Values{"name": "helpful", "limit": 5})
	if err != nil || req.Method != "GET" || req.Path != "/admin/v1/eval/judges/helpful/disagreements" || req.Query.Get("limit") != "5" {
		t.Fatalf("judge disagreements --limit 5: %+v %v", req, err)
	}
	if req, err = c.Prepare(Values{"name": "helpful"}); err != nil || req.Query != nil {
		t.Fatalf("judge disagreements: %+v %v, want no query", req, err)
	}

	body := map[string]any{"judge": "helpful", "version": 2, "run": "r1", "compared": 33, "agreed": 29, "hidden": 1,
		"examples": []map[string]any{
			{"case": "x-c14", "split": "dev", "criterion": "helpful", "input": "[q14] question 14", "answer": "GOOD reply",
				"people_choice": "no", "judge_choice": "yes", "reason": "answers it", "result": "res-1"},
		}}
	want := "judge helpful v2 agreed with people on 29 of 33 compared (calibration run r1)\n" +
		"x-c14 (criterion helpful, dev): people no, judge yes\n" +
		"  asked: [q14] question 14\n" +
		"  answer: GOOD reply\n" +
		"  judge's reason: answers it\n" +
		"2 more not listed: raise --limit\n" +
		"1 held-out disagreement hidden: it needs an admin key or a signed-in person\n"
	if got := printed(t, c, body); got != want {
		t.Errorf("printed\n%s\nwant\n%s", got, want)
	}

	none := map[string]any{"judge": "helpful", "version": 2, "current_version": 2, "compared": 0, "agreed": 0, "hidden": 0, "examples": []any{}}
	if got := printed(t, c, none); got != "judge helpful v2 has no calibration yet: bobr judge calibrate helpful\n" {
		t.Errorf("no calibration printed %q", got)
	}
	gone := map[string]any{"judge": "helpful", "version": 2, "current_version": 2, "calibrated_at": "2026-12-10T09:00:00Z",
		"compared": 0, "agreed": 0, "hidden": 0, "examples": []any{}}
	if got, want := printed(t, c, gone), "judge helpful v2 was calibrated 2026-12-10T09:00:00Z, but that calibration's run or labelled "+
		"examples are gone: bobr judge calibrate helpful\n"; got != want {
		t.Errorf("a calibration with its examples gone printed %q, want %q", got, want)
	}
	older := map[string]any{"judge": "helpful", "version": 2, "current_version": 3, "run": "r1", "calibrated_at": "2026-12-10T09:00:00Z",
		"compared": 19, "agreed": 19, "hidden": 0, "examples": []any{}}
	if got, want := printed(t, c, older), "judge helpful v2 agreed with people on 19 of 19 compared (calibration run r1)\n"+
		"these are from v2, its newest calibration: v3, its current version, has not been calibrated yet\nno disagreement\n"; got != want {
		t.Errorf("an older version's calibration printed %q, want %q", got, want)
	}
	clean := map[string]any{"judge": "helpful", "version": 2, "run": "r1", "compared": 19, "agreed": 19, "hidden": 0, "examples": []any{}}
	if got := printed(t, c, clean); got != "judge helpful v2 agreed with people on 19 of 19 compared (calibration run r1)\nno disagreement\n" {
		t.Errorf("no disagreement printed %q", got)
	}
}
