// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// The trace and span the target score tests use.
const (
	scoreTrace = "4bf92f3577b34da6a3ce929d0e0e4736"
	scoreSpan  = "00f067aa0ba902b7"
)

// targetScore is a feedback score in project demo on a trace, a span of it, or a session.
func targetScore(trace, span, session, name string) core.Score {
	return core.Score{Project: "demo", TraceID: trace, SpanID: span, SessionID: session, Name: name, Value: fptr(1),
		Source: core.ScoreSourceFeedback, State: core.StateScored}
}

func upsertScores(t *testing.T, st *store.PG, keys core.EvalKeys, scores ...core.Score) {
	t.Helper()
	if _, err := st.UpsertCallScores(context.Background(), keys, scores); err != nil {
		t.Fatal(err)
	}
}

func scoreNames(scores []core.Score) string {
	names := make([]string, len(scores))
	for i, sc := range scores {
		names[i] = sc.Name
	}
	return strings.Join(names, ",")
}

// The migration: a score may name only a trace or only a session; a span needs its trace; a score
// names some target.
func TestTraceScoreConstraints(t *testing.T) {
	ctx := context.Background()
	st, _ := dsSetup(t)
	insert := func(trace, span, session any) error {
		_, err := st.Pool().Exec(ctx, `INSERT INTO eval_scores (id, project, name, source, state, trace_id, span_id, session_id)
			VALUES ($1, 'demo', 'helpfulness', 'feedback', 'scored', $2, $3, $4)`, core.NewID(), trace, span, session)
		return err
	}
	if err := insert(scoreTrace, nil, nil); err != nil {
		t.Fatalf("only a trace: %v", err)
	}
	if err := insert(nil, nil, "s1"); err != nil {
		t.Fatalf("only a session: %v", err)
	}
	if err := insert(nil, scoreSpan, "s1"); err == nil || !strings.Contains(err.Error(), "eval_scores_span_trace") {
		t.Fatalf("a span with no trace: %v, want eval_scores_span_trace", err)
	}
	if err := insert(nil, nil, nil); err == nil || !strings.Contains(err.Error(), "eval_scores_target") {
		t.Fatalf("no target: %v, want eval_scores_target", err)
	}
}

func TestUpsertTraceScore(t *testing.T) {
	ctx := context.Background()
	st, keys := dsSetup(t)
	sc := targetScore(scoreTrace, scoreSpan, "", "correct")
	sc.Comment = "the refund was right"
	upsertScores(t, st, keys, sc)
	got, err := st.ListTargetScores(ctx, keys, "demo", core.ScoreTarget{TraceID: scoreTrace})
	if err != nil || len(got) != 1 {
		t.Fatalf("ListTargetScores: %v, %+v", err, got)
	}
	if g := got[0]; g.TraceID != scoreTrace || g.SpanID != scoreSpan || g.SessionID != "" || g.CallID != "" ||
		g.Comment != "the refund was right" || g.Name != "correct" {
		t.Fatalf("stored: %+v", g)
	}
	for _, bad := range []core.Score{targetScore("", "", "", "none"), targetScore("", scoreSpan, "", "span_alone")} {
		if _, err := st.UpsertCallScores(ctx, keys, []core.Score{bad}); !errors.Is(err, core.ErrInvalid) {
			t.Fatalf("%s: %v, want ErrInvalid", bad.Name, err)
		}
	}
	if _, err := st.ListTargetScores(ctx, keys, "demo", core.ScoreTarget{}); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("no target: %v, want ErrInvalid", err)
	}
}

