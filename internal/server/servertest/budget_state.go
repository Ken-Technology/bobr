// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package servertest

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
)

// budgetStateJob is the job that refreshes the budget state cache every 2 seconds (internal/budget/state.go).
const budgetStateJob = "budget.state"

// budgetStateWait is how long WaitBudgetState waits for a round to succeed.
const budgetStateWait = 60 * time.Second

// stateRounds records the rounds of a server's budget state job.
type stateRounds struct {
	mu      sync.Mutex
	watched bool      // the server runs the job
	ok      time.Time // when the last round that succeeded began
	err     error     // the last round's error
}

// watch is the last tweak of a server: it wraps the budget state job's Run so each round records when it
// began and whether it succeeded. Being last, it wraps the job the server runs.
func (r *stateRounds) watch(p *api.Parts) {
	i := slices.IndexFunc(p.Jobs, func(j api.Job) bool { return j.Name == budgetStateJob })
	if i < 0 {
		return
	}
	p.Jobs = slices.Clone(p.Jobs)
	run := p.Jobs[i].Run
	p.Jobs[i].Run = func(ctx context.Context, a *api.API) error {
		began := time.Now()
		err := run(ctx, a)
		r.mu.Lock()
		defer r.mu.Unlock()
		if err == nil {
			r.ok = began
		}
		r.err = err
		return err
	}
	r.mu.Lock()
	r.watched = true
	r.mu.Unlock()
}

// WaitBudgetState waits until a round of the budget state job that began after the call has succeeded, so the
// state cache holds every budget written before the call, read just now. It fails the test when none has
// within 60 seconds. A test calls it after it writes a budget and before the calls the budget acts on: while
// the cache holds no successful refresh of the last 10 seconds, the call path fails closed under a hard
// budget, with "budget state is unavailable", and lets a call under a soft budget go with no mark, and on a
// starved host the first refresh can take that long.
func (s *Server) WaitBudgetState(t testing.TB) {
	t.Helper()
	since := time.Now()
	for {
		s.rounds.mu.Lock()
		watched, ok, err := s.rounds.watched, s.rounds.ok, s.rounds.err
		s.rounds.mu.Unlock()
		switch {
		case !watched:
			t.Fatalf("servertest: the server runs no job %s to wait on", budgetStateJob)
		case !ok.Before(since):
			return
		case time.Since(since) > budgetStateWait:
			t.Fatalf("servertest: no round of the job %s that began in the last %s succeeded; the last error: %v",
				budgetStateJob, budgetStateWait, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
