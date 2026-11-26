// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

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
	if _, err := st.PutSpans(ctx, []core.SpanRecord{span}); err != nil {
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

// A list holds at most 1,000 scores, the oldest.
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
	got, err := st.ListTargetScores(ctx, keys, "demo", core.ScoreTarget{TraceID: scoreTrace})
	if err != nil || len(got) != 1000 || got[0].Name != "s0000" || got[999].Name != "s0999" {
		t.Fatalf("%v: %d scores", err, len(got))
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
