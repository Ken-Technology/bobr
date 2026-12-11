// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package route_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/route"
)

// doWithin runs one call with a deadline d from now (none when d is 0) and hints h. send answers v1 by waiting for
// its context to end, as a vendor slower than the deadline would, and every other vendor at once.
func doWithin(t *testing.T, e *route.Engine, snap *core.Snapshot, r *core.Resolved, d time.Duration, h core.RouteHints) (run, *fakeSend, time.Duration) {
	t.Helper()
	ctx := context.Background()
	if d > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, d)
		defer cancel()
	}
	f := &fakeSend{}
	var slow time.Duration // how long v1's try ran
	send := func(ctx context.Context, tg core.Target) core.Attempt {
		if tg.Vendor != "v1" {
			return f.send(ctx, tg)
		}
		f.sent = append(f.sent, tg.Vendor)
		start := time.Now()
		<-ctx.Done()
		slow = time.Since(start)
		return core.Attempt{Target: tg, Err: &core.VendorError{Kind: core.ErrTimeout, Message: "timed out"}}
	}
	e.Rand = func() float64 { return 0 }
	var out run
	out.err = e.Do(ctx, snap, r, h, send, func(a core.Attempt) { out.reported = append(out.reported, a) })
	return out, f, slow
}

// TestReserveCutsAnEarlierTier: a deadline of 1 s with 300 ms kept for the last tier. The slow first tier is cut
// at about 700 ms, as a timeout the gate does not count, and the last tier answers within the deadline. The first
// tier's own timeout_ms still wins when it ends sooner, and then counts as any timeout.
func TestReserveCutsAnEarlierTier(t *testing.T) {
	snap, r := world([]core.RouteVendor{rv("v1")}, []core.RouteVendor{rv("v2")})
	g := &gate{}
	out, f, slow := doWithin(t, route.New(g), snap, r, time.Second, core.RouteHints{Reserve: 300 * time.Millisecond})
	if out.err != nil || !same(vendors(out.reported), []string{"v1", "v2"}) || !same(f.sent, []string{"v1", "v2"}) {
		t.Fatalf("err %v, reported %v, sent %v", out.err, vendors(out.reported), f.sent)
	}
	if slow < 550*time.Millisecond || slow > 900*time.Millisecond {
		t.Fatalf("the first tier ran %v, want about 700ms", slow)
	}
	cut := out.reported[0].Err
	if cut == nil || cut.Kind != core.ErrTimeout || !cut.Reserve || cut.NotSent || !strings.Contains(cut.Message, "reserve_ms") {
		t.Fatalf("first attempt err %+v", cut)
	}
	if out.reported[1].Err != nil || f.left[0] <= 0 || f.left[0] > 300*time.Millisecond {
		t.Fatalf("last attempt err %+v, time left %v", out.reported[1].Err, f.left)
	}
	if g.done != 2 || g.ended[0] == nil || !g.ended[0].Reserve {
		t.Fatalf("the gate ended %d tries: %+v", g.done, g.ended)
	}

	short := rv("v1")
	short.TimeoutMS = 50
	snap, r = world([]core.RouteVendor{short}, []core.RouteVendor{rv("v2")})
	g = &gate{}
	out, _, slow = doWithin(t, route.New(g), snap, r, time.Second, core.RouteHints{Reserve: 300 * time.Millisecond})
	if out.err != nil || slow > 400*time.Millisecond || out.reported[0].Err == nil || out.reported[0].Err.Reserve || g.ended[0].Reserve {
		t.Fatalf("err %v, ran %v, first attempt %+v", out.err, slow, out.reported[0].Err)
	}
}

// TestReserveSkipsALateEntry: an entry of an earlier tier that would start past the deadline less the reserve is
// skipped: reported with a reserve timeout, never sent and never asked of the gate. The last tier still runs.
func TestReserveSkipsALateEntry(t *testing.T) {
	snap, r := world([]core.RouteVendor{rv("v1"), rv("v2")}, []core.RouteVendor{rv("v3")}, []core.RouteVendor{rv("v4")})
	g := &gate{}
	out, f, _ := doWithin(t, route.New(g), snap, r, time.Second, core.RouteHints{Reserve: 2 * time.Second})
	if out.err != nil || !same(f.sent, []string{"v4"}) || g.calls != 1 {
		t.Fatalf("err %v, sent %v, gate asked %d times", out.err, f.sent, g.calls)
	}
	if got := vendors(out.reported); !same(got, []string{"v1", "v2", "v3", "v4"}) {
		t.Fatalf("reported %v", got)
	}
	for _, a := range out.reported[:3] {
		if a.Err == nil || a.Err.Kind != core.ErrTimeout || !a.Err.Reserve || !a.Err.NotSent || !strings.Contains(a.Err.Message, "skipped") {
			t.Fatalf("skipped attempt %s: %+v", a.Target.Vendor, a.Err)
		}
	}
	if out.reported[3].Err != nil || out.reported[3].Target.Tier != 2 {
		t.Fatalf("last attempt %+v", out.reported[3])
	}
}

// TestReserveEndsARetryWait: a retry whose wait would end past the deadline less the reserve is not made; the
// call moves on to the next vendor instead.
func TestReserveEndsARetryWait(t *testing.T) {
	first := rv("v2")
	first.On = map[core.ErrorKind]core.Action{core.ErrRateLimit: core.ActionRetry}
	snap, r := world([]core.RouteVendor{first}, []core.RouteVendor{rv("v3")})
	f := &fakeSend{queue: map[string][]*core.VendorError{"v2": {{Kind: core.ErrRateLimit, RetryAfter: 500 * time.Millisecond}}}}
	e := route.New(&gate{})
	e.Rand = func() float64 { return 0 }
	var waits []time.Duration
	e.Sleep = func(ctx context.Context, d time.Duration) error { waits = append(waits, d); return nil }
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err := e.Do(ctx, snap, r, core.RouteHints{Reserve: 9900 * time.Millisecond}, f.send, func(core.Attempt) {})
	if err != nil || len(waits) != 0 || !same(f.sent, []string{"v2", "v3"}) {
		t.Fatalf("err %v, waits %v, sent %v", err, waits, f.sent)
	}
}

// TestReserveNeedsADeadlineAndAnEarlierTier: with no deadline the reserve does nothing, and a route with one tier
// has no earlier tier to cut.
func TestReserveNeedsADeadlineAndAnEarlierTier(t *testing.T) {
	snap, r := world([]core.RouteVendor{rv("v2")}, []core.RouteVendor{rv("v3")})
	out, f, _ := doWithin(t, route.New(&gate{}), snap, r, 0, core.RouteHints{Reserve: time.Hour})
	if out.err != nil || !same(f.sent, []string{"v2"}) || f.left[0] != 0 {
		t.Fatalf("no deadline: err %v, sent %v, time left %v", out.err, f.sent, f.left)
	}
	snap, r = world([]core.RouteVendor{rv("v2")})
	out, f, _ = doWithin(t, route.New(&gate{}), snap, r, time.Second, core.RouteHints{Reserve: time.Hour})
	if out.err != nil || !same(f.sent, []string{"v2"}) || f.left[0] < 900*time.Millisecond {
		t.Fatalf("one tier: err %v, sent %v, time left %v", out.err, f.sent, f.left)
	}
}
