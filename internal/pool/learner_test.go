// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package pool

import (
	"math"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// testClock is a clock a test moves by hand.
type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func newTestClock() *testClock {
	return &testClock{now: time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)}
}

func (c *testClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }

func (c *testClock) Advance(d time.Duration) { c.mu.Lock(); c.now = c.now.Add(d); c.mu.Unlock() }

func nearly(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func okAttempt() core.Attempt { return core.Attempt{HTTPStatus: 200} }

func failedAttempt(kind core.ErrorKind, status int) core.Attempt {
	return core.Attempt{HTTPStatus: status, Err: &core.VendorError{Kind: kind, HTTPStatus: status}}
}

func withTTFT(d time.Duration) core.Attempt { a := okAttempt(); a.TTFT = d; return a }

func TestNewLearnerClamps(t *testing.T) {
	for _, c := range []struct {
		name                string
		start, min, ceiling float64
		want, wantMin       float64
		wantCeiling         float64
	}{
		{"start below min", 0, 2, 64, 2, 2, 64},
		{"start above ceiling", 500, 1, 64, 64, 1, 64},
		{"ceiling 0 means 256", 1000, 1, 0, 256, 1, 256},
		{"min 0 means 1", 0, 0, 64, 1, 1, 64},
		{"min above ceiling", 3, 10, 4, 4, 4, 4},
		{"NaN means unset", math.NaN(), math.NaN(), math.NaN(), 1, 1, 256},
	} {
		t.Run(c.name, func(t *testing.T) {
			l := NewLearner(c.start, c.min, c.ceiling, newTestClock())
			if got := l.Limit(); !nearly(got, c.want) {
				t.Errorf("Limit() = %v, want %v", got, c.want)
			}
			if !nearly(l.min, c.wantMin) || !nearly(l.ceiling, c.wantCeiling) {
				t.Errorf("min, ceiling = %v, %v, want %v, %v", l.min, l.ceiling, c.wantMin, c.wantCeiling)
			}
			if s := l.State(); s.Source != "config" || s.LastRateLimitAt != nil || s.RPM != 0 || s.TPM != 0 {
				t.Errorf("State() = %+v, want config with nothing learned", s)
			}
		})
	}
	// A nil clock uses the wall clock.
	l := NewLearner(4, 1, 8, nil)
	l.Observe(failedAttempt(core.ErrRateLimit, 429), 0)
	if s := l.State(); s.LastRateLimitAt == nil || time.Since(*s.LastRateLimitAt) > time.Minute {
		t.Errorf("with a nil clock, LastRateLimitAt = %v, want about now", s.LastRateLimitAt)
	}
}

func TestWidenNeverNarrows(t *testing.T) {
	l := NewLearner(4, 2, 8, newTestClock())
	l.Widen(1, 16)
	if l.min != 1 || l.ceiling != 16 || l.Limit() != 4 {
		t.Errorf("after Widen(1, 16): min %v, ceiling %v, L %v, want 1, 16, 4", l.min, l.ceiling, l.Limit())
	}
	l.Widen(3, 6) // narrower on both sides: nothing changes
	if l.min != 1 || l.ceiling != 16 || l.Limit() != 4 {
		t.Errorf("after Widen(3, 6): min %v, ceiling %v, L %v, want 1, 16, 4", l.min, l.ceiling, l.Limit())
	}
	l.Widen(0, 0) // 0 means 1 and 256
	if l.min != 1 || l.ceiling != 256 {
		t.Errorf("after Widen(0, 0): min %v, ceiling %v, want 1, 256", l.min, l.ceiling)
	}
	if s := l.State(); s.Source != sourceConfig {
		t.Errorf("Widen moved the source to %q, want config", s.Source)
	}
	// The raised ceiling lets L grow past the old one.
	w := NewLearner(8, 1, 8, newTestClock())
	w.Widen(1, 16)
	w.Observe(okAttempt(), 4)
	if got := w.Limit(); !nearly(got, 8.125) {
		t.Errorf("L = %v after a success under the raised ceiling, want 8.125", got)
	}
}

func TestSuccessGrows(t *testing.T) {
	l := NewLearner(4, 1, 256, newTestClock())
	l.Observe(okAttempt(), 1) // two in flight, L/2 = 2
	if got := l.Limit(); !nearly(got, 4.25) {
		t.Errorf("L after a success with 2 in flight at L 4 = %v, want 4.25", got)
	}

	l = NewLearner(10, 1, 256, newTestClock())
	l.Observe(okAttempt(), 0) // one in flight, below L/2 = 5
	if got := l.Limit(); !nearly(got, 10) {
		t.Errorf("L after a success with 1 in flight at L 10 = %v, want 10", got)
	}
	if s := l.State(); s.Source != "config" {
		t.Errorf("Source = %q, want config when L has not moved", s.Source)
	}
}

func TestNeverAboveCeilingOrBelowMin(t *testing.T) {
	l := NewLearner(2, 1, 8, newTestClock())
	for range 10000 {
		l.Observe(okAttempt(), 100)
	}
	if got := l.Limit(); !nearly(got, 8) {
		t.Errorf("L after 10,000 successes at ceiling 8 = %v, want 8", got)
	}

	clock := newTestClock()
	l = NewLearner(200, 3, 256, clock)
	for range 1000 {
		clock.Advance(2 * time.Second)
		l.Observe(failedAttempt(core.ErrRateLimit, 429), 0)
		if got := l.Limit(); got < 3 {
			t.Fatalf("L = %v, below min 3", got)
		}
	}
	if got := l.Limit(); !nearly(got, 3) {
		t.Errorf("L after 1,000 429s = %v, want min 3", got)
	}
}

func TestDecreases(t *testing.T) {
	for _, c := range []struct {
		name string
		att  core.Attempt
		want float64
	}{
		{"429", failedAttempt(core.ErrRateLimit, 429), 7},
		{"503", failedAttempt(core.ErrServer, 503), 8},
		{"529", failedAttempt(core.ErrServer, 529), 8},
		{"503 of another kind", failedAttempt(core.ErrUnavailable, 503), 8},
		{"503 on the attempt only", core.Attempt{HTTPStatus: 503, Err: &core.VendorError{Kind: core.ErrServer}}, 8},
		{"timeout", failedAttempt(core.ErrTimeout, 0), 9},
		{"timeout the route's reserve cut", core.Attempt{Err: &core.VendorError{Kind: core.ErrTimeout, Reserve: true}}, 10},
		{"first_answer_ms cut with no output", core.Attempt{Err: &core.VendorError{Kind: core.ErrTimeout, FirstAnswer: true}}, 10},
		{"first_answer_ms cut after reasoning", core.Attempt{Err: &core.VendorError{Kind: core.ErrTimeout, FirstAnswer: true, Thinking: true}}, 10},
		{"500", failedAttempt(core.ErrServer, 500), 10},
		{"bad_request", failedAttempt(core.ErrBadRequest, 400), 10},
		{"auth", failedAttempt(core.ErrAuth, 401), 10},
		{"billing", failedAttempt(core.ErrBilling, 402), 10},
		{"limited", failedAttempt(core.ErrLimited, 0), 10},
		{"limited with 429", failedAttempt(core.ErrLimited, 429), 10},
		{"circuit_open", failedAttempt(core.ErrCircuitOpen, 0), 10},
		{"circuit_open with 503", failedAttempt(core.ErrCircuitOpen, 503), 10},
		{"budget", failedAttempt(core.ErrBudget, 0), 10},
		{"privacy", failedAttempt(core.ErrPrivacy, 0), 10},
		{"canceled", failedAttempt(core.ErrCanceled, 0), 10},
		{"canceled with 529", failedAttempt(core.ErrCanceled, 529), 10},
	} {
		t.Run(c.name, func(t *testing.T) {
			clock := newTestClock()
			l := NewLearner(10, 1, 256, clock)
			clock.Advance(2 * time.Second)
			l.Observe(c.att, 9)
			if got := l.Limit(); !nearly(got, c.want) {
				t.Errorf("L = %v, want %v", got, c.want)
			}
		})
	}

	// One after another, each 2 s apart.
	clock := newTestClock()
	l := NewLearner(10, 1, 256, clock)
	want := 10.0
	for _, step := range []struct {
		att    core.Attempt
		factor float64
	}{
		{failedAttempt(core.ErrRateLimit, 429), 0.7},
		{failedAttempt(core.ErrServer, 503), 0.8},
		{failedAttempt(core.ErrServer, 529), 0.8},
		{failedAttempt(core.ErrTimeout, 0), 0.9},
	} {
		clock.Advance(2 * time.Second)
		l.Observe(step.att, 0)
		want *= step.factor
		if got := l.Limit(); !nearly(got, want) {
			t.Errorf("after %s: L = %v, want %v", step.att.Err.Kind, got, want)
		}
	}
}

// A route vendor's first_answer_ms cuts a share of a reasoning model's calls on purpose: the route wants a faster
// start, which says nothing of the vendor's load. Ten cuts, thinking or silent, each a second past the last decrease,
// leave L where it was; ten plain timeouts the same way lower it each time.
func TestFirstAnswerCutsKeepTheLimit(t *testing.T) {
	clock := newTestClock()
	l := NewLearner(20, 1, 256, clock)
	for i := range 10 {
		clock.Advance(2 * time.Second)
		l.Observe(core.Attempt{Err: &core.VendorError{Kind: core.ErrTimeout, FirstAnswer: true, Thinking: i%2 == 0}}, 19)
	}
	if got := l.Limit(); !nearly(got, 20) {
		t.Fatalf("L after 10 first_answer_ms cuts = %v, want 20", got)
	}
	for range 10 {
		clock.Advance(2 * time.Second)
		l.Observe(failedAttempt(core.ErrTimeout, 0), 19)
	}
	if got, want := l.Limit(), 20*math.Pow(0.9, 10); !nearly(got, want) {
		t.Fatalf("L after 10 plain timeouts = %v, want %v", got, want)
	}
}

func TestOneDecreasePerSecond(t *testing.T) {
	clock := newTestClock()
	l := NewLearner(10, 1, 256, clock)
	first := clock.Now()
	l.Observe(failedAttempt(core.ErrRateLimit, 429), 0)
	clock.Advance(300 * time.Millisecond)
	second := clock.Now()
	l.Observe(failedAttempt(core.ErrRateLimit, 429), 0)
	if got := l.Limit(); !nearly(got, 7) {
		t.Fatalf("L after two 429s 300 ms apart = %v, want 7", got)
	}
	if s := l.State(); s.LastRateLimitAt == nil || !s.LastRateLimitAt.Equal(second) {
		t.Errorf("LastRateLimitAt = %v, want the second 429 at %v", s.LastRateLimitAt, second)
	}
	clock.Advance(400 * time.Millisecond)
	l.Observe(failedAttempt(core.ErrServer, 503), 0)
	if got := l.Limit(); !nearly(got, 7) {
		t.Fatalf("L after a 503 700 ms after the first 429 = %v, want 7", got)
	}
	clock.Advance(400 * time.Millisecond) // 1.1 s after the first
	third := clock.Now()
	l.Observe(failedAttempt(core.ErrRateLimit, 429), 0)
	if got := l.Limit(); !nearly(got, 4.9) {
		t.Errorf("L after a 429 1.1 s after the first = %v, want 4.9", got)
	}
	if s := l.State(); s.LastRateLimitAt == nil || !s.LastRateLimitAt.Equal(third) || third.Sub(first) != 1100*time.Millisecond {
		t.Errorf("LastRateLimitAt = %v, want %v", s.LastRateLimitAt, third)
	}
	// The returned time is a copy.
	s := l.State()
	*s.LastRateLimitAt = time.Time{}
	if got := l.State().LastRateLimitAt; got == nil || !got.Equal(third) {
		t.Errorf("changing State().LastRateLimitAt changed the learner: %v", got)
	}
}

func TestSlowProbeNearTheLast429(t *testing.T) {
	clock := newTestClock()
	l := NewLearner(10, 1, 256, clock)
	l.Observe(failedAttempt(core.ErrRateLimit, 429), 0)
	if got := l.Limit(); !nearly(got, 7) {
		t.Fatalf("L after a 429 at 10 = %v, want 7", got)
	}
	for l.Limit() <= 9 {
		before := l.Limit()
		clock.Advance(time.Second)
		l.Observe(okAttempt(), 100)
		if got := l.Limit(); !nearly(got, before+1/before) {
			t.Fatalf("below 9: L %v grew to %v, want +1/L", before, got)
		}
	}
	for range 5 {
		before := l.Limit()
		clock.Advance(time.Second)
		l.Observe(okAttempt(), 100)
		if got := l.Limit(); !nearly(got, before+0.1/before) {
			t.Fatalf("above 9: L %v grew to %v, want +0.1/L", before, got)
		}
	}
	clock.Advance(10 * time.Minute)
	before := l.Limit()
	l.Observe(okAttempt(), 100)
	if got := l.Limit(); !nearly(got, before+1/before) {
		t.Errorf("10 minutes after the 429: L %v grew to %v, want +1/L", before, got)
	}
}

func TestSlowFirstToken(t *testing.T) {
	clock := newTestClock()
	l := NewLearner(10, 1, 256, clock)
	l.Observe(withTTFT(100*time.Millisecond), 9)
	clock.Advance(time.Minute)
	l.Observe(withTTFT(100*time.Millisecond), 9)
	clock.Advance(2 * time.Second)

	before := l.Limit()
	l.Observe(withTTFT(350*time.Millisecond), 9)
	if got := l.Limit(); !nearly(got, 0.9*before) {
		t.Errorf("a 350 ms first token against a 100 ms low: L %v became %v, want x 0.9", before, got)
	}
	before = l.Limit()
	l.Observe(withTTFT(250*time.Millisecond), 9)
	if got := l.Limit(); !nearly(got, before+1/before) {
		t.Errorf("a 250 ms first token: L %v became %v, want +1/L", before, got)
	}

	// No low yet: a slow first token is not a signal.
	l = NewLearner(10, 1, 256, clock)
	l.Observe(withTTFT(2*time.Second), 0)
	if got := l.Limit(); !nearly(got, 10) {
		t.Errorf("a first-ever 2 s first token: L = %v, want 10", got)
	}

	// A low older than 5 minutes is forgotten.
	l = NewLearner(10, 1, 256, clock)
	l.Observe(withTTFT(100*time.Millisecond), 0)
	clock.Advance(4 * time.Minute)
	l.Observe(withTTFT(time.Second), 0)
	if got := l.Limit(); !nearly(got, 9) {
		t.Errorf("a 1 s first token 4 minutes after a 100 ms one: L = %v, want 9", got)
	}
	l = NewLearner(10, 1, 256, clock)
	l.Observe(withTTFT(100*time.Millisecond), 0)
	clock.Advance(6 * time.Minute)
	l.Observe(withTTFT(time.Second), 0)
	if got := l.Limit(); !nearly(got, 10) {
		t.Errorf("a 1 s first token 6 minutes after a 100 ms one: L = %v, want 10", got)
	}
	// A failed try's first token is not part of the low.
	l = NewLearner(10, 1, 256, clock)
	bad := failedAttempt(core.ErrServer, 500)
	bad.TTFT = 10 * time.Millisecond
	l.Observe(bad, 0)
	l.Observe(withTTFT(100*time.Millisecond), 0)
	if got := l.Limit(); !nearly(got, 10) {
		t.Errorf("a failed try's 10 ms first token made a 100 ms one slow: L = %v, want 10", got)
	}
}

func TestHeaderLimits(t *testing.T) {
	clock := newTestClock()
	l := NewLearner(10, 1, 256, clock)
	l.RateLimit(core.VendorRateLimit{LimitRequests: 6000, RemainingRequests: 5000, LimitTokens: 1000000, RemainingTokens: 900000}, 2)
	s := l.State()
	if s.RPM != 3000 || s.TPM != 500000 || s.Source != "vendor_header" || !nearly(s.Concurrency, 10) {
		t.Errorf("with 2 processes: State() = %+v, want RPM 3000, TPM 500000, vendor_header, L 10", s)
	}
	for _, n := range []int{1, 0, -3} {
		l.RateLimit(core.VendorRateLimit{LimitRequests: 6000, RemainingRequests: 5000, LimitTokens: 1000000, RemainingTokens: 900000}, n)
		if s := l.State(); s.RPM != 6000 || s.TPM != 1000000 {
			t.Errorf("with %d processes: RPM, TPM = %d, %d, want 6000, 1000000", n, s.RPM, s.TPM)
		}
	}

	// Under 5% of the request quota left: a decrease, once per second.
	l.RateLimit(core.VendorRateLimit{LimitRequests: 6000, RemainingRequests: 200}, 1)
	if got := l.Limit(); !nearly(got, 9) {
		t.Errorf("200 of 6000 requests left: L = %v, want 9", got)
	}
	clock.Advance(500 * time.Millisecond)
	l.RateLimit(core.VendorRateLimit{LimitRequests: 6000, RemainingRequests: 100}, 1)
	if got := l.Limit(); !nearly(got, 9) {
		t.Errorf("a second low quota 500 ms later: L = %v, want 9", got)
	}
	clock.Advance(600 * time.Millisecond)
	l.RateLimit(core.VendorRateLimit{LimitRequests: 6000, RemainingRequests: 300}, 1)
	if got := l.Limit(); !nearly(got, 9) {
		t.Errorf("300 of 6000 left (exactly 5%%): L = %v, want 9", got)
	}
	// Remaining 0 means not stated (a missing or unreadable count): no decrease.
	clock.Advance(1100 * time.Millisecond)
	l.RateLimit(core.VendorRateLimit{LimitRequests: 6000, RemainingRequests: 0}, 1)
	if got := l.Limit(); !nearly(got, 9) {
		t.Errorf("a limit with no remaining count: L = %v, want 9", got)
	}
	l.RateLimit(core.VendorRateLimit{LimitRequests: 6000, RemainingRequests: 1}, 1)
	if got := l.Limit(); !nearly(got, 8.1) {
		t.Errorf("1 of 6000 left: L = %v, want 8.1", got)
	}

	// Ten minutes and a second after the last header, the limits lapse.
	clock.Advance(10*time.Minute + time.Second)
	if s := l.State(); s.RPM != 0 || s.TPM != 0 || s.Source != "learned" {
		t.Errorf("after the limits lapsed: State() = %+v, want RPM 0, TPM 0, learned", s)
	}
	l = NewLearner(10, 1, 256, clock)
	l.RateLimit(core.VendorRateLimit{LimitRequests: 6000, RemainingRequests: 5000}, 1)
	clock.Advance(10*time.Minute + time.Second)
	if s := l.State(); s.RPM != 0 || s.TPM != 0 || s.Source != "config" {
		t.Errorf("after the limits lapsed, L unmoved: State() = %+v, want RPM 0, TPM 0, config", s)
	}

	// A report with only token headers sets TPM and leaves RPM.
	l = NewLearner(10, 1, 256, clock)
	l.RateLimit(core.VendorRateLimit{LimitRequests: 6000, RemainingRequests: 5000}, 1)
	clock.Advance(time.Minute)
	l.RateLimit(core.VendorRateLimit{LimitTokens: 80000, RemainingTokens: 100}, 1)
	if s := l.State(); s.RPM != 6000 || s.TPM != 80000 || !nearly(s.Concurrency, 10) {
		t.Errorf("after a token-only report: State() = %+v, want RPM 6000, TPM 80000, L 10", s)
	}
	// Each limit lapses 10 minutes after the header that stated it.
	clock.Advance(9*time.Minute + time.Second)
	if s := l.State(); s.RPM != 0 || s.TPM != 80000 || s.Source != "vendor_header" {
		t.Errorf("10 minutes after the RPM header: State() = %+v, want RPM 0, TPM 80000, vendor_header", s)
	}
	// A report that states no limit changes nothing.
	l.RateLimit(core.VendorRateLimit{}, 1)
	if s := l.State(); s.TPM != 80000 || !nearly(s.Concurrency, 10) {
		t.Errorf("after an empty report: State() = %+v", s)
	}
}

func TestSourceLearned(t *testing.T) {
	l := NewLearner(10, 1, 256, newTestClock())
	l.Observe(failedAttempt(core.ErrRateLimit, 429), 0)
	if s := l.State(); s.Source != "learned" || !nearly(s.Concurrency, 7) {
		t.Errorf("after one 429: State() = %+v, want learned at 7", s)
	}
}

// A vendor that serves 4 tries at once and refuses the rest with 429: the learner settles near 4.
func TestConvergesOnAVendorLimit(t *testing.T) {
	const vendorLimit = 4
	clock := newTestClock()
	l := NewLearner(2, 1, 256, clock)
	tries, refused := 0, 0
	for round := range 300 {
		n := int(math.Floor(l.Limit()))
		for i := range min(n, vendorLimit) {
			l.Observe(okAttempt(), i)
		}
		for i := vendorLimit; i < n; i++ {
			l.Observe(failedAttempt(core.ErrRateLimit, 429), i)
			refused++
		}
		tries += n
		if got := l.Limit(); round >= 30 && (got < 2 || got > 6) {
			t.Fatalf("round %d: L = %v, want 2 to 6", round, got)
		}
		clock.Advance(300 * time.Millisecond)
	}
	if refused*10 >= tries {
		t.Errorf("%d of %d tries got a 429, want under 10%%", refused, tries)
	}
	t.Logf("L %.2f after 300 rounds; %d of %d tries got a 429", l.Limit(), refused, tries)
}

func TestConcurrentUse(t *testing.T) {
	clock := newTestClock()
	l := NewLearner(8, 2, 32, clock)
	atts := []core.Attempt{okAttempt(), withTTFT(50 * time.Millisecond), withTTFT(time.Second),
		failedAttempt(core.ErrRateLimit, 429), failedAttempt(core.ErrServer, 503), failedAttempt(core.ErrTimeout, 0), failedAttempt(core.ErrLimited, 429)}
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Go(func() {
			for i := range 1000 {
				clock.Advance(10 * time.Millisecond)
				l.Observe(atts[(g+i)%len(atts)], i%40)
				l.RateLimit(core.VendorRateLimit{LimitRequests: 6000, RemainingRequests: (i * 37) % 6000, LimitTokens: 100000}, g)
				if s := l.State(); s.Concurrency < 2 || s.Concurrency > 32 {
					t.Errorf("L = %v, outside [2, 32]", s.Concurrency)
					return
				}
			}
		})
	}
	wg.Wait()
	if got := l.Limit(); got < 2 || got > 32 {
		t.Errorf("L = %v, outside [2, 32]", got)
	}
}
