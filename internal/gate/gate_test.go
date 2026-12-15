// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package gate_test

import (
	"context"
	"io"
	"log/slog"
	"math/rand/v2"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/gate"
)

type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *clock) Add(d time.Duration) { c.mu.Lock(); defer c.mu.Unlock(); c.now = c.now.Add(d) }
func newClock() *clock               { return &clock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)} }
func newGate(c *clock) *gate.Gate {
	return gate.New(c, slog.New(slog.NewTextHandler(io.Discard, nil)), gate.Options{})
}
func target(vendor string) core.Target {
	return core.Target{Project: "demo", Model: "small-1", Vendor: vendor}
}
func fail(k core.ErrorKind) *core.VendorError { return &core.VendorError{Kind: k} }

// limited returns tg with the route limits l.
func limited(tg core.Target, l core.Limits) core.Target {
	tg.Route.Limits = l
	return tg
}

// try allows t, ends it with err, and returns the refusal when there was one.
func try(t *testing.T, g *gate.Gate, tg core.Target, err *core.VendorError) *core.VendorError {
	t.Helper()
	done, refused := g.Allow(tg)
	if refused != nil {
		if done != nil {
			t.Fatal("a refusal came with a done")
		}
		return refused
	}
	done(core.Usage{}, err)
	return nil
}

// allow allows tg and fails the test when it is refused.
func allow(t *testing.T, g *gate.Gate, tg core.Target) func(core.Usage, *core.VendorError) {
	t.Helper()
	done, refused := g.Allow(tg)
	if refused != nil {
		t.Fatalf("refused: %v", refused)
	}
	return done
}

// wantRefused fails the test unless r is a refusal of kind k with RetryAfter after.
func wantRefused(t *testing.T, r *core.VendorError, k core.ErrorKind, after time.Duration) {
	t.Helper()
	if r == nil || r.Kind != k || r.RetryAfter != after {
		t.Fatalf("refusal = %+v, want %s with %v", r, k, after)
	}
}

// open fails tg five times with server_error, which opens its circuit.
func open(t *testing.T, g *gate.Gate, tg core.Target) {
	t.Helper()
	for i := 0; i < 5; i++ {
		if r := try(t, g, tg, fail(core.ErrServer)); r != nil {
			t.Fatalf("failure %d was refused: %v", i+1, r)
		}
	}
}

func TestCircuitOpensAfterFiveAndTriesOnce(t *testing.T) {
	c := newClock()
	g := newGate(c)
	a := target("fake-a")
	open(t, g, a)
	r := try(t, g, a, nil)
	if r == nil || r.Kind != core.ErrCircuitOpen || r.RetryAfter != 30*time.Second {
		t.Fatalf("sixth try: %+v, want circuit_open with 30s", r)
	}
	if r := try(t, g, target("fake-b"), nil); r != nil {
		t.Fatalf("another vendor was refused: %v", r)
	}
	c.Add(10 * time.Second)
	if r := try(t, g, a, nil); r == nil || r.RetryAfter != 20*time.Second {
		t.Fatalf("during the cool-down: %+v, want 20s left", r)
	}

	c.Add(20 * time.Second)
	done, refused := g.Allow(a) // the one trial
	if refused != nil {
		t.Fatalf("trial refused: %v", refused)
	}
	if _, r := g.Allow(a); r == nil || r.Kind != core.ErrCircuitOpen || r.RetryAfter != time.Second {
		t.Fatalf("a second try during the trial: %+v, want circuit_open with 1s", r)
	}
	done(core.Usage{}, nil)
	for i := 0; i < 3; i++ {
		if r := try(t, g, a, nil); r != nil {
			t.Fatalf("closed circuit refused: %v", r)
		}
	}
}

// TestRulesSayWhatTheGateDoes: what Rules tells is what the gate does, with its defaults and with set options.
// A circuit opens at the Failures-th failure in a row and not before, for CoolDown; a billing failure skips every
// model of the vendor for VendorCoolDown; a longer Retry-After opens a circuit for MaxOpen; and a timeout counts
// only once the try ran for SlowTimeout.
func TestRulesSayWhatTheGateDoes(t *testing.T) {
	for _, o := range []gate.Options{{}, {Threshold: 3, CoolDown: 2 * time.Second, VendorCoolDown: time.Minute}} {
		c := newClock()
		g := gate.New(c, nil, o)
		r := g.Rules()

		a := target("fake-a")
		for i := 0; i < r.Failures; i++ {
			if refused := try(t, g, a, fail(core.ErrServer)); refused != nil {
				t.Fatalf("%+v: failure %d of %d was refused: %v", o, i+1, r.Failures, refused)
			}
		}
		wantRefused(t, try(t, g, a, nil), core.ErrCircuitOpen, r.CoolDown)

		b1, b2 := target("fake-b"), target("fake-b")
		b2.Model = "large-1"
		if refused := try(t, g, b1, fail(core.ErrBilling)); refused != nil {
			t.Fatal(refused)
		}
		wantRefused(t, try(t, g, b2, nil), core.ErrCircuitOpen, r.VendorCoolDown)

		long := target("fake-c")
		if refused := try(t, g, long, &core.VendorError{Kind: core.ErrRateLimit, RetryAfter: r.MaxOpen + time.Hour}); refused != nil {
			t.Fatal(refused)
		}
		wantRefused(t, try(t, g, long, nil), core.ErrCircuitOpen, r.MaxOpen)

		slow := target("fake-c")
		slow.Model = "embed-1"
		for _, ran := range []time.Duration{r.SlowTimeout - time.Millisecond, r.SlowTimeout} {
			for i := 0; i < r.Failures; i++ {
				done := allow(t, g, slow)
				c.Add(ran)
				done(core.Usage{}, fail(core.ErrTimeout))
			}
			refused := try(t, g, slow, nil)
			if ran < r.SlowTimeout && refused != nil {
				t.Fatalf("%+v: timeouts after %v opened the circuit: %v", o, ran, refused)
			}
			if ran == r.SlowTimeout {
				wantRefused(t, refused, core.ErrCircuitOpen, r.CoolDown)
			}
		}
	}
}

