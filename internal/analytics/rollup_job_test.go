// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package analytics

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// refreshStore is a core.Store whose RefreshRollups answers from a list and counts its calls.
type refreshStore struct {
	core.Store
	answers []int
	err     error
	limits  []int
	tick    func() // runs on each call: the test's clock
}

func (s *refreshStore) RefreshRollups(ctx context.Context, limit int) (int, error) {
	s.limits = append(s.limits, limit)
	if s.tick != nil {
		s.tick()
	}
	if len(s.answers) == 0 {
		return 0, s.err
	}
	n := s.answers[0]
	s.answers = s.answers[1:]
	return n, nil
}

func TestRefreshRound(t *testing.T) {
	ctx := context.Background()
	// Until the store answers 0 hours, 50 hours per call.
	st := &refreshStore{answers: []int{50, 50, 7}}
	if err := RefreshRound(ctx, st); err != nil {
		t.Fatal(err)
	}
	if want := []int{50, 50, 50, 50}; len(st.limits) != len(want) || st.limits[0] != 50 || st.limits[3] != 50 {
		t.Fatalf("calls %v, want %v", st.limits, want)
	}

	// The store's error ends the round.
	boom := errors.New("boom")
	st = &refreshStore{answers: []int{50}, err: boom}
	if err := RefreshRound(ctx, st); !errors.Is(err, boom) || len(st.limits) != 2 {
		t.Fatalf("error: %v after %d calls, want boom after 2", err, len(st.limits))
	}

	// 50 seconds after the round began it stops, though hours are left: each call here takes 20 seconds.
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	defer func(old func() time.Time) { roundClock = old }(roundClock)
	roundClock = func() time.Time { return now }
	st = &refreshStore{answers: []int{50, 50, 50, 50, 50, 50}, tick: func() { now = now.Add(20 * time.Second) }}
	if err := RefreshRound(ctx, st); err != nil || len(st.limits) != 3 {
		t.Fatalf("budget: %v after %d calls, want nil after 3 (60 s)", err, len(st.limits))
	}
	// At 49 seconds it goes on.
	now = time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	st = &refreshStore{answers: []int{50, 50, 50, 50, 50, 50}, tick: func() { now = now.Add(49 * time.Second / 2) }}
	if err := RefreshRound(ctx, st); err != nil || len(st.limits) != 3 {
		t.Fatalf("budget at 49 s: %v after %d calls, want nil after 3 (73.5 s)", err, len(st.limits))
	}
}
