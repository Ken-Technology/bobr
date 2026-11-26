// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

func fptr(v float64) *float64 { return &v }

// callScore is a feedback score on call in project demo.
func callScore(call, name string, value float64, comment, externalID string) core.Score {
	return core.Score{Project: "demo", CallID: call, Name: name, Value: fptr(value), Comment: comment,
		ExternalID: externalID, Source: core.ScoreSourceFeedback, State: core.StateScored}
}

func TestUpsertCallScoresInsertsAndReplaces(t *testing.T) {
	ctx := context.Background()
	st, keys := dsSetup(t)
	call := core.NewID()
	first := []core.Score{callScore(call, "user_rating", 1, "Helpful", "fb-1"), callScore(call, "sent_unedited", 1, "", "")}
	if n, err := st.UpsertCallScores(ctx, keys, first); err != nil || n != 2 {
		t.Fatalf("first upsert: %d, %v", n, err)
	}
	if first[0].ID == "" || first[1].ID == "" || first[0].CreatedAt.IsZero() {
		t.Fatalf("ids and times not written back: %+v", first)
	}
	again := []core.Score{callScore(call, "user_rating", 0, "", "fb-1")}
	if n, err := st.UpsertCallScores(ctx, keys, again); err != nil || n != 1 {
		t.Fatalf("second upsert: %d, %v", n, err)
	}
	if again[0].ID != first[0].ID {
		t.Fatalf("the replaced score has id %s, want its first id %s", again[0].ID, first[0].ID)
	}
	got, err := st.ListCallScores(ctx, keys, "demo", call)
	if err != nil || len(got) != 2 {
		t.Fatalf("ListCallScores: %v, %+v", err, got)
	}
	var fb core.Score
	for _, sc := range got {
		if sc.ExternalID == "fb-1" {
			fb = sc
		}
	}
	if fb.ID != first[0].ID || fb.Value == nil || *fb.Value != 0 || fb.Comment != "" || fb.Source != core.ScoreSourceFeedback {
		t.Fatalf("fb-1 after the replace: %+v", fb)
	}
}

func TestUpsertCallScoresLastWinsInBatch(t *testing.T) {
	ctx := context.Background()
	st, keys := dsSetup(t)
	call := core.NewID()
	batch := []core.Score{callScore(call, "user_rating", 1, "", "fb-2"), callScore(call, "user_rating", 0, "", "fb-2")}
	n, err := st.UpsertCallScores(ctx, keys, batch)
	if err != nil || n != 1 {
		t.Fatalf("upsert: %d, %v", n, err)
	}
	got, err := st.ListCallScores(ctx, keys, "demo", call)
	if err != nil || len(got) != 1 || *got[0].Value != 0 {
		t.Fatalf("ListCallScores: %v, %+v", err, got)
	}
	if batch[0].ID != got[0].ID || batch[1].ID != got[0].ID {
		t.Fatalf("slice ids %s and %s, want both %s", batch[0].ID, batch[1].ID, got[0].ID)
	}
}

func TestCallScoresSealed(t *testing.T) {
	ctx := context.Background()
	st, keys := dsSetup(t)
	call := core.NewID()
	scores := []core.Score{callScore(call, "user_rating", 1, "Helpful answer", "")}
	if _, err := st.UpsertCallScores(ctx, keys, scores); err != nil {
		t.Fatal(err)
	}
	var stored []byte
	if err := st.Pool().QueryRow(ctx, `SELECT comment FROM eval_scores WHERE id = $1`, scores[0].ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if len(stored) == 0 || bytes.Contains(stored, []byte("Helpful answer")) {
		t.Fatalf("the comment column holds %q, want sealed text", stored)
	}
	got, err := st.ListCallScores(ctx, keys, "demo", call)
	if err != nil || len(got) != 1 || got[0].Comment != "Helpful answer" {
		t.Fatalf("ListCallScores: %v, %+v", err, got)
	}
}

func TestListCallScoresOrderAndProject(t *testing.T) {
	ctx := context.Background()
	st, keys := dsSetup(t)
	newProject(t, st, "other")
	call, otherCall := core.NewID(), core.NewID()
	for _, sc := range []core.Score{
		callScore(call, "first", 1, "", ""),
		callScore(otherCall, "elsewhere", 1, "", ""),
		{Project: "other", CallID: call, Name: "other_project", Value: fptr(1), Source: core.ScoreSourceFeedback, State: core.StateScored},
		callScore(call, "second", 0, "", ""),
	} {
		if _, err := st.UpsertCallScores(ctx, keys, []core.Score{sc}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := st.ListCallScores(ctx, keys, "demo", call)
	if err != nil || len(got) != 2 || got[0].Name != "first" || got[1].Name != "second" {
		t.Fatalf("ListCallScores: %v, %+v", err, got)
	}
	none, err := st.ListCallScores(ctx, keys, "demo", core.NewID())
	if err != nil || none == nil || len(none) != 0 {
		t.Fatalf("an unknown call: %v, %#v", err, none)
	}
}

func TestUpsertCallScoresNeedsCall(t *testing.T) {
	st, keys := dsSetup(t)
	sc := callScore("", "user_rating", 1, "", "")
	if _, err := st.UpsertCallScores(context.Background(), keys, []core.Score{sc}); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("a score with no call: %v, want ErrInvalid", err)
	}
}