// TestStaleSuccessKeepsTheCircuitOpen: a try that started before the circuit opened and succeeds after it
// opened does not close it.
func TestStaleSuccessKeepsTheCircuitOpen(t *testing.T) {
	c := newClock()
	g := newGate(c)
	a := target("fake-a")
	slow, refused := g.Allow(a)
	if refused != nil {
		t.Fatal(refused)
	}
	open(t, g, a)
	slow(core.Usage{}, nil)
	if r := try(t, g, a, nil); r == nil || r.Kind != core.ErrCircuitOpen {
		t.Fatalf("after a stale success: %+v, want circuit_open", r)
	}
}

// TestStaleFailureDoesNotCount: a try that started before the circuit opened and fails after it opened
// neither reopens the circuit nor counts toward the next opening.
func TestStaleFailureDoesNotCount(t *testing.T) {
	c := newClock()
	g := newGate(c)
	a := target("fake-a")
	slow := allow(t, g, a)
	open(t, g, a)
	c.Add(30 * time.Second)
	if r := try(t, g, a, nil); r != nil { // the trial closes the circuit
		t.Fatal(r)
	}
	slow(core.Usage{}, fail(core.ErrServer))
	for i := 0; i < 4; i++ {
		if r := try(t, g, a, fail(core.ErrServer)); r != nil {
			t.Fatalf("failure %d was refused: the stale failure counted: %v", i+1, r)
		}
	}
	if r := try(t, g, a, nil); r != nil {
		t.Fatalf("after four failures: %v", r)
	}
}

// TestStaleTryGivesBackItsSlot: a try that started before the circuit opened gives back its concurrency
// slot when it ends, though its result no longer counts.
func TestStaleTryGivesBackItsSlot(t *testing.T) {
	c := newClock()
	g := newGate(c)
	a := target("fake-a")
	one := limited(a, core.Limits{Concurrency: 1})
	slow := allow(t, g, one)
	open(t, g, a) // with no limit set, these tries do not wait for the slot slow holds
	c.Add(30 * time.Second)
	if r := try(t, g, a, nil); r != nil { // the trial closes the circuit
		t.Fatal(r)
	}
	slow(core.Usage{}, fail(core.ErrServer))
	if r := try(t, g, one, nil); r != nil {
		t.Fatalf("after the stale try ended: %v, want its slot back", r)
	}
}

// TestStaleBillingOpensTheVendorCircuit: a billing failure skips every model of the vendor even when it
// ends a try that started before the route circuit opened: the account failed, whatever the generation.
func TestStaleBillingOpensTheVendorCircuit(t *testing.T) {
	c := newClock()
	g := newGate(c)
	a, a2 := target("fake-a"), target("fake-a")
	a2.Model = "small-2"
	slow := allow(t, g, a)
	open(t, g, a)
	slow(core.Usage{}, fail(core.ErrBilling))
	wantRefused(t, try(t, g, a2, nil), core.ErrCircuitOpen, 5*time.Minute)
}

// TestVendorCircuit: a billing failure on one model skips every model of that vendor for 5 minutes.
func TestVendorCircuit(t *testing.T) {
	c := newClock()
	g := newGate(c)
	a1, a2 := target("fake-a"), target("fake-a")
	a2.Model = "small-2"
	if r := try(t, g, a1, fail(core.ErrBilling)); r != nil {
		t.Fatal(r)
	}
	if r := try(t, g, a2, nil); r == nil || r.Kind != core.ErrCircuitOpen || r.RetryAfter != 5*time.Minute {
		t.Fatalf("another model of the vendor: %+v, want circuit_open with 5m", r)
	}
	if r := try(t, g, target("fake-b"), nil); r != nil {
		t.Fatalf("another vendor was refused: %v", r)
	}
	c.Add(5 * time.Minute)
	if r := try(t, g, a2, nil); r != nil {
		t.Fatalf("after the vendor cool-down: %v", r)
	}
}

// TestRefusalSaysWhichCircuit: the account circuit's refusal, which an auth or billing answer opened, is marked
// Account; the route circuit's, which server errors opened, is not.
func TestRefusalSaysWhichCircuit(t *testing.T) {
	c := newClock()
	g := newGate(c)
	open(t, g, target("fake-a"))
	if r := try(t, g, target("fake-a"), nil); r == nil || r.Kind != core.ErrCircuitOpen || r.Account {
		t.Fatalf("route circuit: %+v, want circuit_open without Account", r)
	}
	for _, k := range []core.ErrorKind{core.ErrAuth, core.ErrBilling} {
		b := target("fake-" + string(k))
		if r := try(t, g, b, fail(k)); r != nil {
			t.Fatal(r)
		}
		if r := try(t, g, b, nil); r == nil || r.Kind != core.ErrCircuitOpen || !r.Account {
			t.Fatalf("account circuit after %s: %+v, want circuit_open with Account", k, r)
		}
	}
}

