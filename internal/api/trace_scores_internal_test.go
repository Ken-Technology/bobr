// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// commentRuleStore answers the reads of the comment rule: the registry snapshot, or snapErr, and one plain
// row of the call, or callsErr. It keeps the scores it is asked to store.
type commentRuleStore struct {
	core.Store
	snapErr, callsErr error
	stored            []core.Score
}

func (s *commentRuleStore) LoadSnapshot(_ context.Context, project string) (*core.Snapshot, error) {
	if s.snapErr != nil {
		return nil, s.snapErr
	}
	return &core.Snapshot{Project: project}, nil
}

func (s *commentRuleStore) ListCalls(_ context.Context, _ string, f core.CallFilter) ([]core.CallRow, string, error) {
	if s.callsErr != nil {
		return nil, "", s.callsErr
	}
	return []core.CallRow{{ID: f.CallID, CallID: f.CallID, Operation: "support.reply", Status: "ok"}}, "", nil
}

func (s *commentRuleStore) UpsertCallScores(_ context.Context, _ core.EvalKeys, scores []core.Score) (int, error) {
	s.stored = append(s.stored, scores...)
	return len(scores), nil
}

// A read the comment rule cannot make drops the comment and never refuses the score: a ListCalls error, and a
// registry snapshot that cannot be read, which would otherwise mark no operation sensitive.
func TestCommentRuleReadFailures(t *testing.T) {
	down := errors.New("connection refused")
	for name, c := range map[string]struct {
		snapErr, callsErr error
		keep              bool
	}{
		"every read works":         {keep: true},
		"the call's rows fail":     {callsErr: down},
		"the snapshot cannot load": {snapErr: down},
	} {
		t.Run(name, func(t *testing.T) {
			st := &commentRuleStore{snapErr: c.snapErr, callsErr: c.callsErr}
			a := New(Parts{Log: slog.New(slog.DiscardHandler), Clock: fixedClock{}, Ledger: &rows{}, Store: st,
				Registry: registry.New(st, time.Hour, slog.New(slog.DiscardHandler))})
			one := 1.0
			in := scoreInput{CallID: core.NewID(), Name: "user_rating", Value: &one, Comment: "Helpful"}
			got, err := a.storeScores(context.Background(), "demo", []scoreInput{in}, core.ScoreSourceFeedback)
			if err != nil {
				t.Fatalf("the score was refused: %v", err)
			}
			if want := map[bool]string{true: "Helpful"}[c.keep]; len(got) != 1 || len(st.stored) != 1 ||
				got[0].Comment != want || st.stored[0].Comment != want || got[0].CallID != in.CallID {
				t.Fatalf("stored %+v, answered %+v, want comment %q", st.stored, got, want)
			}
		})
	}
}
