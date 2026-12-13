// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package route_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/route"
)

// budgeted is v1 with retry_ms ms and a retry rule for each kind.
func budgeted(ms int, kinds ...core.ErrorKind) core.RouteVendor {
	v := rv("v1")
	v.RetryMS = ms
	v.On = map[core.ErrorKind]core.Action{}
	for _, k := range kinds {
		v.On[k] = core.ActionRetry
	}
	return v
}

func seconds(s ...float64) []time.Duration {
	out := make([]time.Duration, len(s))
	for i, x := range s {
		out[i] = time.Duration(x * float64(time.Second))
	}
	return out
}

func repeat(e *core.VendorError, n int) []*core.VendorError {
	out := make([]*core.VendorError, n)
	for i := range out {
		out[i] = e
	}
	return out
}

func sameWaits(a, b []time.Duration) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestRetryBudget: an entry with retry_ms retries with no count limit, from 1 s doubling up to 30 s (the low end of
// the jitter here, 80%), until the budget runs out; the last wait is cut so its try still has route.MinRetryLeft (5 s)
// of the budget, a longer Retry-After wins, and one that does not leave those 5 s makes no retry, nor does a budget
// of 5 s or less. Then the entry's rule moves on. The tries take no time here, so only the waits spend the budget.
func TestRetryBudget(t *testing.T) {
	server := ve(core.ErrServer)
	cases := []struct {
		name  string
		entry core.RouteVendor
		queue []*core.VendorError
		sent  []string
		waits []time.Duration
	}{
		{"retries until the vendor answers", budgeted(120_000, core.ErrServer), repeat(server, 5),
			[]string{"v1", "v1", "v1", "v1", "v1", "v1"}, seconds(0.8, 1.6, 3.2, 6.4, 12.8)},
		{"the backoff stops growing at 30 seconds", budgeted(3_600_000, core.ErrServer), repeat(server, 8),
			[]string{"v1", "v1", "v1", "v1", "v1", "v1", "v1", "v1", "v1"}, seconds(0.8, 1.6, 3.2, 6.4, 12.8, 24, 24, 24)},
		{"the last wait leaves its try five seconds of the budget, then the next vendor", budgeted(10_000, core.ErrServer), repeat(server, 9),
			[]string{"v1", "v1", "v1", "v1", "v2"}, seconds(0.8, 1.6, 2.6)},
		{"a longer Retry-After wins", budgeted(120_000, core.ErrServer), []*core.VendorError{{Kind: core.ErrServer, RetryAfter: 5 * time.Second}},
			[]string{"v1", "v1"}, seconds(5)},
		{"a Retry-After past the budget makes no retry", budgeted(10_000, core.ErrServer), []*core.VendorError{{Kind: core.ErrServer, RetryAfter: 11 * time.Second}},
			[]string{"v1", "v2"}, nil},
		{"a Retry-After that leaves its try less than five seconds makes no retry", budgeted(10_000, core.ErrServer),
			[]*core.VendorError{{Kind: core.ErrServer, RetryAfter: 5500 * time.Millisecond}}, []string{"v1", "v2"}, nil},
		{"a budget of five seconds makes no retry", budgeted(5_000, core.ErrServer), repeat(server, 9),
			[]string{"v1", "v2"}, nil},
		{"a kind with no retry rule moves on", budgeted(120_000, core.ErrServer), []*core.VendorError{ve(core.ErrTimeout)},
			[]string{"v1", "v2"}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			snap, r := world([]core.RouteVendor{c.entry}, []core.RouteVendor{rv("v2")})
			f := &fakeSend{queue: map[string][]*core.VendorError{"v1": c.queue}}
			out := do(t, route.New(&gate{}), f, snap, r)
			if out.err != nil || !same(f.sent, c.sent) || !sameWaits(out.waits, c.waits) {
				t.Fatalf("err %v, sent %v, waits %v; want sent %v, waits %v", out.err, f.sent, out.waits, c.sent, c.waits)
			}
			if len(out.reported) != len(c.sent) {
				t.Fatalf("reported %d attempts for %d sends", len(out.reported), len(c.sent))
			}
		})
	}
}