// TestVendorCircuitHasNoTrial: when the vendor circuit ends every try passes, and the next billing or auth
// failure opens it again; the failure also counts toward the route state's own circuit.
func TestVendorCircuitHasNoTrial(t *testing.T) {
	c := newClock()
	g := newGate(c)
	a := target("fake-a")
	if r := try(t, g, a, fail(core.ErrBilling)); r != nil {
		t.Fatal(r)
	}
	c.Add(5 * time.Minute)
	first, second := allow(t, g, a), allow(t, g, a) // no trial: both pass
	first(core.Usage{}, fail(core.ErrAuth))
	second(core.Usage{}, nil)
	wantRefused(t, try(t, g, a, nil), core.ErrCircuitOpen, 5*time.Minute)

	// After four server errors, an auth failure is the fifth counted failure: the route circuit opens too,
	// so once the vendor circuit ends its next try is a trial.
	b := target("fake-b")
	for i := 0; i < 4; i++ {
		if r := try(t, g, b, fail(core.ErrServer)); r != nil {
			t.Fatal(r)
		}
	}
	if r := try(t, g, b, fail(core.ErrAuth)); r != nil {
		t.Fatal(r)
	}
	c.Add(5 * time.Minute)
	trial := allow(t, g, b)
	wantRefused(t, try(t, g, b, nil), core.ErrCircuitOpen, time.Second)
	trial(core.Usage{}, nil)
	if r := try(t, g, b, nil); r != nil {
		t.Fatalf("after the trial's success: %v", r)
	}
}

func TestFailedTrialReopens(t *testing.T) {
	c := newClock()
	g := newGate(c)
	a := target("fake-a")
	open(t, g, a)
	c.Add(30 * time.Second)
	if r := try(t, g, a, fail(core.ErrServer)); r != nil {
		t.Fatalf("trial refused: %v", r)
	}
	wantRefused(t, try(t, g, a, nil), core.ErrCircuitOpen, 30*time.Second)
	c.Add(30 * time.Second)
	if r := try(t, g, a, nil); r != nil {
		t.Fatalf("second trial refused: %v", r)
	}
}

func TestNeutralTrialFreesTheSlot(t *testing.T) {
	c := newClock()
	g := newGate(c)
	a := target("fake-a")
	open(t, g, a)
	c.Add(30 * time.Second)
	if r := try(t, g, a, fail(core.ErrBadRequest)); r != nil {
		t.Fatalf("trial refused: %v", r)
	}
	trial := allow(t, g, a) // the next try is the new trial
	wantRefused(t, try(t, g, a, nil), core.ErrCircuitOpen, time.Second)
	trial(core.Usage{}, nil)
	if r := try(t, g, a, nil); r != nil {
		t.Fatalf("after the trial's success: %v", r)
	}
}

// TestNotSentDoesNotCount: an adapter's refusal made before anything was sent never counts toward the circuit,
// whatever its kind, and ends a trial as neutral.
func TestNotSentDoesNotCount(t *testing.T) {
	c := newClock()
	g := newGate(c)
	a := target("fake-a")
	for _, k := range []core.ErrorKind{core.ErrUnavailable, core.ErrServer} {
		for i := 0; i < 10; i++ {
			if r := try(t, g, a, &core.VendorError{Kind: k, NotSent: true}); r != nil {
				t.Fatalf("%s refusal %d: refused %v", k, i+1, r)
			}
		}
	}
	if r := try(t, g, a, nil); r != nil {
		t.Fatalf("after the refusals: %v", r)
	}

	open(t, g, a)
	c.Add(30 * time.Second)
	if r := try(t, g, a, &core.VendorError{Kind: core.ErrUnavailable, NotSent: true}); r != nil {
		t.Fatalf("trial refused: %v", r)
	}
	if r := try(t, g, a, nil); r != nil { // the next try is the new trial, and its success closes the circuit
		t.Fatalf("the trial after a refusal: %v", r)
	}
	if r := try(t, g, a, nil); r != nil {
		t.Fatalf("after the trial's success: %v", r)
	}
}

// TestDeclinedDoesNotCount: a vendor's answer that it does not take a field the caller set (VendorError.Declined)
// never counts toward the circuit, though it was sent and its kind is unavailable: ten in a row leave it closed.
func TestDeclinedDoesNotCount(t *testing.T) {
	g := newGate(newClock())
	a := target("fake-a")
	for i := 0; i < 10; i++ {
		if r := try(t, g, a, &core.VendorError{Kind: core.ErrUnavailable, HTTPStatus: 400, Declined: "aspect_ratio"}); r != nil {
			t.Fatalf("declined answer %d: refused %v", i+1, r)
		}
	}
	if r := try(t, g, a, nil); r != nil {
		t.Fatalf("after the declined answers: %v", r)
	}
	for i := 0; i < 5; i++ { // the same answer without Declined counts
		_ = try(t, g, a, &core.VendorError{Kind: core.ErrUnavailable, HTTPStatus: 400})
	}
	if r := try(t, g, a, nil); r == nil || r.Kind != core.ErrCircuitOpen {
		t.Fatalf("after five unavailable answers: %v, want circuit_open", r)
	}
}

// TestReserveCutDoesNotCount: a slow try the route's reserve_ms cut short (VendorError.Reserve) never counts toward
// the circuit, however long it ran: the caller's deadline ended it, not the vendor. The same timeout without the
// flag counts.
func TestReserveCutDoesNotCount(t *testing.T) {
	c := newClock()
	g := newGate(c)
	a := target("fake-a")
	for i := 0; i < 10; i++ {
		done := allow(t, g, a)
		c.Add(7 * time.Second)
		done(core.Usage{}, &core.VendorError{Kind: core.ErrTimeout, Reserve: true})
	}
	if r := try(t, g, a, nil); r != nil {
		t.Fatalf("after the reserve cuts: %v", r)
	}
	for i := 0; i < 5; i++ {
		done := allow(t, g, a)
		c.Add(7 * time.Second)
		done(core.Usage{}, &core.VendorError{Kind: core.ErrTimeout})
	}
	if r := try(t, g, a, nil); r == nil || r.Kind != core.ErrCircuitOpen {
		t.Fatalf("after five slow timeouts: %v", r)
	}
}

