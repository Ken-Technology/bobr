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