// TestRetryBudgetWaitsOutAnOpenCircuit: a gate refusal with a retry rule waits at least its Retry-After, from the
// same budget, and the vendor is tried again once the circuit lets it through.
func TestRetryBudgetWaitsOutAnOpenCircuit(t *testing.T) {
	snap, r := world([]core.RouteVendor{budgeted(120_000, core.ErrServer, core.ErrCircuitOpen)})
	open := &core.VendorError{Kind: core.ErrCircuitOpen, RetryAfter: 20 * time.Second, Message: "bobr: circuit open"}
	g := &gate{refuseCall: map[int]*core.VendorError{2: open, 3: {Kind: core.ErrCircuitOpen, RetryAfter: time.Second}}}
	f := &fakeSend{queue: map[string][]*core.VendorError{"v1": {ve(core.ErrServer)}}}
	out := do(t, route.New(g), f, snap, r)
	// Tries: a 5xx, the open circuit (20 s), the circuit's one trial taken (1 s, under the 3.2 s backoff), then served.
	if out.err != nil || !same(f.sent, []string{"v1", "v1"}) || !sameWaits(out.waits, seconds(0.8, 20, 3.2)) || len(out.reported) != 4 {
		t.Fatalf("err %v, sent %v, waits %v, reported %d", out.err, f.sent, out.waits, len(out.reported))
	}
}

// TestRetryBudgetStopsAtTheDeadline: no wait is made that ends at or after the call's deadline.
func TestRetryBudgetStopsAtTheDeadline(t *testing.T) {
	snap, r := world([]core.RouteVendor{budgeted(120_000, core.ErrServer)}, []core.RouteVendor{rv("v2")})
	f := &fakeSend{queue: map[string][]*core.VendorError{"v1": repeat(ve(core.ErrServer), 9)}}
	var waits []time.Duration
	e := &route.Engine{Gate: &gate{}, Rand: func() float64 { return 0 },
		Sleep: func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := e.Do(ctx, snap, r, core.RouteHints{}, f.send, func(core.Attempt) {}); err != nil {
		t.Fatal(err)
	}
	// The sleeps take no time here, so 0.8 and 1.6 fit the 3 s left and 3.2 does not.
	if !same(f.sent, []string{"v1", "v1", "v1", "v2"}) || !sameWaits(waits, seconds(0.8, 1.6)) {
		t.Fatalf("sent %v, waits %v", f.sent, waits)
	}
}

// TestRetryBudgetNeverRetriesACommittedStream: once a stream sent its first chunk, its failure ends the call.
func TestRetryBudgetNeverRetriesACommittedStream(t *testing.T) {
	snap, r := world([]core.RouteVendor{budgeted(120_000, core.ErrServer)}, []core.RouteVendor{rv("v2")})
	sends := 0
	send := func(_ context.Context, tg core.Target) core.Attempt {
		sends++
		return core.Attempt{Target: tg, Committed: true, Err: &core.VendorError{Kind: core.ErrServer, Message: "the answer ended early"}}
	}
	var waits []time.Duration
	e := &route.Engine{Gate: &gate{}, Sleep: func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }}
	err := e.Do(context.Background(), snap, r, core.RouteHints{}, send, func(core.Attempt) {})
	var vErr *core.VendorError
	if !errors.As(err, &vErr) || vErr.Kind != core.ErrServer || sends != 1 || len(waits) != 0 {
		t.Fatalf("err %v, sends %d, waits %v", err, sends, waits)
	}
}

// rerun runs its inner router twice when the first run fails, as a pool or a budget router can.
type rerun struct{ inner core.Router }

func (r rerun) Do(ctx context.Context, snap *core.Snapshot, res *core.Resolved, h core.RouteHints, send core.Send, onAttempt func(core.Attempt)) error {
	if err := r.inner.Do(ctx, snap, res, h, send, onAttempt); err == nil {
		return nil
	}
	return r.inner.Do(ctx, snap, res, h, send, onAttempt)
}