func TestRateLimitTrip(t *testing.T) {
	c := newClock()
	g := newGate(c)
	a := target("fake-a")
	if r := try(t, g, a, &core.VendorError{Kind: core.ErrRateLimit, RetryAfter: 10 * time.Second}); r != nil {
		t.Fatal(r)
	}
	wantRefused(t, try(t, g, a, nil), core.ErrCircuitOpen, 10*time.Second)
	c.Add(10 * time.Second)
	if r := try(t, g, a, nil); r != nil {
		t.Fatalf("trial refused: %v", r)
	}

	// A rate_limit with no Retry-After only counts.
	b := target("fake-b")
	for i := 0; i < 4; i++ {
		if r := try(t, g, b, fail(core.ErrRateLimit)); r != nil {
			t.Fatalf("rate_limit %d opened the circuit: %v", i+1, r)
		}
	}
	if r := try(t, g, b, fail(core.ErrRateLimit)); r != nil {
		t.Fatal(r)
	}
	wantRefused(t, try(t, g, b, nil), core.ErrCircuitOpen, 30*time.Second)

	// A wait of 2 hours opens it for 1 hour.
	d := target("fake-d")
	if r := try(t, g, d, &core.VendorError{Kind: core.ErrRateLimit, RetryAfter: 2 * time.Hour}); r != nil {
		t.Fatal(r)
	}
	wantRefused(t, try(t, g, d, nil), core.ErrCircuitOpen, time.Hour)

	// A failed trial reopens it for the 429's wait.
	c.Add(time.Hour)
	if r := try(t, g, d, &core.VendorError{Kind: core.ErrRateLimit, RetryAfter: 7 * time.Second}); r != nil {
		t.Fatal(r)
	}
	wantRefused(t, try(t, g, d, nil), core.ErrCircuitOpen, 7*time.Second)
}

func TestKinds(t *testing.T) {
	c := newClock()
	g := newGate(c)

	// A neutral kind neither counts nor resets.
	a := target("fake-a")
	for _, err := range []*core.VendorError{fail(core.ErrServer), fail(core.ErrServer), fail(core.ErrServer),
		{Kind: core.ErrBadRequest, HTTPStatus: 0}, fail(core.ErrServer)} {
		if r := try(t, g, a, err); r != nil {
			t.Fatal(r)
		}
	}
	if r := try(t, g, a, fail(core.ErrTimeout)); r != nil { // a short timeout: neutral
		t.Fatal(r)
	}
	if r := try(t, g, a, fail(core.ErrEmptyOutput)); r != nil {
		t.Fatalf("four counted failures opened the circuit: %v", r)
	}
	if r := try(t, g, a, nil); r == nil || r.Kind != core.ErrCircuitOpen {
		t.Fatalf("after the fifth counted failure: %+v", r)
	}

	// A success resets the count.
	b := target("fake-b")
	for _, err := range []*core.VendorError{fail(core.ErrServer), fail(core.ErrServer), fail(core.ErrServer), fail(core.ErrServer), nil,
		fail(core.ErrBadOutput), fail(core.ErrBadOutput), fail(core.ErrBadOutput), fail(core.ErrBadOutput)} {
		if r := try(t, g, b, err); r != nil {
			t.Fatal(r)
		}
	}
	if r := try(t, g, b, nil); r != nil {
		t.Fatalf("four, a success, four: %v", r)
	}

	// The request's own failures never open it.
	for _, k := range []core.ErrorKind{core.ErrContextLength, core.ErrRefused, core.ErrCanceled, core.ErrBadRequest} {
		tg := target("fake-" + string(k))
		for i := 0; i < 6; i++ {
			if r := try(t, g, tg, fail(k)); r != nil {
				t.Fatalf("%s %d: %v", k, i+1, r)
			}
		}
	}

	// unavailable counts.
	u := target("fake-u")
	for i := 0; i < 5; i++ {
		if r := try(t, g, u, fail(core.ErrUnavailable)); r != nil {
			t.Fatal(r)
		}
	}
	if r := try(t, g, u, nil); r == nil || r.Kind != core.ErrCircuitOpen {
		t.Fatalf("after five unavailable: %+v", r)
	}

	for _, k := range []core.ErrorKind{core.ErrRateLimit, core.ErrServer, core.ErrTimeout, core.ErrEmptyOutput, core.ErrBadOutput,
		core.ErrAuth, core.ErrBilling, core.ErrUnavailable} {
		if !gate.Counts(k) {
			t.Errorf("Counts(%s) = false", k)
		}
	}
	for _, k := range []core.ErrorKind{core.ErrBadRequest, core.ErrRefused, core.ErrCanceled, core.ErrContextLength,
		core.ErrCircuitOpen, core.ErrLimited, ""} {
		if gate.Counts(k) {
			t.Errorf("Counts(%q) = true", k)
		}
	}
}

func TestTimeoutRule(t *testing.T) {
	c := newClock()
	g := newGate(c)

	// timeouts that end at once are the caller's short deadline.
	a := target("fake-a")
	for i := 0; i < 6; i++ {
		if r := try(t, g, a, fail(core.ErrTimeout)); r != nil {
			t.Fatalf("timeout %d: %v", i+1, r)
		}
	}
	if r := try(t, g, a, nil); r != nil {
		t.Fatalf("after six short timeouts: %v", r)
	}

	// timeouts after a run of 5 s say the vendor is slow.
	slowly := func(tg core.Target, ran time.Duration) {
		t.Helper()
		for i := 0; i < 5; i++ {
			done := allow(t, g, tg)
			c.Add(ran)
			done(core.Usage{}, fail(core.ErrTimeout))
		}
		if r := try(t, g, tg, nil); r == nil || r.Kind != core.ErrCircuitOpen {
			t.Fatalf("after five timeouts of %v: %+v", ran, r)
		}
	}
	slowly(target("fake-b"), 5*time.Second)

	// Just under 5 s does not count.
	d := target("fake-d")
	for i := 0; i < 5; i++ {
		done := allow(t, g, d)
		c.Add(5*time.Second - time.Millisecond)
		done(core.Usage{}, fail(core.ErrTimeout))
	}
	if r := try(t, g, d, nil); r != nil {
		t.Fatalf("after five timeouts under 5s: %v", r)
	}

	// A route timeout_ms shorter than 5 s is enough.
	e := target("fake-e")
	e.Route.TimeoutMS = 200
	slowly(e, 200*time.Millisecond)

	// A route timeout_ms longer than 5 s still counts at 5 s.
	f := target("fake-f")
	f.Route.TimeoutMS = 60000
	slowly(f, 5*time.Second)

	// So does one too big for a time.Duration in nanoseconds: 18446744073710 ms times time.Millisecond wraps
	// to about 0.45 ms, and must not make every fast timeout count. An int holds it only on 64-bit targets.
	if strconv.IntSize == 64 {
		huge := int64(18446744073710)
		h := target("fake-h")
		h.Route.TimeoutMS = int(huge)
		for i := 0; i < 5; i++ {
			done := allow(t, g, h)
			c.Add(time.Millisecond)
			done(core.Usage{}, fail(core.ErrTimeout))
		}
		if r := try(t, g, h, nil); r != nil {
			t.Fatalf("after five 1 ms timeouts with a huge timeout_ms: %v", r)
		}
		slowly(h, 5*time.Second)
	}
}