// A trace's list holds its own scores, its spans' and its calls'; a span's, the span's and its call's.
func TestListTargetScoresTrace(t *testing.T) {
	ctx := context.Background()
	st, keys := dsSetup(t)
	// A ledger row of the trace, whose span S is stored with the row's id.
	call := core.NewID()
	row := callRow(call, 1, "support.reply", spanT0)
	row.Project, row.TraceID = "demo", scoreTrace
	if _, err := st.InsertCalls(ctx, []core.CallRow{row}); err != nil {
		t.Fatal(err)
	}
	span := minimalSpan("demo", 0)
	span.TraceID, span.SpanID, span.CallID = scoreTrace, scoreSpan, call
	if _, err := st.PutSpans(ctx, []core.SpanRecord{span}, nil); err != nil {
		t.Fatal(err)
	}
	onCall := callScore(call, "on_call", 1, "", "")
	upsertScores(t, st, keys, onCall)
	upsertScores(t, st, keys, targetScore(scoreTrace, "", "", "on_trace"))
	upsertScores(t, st, keys, targetScore(scoreTrace, scoreSpan, "", "on_span"))
	upsertScores(t, st, keys, targetScore("0af7651916cd43dd8448eb211c80319c", "", "", "other_trace"))
	upsertScores(t, st, keys, targetScore(scoreTrace, "b7ad6b7169203331", "", "other_span"))

	got, err := st.ListTargetScores(ctx, keys, "demo", core.ScoreTarget{TraceID: scoreTrace})
	if err != nil || scoreNames(got) != "on_call,on_trace,on_span,other_span" {
		t.Fatalf("the trace's list: %v, %s", err, scoreNames(got))
	}
	got, err = st.ListTargetScores(ctx, keys, "demo", core.ScoreTarget{TraceID: scoreTrace, SpanID: scoreSpan})
	if err != nil || scoreNames(got) != "on_call,on_span" {
		t.Fatalf("the span's list: %v, %s", err, scoreNames(got))
	}
	got, err = st.ListTargetScores(ctx, keys, "demo", core.ScoreTarget{TraceID: scoreTrace, SpanID: "b7ad6b7169203331"})
	if err != nil || scoreNames(got) != "other_span" {
		t.Fatalf("a span with no call: %v, %s", err, scoreNames(got))
	}
	none, err := st.ListTargetScores(ctx, keys, "demo", core.ScoreTarget{TraceID: "5bf92f3577b34da6a3ce929d0e0e4736"})
	if err != nil || none == nil || len(none) != 0 {
		t.Fatalf("an unknown trace: %v, %#v", err, none)
	}
	// The call's own list holds the score on the call alone.
	if got, err := st.ListCallScores(ctx, keys, "demo", call); err != nil || scoreNames(got) != "on_call" {
		t.Fatalf("the call's list: %v, %s", err, scoreNames(got))
	}
}

func TestListTargetScoresSession(t *testing.T) {
	ctx := context.Background()
	st, keys := dsSetup(t)
	upsertScores(t, st, keys, targetScore("", "", "s1", "first"), targetScore("", "", "s2", "elsewhere"),
		targetScore("", "", "s1", "second"))
	got, err := st.ListTargetScores(ctx, keys, "demo", core.ScoreTarget{SessionID: "s1"})
	if err != nil || scoreNames(got) != "first,second" || got[0].SessionID != "s1" {
		t.Fatalf("s1: %v, %+v", err, got)
	}
}

