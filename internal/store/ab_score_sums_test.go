// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"cmp"
	"context"
	"errors"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// ssT0 is the start of the phase the score sums tests read: experiment e1 of project demo, one hour long.
var ssT0 = time.Date(2026, 11, 21, 9, 0, 0, 0, time.UTC)

// ssCall writes one call of unit in variant at ssT0 plus d, as the gateway writes it for e1, after change edits
// the row. It returns the call id.
func ssCall(t *testing.T, st *store.PG, unit, variant string, d time.Duration, change ...func(r *core.CallRow)) string {
	t.Helper()
	r := osRow(unit, variant, ssT0.Add(d))
	r.Experiment = "e1"
	for _, c := range change {
		c(&r)
	}
	insertRows(t, st, r)
	return r.CallID
}

// ssScore is one eval_scores row on a call.
type ssScore struct {
	project, call, name, source, judge, state string
	version                                   int64
	value                                     *float64
	at                                        time.Time
}

// ssInsert writes s straight into eval_scores. An empty project is demo, source feedback, state scored; a zero
// time is ssT0 plus 30 minutes.
func ssInsert(t *testing.T, st *store.PG, s ssScore) {
	t.Helper()
	s.project = cmp.Or(s.project, "demo")
	s.source = cmp.Or(s.source, "feedback")
	s.state = cmp.Or(s.state, "scored")
	if s.at.IsZero() {
		s.at = ssT0.Add(30 * time.Minute)
	}
	_, err := st.Pool().Exec(context.Background(), `INSERT INTO eval_scores (id, project, call_id, name, source, judge,
		judge_version, state, value, external_id, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
		core.NewID(), s.project, s.call, s.name, s.source, s.judge, s.version, s.state, s.value, core.NewID(), s.at)
	if err != nil {
		t.Fatalf("insert score: %v", err)
	}
}

func ssV(v float64) *float64 { return &v }

// ssQuery is the phase [ssT0, ssT0+1h) of e1 by unit.
func ssQuery(unit core.UnitKind) core.SumsQuery {
	return core.SumsQuery{Experiment: "e1", Unit: unit, Since: ssT0, Until: ssT0.Add(time.Hour), Window: time.Minute,
		Now: ssT0.Add(time.Hour)}
}

// ssSums answers ScoreSums sorted by unit, source, judge and version.
func ssSums(t *testing.T, st *store.PG, unit core.UnitKind, name string) []core.UnitScore {
	t.Helper()
	got, err := st.ScoreSums(context.Background(), "demo", ssQuery(unit), name)
	if err != nil {
		t.Fatalf("score sums of %s by %s: %v", name, unit, err)
	}
	slices.SortFunc(got, func(a, b core.UnitScore) int {
		return cmp.Or(strings.Compare(a.Unit, b.Unit), strings.Compare(a.Source, b.Source), strings.Compare(a.Judge, b.Judge),
			cmp.Compare(a.Version, b.Version))
	})
	return got
}

// wantScores checks got against want, Sum to 1e-12 and Newest when want's is set.
func wantScores(t *testing.T, what string, got, want []core.UnitScore) {
	t.Helper()
	slices.SortFunc(want, func(a, b core.UnitScore) int {
		return cmp.Or(strings.Compare(a.Unit, b.Unit), strings.Compare(a.Source, b.Source), strings.Compare(a.Judge, b.Judge),
			cmp.Compare(a.Version, b.Version))
	})
	if len(got) != len(want) {
		t.Fatalf("%s: %d rows %+v, want %d %+v", what, len(got), got, len(want), want)
	}
	for i := range want {
		g, w := got[i], want[i]
		if g.Unit != w.Unit || g.Variant != w.Variant || g.Source != w.Source || g.Judge != w.Judge || g.Version != w.Version ||
			g.Count != w.Count || math.Abs(g.Sum-w.Sum) > 1e-12 || (!w.Newest.IsZero() && !g.Newest.Equal(w.Newest)) {
			t.Errorf("%s row %d = %+v, want %+v", what, i, g, w)
		}
	}
}

// TestScoreSums: each unit's scored calls of the phase and the sum of their mean scores, by source and judge
// version. Rows outside the phase's trusted gateway calls, and scores of another name, project, state or source,
// do not count.
func TestScoreSums(t *testing.T) {
	st := testdb.Store(t)
	ctx := context.Background()
	tenant := func(v string) func(r *core.CallRow) { return func(r *core.CallRow) { r.Tenant = v } }

	// u1: two calls in default, each with a feedback score, 1 and 0. Both carry tenant t1.
	a := ssCall(t, st, "u1", "default", time.Minute, tenant("t1"))
	b := ssCall(t, st, "u1", "default", 2*time.Minute, tenant("t1"))
	ssInsert(t, st, ssScore{call: a, name: "thumbs", value: ssV(1), at: ssT0.Add(10 * time.Minute)})
	ssInsert(t, st, ssScore{call: b, name: "thumbs", value: ssV(0), at: ssT0.Add(20 * time.Minute)})
	// u2: one call in concise with two attempts, and two feedback scores on it, 1 and 0: one call of mean 0.5.
	c := ssCall(t, st, "u2", "concise", 3*time.Minute)
	retry := osRow("u2", "concise", ssT0.Add(3*time.Minute+time.Second))
	retry.ID, retry.CallID, retry.Attempt, retry.Experiment = core.NewID(), c, 2, "e1"
	insertRows(t, st, retry)
	ssInsert(t, st, ssScore{call: c, name: "thumbs", value: ssV(1)})
	ssInsert(t, st, ssScore{call: c, name: "thumbs", value: ssV(0)})
	// A call with no unit key: a unit of its own.
	d := ssCall(t, st, "", "concise", 4*time.Minute)
	ssInsert(t, st, ssScore{call: d, name: "thumbs", value: ssV(1)})

	// Rows that do not count, each on its own call with a feedback score.
	for _, change := range []func(r *core.CallRow){
		func(r *core.CallRow) { r.Run = "r1" },
		func(r *core.CallRow) { r.VariantForced = true },
		func(r *core.CallRow) { r.Source, r.Trusted = "ingest", false },
		func(r *core.CallRow) { r.Experiment = "e2" },
		func(r *core.CallRow) { r.StartedAt = ssT0.Add(time.Hour) }, // the end is exclusive
		func(r *core.CallRow) { r.StartedAt = ssT0.Add(-time.Second) },
	} {
		ssInsert(t, st, ssScore{call: ssCall(t, st, "u9", "default", 5*time.Minute, change), name: "thumbs", value: ssV(1)})
	}
	// Scores that do not count, on u1's first call, whose feedback score is 1: each would pull its mean to 0, or
	// add a group of its own.
	for _, s := range []ssScore{
		{source: "imported", value: ssV(0)},
		{source: "code", value: ssV(0)},
		{state: "grader_error", value: ssV(0)},
		{}, // no value
		{name: "other", value: ssV(0)},
		{project: "other", value: ssV(0)},
	} {
		s.call, s.name = a, cmp.Or(s.name, "thumbs")
		ssInsert(t, st, s)
	}
	// u3: a call whose only score has no value, so it has no scored call.
	ssInsert(t, st, ssScore{call: ssCall(t, st, "u3", "default", 6*time.Minute), name: "thumbs"})
	// Judge scores of helpful on u1's calls: version 1 on the first, version 2 on both.
	ssInsert(t, st, ssScore{call: a, name: "helpful", source: "judge", judge: "helpful", version: 1, value: ssV(0.8)})
	ssInsert(t, st, ssScore{call: a, name: "helpful", source: "judge", judge: "helpful", version: 2, value: ssV(0.6),
		at: ssT0.Add(40 * time.Minute)})
	ssInsert(t, st, ssScore{call: b, name: "helpful", source: "judge", judge: "helpful", version: 2, value: ssV(0.4),
		at: ssT0.Add(50 * time.Minute)})

	wantScores(t, "thumbs by unit", ssSums(t, st, core.UnitUnit, "thumbs"), []core.UnitScore{
		{Unit: "u1", Variant: "default", Source: "feedback", Sum: 1, Count: 2, Newest: ssT0.Add(20 * time.Minute)},
		{Unit: "u2", Variant: "concise", Source: "feedback", Sum: 0.5, Count: 1, Newest: ssT0.Add(30 * time.Minute)},
		{Unit: d, Variant: "concise", Source: "feedback", Sum: 1, Count: 1},
	})
	wantScores(t, "helpful by unit", ssSums(t, st, core.UnitUnit, "helpful"), []core.UnitScore{
		{Unit: "u1", Variant: "default", Source: "judge", Judge: "helpful", Version: 1, Sum: 0.8, Count: 1},
		{Unit: "u1", Variant: "default", Source: "judge", Judge: "helpful", Version: 2, Sum: 1, Count: 2,
			Newest: ssT0.Add(50 * time.Minute)},
	})
	wantScores(t, "thumbs by call", ssSums(t, st, core.UnitCall, "thumbs"), []core.UnitScore{
		{Unit: a, Variant: "default", Source: "feedback", Sum: 1, Count: 1},
		{Unit: b, Variant: "default", Source: "feedback", Sum: 0, Count: 1},
		{Unit: c, Variant: "concise", Source: "feedback", Sum: 0.5, Count: 1},
		{Unit: d, Variant: "concise", Source: "feedback", Sum: 1, Count: 1},
	})
	// By tenant: u1's calls share t1; the others have none, so each is a unit of its own.
	wantScores(t, "thumbs by tenant", ssSums(t, st, core.UnitTenant, "thumbs"), []core.UnitScore{
		{Unit: "t1", Variant: "default", Source: "feedback", Sum: 1, Count: 2},
		{Unit: c, Variant: "concise", Source: "feedback", Sum: 0.5, Count: 1},
		{Unit: d, Variant: "concise", Source: "feedback", Sum: 1, Count: 1},
	})

	if got := ssSums(t, st, core.UnitUnit, "nothing"); got == nil || len(got) != 0 {
		t.Errorf("a name with no scores = %#v, want an empty list", got)
	}
	if _, err := st.ScoreSums(ctx, "demo", ssQuery("team"), "thumbs"); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("unit team: %v, want ErrInvalid", err)
	}
}

// TestScoreSumsPeopleOnce: a call scored by both a person and the app is one scored call, its mean over both
// sources, under source "feedback,human"; the unit's calls with one source keep theirs. Judge scores stay apart.
func TestScoreSumsPeopleOnce(t *testing.T) {
	st := testdb.Store(t)
	a := ssCall(t, st, "u1", "default", time.Minute)
	b := ssCall(t, st, "u1", "default", 2*time.Minute)
	ssInsert(t, st, ssScore{call: a, name: "thumbs", source: "human", value: ssV(1), at: ssT0.Add(10 * time.Minute)})
	ssInsert(t, st, ssScore{call: a, name: "thumbs", source: "feedback", value: ssV(0), at: ssT0.Add(20 * time.Minute)})
	ssInsert(t, st, ssScore{call: a, name: "thumbs", source: "judge", judge: "j", version: 1, value: ssV(1)})
	ssInsert(t, st, ssScore{call: b, name: "thumbs", source: "feedback", value: ssV(1)})

	wantScores(t, "thumbs", ssSums(t, st, core.UnitUnit, "thumbs"), []core.UnitScore{
		{Unit: "u1", Variant: "default", Source: "feedback", Sum: 1, Count: 1},
		{Unit: "u1", Variant: "default", Source: "feedback,human", Sum: 0.5, Count: 1, Newest: ssT0.Add(20 * time.Minute)},
		{Unit: "u1", Variant: "default", Source: "judge", Judge: "j", Version: 1, Sum: 1, Count: 1},
	})
}