// TestRetryBudgetIsTheCalls: inside Rule, a second run of the engine in the same call does not start the budget
// over, and skips the entry when its budget has no more than route.MinRetryLeft left; without Rule, each run has its
// own.
func TestRetryBudgetIsTheCalls(t *testing.T) {
	for _, c := range []struct {
		name  string
		rule  bool
		sent  int
		waits []time.Duration
	}{
		// 0.8 s, then 1.2 s so the third try keeps the last 5 s; the second run tries nothing.
		{"inside Rule", true, 3, seconds(0.8, 1.2)},
		{"without Rule", false, 6, seconds(0.8, 1.2, 0.8, 1.2)},
	} {
		t.Run(c.name, func(t *testing.T) {
			snap, r := world([]core.RouteVendor{budgeted(7_000, core.ErrServer)})
			f := &fakeSend{queue: map[string][]*core.VendorError{"v1": repeat(ve(core.ErrServer), 20)}}
			var waits []time.Duration
			clock := &fakeClock{}
			e := &route.Engine{Gate: &gate{}, Rand: func() float64 { return 0 }, Now: clock.Now,
				Sleep: func(_ context.Context, d time.Duration) error { waits = append(waits, d); clock.add(d); return nil }}
			var router core.Router = rerun{inner: e}
			if c.rule {
				router = route.Rule(router)
			}
			err := router.Do(context.Background(), snap, r, core.RouteHints{}, f.send, func(core.Attempt) {})
			if err == nil || len(f.sent) != c.sent || !sameWaits(waits, c.waits) {
				t.Fatalf("err %v, sent %d, waits %v; want %d sends, waits %v", err, len(f.sent), waits, c.sent, c.waits)
			}
		})
	}
}

// fakeClock is a retry budget's clock that only the test moves.
type fakeClock struct{ now time.Time }

func (c *fakeClock) Now() time.Time                   { return c.now }
func (c *fakeClock) add(d time.Duration)              { c.now = c.now.Add(d) }
func (c *fakeClock) since(t0 time.Time) time.Duration { return c.now.Sub(t0) }

// hangs is a send to a vendor that never answers: each try runs its whole timeout_ms on clock, then fails with a
// timeout. It records each try's timeout_ms.
func hangs(clock *fakeClock, timeouts *[]int) core.Send {
	return func(_ context.Context, t core.Target) core.Attempt {
		*timeouts = append(*timeouts, t.Route.TimeoutMS)
		clock.add(time.Duration(t.Route.TimeoutMS) * time.Millisecond)
		return core.Attempt{Target: t, Err: &core.VendorError{Kind: core.ErrTimeout, Message: "no answer within timeout_ms"}}
	}
}

// TestRetryBudgetCountsTryTime: retry_ms is wall time from the entry's first try, its tries and its waits together,
// and each retry's timeout_ms is cut to what is left. A vendor that hangs on an entry with timeout_ms 60 s and
// retry_ms 120 s gets two tries, the second cut to the 59.2 s left after a 0.8 s wait, so the call ends after two
// minutes, not after ten tries of a minute each and two minutes of waits.
func TestRetryBudgetCountsTryTime(t *testing.T) {
	entry := budgeted(120_000, core.ErrTimeout)
	entry.TimeoutMS = 60_000
	snap, r := world([]core.RouteVendor{entry})
	clock := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	start := clock.now
	var timeouts []int
	var waits []time.Duration
	e := &route.Engine{Gate: &gate{}, Rand: func() float64 { return 0 }, Now: clock.Now,
		Sleep: func(_ context.Context, d time.Duration) error { waits = append(waits, d); clock.add(d); return nil }}
	err := e.Do(context.Background(), snap, r, core.RouteHints{}, hangs(clock, &timeouts), func(core.Attempt) {})
	var vErr *core.VendorError
	if !errors.As(err, &vErr) || vErr.Kind != core.ErrTimeout || !vErr.Waited {
		t.Fatalf("err %#v, want a timeout that says the budget ran out", err)
	}
	if took := clock.since(start); len(timeouts) != 2 || timeouts[0] != 60_000 || timeouts[1] != 59_200 ||
		!sameWaits(waits, seconds(0.8)) || took != 2*time.Minute {
		t.Fatalf("%d tries with timeout_ms %v and waits %v took %v; want 2 tries, 60000 then 59200, one wait of 0.8s, 2m0s",
			len(timeouts), timeouts, waits, took)
	}
}

