// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sync"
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

// A posted score never replaces an imported score that holds its external id: the batch is ErrConflict,
// nothing of it is stored, and the imported score keeps its run, result, source and value.
func TestUpsertCallScoresKeepsImportedScore(t *testing.T) {
	ctx := context.Background()
	st, keys := dsSetup(t)
	run, result := core.NewID(), core.NewID()
	imported := core.Score{Project: "demo", ResultID: result, RunID: run, Name: "accuracy", Source: core.ScoreSourceImported,
		Judge: "imported:langfuse:api", State: core.StateScored, Value: fptr(0.8), ExternalID: "langfuse:x"}
	if err := st.PutScores(ctx, keys, []core.Score{imported}); err != nil {
		t.Fatal(err)
	}
	call := core.NewID()
	batch := []core.Score{callScore(call, "user_rating", 1, "", "fb-new"), callScore(call, "user_rating", 0, "", "langfuse:x")}
	if n, err := st.UpsertCallScores(ctx, keys, batch); !errors.Is(err, core.ErrConflict) || n != 0 {
		t.Fatalf("a posted score on an imported score's external id: %d, %v, want ErrConflict", n, err)
	}
	var source string
	var resultID, runID, callID *string
	var value *float64
	if err := st.Pool().QueryRow(ctx, `SELECT source, result_id::text, run_id::text, call_id::text, value FROM eval_scores
		WHERE project = 'demo' AND external_id = 'langfuse:x'`).Scan(&source, &resultID, &runID, &callID, &value); err != nil {
		t.Fatal(err)
	}
	if source != core.ScoreSourceImported || resultID == nil || *resultID != result || runID == nil || *runID != run ||
		callID != nil || value == nil || *value != 0.8 {
		t.Fatalf("the imported score after the post: source %s, result %v, run %v, call %v, value %v", source, resultID, runID, callID, value)
	}
	if got, err := st.ListCallScores(ctx, keys, "demo", call); err != nil || len(got) != 0 {
		t.Fatalf("the refused batch stored %+v, %v", got, err)
	}
}

// Two batches that share external ids in opposite orders both store: each writes its rows in external id
// order, so neither waits on a row the other locked after one it waits for. Before, about every pair of
// 60-score batches deadlocked. The ids come back in request order.
func TestUpsertCallScoresOppositeOrders(t *testing.T) {
	ctx := context.Background()
	st, keys := dsSetup(t)
	call := core.NewID()
	for round := range 5 {
		up, down := make([]core.Score, 60), make([]core.Score, 60)
		for i := range up {
			up[i] = callScore(call, "user_rating", float64(round), "", fmt.Sprintf("r%d-%02d", round, i))
			down[len(down)-1-i] = callScore(call, "user_rating", float64(round), "", fmt.Sprintf("r%d-%02d", round, i))
		}
		var wg sync.WaitGroup
		errs := make([]error, 2)
		start := make(chan struct{})
		for j, batch := range [][]core.Score{up, down} {
			wg.Go(func() {
				<-start
				_, errs[j] = st.UpsertCallScores(ctx, keys, batch)
			})
		}
		close(start)
		wg.Wait()
		if err := errors.Join(errs...); err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		for i := range up {
			if up[i].ID == "" || up[i].ID != down[len(down)-1-i].ID {
				t.Fatalf("round %d: %s has id %q in one batch and %q in the other", round, up[i].ExternalID, up[i].ID, down[len(down)-1-i].ID)
			}
		}
	}
}

// A batch lists in request order, though its scores are written in external id order.
func TestUpsertCallScoresListInRequestOrder(t *testing.T) {
	ctx := context.Background()
	st, keys := dsSetup(t)
	call := core.NewID()
	batch := []core.Score{callScore(call, "first", 1, "", "c"), callScore(call, "second", 1, "", "a"),
		callScore(call, "third", 1, "", ""), callScore(call, "fourth", 1, "", "b")}
	if _, err := st.UpsertCallScores(ctx, keys, batch); err != nil {
		t.Fatal(err)
	}
	got, err := st.ListCallScores(ctx, keys, "demo", call)
	if err != nil || len(got) != 4 {
		t.Fatalf("ListCallScores: %v, %+v", err, got)
	}
	for i, sc := range got {
		if sc.ID != batch[i].ID || !sc.CreatedAt.Equal(batch[i].CreatedAt) {
			t.Fatalf("listed %s at %d, want %s: %+v", sc.Name, i, batch[i].Name, got)
		}
	}
}