// A stream that its route vendor's first_token_ms cut (VendorError.FirstToken) counts once it ran for that bound,
// shorter than 5 s: a vendor that takes requests and never streams opens the circuit. Another timeout on the same
// entry, such as a call that is not streamed and met the caller's deadline, still needs 5 s or the entry's timeout_ms.
func TestFirstTokenTimeoutRule(t *testing.T) {
	c := newClock()
	g := newGate(c)
	cut := func(tg core.Target, ran time.Duration, err func() *core.VendorError) {
		t.Helper()
		for i := 0; i < 5; i++ {
			done := allow(t, g, tg)
			c.Add(ran)
			done(core.Usage{}, err())
		}
	}
	firstToken := func() *core.VendorError { return &core.VendorError{Kind: core.ErrTimeout, FirstToken: true} }

	a := target("fake-a")
	a.Route.FirstTokenMS = 200
	cut(a, 200*time.Millisecond, func() *core.VendorError { return fail(core.ErrTimeout) })
	if r := try(t, g, a, nil); r != nil {
		t.Fatalf("after five 200 ms timeouts that first_token_ms did not cut: %v", r)
	}
	cut(a, 199*time.Millisecond, firstToken)
	if r := try(t, g, a, nil); r != nil {
		t.Fatalf("after five first_token_ms cuts under 200 ms: %v", r)
	}
	cut(a, 200*time.Millisecond, firstToken)
	if r := try(t, g, a, nil); r == nil || r.Kind != core.ErrCircuitOpen {
		t.Fatalf("after five first_token_ms cuts of 200 ms: %+v", r)
	}

	// A first_token_ms of 5 s or more counts at 5 s, as timeout_ms does.
	b := target("fake-b")
	b.Route.FirstTokenMS = 60000
	cut(b, 5*time.Second, firstToken)
	if r := try(t, g, b, nil); r == nil || r.Kind != core.ErrCircuitOpen {
		t.Fatalf("after five first_token_ms cuts of 5 s: %+v", r)
	}
}

// A stream that its route vendor's first_answer_ms cut (VendorError.FirstAnswer) never counts at that bound: a model
// that reasons without streaming it sends nothing until its answer, so a cut with no output says the vendor is slow
// to answer, not down. It counts as a plain timeout does, once the try ran for 5 s, or for its timeout_ms when that
// is shorter. One it cut while the vendor streamed reasoning (VendorError.Thinking) never counts, however long it
// ran: the vendor is working.
func TestFirstAnswerTimeoutRule(t *testing.T) {
	c := newClock()
	g := newGate(c)
	cut := func(tg core.Target, ran time.Duration, err *core.VendorError) {
		t.Helper()
		for i := 0; i < 5; i++ {
			done := allow(t, g, tg)
			c.Add(ran)
			e := *err
			done(core.Usage{}, &e)
		}
	}
	silent := &core.VendorError{Kind: core.ErrTimeout, FirstAnswer: true}
	thinking := &core.VendorError{Kind: core.ErrTimeout, FirstAnswer: true, Thinking: true}

	// A reasoning model at first_answer_ms 3000 that streams no reasoning: five cuts of 3 s leave the circuit closed,
	// so every call, a call that is not streamed too, still tries the vendor.
	a := target("fake-a")
	a.Route.FirstTokenMS, a.Route.FirstAnswerMS = 100, 3000
	cut(a, 3*time.Second, silent)
	if r := try(t, g, a, nil); r != nil {
		t.Fatalf("after five first_answer_ms cuts of 3 s with no output: %v", r)
	}
	cut(a, 3*time.Second, thinking)
	if r := try(t, g, a, nil); r != nil {
		t.Fatalf("after five first_answer_ms cuts of 3 s of reasoning: %v", r)
	}
	// From 5 s, a silent cut counts as any timeout does.
	cut(a, 5*time.Second, silent)
	if r := try(t, g, a, nil); r == nil || r.Kind != core.ErrCircuitOpen {
		t.Fatalf("after five first_answer_ms cuts of 5 s with no output: %+v", r)
	}

	// A timeout_ms under 5 s is the floor instead: a silent cut counts once the try ran for it.
	b := target("fake-b")
	b.Route.FirstAnswerMS, b.Route.TimeoutMS = 3000, 4000
	cut(b, 3*time.Second, silent)
	if r := try(t, g, b, nil); r != nil {
		t.Fatalf("after five first_answer_ms cuts of 3 s under timeout_ms 4000: %v", r)
	}
	cut(b, 4*time.Second, silent)
	if r := try(t, g, b, nil); r == nil || r.Kind != core.ErrCircuitOpen {
		t.Fatalf("after five first_answer_ms cuts that ran for timeout_ms 4000: %+v", r)
	}

	// A cut after reasoning never counts, however long the try ran.
	d := target("fake-d")
	d.Route.FirstAnswerMS = 60000
	cut(d, time.Minute, thinking)
	if r := try(t, g, d, nil); r != nil {
		t.Fatalf("after five first_answer_ms cuts of a minute of reasoning: %v", r)
	}
	cut(d, 5*time.Second, silent)
	if r := try(t, g, d, nil); r == nil || r.Kind != core.ErrCircuitOpen {
		t.Fatalf("after five first_answer_ms cuts of 5 s with no output: %+v", r)
	}
}

