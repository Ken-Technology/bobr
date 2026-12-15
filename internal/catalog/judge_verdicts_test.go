// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestJudgeVerdictsCommand(t *testing.T) {
	c := mustFind(t, "judge", "verdicts")
	if ToolName(c) != "judge_verdicts" || c.Mutates || c.Write || c.CLIOnly {
		t.Fatalf("judge verdicts: tool %q, mutates %v, write %v, CLI only %v", ToolName(c), c.Mutates, c.Write, c.CLIOnly)
	}
	req, err := c.Prepare(Values{"name": "help ful", "version": 3, "limit": 5, "cursor": "s3"})
	if err != nil || req.Method != "GET" || req.Path != "/admin/v1/eval/judges/help%20ful/verdicts" ||
		req.Query.Get("version") != "3" || req.Query.Get("limit") != "5" || req.Query.Get("cursor") != "s3" {
		t.Fatalf("judge verdicts --version 3 --limit 5 --cursor s3: %+v %v", req, err)
	}
	if req, err = c.Prepare(Values{"name": "helpful"}); err != nil || req.Query != nil {
		t.Fatalf("judge verdicts: %+v %v, want no query", req, err)
	}

	body := map[string]any{"judge": "helpful", "version": 2, "next_cursor": "s3", "verdicts": []map[string]any{
		{"at": "2026-03-02T10:04:05Z", "version": 2, "run": "r1", "case": "c14", "candidate": "variant:default",
			"criterion": "helpful", "choice": "yes", "state": "scored", "reason": "answers it", "answer": "GOOD reply\nsecond line"},
		{"at": "2026-03-02T10:03:00Z", "version": 2, "run": "r2", "criterion": "helpful", "choice": "no", "state": "scored",
			"held_out": true},
		{"at": "2026-03-02T10:02:30Z", "version": 2, "run": "r2", "case": "c04", "criterion": "helpful", "choice": "yes",
			"state": "scored", "held_out": true, "reason": "answers it", "answer": "GOOD reply"},
		{"at": "2026-03-02T10:02:00Z", "version": 2, "run": "r1", "case": "c05", "criterion": "helpful",
			"state": "grader_error", "reason": strings.Repeat("x", 70)},
		{"at": "2026-03-02T10:01:00Z", "version": 2, "call": "call-1", "value": 0.75, "state": "scored"},
	}}
	want := [][]string{
		{"judge helpful v2"},
		{"WHEN", "RUN", "CASE", "CHOICE", "REASON", "ANSWER"},
		{"2026-03-02 10:04", "r1", "c14", "yes", "answers it", "GOOD reply"},
		{"2026-03-02 10:03", "r2", "held out", "no", "-", "-"},
		{"2026-03-02 10:02", "r2", "c04 (held out)", "yes", "answers it", "GOOD reply"},
		{"2026-03-02 10:02", "r1", "c05", "grader_error", strings.Repeat("x", 60) + "...", "-"},
		{"2026-03-02 10:01", "-", "-", "0.75", "-", "-"},
		{"more: --cursor s3"},
	}
	cells := regexp.MustCompile(`\s{2,}`)
	lines := strings.Split(strings.TrimSuffix(printed(t, c, body), "\n"), "\n")
	if len(lines) != len(want) {
		t.Fatalf("printed %d lines, want %d:\n%s", len(lines), len(want), strings.Join(lines, "\n"))
	}
	for i, line := range lines {
		if got := cells.Split(line, -1); !slices.Equal(got, want[i]) {
			t.Errorf("line %d: %q, want %q", i, got, want[i])
		}
	}

	if got := printed(t, c, map[string]any{"judge": "helpful", "version": 2, "verdicts": []any{}}); got != "judge helpful v2 has no verdicts yet\n" {
		t.Errorf("no verdict printed %q", got)
	}
}