// TestRetryBudgetLeavesEveryRetryFiveSeconds: no retry starts with less than route.MinRetryLeft (5 s) of its budget
// left, so a retry's try is never cut so short that it can only be billed and cut off. A vendor that hangs on an entry
// with timeout_ms 10 s and retry_ms 25 s gets two tries, 10 s each with a 0.8 s wait between: the 4.2 s left after
// them makes no third, and the call answers the last try's timeout, which says the budget ran out (x-should-retry
// false), at 20.8 s.
func TestRetryBudgetLeavesEveryRetryFiveSeconds(t *testing.T) {
	if route.MinRetryLeft != 5*time.Second {
		t.Fatalf("MinRetryLeft %v, want 5s", route.MinRetryLeft)
	}
	entry := budgeted(25_000, core.ErrTimeout)
	entry.TimeoutMS = 10_000
	snap, r := world([]core.RouteVendor{entry})
	clock := &fakeClock{}
	var timeouts []int
	var waits []time.Duration
	e := &route.Engine{Gate: &gate{}, Rand: func() float64 { return 0 }, Now: clock.Now,
		Sleep: func(_ context.Context, d time.Duration) error { waits = append(waits, d); clock.add(d); return nil }}
	err := e.Do(context.Background(), snap, r, core.RouteHints{}, hangs(clock, &timeouts), func(core.Attempt) {})
	var vErr *core.VendorError
	if !errors.As(err, &vErr) || vErr.Kind != core.ErrTimeout || !vErr.Waited {
		t.Fatalf("err %#v, want the last try's timeout, which says the budget ran out", err)
	}
	if took := clock.since(time.Time{}); len(timeouts) != 2 || timeouts[0] != 10_000 || timeouts[1] != 10_000 ||
		!sameWaits(waits, seconds(0.8)) || took != 20800*time.Millisecond {
		t.Fatalf("%d tries with timeout_ms %v and waits %v took %v; want 2 tries of 10000, one wait of 0.8s, 20.8s",
			len(timeouts), timeouts, waits, took)
	}
}

// TestRetryBudgetRanOutSaysWaited: once an entry's budget ran out, the call's error carries Waited whatever ended
// the call: a retry cut at the end of the budget that times out where only server_error retries, and, inside Rule, a
// later run whose try is refused limited, which no rule retries and which would otherwise tell the caller to retry.
func TestRetryBudgetRanOutSaysWaited(t *testing.T) {
	t.Run("a cut retry with no rule for its kind", func(t *testing.T) {
		snap, r := world([]core.RouteVendor{budgeted(10_000, core.ErrServer)})
		clock := &fakeClock{}
		var timeouts []int
		failed := 0
		send := func(ctx context.Context, tg core.Target) core.Attempt {
			if failed < 3 { // three quick 5xx, then a vendor that hangs
				failed++
				return core.Attempt{Target: tg, Err: ve(core.ErrServer)}
			}
			return hangs(clock, &timeouts)(ctx, tg)
		}
		e := &route.Engine{Gate: &gate{}, Rand: func() float64 { return 0 }, Now: clock.Now,
			Sleep: func(_ context.Context, d time.Duration) error { clock.add(d); return nil }}
		err := e.Do(context.Background(), snap, r, core.RouteHints{}, send, func(core.Attempt) {})
		// Waits 0.8 and 1.6 s, then 2.6 s so the fourth try keeps the last 5 s, which it hangs through.
		var vErr *core.VendorError
		if !errors.As(err, &vErr) || vErr.Kind != core.ErrTimeout || !vErr.Waited || len(timeouts) != 1 || timeouts[0] != 5000 {
			t.Fatalf("err %#v, timeouts %v; want a timeout after a 5000 ms try that says the budget ran out", err, timeouts)
		}
	})
	t.Run("a later run refused limited", func(t *testing.T) {
		open := &core.VendorError{Kind: core.ErrCircuitOpen, RetryAfter: 20 * time.Second}
		limited := &core.VendorError{Kind: core.ErrLimited, RetryAfter: time.Second}
		snap, r := world([]core.RouteVendor{budgeted(30_000, core.ErrCircuitOpen)})
		clock := &fakeClock{}
		g := &gate{refuseCall: map[int]*core.VendorError{1: open, 2: open, 3: limited}}
		e := &route.Engine{Gate: g, Now: clock.Now, Sleep: func(_ context.Context, d time.Duration) error { clock.add(d); return nil }}
		var reported []core.Attempt
		err := route.Rule(rerun{inner: e}).Do(context.Background(), snap, r, core.RouteHints{}, (&fakeSend{}).send,
			func(a core.Attempt) { reported = append(reported, a) })
		var vErr *core.VendorError
		if !errors.As(err, &vErr) || vErr.Kind != core.ErrLimited || !vErr.Waited || len(reported) != 3 {
			t.Fatalf("err %#v after %d attempts, want limited that says the budget ran out after 3", err, len(reported))
		}
	})
}

