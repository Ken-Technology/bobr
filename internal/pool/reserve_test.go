// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package pool

import (
	"context"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestReserveEndsTheQueueWait: a call whose route keeps a reserve for its last tier waits for a pool slot no later
// than the reserve starts, however long queue_ms is: the wait would only eat the last tier's time.
func TestReserveEndsTheQueueWait(t *testing.T) {
	p, _, _ := testPool(t)
	snap := testSnap()
	res := poolRes(core.PoolSpec{Initial: 1, QueueMS: 2000}, alpha(), beta())
	setMember(p, memberOf(p, snap, res, 0), 1, 1)
	setMember(p, memberOf(p, snap, res, 1), 1, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	start := time.Now()
	if err := p.Wrap(&fakeInner{}).Do(ctx, snap, res, core.RouteHints{Reserve: 4950 * time.Millisecond}, okSend, noAttempt); err != nil {
		t.Fatal(err)
	}
	if waited := time.Since(start); waited > time.Second {
		t.Errorf("waited %v for a slot, past the reserve", waited)
	}
}

// TestNoRescueAfterAReserveSkip: a member the route's reserve skipped (reported, never sent) counts as tried, so
// the call does not run again only to skip it again and send the last tier twice.
func TestNoRescueAfterAReserveSkip(t *testing.T) {
	p, _, _ := testPool(t)
	snap := testSnap()
	res := poolRes(core.PoolSpec{Initial: 4}, alpha(), beta())
	runs := 0
	inner := innerFunc(func(ctx context.Context, snap *core.Snapshot, run *core.Resolved, send core.Send, onAttempt func(core.Attempt)) error {
		runs++
		tg, _ := findTarget(snap, run, "alpha")
		onAttempt(send(ctx, tg))
		tg, _ = findTarget(snap, run, "beta")
		onAttempt(core.Attempt{Target: tg, Err: &core.VendorError{Kind: core.ErrTimeout, Reserve: true}})
		tg, _ = findTarget(snap, run, "gamma")
		att := send(ctx, tg)
		onAttempt(att)
		return att.Err
	})
	serverErr := func(_ context.Context, tg core.Target) core.Attempt {
		return core.Attempt{Target: tg, HTTPStatus: 500, Err: &core.VendorError{Kind: core.ErrServer, HTTPStatus: 500}}
	}
	if err := p.Wrap(inner).Do(context.Background(), snap, res, core.RouteHints{}, serverErr, noAttempt); err == nil {
		t.Fatal("Do = nil, want the run's error")
	}
	if runs != 1 {
		t.Errorf("%d runs, want 1", runs)
	}
}