// A list holds at most 1,000 scores, the oldest, and a page of it the cursor of the next page. The next page
// holds the rest, even when the last score of the page before was withdrawn meanwhile.
func TestListTargetScoresCap(t *testing.T) {
	ctx := context.Background()
	st, keys := dsSetup(t)
	scores := make([]core.Score, 1001)
	for i := range scores {
		scores[i] = targetScore(scoreTrace, "", "", fmt.Sprintf("s%04d", i))
	}
	upsertScores(t, st, keys, scores...)
	// One transaction writes them all at once: spread the times so the oldest is the first.
	if _, err := st.Pool().Exec(ctx, `UPDATE eval_scores SET created_at = $1::timestamptz + (substr(name, 2)::int * interval '1 second')
		WHERE project = 'demo'`, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	target := core.ScoreTarget{TraceID: scoreTrace}
	got, err := st.ListTargetScores(ctx, keys, "demo", target)
	if err != nil || len(got) != 1000 || got[0].Name != "s0000" || got[999].Name != "s0999" {
		t.Fatalf("%v: %d scores", err, len(got))
	}
	page, next, err := st.ListTargetScorePage(ctx, keys, "demo", target, "")
	if err != nil || len(page) != 1000 || page[999].Name != "s0999" || next == "" {
		t.Fatalf("the first page: %v, %d scores, next %q", err, len(page), next)
	}
	if _, err := st.DeleteScore(ctx, "demo", page[999].ID, ""); err != nil {
		t.Fatal(err)
	}
	rest, last, err := st.ListTargetScorePage(ctx, keys, "demo", target, next)
	if err != nil || scoreNames(rest) != "s1000" || last != "" {
		t.Fatalf("the second page: %v, %q, next %q; want s1000 and no next page", err, scoreNames(rest), last)
	}
}

// Pages follow created_at, then id: scores written at the same time page by their ids, each once. A cursor
// this server did not answer, and naming no target, are ErrInvalid.
func TestListTargetScorePage(t *testing.T) {
	ctx := context.Background()
	st, keys := dsSetup(t)
	store.SetTargetScorePage(t, 2)
	upsertScores(t, st, keys, targetScore("", "", "s1", "a"), targetScore("", "", "s2", "elsewhere"),
		targetScore("", "", "s1", "b"), targetScore("", "", "s1", "c"), targetScore("", "", "s1", "d"),
		targetScore("", "", "s1", "e"))
	if _, err := st.Pool().Exec(ctx, `UPDATE eval_scores SET created_at = $1 WHERE session_id = 's1'`,
		time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	rows, _ := st.Pool().Query(ctx, `SELECT id::text FROM eval_scores WHERE session_id = 's1' ORDER BY id`)
	want, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	var sizes []int
	after := ""
	for range 5 {
		page, next, err := st.ListTargetScorePage(ctx, keys, "demo", core.ScoreTarget{SessionID: "s1"}, after)
		if err != nil {
			t.Fatal(err)
		}
		sizes = append(sizes, len(page))
		for _, sc := range page {
			got = append(got, sc.ID)
		}
		if after = next; after == "" {
			break
		}
	}
	if fmt.Sprint(sizes) != "[2 2 1]" || !slices.Equal(got, want) {
		t.Fatalf("pages of %v holding %v, want pages of [2 2 1] holding %v", sizes, got, want)
	}

	cursor := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
	for _, bad := range []string{"x", cursor("yesterday|" + want[0]), cursor("2026-01-01T00:00:00Z|not-a-uuid"), cursor("2026-01-01T00:00:00Z")} {
		if _, _, err := st.ListTargetScorePage(ctx, keys, "demo", core.ScoreTarget{SessionID: "s1"}, bad); !errors.Is(err, core.ErrInvalid) {
			t.Errorf("cursor %q: %v, want ErrInvalid", bad, err)
		}
	}
	if _, _, err := st.ListTargetScorePage(ctx, keys, "demo", core.ScoreTarget{}, ""); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("no target: %v, want ErrInvalid", err)
	}
}

func TestTraceScoreOtherProject(t *testing.T) {
	ctx := context.Background()
	st, keys := dsSetup(t)
	newProject(t, st, "other")
	upsertScores(t, st, keys, targetScore(scoreTrace, "", "", "in_demo"), targetScore("", "", "s1", "session_in_demo"))
	for _, target := range []core.ScoreTarget{{TraceID: scoreTrace}, {TraceID: scoreTrace, SpanID: scoreSpan}, {SessionID: "s1"}} {
		got, err := st.ListTargetScores(ctx, keys, "other", target)
		if err != nil || len(got) != 0 {
			t.Fatalf("%+v in project other: %v, %+v", target, err, got)
		}
	}
}
