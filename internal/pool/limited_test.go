// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package pool

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/gate"
	"github.com/Ken-Technology/bobr/internal/route"
	"github.com/Ken-Technology/bobr/internal/simple"
)

// TestALimitedRefusalRunsAgainOnAFreshCopy, on the real route engine and gate: the route is a pool of alpha alone,
// which takes 1 call at once, so the route as configured is as full as the pool. A try the pool cannot see holds the
// gate's one slot, as the gate still holds a try whose send returned and freed the pool's slot a moment before. The
// call's copy holds alpha and the gate refuses it as limited. The call runs again on a fresh copy, at the front of its
// queue, ahead of a call that queued meanwhile, once alpha's short hold ends: by then the gate freed its slot, and the
// call succeeds. Running as configured at once would meet the same refusal and answer limited.
func TestALimitedRefusalRunsAgainOnAFreshCopy(t *testing.T) {
	p := New(Options{Box: &countingBox{}, Clock: wallClock{}, Node: "n-self"})
	snap := testSnap()
	one := alpha()
	one.Limits.Concurrency = 1
	res := poolRes(core.PoolSpec{Initial: 1, QueueMS: 2000}, one)
	res.Model.Route = res.Model.Route[:1] // the pool alone: no tier after it serves the call
	ma := memberOf(p, snap, res, 0)
	g := gate.New(wallClock{}, nil, gate.Options{})
	tg, err := simple.TargetFor(snap, res.ModelName, 0, one)
	if err != nil {
		t.Fatal(err)
	}
	free, refused := g.Allow(tg) // the try the pool cannot see
	if refused != nil {
		t.Fatalf("the gate refused the outside try: %v", refused)
	}

	// The second copy is the fresh one: before its wait, the gate frees its slot and another call queues for alpha.
	builds := 0
	p.buildHook = func() {
		if builds++; builds != 2 {
			return
		}
		free(core.Usage{}, nil)
		p.locked(func() {
			key := queueKey([]*member{ma})
			q := p.queues[key]
			if q == nil {
				q = &queue{members: []*member{ma}, freed: make(chan struct{})}
				p.queues[key] = q
			}
			q.waiters = append(q.waiters, &waiter{})
		})
	}
	engine := route.New(g)
	var runs []*core.Resolved
	inner := innerFunc(func(ctx context.Context, snap *core.Snapshot, run *core.Resolved, send core.Send, onAttempt func(core.Attempt)) error {
		runs = append(runs, run)
		return engine.Do(ctx, snap, run, core.RouteHints{}, send, onAttempt)
	})
	var kinds []core.ErrorKind
	start := time.Now()
	err = p.Wrap(inner).Do(context.Background(), snap, res, core.RouteHints{}, okSend, func(att core.Attempt) {
		var k core.ErrorKind
		if att.Err != nil {
			k = att.Err.Kind
		}
		kinds = append(kinds, k)
	})
	waited := time.Since(start)
	if err != nil {
		t.Fatalf("Do = %v, want the fresh copy's success", err)
	}
	if len(runs) != 2 || runs[0] == res || runs[1] == res {
		t.Fatalf("%d runs, the last as configured: %v; want 2, both on a copy of the route", len(runs), runs[len(runs)-1] == res)
	}
	if want := []core.ErrorKind{core.ErrLimited, ""}; !reflect.DeepEqual(kinds, want) {
		t.Errorf("attempts %v, want the gate's refusal, then the success", kinds)
	}
	// The fresh copy waited out alpha's hold, not the refusal's Retry-After (a second), nor queue_ms behind the call
	// that queued meanwhile.
	if waited < limitedHold/2 || waited > time.Second {
		t.Errorf("the call took %v, want about alpha's hold of %v", waited, limitedHold)
	}
	if n := inFlightOf(p, ma); n != 0 {
		t.Errorf("alpha in flight = %d after the call, want 0", n)
	}
}

// TestALimitedRefusalHoldsTheMemberBriefly: a member the gate refused for bobr's own limit is out of the copies for the
// refusal's Retry-After, limitedHold at most, and then takes its full learned slots again, with no half-open trial as
// after a cool-down, and its learned limit where it was.
func TestALimitedRefusalHoldsTheMemberBriefly(t *testing.T) {
	p, clk, _ := testPool(t)
	snap := testSnap()
	res := poolRes(core.PoolSpec{Initial: 4}, alpha(), beta())
	ma := memberOf(p, snap, res, 0)
	before := limitNow(p, ma)
	pool0 := func() core.Tier {
		t.Helper()
		inner := &fakeInner{}
		if err := p.Wrap(inner).Do(context.Background(), snap, res, core.RouteHints{}, okSend, noAttempt); err != nil {
			t.Fatal(err)
		}
		return inner.last().Model.Route[0]
	}
	refuse := func(after time.Duration) {
		t.Helper()
		inner := innerFunc(func(_ context.Context, snap *core.Snapshot, run *core.Resolved, _ core.Send, onAttempt func(core.Attempt)) error {
			tg, _ := findTarget(snap, run, "alpha")
			onAttempt(core.Attempt{Target: tg, Err: &core.VendorError{Kind: core.ErrLimited, RetryAfter: after}})
			return nil
		})
		if err := p.Wrap(inner).Do(context.Background(), snap, res, core.RouteHints{}, okSend, noAttempt); err != nil {
			t.Fatal(err)
		}
	}

	for _, c := range []struct {
		name  string
		after time.Duration // the refusal's Retry-After
		held  time.Duration // how long alpha is out of the copies
	}{
		{"a concurrency limit", time.Second, limitedHold},
		{"a rate limit that frees sooner", limitedHold / 4, limitedHold / 4},
	} {
		refuse(c.after)
		clk.Advance(c.held - time.Millisecond)
		if v := vendorsOf(pool0()); !reflect.DeepEqual(v, []string{"beta"}) {
			t.Errorf("%s: held: pool tier = %v, want beta alone", c.name, v)
		}
		clk.Advance(time.Millisecond)
		tier := pool0()
		if len(tier.Vendors) != 2 || tier.Vendors[0].Vendor != "alpha" || tier.Vendors[0].Limits.Concurrency != 4 {
			t.Errorf("%s: after the hold: pool tier = %+v, want alpha with its 4 slots, and beta", c.name, tier.Vendors)
		}
	}
	if l := limitNow(p, ma); l != before {
		t.Errorf("alpha L = %v after the refusals, want %v", l, before)
	}
}