// TestRetryBudgetSpentSaysWaited: a call whose route vendor's retries spent its retry_ms carries Waited on its error,
// so the answer tells the caller not to retry, even when its last try was a refusal before sending; one that the
// call's deadline stopped, or that had no budget, does not. An attempt's own error is never marked.
func TestRetryBudgetSpentSaysWaited(t *testing.T) {
	open := &core.VendorError{Kind: core.ErrCircuitOpen, RetryAfter: 20 * time.Second}
	cases := []struct {
		name   string
		entry  core.RouteVendor
		refuse *core.VendorError
		waited bool
	}{
		{"an open circuit past the budget", budgeted(30_000, core.ErrCircuitOpen), open, true},
		{"a Retry-After past the budget at once", budgeted(10_000, core.ErrCircuitOpen), open, true},
		{"no budget", func() core.RouteVendor {
			v := rv("v1")
			v.On = map[core.ErrorKind]core.Action{core.ErrCircuitOpen: core.ActionRetry}
			return v
		}(), open, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			snap, r := world([]core.RouteVendor{c.entry})
			out := do(t, route.New(&gate{refuse: map[string]*core.VendorError{"v1": c.refuse}}), &fakeSend{}, snap, r)
			var vErr *core.VendorError
			if !errors.As(out.err, &vErr) || vErr.Kind != core.ErrCircuitOpen || vErr.Waited != c.waited {
				t.Fatalf("err %#v, want circuit_open with Waited %v", out.err, c.waited)
			}
			for _, a := range out.reported {
				if a.Err.Waited {
					t.Fatalf("attempt error marked: %+v", a.Err)
				}
			}
		})
	}
	// The call's deadline, not the budget, ends the retries: the caller may still retry.
	snap, r := world([]core.RouteVendor{budgeted(120_000, core.ErrCircuitOpen)})
	e := &route.Engine{Gate: &gate{refuse: map[string]*core.VendorError{"v1": open}}, Sleep: func(context.Context, time.Duration) error { return nil }}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := e.Do(ctx, snap, r, core.RouteHints{}, (&fakeSend{}).send, func(core.Attempt) {})
	var vErr *core.VendorError
	if !errors.As(err, &vErr) || vErr.Kind != core.ErrCircuitOpen || vErr.Waited {
		t.Fatalf("deadline: err %#v", err)
	}
}

// TestRetryBudgetOnlyAStoppedRetrySaysWaited: the call's error says the budget ran out only when the budget stopped a
// retry. An entry stored with a retry_ms of 5 s or less (route.MinRetryLeft) whose try is refused at once, with a kind
// no rule of it retries, waited nothing: the answer still tells the caller to retry.
func TestRetryBudgetOnlyAStoppedRetrySaysWaited(t *testing.T) {
	for _, refuse := range []*core.VendorError{
		{Kind: core.ErrCircuitOpen, RetryAfter: 20 * time.Second, Message: "bobr: circuit open"},
		{Kind: core.ErrLimited, RetryAfter: time.Second, Message: "bobr: limited"},
	} {
		t.Run(string(refuse.Kind), func(t *testing.T) {
			snap, r := world([]core.RouteVendor{budgeted(3_000, core.ErrServer)})
			out := do(t, route.New(&gate{refuse: map[string]*core.VendorError{"v1": refuse}}), &fakeSend{}, snap, r)
			var vErr *core.VendorError
			if !errors.As(out.err, &vErr) || vErr.Kind != refuse.Kind || vErr.Waited {
				t.Fatalf("err %#v, want %s that does not say the budget ran out", out.err, refuse.Kind)
			}
		})
	}
}

