// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestRecentJudgeScoresPagesNewestFirst: one judge version's scores come newest first, a tie in time broken by id,
// a page at a time. Another judge's score, and another version's, never come with them.
func TestRecentJudgeScoresPagesNewestFirst(t *testing.T) {
	ctx := context.Background()
	st, keys := dsSetup(t)
	at := time.Date(2026, 3, 2, 10, 0, 0, 0, time.UTC)
	judged := func(judge string, version int64, minute int, reason string) core.Score {
		return core.Score{ID: core.NewID(), Project: "demo", CallID: core.NewID(), Name: judge, Criterion: judge,
			Source: core.ScoreSourceJudge, Judge: judge, JudgeVersion: version, State: core.StateScored, Choice: "yes",
			Reason: reason, CreatedAt: at.Add(time.Duration(minute) * time.Minute)}
	}
	var mine []core.Score
	for i := range 5 {
		mine = append(mine, judged("helpful", 1, i/2, fmt.Sprintf("reason %d", i))) // minutes 0, 0, 1, 1, 2: two ties
	}
	newer := judged("helpful", 2, 3, "version 2")
	if err := st.PutScores(ctx, keys, append(slices.Clone(mine), judged("tone", 1, 3, "another judge"), newer)); err != nil {
		t.Fatal(err)
	}
	slices.SortFunc(mine, func(a, b core.Score) int { return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), cmp.Compare(b.ID, a.ID)) })

	var got []core.JudgeScoreRow
	cursor := ""
	for page := 0; ; page++ {
		rows, next, err := st.RecentJudgeScores(ctx, keys, "demo", "helpful", 1, cursor, 2)
		if err != nil || len(rows) > 2 || page > 3 {
			t.Fatalf("page %d: %d rows, %v", page, len(rows), err)
		}
		got = append(got, rows...)
		if next == "" {
			break
		}
		cursor = next
	}
	if len(got) != len(mine) {
		t.Fatalf("%d scores listed, want %d", len(got), len(mine))
	}
	for i, row := range got {
		if row.Score.ID != mine[i].ID || row.Score.Reason != mine[i].Reason || row.CaseID != "" || row.Output != nil {
			t.Errorf("row %d: %+v, want score %s (%s) on no result", i, row, mine[i].ID, mine[i].Reason)
		}
	}
	if rows, next, err := st.RecentJudgeScores(ctx, keys, "demo", "helpful", 2, "", 2); err != nil || len(rows) != 1 ||
		rows[0].Score.ID != newer.ID || next != "" {
		t.Errorf("version 2: %+v %q %v, want its one score", rows, next, err)
	}
	if rows, _, err := st.RecentJudgeScores(ctx, keys, "demo", "helpful", 3, "", 2); err != nil || len(rows) != 0 {
		t.Errorf("version 3: %+v %v, want no score", rows, err)
	}
	if _, _, err := st.RecentJudgeScores(ctx, keys, "demo", "helpful", 1, "nope", 2); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("a cursor that is not a score id: %v, want ErrInvalid", err)
	}
}

// TestRecentJudgeScoresOnResults: a judge score on a result comes with the result's candidate, case, split, opened
// output and output expiry, and without the output once it expired. A score of another source on the same result, the same judge's
// score in another project, and a cursor that names a score of another project never bring a row.
func TestRecentJudgeScoresOnResults(t *testing.T) {
	ctx := context.Background()
	st, keys := dsSetup(t)
	newProject(t, st, "other")
	vf := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	one := 1.0
	on := func(run *core.EvalRun, caseID, split, text string, expires time.Time) core.EvalResult {
		res := reusable(run, "variant:default", vf, text)
		res.ID, res.CaseID, res.Split, res.OutputExpiresAt = core.ResultID(run.ID, caseID, "variant:default", 0), caseID, split, &expires
		res.Scores = []core.Score{
			{Name: "helpful", Criterion: "helpful", Source: core.ScoreSourceJudge, Judge: "helpful", JudgeVersion: 1,
				JudgeModelVersion: 1, State: core.StateScored, Choice: "yes", Reason: "answers " + caseID},
			{Name: "starts-good", Source: core.ScoreSourceCode, State: core.StateScored, Value: &one, Reason: "matches"},
		}
		return res
	}
	run, otherRun := reuseRun(t, st, "demo"), reuseRun(t, st, "other")
	later, past := time.Now().UTC().Add(time.Hour), time.Now().UTC().Add(-time.Hour)
	put(t, st, keys,
		on(run, "c01", core.SplitDev, "GOOD reply\nsecond line", later),
		on(run, "c02", core.SplitHoldout, "held reply", later),
		on(run, "c03", core.SplitDev, "gone reply", past))
	put(t, st, keys, on(otherRun, "c01", core.SplitDev, "other project", later))
	if _, err := st.ExpireOutputs(ctx, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}

	rows, next, err := st.RecentJudgeScores(ctx, keys, "demo", "helpful", 1, "", 10)
	if err != nil || next != "" || len(rows) != 3 {
		t.Fatalf("%+v %q %v, want the 3 judge scores of project demo on one page", rows, next, err)
	}
	byCase := map[string]core.JudgeScoreRow{}
	for _, row := range rows {
		if row.Score.Source != core.ScoreSourceJudge || row.Score.RunID != run.ID || row.Candidate != "variant:default" {
			t.Errorf("row %+v, want a judge score of run %s on candidate variant:default", row, run.ID)
		}
		byCase[row.CaseID] = row
	}
	if row := byCase["c01"]; row.Split != core.SplitDev || core.ResponseLine(row.Output) != "GOOD reply" || row.Score.Reason != "answers c01" ||
		row.OutputExpiresAt == nil || row.OutputExpiresAt.Sub(later).Abs() > time.Millisecond {
		t.Errorf("c01: %+v, want split dev, answer GOOD reply, its reason and its output expiry %s", row, later)
	}
	if row := byCase["c02"]; row.Split != core.SplitHoldout || core.ResponseLine(row.Output) != "held reply" {
		t.Errorf("c02: %+v, want split holdout and its answer", row)
	}
	if row, ok := byCase["c03"]; !ok || row.Split != core.SplitDev || row.Output != nil {
		t.Errorf("c03: %+v (listed %v), want it listed with no output once the output expired", row, ok)
	}

	others, err := st.ListScores(ctx, keys, "other", core.ScoreFilter{RunID: otherRun.ID, Source: core.ScoreSourceJudge})
	if err != nil || len(others) != 1 {
		t.Fatalf("project other's judge scores: %+v %v, want 1", others, err)
	}
	if rows, next, err := st.RecentJudgeScores(ctx, keys, "demo", "helpful", 1, others[0].ID, 10); err != nil || len(rows) != 0 || next != "" {
		t.Errorf("a cursor naming project other's score: %+v %q %v, want an empty page", rows, next, err)
	}
	if rows, _, err := st.RecentJudgeScores(ctx, keys, "other", "helpful", 1, "", 10); err != nil || len(rows) != 1 ||
		rows[0].CaseID != "c01" || core.ResponseLine(rows[0].Output) != "other project" {
		t.Errorf("project other: %+v %v, want its one score with its own answer", rows, err)
	}
}