func TestVendorCircuitWait(t *testing.T) {
	c := newClock()
	g := newGate(c)
	a1, a2 := target("fake-a"), target("fake-a")
	a2.Model = "small-2"
	if r := try(t, g, a1, &core.VendorError{Kind: core.ErrAuth, RetryAfter: 10 * time.Minute}); r != nil {
		t.Fatal(r)
	}
	wantRefused(t, try(t, g, a2, nil), core.ErrCircuitOpen, 10*time.Minute)
	c.Add(5 * time.Minute)
	wantRefused(t, try(t, g, a2, nil), core.ErrCircuitOpen, 5*time.Minute)
	c.Add(5 * time.Minute)
	if r := try(t, g, a2, nil); r != nil {
		t.Fatalf("after 10 minutes: %v", r)
	}

	// A wait above one hour is cut to one hour.
	b := target("fake-b")
	if r := try(t, g, b, &core.VendorError{Kind: core.ErrBilling, RetryAfter: 3 * time.Hour}); r != nil {
		t.Fatal(r)
	}
	wantRefused(t, try(t, g, b, nil), core.ErrCircuitOpen, time.Hour)
}

func TestConcurrency(t *testing.T) {
	g := newGate(newClock())
	a := limited(target("fake-a"), core.Limits{Concurrency: 2})
	first := allow(t, g, a)
	allow(t, g, a)
	wantRefused(t, try(t, g, a, nil), core.ErrLimited, time.Second)
	first(core.Usage{}, nil)
	allow(t, g, a)
	wantRefused(t, try(t, g, a, nil), core.ErrLimited, time.Second)
}

func TestRPM(t *testing.T) {
	c := newClock()
	g := newGate(c)
	a := limited(target("fake-a"), core.Limits{RPM: 2})
	for i := 0; i < 2; i++ {
		if r := try(t, g, a, nil); r != nil {
			t.Fatalf("try %d: %v", i+1, r)
		}
	}
	wantRefused(t, try(t, g, a, nil), core.ErrLimited, 30*time.Second)
	c.Add(30 * time.Second)
	if r := try(t, g, a, nil); r != nil {
		t.Fatalf("after 30s: %v", r)
	}
	wantRefused(t, try(t, g, a, nil), core.ErrLimited, 30*time.Second)

	b := limited(target("fake-b"), core.Limits{RPM: 1})
	if r := try(t, g, b, nil); r != nil {
		t.Fatal(r)
	}
	wantRefused(t, try(t, g, b, nil), core.ErrLimited, time.Minute)
}

// TestRPMEntryRateGivesBack: a try its rate limit at entry refused (EntryRate) sent nothing and gives its rpm token
// back, so the next try still finds it. Any other try keeps it spent, one an adapter refused before sending (NotSent)
// included, as before rate limits at entry.
func TestRPMEntryRateGivesBack(t *testing.T) {
	c := newClock()
	g := newGate(c)
	a := limited(target("fake-a"), core.Limits{RPM: 2})
	for i, err := range []*core.VendorError{
		{Kind: core.ErrLimited, NotSent: true, EntryRate: true},
		{Kind: core.ErrLimited, NotSent: true, EntryRate: true},
		{Kind: core.ErrUnavailable, NotSent: true},
	} {
		if r := try(t, g, a, err); r != nil {
			t.Fatalf("try %d: %v", i+1, r)
		}
	}
	if r := try(t, g, a, fail(core.ErrServer)); r != nil {
		t.Fatalf("after the refusals: %v", r)
	}
	wantRefused(t, try(t, g, a, nil), core.ErrLimited, time.Minute/2)
}

func TestTPM(t *testing.T) {
	c := newClock()
	g := newGate(c)
	a := limited(target("fake-a"), core.Limits{TPM: 1000})
	done := allow(t, g, a)
	done(core.Usage{InputTokens: 600, CacheReadTokens: 200, CacheWriteLongTokens: 100, OutputTokens: 200}, nil)
	_, r := g.Allow(a)
	if r == nil || r.Kind != core.ErrLimited {
		t.Fatalf("after 1,100 tokens: %+v, want limited", r)
	}
	if want := 6060 * time.Millisecond; r.RetryAfter < want-10*time.Millisecond || r.RetryAfter > want+10*time.Millisecond {
		t.Fatalf("RetryAfter = %v, want about %v", r.RetryAfter, want)
	}
	c.Add(7 * time.Second)
	if r := try(t, g, a, nil); r != nil {
		t.Fatalf("after 7s: %v", r)
	}

	// Every token class counts, and a failed try's tokens count too.
	b := limited(target("fake-b"), core.Limits{TPM: 600})
	done = allow(t, g, b)
	done(core.Usage{InputTokens: 100, CacheReadTokens: 100, CacheWriteTokens: 100, CacheWriteLongTokens: 100, ReasoningTokens: 100,
		OutputTokens: 100}, fail(core.ErrBadOutput))
	wantRefused(t, try(t, g, b, nil), core.ErrLimited, 100*time.Millisecond)
}

