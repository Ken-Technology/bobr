// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// driftStoreDay is back days before 2026-11-25, at UTC midnight.
func driftStoreDay(back int) time.Time {
	return time.Date(2026, 11, 25, 0, 0, 0, 0, time.UTC).AddDate(0, 0, -back)
}

// driftStoreRows is each row as "project/operation/question/kind/vendor/model/day/choice/n/abstained/sum/sumsq",
// and fails the test unless every day is a UTC midnight.
func driftStoreRows(t *testing.T, rows []core.VerdictDaily) []string {
	t.Helper()
	out := []string{}
	for _, r := range rows {
		if r.Day.Location() != time.UTC || !r.Day.Equal(r.Day.Truncate(24*time.Hour)) {
			t.Fatalf("day %v is not a UTC midnight", r.Day)
		}
		out = append(out, fmt.Sprintf("%s/%s/%s/%s/%s/%s/%s/%s/%d/%d/%g/%g", r.Project, r.Operation, r.QuestionID, r.Kind, r.Vendor,
			r.VendorModel, r.Day.Format(time.DateOnly), r.Choice, r.N, r.Abstained, r.SumNum, r.SumNumSq))
	}
	return out
}

func TestDriftListVerdictDaily(t *testing.T) {
	ctx := context.Background()
	u := testdb.New(t)
	conn, err := pgx.Connect(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	insert := func(project, operation, question, kind, vendor, model string, back int, choice string, n int64) {
		t.Helper()
		if _, err := conn.Exec(ctx, `INSERT INTO verdict_daily (project, operation, question_id, kind, vendor, vendor_model,
			day, choice, n, abstained, sum_num, sum_num_sq) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`,
			project, operation, question, kind, vendor, model, driftStoreDay(back), choice, n, n/10, float64(n)/2, float64(n)/4); err != nil {
			t.Fatal(err)
		}
	}
	// The window is 5 days back to today. Inserted out of order.
	insert("drift-p1", "lead.fit", "size", core.EvalChoice, "fake-w2", "judge-1", 1, "large", 20)
	insert("drift-p1", "lead.fit", "b2b", core.EvalBoolean, "fake-w1", "judge-1", 0, "", 10)
	insert("drift-p1", "lead.fit", "b2b", core.EvalScore, "fake-w1", "judge-1", 0, "", 30)   // b2b of another kind, same vendor and day
	insert("drift-p1", "lead.fit", "b2b", core.EvalBoolean, "fake-w1", "judge-2", 5, "", 40) // the first day of the window
	insert("drift-p1", "lead.fit", "b2b", core.EvalBoolean, "fake-w1", "judge-1", 3, "", 50)
	insert("drift-p1", "lead.fit", "size", core.EvalChoice, "fake-w1", "judge-1", 1, "small", 60)
	insert("drift-p1", "lead.fit", "size", core.EvalChoice, "fake-w1", "judge-1", 1, "", 70)
	insert("drift-p1", "lead.fit", "b2b", core.EvalBoolean, "fake-w1", "judge-1", 6, "", 80)  // a day before the window
	insert("drift-p1", "lead.fit", "b2b", core.EvalBoolean, "fake-w1", "judge-1", -1, "", 90) // a day after it
	insert("drift-p1", "lead.size", "b2b", core.EvalBoolean, "fake-w1", "judge-1", 0, "", 100)
	insert("drift-p2", "lead.fit", "b2b", core.EvalBoolean, "fake-w1", "judge-1", 0, "", 110)

	// A session in a time zone far from UTC reads the same days.
	st, err := store.Open(ctx, u+"&timezone=Pacific%2FKiritimati")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	list := func(f core.VerdictFilter) []string {
		t.Helper()
		rows, err := st.ListVerdictDaily(ctx, f)
		if err != nil {
			t.Fatalf("ListVerdictDaily(%+v): %v", f, err)
		}
		if rows == nil {
			t.Fatalf("ListVerdictDaily(%+v) is nil, want an empty slice", f)
		}
		return driftStoreRows(t, rows)
	}
	window := core.VerdictFilter{Project: "drift-p1", Operation: "lead.fit", FirstDay: driftStoreDay(5), LastDay: driftStoreDay(0)}
	want := []string{
		"drift-p1/lead.fit/b2b/boolean/fake-w1/judge-1/2026-11-22//50/5/25/12.5",
		"drift-p1/lead.fit/b2b/boolean/fake-w1/judge-1/2026-11-25//10/1/5/2.5",
		"drift-p1/lead.fit/b2b/boolean/fake-w1/judge-2/2026-11-20//40/4/20/10",
		"drift-p1/lead.fit/b2b/score/fake-w1/judge-1/2026-11-25//30/3/15/7.5",
		"drift-p1/lead.fit/size/choice/fake-w1/judge-1/2026-11-24//70/7/35/17.5",
		"drift-p1/lead.fit/size/choice/fake-w1/judge-1/2026-11-24/small/60/6/30/15",
		"drift-p1/lead.fit/size/choice/fake-w2/judge-1/2026-11-24/large/20/2/10/5",
	}
	if got := list(window); !slices.Equal(got, want) {
		t.Fatalf("the window:\n got  %v\n want %v", got, want)
	}

	// One question: its rows of both kinds.
	f := window
	f.Question = "b2b"
	if got := list(f); !slices.Equal(got, want[:4]) {
		t.Fatalf("question b2b:\n got  %v\n want %v", got, want[:4])
	}

	// Another project reads its own row only, and none of drift-p1's.
	f = window
	f.Project = "drift-p2"
	if got := list(f); !slices.Equal(got, []string{"drift-p2/lead.fit/b2b/boolean/fake-w1/judge-1/2026-11-25//110/11/55/27.5"}) {
		t.Fatalf("drift-p2: %v", got)
	}
	f.Project = "drift-p3"
	if got := list(f); len(got) != 0 {
		t.Fatalf("a project with no rows: %v", got)
	}

	// No operation is every operation of the project.
	f = window
	f.Operation, f.Question = "", "b2b"
	if got := list(f); len(got) != 5 || got[4] != "drift-p1/lead.size/b2b/boolean/fake-w1/judge-1/2026-11-25//100/10/50/25" {
		t.Fatalf("every operation: %v", got)
	}

	// An empty window: a window with no rows in it, and a last day before the first.
	f = window
	f.FirstDay, f.LastDay = driftStoreDay(30), driftStoreDay(20)
	if got := list(f); len(got) != 0 {
		t.Fatalf("a window with no rows: %v", got)
	}
	f.FirstDay, f.LastDay = driftStoreDay(0), driftStoreDay(5)
	if got := list(f); len(got) != 0 {
		t.Fatalf("a last day before the first: %v", got)
	}

	// One day: the first and last day are the same.
	f.FirstDay, f.LastDay = driftStoreDay(5), driftStoreDay(5)
	if got := list(f); !slices.Equal(got, want[2:3]) {
		t.Fatalf("one day: %v", got)
	}
}
