// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package gate_test

import (
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/gate"
)

var _ core.ScoringGate = (*gate.Gate)(nil)

// allowScored allows tg with AllowScored and fails the test when it is refused.
func allowScored(t *testing.T, g *gate.Gate, tg core.Target) (score func(*core.VendorError), done func(core.Usage, *core.VendorError)) {
	t.Helper()
	score, done, refused := g.AllowScored(tg)
	if refused != nil {
		t.Fatalf("refused: %v", refused)
	}
	return score, done
}

// TestScoredTriesEndWithoutCounting: tries scored a success early (a socket's 101) that end later with a
// timeout, each after a long life, never open the circuit.
func TestScoredTriesEndWithoutCounting(t *testing.T) {
	c := newClock()
	g := newGate(c)
	a := target("fake-a")
	for i := 0; i < 10; i++ {
		score, done := allowScored(t, g, a)
		score(nil)
		c.Add(time.Hour)
		done(core.Usage{}, fail(core.ErrTimeout))
	}
	if r := try(t, g, a, nil); r != nil {
		t.Fatalf("after ten scored tries that timed out: %v", r)
	}
}

// TestScoreEndsTheTrialAtOnce: the trial after a cool-down, scored a success early, closes the circuit then,
// while the try still runs: other tries go through, and the try keeps its concurrency slot until done.
func TestScoreEndsTheTrialAtOnce(t *testing.T) {
	c := newClock()
	g := newGate(c)
	a := limited(target("fake-a"), core.Limits{Concurrency: 2})
	open(t, g, a)
	c.Add(30 * time.Second)
	score, done := allowScored(t, g, a) // the one trial
	if _, r := g.Allow(a); r == nil || r.Kind != core.ErrCircuitOpen {
		t.Fatalf("a second try during the unscored trial: %+v, want circuit_open", r)
	}
	score(nil)
	other := allow(t, g, a)
	_, r := g.Allow(a)
	wantRefused(t, r, core.ErrLimited, time.Second) // the scored trial still holds its slot
	other(core.Usage{}, nil)
	done(core.Usage{}, fail(core.ErrServer)) // counts toward no circuit
	for i := 0; i < 4; i++ {
		if r := try(t, g, a, fail(core.ErrServer)); r != nil {
			t.Fatalf("failure %d after the scored trial was refused: %v", i+1, r)
		}
	}
	if r := try(t, g, a, nil); r != nil {
		t.Fatalf("four failures opened the circuit: the scored trial's end counted: %v", r)
	}
}

// TestScoreCountsAFailure: a failure scored early counts like one done reports, once: the done after it and a
// second score change nothing.
func TestScoreCountsAFailure(t *testing.T) {
	c := newClock()
	g := newGate(c)
	a := target("fake-a")
	for i := 0; i < 4; i++ {
		if r := try(t, g, a, fail(core.ErrServer)); r != nil {
			t.Fatal(r)
		}
	}
	score, done := allowScored(t, g, a)
	score(fail(core.ErrServer))
	score(nil)
	done(core.Usage{}, nil)
	if r := try(t, g, a, nil); r == nil || r.Kind != core.ErrCircuitOpen {
		t.Fatalf("after a fifth failure scored early: %+v, want circuit_open", r)
	}
}

// TestScoreAfterDoneDoesNothing: done settled the circuits, so a late score is ignored.
func TestScoreAfterDoneDoesNothing(t *testing.T) {
	c := newClock()
	g := newGate(c)
	a := target("fake-a")
	for i := 0; i < 4; i++ {
		if r := try(t, g, a, fail(core.ErrServer)); r != nil {
			t.Fatal(r)
		}
	}
	score, done := allowScored(t, g, a)
	done(core.Usage{}, fail(core.ErrServer))
	score(nil)
	if r := try(t, g, a, nil); r == nil || r.Kind != core.ErrCircuitOpen {
		t.Fatalf("a late score closed the circuit: %+v", r)
	}
}

// TestScoredTryChargesItsTokens: done after score still charges the try's usage to the tpm limit.
func TestScoredTryChargesItsTokens(t *testing.T) {
	c := newClock()
	g := newGate(c)
	a := limited(target("fake-a"), core.Limits{TPM: 100})
	score, done := allowScored(t, g, a)
	score(nil)
	done(core.Usage{InputTokens: 100}, nil)
	if _, r := g.Allow(a); r == nil || r.Kind != core.ErrLimited {
		t.Fatalf("after a scored try used the minute's tokens: %+v, want limited", r)
	}
}