// TestTPMDebtHasAFloor: a vendor that reports absurd usage puts the route at most one hour in debt.
func TestTPMDebtHasAFloor(t *testing.T) {
	c := newClock()
	g := newGate(c)
	a := limited(target("fake-a"), core.Limits{TPM: 1000})
	done := allow(t, g, a)
	done(core.Usage{OutputTokens: 1e12}, nil)
	_, r := g.Allow(a)
	if r == nil || r.Kind != core.ErrLimited || r.RetryAfter <= 0 || r.RetryAfter > 61*time.Minute {
		t.Fatalf("after 1e12 tokens: %+v, want limited for at most 61 minutes", r)
	}
	c.Add(61 * time.Minute)
	if r := try(t, g, a, nil); r != nil {
		t.Fatalf("after 61 minutes: %v", r)
	}
}

// TestTPMDebtFloorFollowsTheLimit: debt run up under a high limit is cut to one hour at a limit lowered after.
func TestTPMDebtFloorFollowsTheLimit(t *testing.T) {
	c := newClock()
	g := newGate(c)
	a := target("fake-a")
	done := allow(t, g, limited(a, core.Limits{TPM: 1_000_000}))
	done(core.Usage{OutputTokens: 1e12}, nil)
	low := limited(a, core.Limits{TPM: 1})
	_, r := g.Allow(low)
	if r == nil || r.Kind != core.ErrLimited || r.RetryAfter <= 0 || r.RetryAfter > 61*time.Minute {
		t.Fatalf("at the lowered limit: %+v, want limited for at most 61 minutes", r)
	}
	c.Add(61 * time.Minute)
	if r := try(t, g, low, nil); r != nil {
		t.Fatalf("after 61 minutes: %v", r)
	}
}

func TestLimitChangeKeepsItsCounts(t *testing.T) {
	c := newClock()
	g := newGate(c)

	a := target("fake-a")
	allow(t, g, limited(a, core.Limits{Concurrency: 2}))
	allow(t, g, limited(a, core.Limits{Concurrency: 2}))
	allow(t, g, limited(a, core.Limits{Concurrency: 3}))
	wantRefused(t, try(t, g, limited(a, core.Limits{Concurrency: 3}), nil), core.ErrLimited, time.Second)

	b := target("fake-b")
	for i := 0; i < 2; i++ {
		if r := try(t, g, limited(b, core.Limits{RPM: 2}), nil); r != nil {
			t.Fatal(r)
		}
	}
	wantRefused(t, try(t, g, limited(b, core.Limits{RPM: 4}), nil), core.ErrLimited, 15*time.Second)

	d := target("fake-d")
	if r := try(t, g, limited(d, core.Limits{RPM: 1}), nil); r != nil {
		t.Fatal(r)
	}
	if r := try(t, g, limited(d, core.Limits{}), nil); r != nil {
		t.Fatalf("with the limit removed: %v", r)
	}

	// A lowered limit cuts the tokens the bucket holds to its new size.
	e := target("fake-e")
	if r := try(t, g, limited(e, core.Limits{RPM: 10}), nil); r != nil {
		t.Fatal(r)
	}
	if r := try(t, g, limited(e, core.Limits{RPM: 1}), nil); r != nil {
		t.Fatal(r)
	}
	wantRefused(t, try(t, g, limited(e, core.Limits{RPM: 1}), nil), core.ErrLimited, time.Minute)
}

func TestRefusalUsesNothingUp(t *testing.T) {
	g := newGate(newClock())
	a := limited(target("fake-a"), core.Limits{Concurrency: 1, RPM: 2})
	first := allow(t, g, a)
	wantRefused(t, try(t, g, a, nil), core.ErrLimited, time.Second)
	first(core.Usage{}, nil)
	third := allow(t, g, a)
	third(core.Usage{}, nil)
	wantRefused(t, try(t, g, a, nil), core.ErrLimited, 30*time.Second)
}

func TestCircuitIsCheckedFirst(t *testing.T) {
	c := newClock()
	g := newGate(c)
	a := target("fake-a")
	open(t, g, a)
	one := limited(a, core.Limits{RPM: 1})
	wantRefused(t, try(t, g, one, nil), core.ErrCircuitOpen, 30*time.Second)
	c.Add(30 * time.Second)
	if r := try(t, g, one, nil); r != nil {
		t.Fatalf("trial refused: %v", r)
	}
	wantRefused(t, try(t, g, one, nil), core.ErrLimited, time.Minute)
}

func TestDoneRunsOnce(t *testing.T) {
	g := newGate(newClock())
	a := limited(target("fake-a"), core.Limits{Concurrency: 1})
	done := allow(t, g, a)
	done(core.Usage{}, nil)
	done(core.Usage{}, nil)
	allow(t, g, a)
	wantRefused(t, try(t, g, a, nil), core.ErrLimited, time.Second)

	// A second done with a failure does not count it either.
	b := target("fake-b")
	for i := 0; i < 3; i++ {
		done := allow(t, g, b)
		done(core.Usage{}, fail(core.ErrServer))
		done(core.Usage{}, fail(core.ErrServer))
	}
	if r := try(t, g, b, nil); r != nil {
		t.Fatalf("three failures, each done twice: %v", r)
	}
}

func TestSeparateKeys(t *testing.T) {
	g := newGate(newClock())
	a := target("fake-a")
	open(t, g, a)
	other := a
	other.Project = "other"
	small2 := a
	small2.Model = "small-2"
	for _, tg := range []core.Target{other, small2, target("fake-b")} {
		if r := try(t, g, tg, nil); r != nil {
			t.Fatalf("%+v was refused: %v", tg, r)
		}
	}
	wantRefused(t, try(t, g, a, nil), core.ErrCircuitOpen, 30*time.Second)

	// The vendor circuit is per project too.
	if r := try(t, g, small2, fail(core.ErrBilling)); r != nil {
		t.Fatal(r)
	}
	if r := try(t, g, other, nil); r != nil {
		t.Fatalf("a billing failure in demo refused project other: %v", r)
	}
	wantRefused(t, try(t, g, target("fake-a"), nil), core.ErrCircuitOpen, 5*time.Minute)
}