// TestRetryBudgetRerunHoldsAStartedEntry: inside Rule, a later run of the engine cuts the first try of an entry whose
// budget an earlier run started to what is left of it, and skips the entry when no more than route.MinRetryLeft is
// left, so a vendor that hangs cannot stretch the call past retry_ms however many times a router inside runs it.
func TestRetryBudgetRerunHoldsAStartedEntry(t *testing.T) {
	cases := []struct {
		name     string
		entry    core.RouteVendor
		timeouts []int
		took     time.Duration
	}{
		// The first run spends the whole 120 s on two tries, so the second run tries nothing.
		{"a spent entry is skipped", func() core.RouteVendor {
			v := budgeted(120_000, core.ErrTimeout)
			v.TimeoutMS = 60_000
			return v
		}(), []int{60_000, 59_200}, 2 * time.Minute},
		// The first run's try times out, which no rule retries, after 90 s; the second run's is cut to the 30 s left.
		{"a started entry is cut", func() core.RouteVendor {
			v := budgeted(120_000, core.ErrServer)
			v.TimeoutMS = 90_000
			return v
		}(), []int{90_000, 30_000}, 2 * time.Minute},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			snap, r := world([]core.RouteVendor{c.entry})
			clock := &fakeClock{}
			var timeouts []int
			e := &route.Engine{Gate: &gate{}, Rand: func() float64 { return 0 }, Now: clock.Now,
				Sleep: func(_ context.Context, d time.Duration) error { clock.add(d); return nil }}
			err := route.Rule(rerun{inner: e}).Do(context.Background(), snap, r, core.RouteHints{}, hangs(clock, &timeouts), func(core.Attempt) {})
			var vErr *core.VendorError
			if !errors.As(err, &vErr) || vErr.Kind != core.ErrTimeout || !vErr.Waited {
				t.Fatalf("err %#v, want a timeout that says the budget ran out", err)
			}
			if took := clock.since(time.Time{}); !slices.Equal(timeouts, c.timeouts) || took != c.took {
				t.Fatalf("tries with timeout_ms %v took %v; want %v, %v", timeouts, took, c.timeouts, c.took)
			}
		})
	}
}

// TestRetryBudgetIsBoundedForTheCall: no retry of any entry starts once core.MaxRetryMS (240 s) passed since the call's
// first try, and a retry's timeout_ms is cut to end by then, so a route of several entries with retry_ms, or an entry
// stored with more than the bound, cannot hold a call with no deadline past a proxy's timeout with retries. A later
// tier's first try still runs with its own timeout_ms.
func TestRetryBudgetIsBoundedForTheCall(t *testing.T) {
	if core.MaxRetryMS != 240_000 {
		t.Fatalf("MaxRetryMS %d, want 240000", core.MaxRetryMS)
	}
	entry := func(vendor string, ms int) core.RouteVendor {
		v := budgeted(ms, core.ErrTimeout)
		v.Vendor, v.TimeoutMS = vendor, 60_000
		return v
	}
	cases := []struct {
		name     string
		tiers    [][]core.RouteVendor
		timeouts []int
		took     time.Duration
	}{
		// v1: 60 s, waits 0.8, 1.6 and 3.2 s between, the fourth try cut to the 54.4 s left; v2's first try, then no retry.
		{"two tiers of four minutes", [][]core.RouteVendor{{entry("v1", 240_000)}, {entry("v2", 240_000)}},
			[]int{60_000, 60_000, 60_000, 54_400, 60_000}, 5 * time.Minute},
		{"an entry stored with an hour", [][]core.RouteVendor{{entry("v1", 3_600_000)}},
			[]int{60_000, 60_000, 60_000, 54_400}, 4 * time.Minute},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			snap, r := world(c.tiers...)
			clock := &fakeClock{}
			var timeouts []int
			e := &route.Engine{Gate: &gate{}, Rand: func() float64 { return 0 }, Now: clock.Now,
				Sleep: func(_ context.Context, d time.Duration) error { clock.add(d); return nil }}
			err := route.Rule(e).Do(context.Background(), snap, r, core.RouteHints{}, hangs(clock, &timeouts), func(core.Attempt) {})
			var vErr *core.VendorError
			if !errors.As(err, &vErr) || vErr.Kind != core.ErrTimeout || !vErr.Waited {
				t.Fatalf("err %#v, want a timeout that says the budget ran out", err)
			}
			if took := clock.since(time.Time{}); !slices.Equal(timeouts, c.timeouts) || took != c.took {
				t.Fatalf("tries with timeout_ms %v took %v; want %v, %v", timeouts, took, c.timeouts, c.took)
			}
		})
	}
}
