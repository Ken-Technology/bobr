// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package route_test

import (
	"context"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/route"
)

// scoringGate is gate with AllowScored: scored holds what each score got, in order.
type scoringGate struct {
	gate
	scored []*core.VendorError
}

func (g *scoringGate) AllowScored(t core.Target) (func(*core.VendorError), func(core.Usage, *core.VendorError), *core.VendorError) {
	done, refused := g.Allow(t)
	if refused != nil {
		return nil, nil, refused
	}
	return func(err *core.VendorError) { g.scored = append(g.scored, err) }, done, nil
}

// TestScoreReachesTheGate: with a gate that scores early, a send that calls core.ScoreAttempt scores its try
// through the gate's score, and done still gets the attempt's end.
func TestScoreReachesTheGate(t *testing.T) {
	g := &scoringGate{}
	e := route.New(g)
	snap, r := world([]core.RouteVendor{rv("v1")})
	ended := &core.VendorError{Kind: core.ErrTimeout}
	send := func(ctx context.Context, tg core.Target) core.Attempt {
		core.ScoreAttempt(ctx, nil)
		return core.Attempt{Target: tg, Err: ended, Committed: true}
	}
	if err := e.Do(context.Background(), snap, r, core.RouteHints{}, send, func(core.Attempt) {}); err != ended {
		t.Fatalf("Do = %v", err)
	}
	if len(g.scored) != 1 || g.scored[0] != nil {
		t.Fatalf("scored %v, want one success", g.scored)
	}
	if g.done != 1 || len(g.ended) != 1 || g.ended[0] != ended {
		t.Fatalf("done %d with %v", g.done, g.ended)
	}
}

// TestScoreWithoutAScoringGate: with a gate that cannot score early, core.ScoreAttempt does nothing and done
// gets the attempt's end, as before.
func TestScoreWithoutAScoringGate(t *testing.T) {
	g := &gate{}
	e := route.New(g)
	snap, r := world([]core.RouteVendor{rv("v1")})
	send := func(ctx context.Context, tg core.Target) core.Attempt {
		core.ScoreAttempt(ctx, nil)
		return core.Attempt{Target: tg}
	}
	if err := e.Do(context.Background(), snap, r, core.RouteHints{}, send, func(core.Attempt) {}); err != nil {
		t.Fatalf("Do = %v", err)
	}
	if g.done != 1 {
		t.Fatalf("done %d", g.done)
	}
	core.ScoreAttempt(context.Background(), nil) // a context no engine made
}