func TestManyAtOnce(t *testing.T) {
	g := newGate(newClock())
	a := limited(target("fake-a"), core.Limits{Concurrency: 5})
	start := make(chan struct{})
	var (
		mu    sync.Mutex
		dones []func(core.Usage, *core.VendorError)
		wg    sync.WaitGroup
	)
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if done, refused := g.Allow(a); refused == nil {
				mu.Lock()
				dones = append(dones, done)
				mu.Unlock()
			}
		}()
	}
	close(start)
	wg.Wait()
	if len(dones) != 5 {
		t.Fatalf("%d allowed at once, want 5", len(dones))
	}
	for _, done := range dones {
		done(core.Usage{}, nil)
	}
	allow(t, g, a)
}

func TestRace(t *testing.T) {
	c := newClock()
	g := newGate(c)
	targets := []core.Target{
		limited(target("fake-a"), core.Limits{Concurrency: 3, RPM: 600, TPM: 100000}),
		target("fake-b"),
	}
	kinds := []core.ErrorKind{"", core.ErrServer, core.ErrRateLimit, core.ErrTimeout, core.ErrBadRequest, core.ErrBilling}
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(seed uint64) {
			defer wg.Done()
			r := rand.New(rand.NewPCG(seed, 1))
			for j := 0; j < 200; j++ {
				done, refused := g.Allow(targets[r.IntN(len(targets))])
				if refused != nil {
					c.Add(time.Second)
					continue
				}
				var err *core.VendorError
				if k := kinds[r.IntN(len(kinds))]; k != "" {
					err = &core.VendorError{Kind: k, RetryAfter: time.Duration(r.IntN(3)) * time.Second}
				}
				done(core.Usage{InputTokens: 10, OutputTokens: 10}, err)
			}
		}(uint64(i))
	}
	wg.Wait()
}

// record is a slog.Handler that keeps each line as "LEVEL message key=value ...", and first runs probe when
// it is set.
type record struct {
	mu    sync.Mutex
	lines []string
	probe func()
}

func (h *record) Enabled(context.Context, slog.Level) bool { return true }
func (h *record) WithAttrs([]slog.Attr) slog.Handler       { return h }
func (h *record) WithGroup(string) slog.Handler            { return h }
func (h *record) Handle(_ context.Context, r slog.Record) error {
	if h.probe != nil {
		h.probe()
	}
	l := r.Level.String() + " " + r.Message
	r.Attrs(func(a slog.Attr) bool { l += " " + a.String(); return true })
	h.mu.Lock()
	defer h.mu.Unlock()
	h.lines = append(h.lines, l)
	return nil
}

func (h *record) got() []string { h.mu.Lock(); defer h.mu.Unlock(); return slices.Clone(h.lines) }

// TestLogLines: each circuit change logs one line that says what changed, with the key id on a tenant key.
func TestLogLines(t *testing.T) {
	c := newClock()
	h := &record{}
	g := gate.New(c, slog.New(h), gate.Options{})
	a := target("fake-a")
	open(t, g, a)
	c.Add(30 * time.Second)
	if r := try(t, g, a, nil); r != nil {
		t.Fatal(r)
	}
	b := onKey(target("fake-b"), "tk_1")
	if r := try(t, g, b, fail(core.ErrAuth)); r != nil {
		t.Fatal(r)
	}
	g.CloseVendor("demo", "fake-b", "tk_1")
	want := []string{
		"WARN circuit open project=demo model=small-1 vendor=fake-a kind=server_error cool_down=30s",
		"INFO circuit closed project=demo model=small-1 vendor=fake-a",
		"WARN vendor circuit open project=demo vendor=fake-b kind=auth cool_down=5m0s key_id=tk_1",
		"INFO vendor circuit closed project=demo vendor=fake-b key_id=tk_1",
	}
	if got := h.got(); !slices.Equal(got, want) {
		t.Fatalf("log lines:\n%q\nwant\n%q", got, want)
	}
}

// TestVendorCircuitLogsOnce: billing failures in flight together open the vendor circuit once, so it logs
// once; the later one still pushes the circuit's end later.
func TestVendorCircuitLogsOnce(t *testing.T) {
	c := newClock()
	h := &record{}
	g := gate.New(c, slog.New(h), gate.Options{})
	a := target("fake-a")
	first, second := allow(t, g, a), allow(t, g, a)
	first(core.Usage{}, fail(core.ErrBilling))
	c.Add(time.Millisecond)
	second(core.Usage{}, fail(core.ErrBilling))
	wantRefused(t, try(t, g, a, nil), core.ErrCircuitOpen, 5*time.Minute)
	if got := h.got(); len(got) != 1 {
		t.Fatalf("log lines = %q, want one vendor circuit open", got)
	}
}

// TestLogsOutsideTheLock: the gate logs after releasing its lock, so a log handler that blocks never holds up
// other calls. This handler calls the gate back, which never returns while the gate holds its lock.
func TestLogsOutsideTheLock(t *testing.T) {
	c := newClock()
	h := &record{}
	g := gate.New(c, slog.New(h), gate.Options{Threshold: 1})
	h.probe = func() { g.CloseVendor("none", "none", "") } // takes the gate's lock
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		a := target("fake-a")
		if done, _ := g.Allow(a); done != nil {
			done(core.Usage{}, fail(core.ErrBilling)) // opens the vendor and the route circuit
		}
		g.CloseVendor("demo", "fake-a", "")
		c.Add(30 * time.Second)
		if done, _ := g.Allow(a); done != nil {
			done(core.Usage{}, nil) // the trial closes the route circuit
		}
	}()
	select {
	case <-finished:
	case <-time.After(10 * time.Second):
		t.Fatal("a handler that calls the gate never returned: the gate logged under its lock")
	}
	if got := h.got(); len(got) != 4 {
		t.Fatalf("log lines = %q, want 4", got)
	}
}
