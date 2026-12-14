// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package pool

import (
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The sources State reports for a member's limits.
const (
	sourceVendorHeader = "vendor_header" // the vendor's rate-limit headers stated a limit in the last 10 minutes
	sourceLearned      = "learned"       // L moved from where it started
	sourceConfig       = "config"        // L is where it started and no header limit is live
)

const (
	defaultCeiling = 256              // a member's ceiling when limits.concurrency is not set
	decreaseGap    = time.Second      // at most one decrease a second, whatever its cause
	probeWindow    = 10 * time.Minute // how long a 429's level slows growth near it
	headerLife     = 10 * time.Minute // how long a header limit lasts after the last header that stated it
	ttftMinutes    = 5                // the minutes the first-token low covers
	lowQuota       = 0.05             // under this share of the request quota left is a decrease
)

// Learner keeps one member's learned concurrency limit. Safe for concurrent use.
//
// The rule is the textbook additive increase and multiplicative decrease (AIMD) of congestion
// control: a success with the member at least half busy adds 1/L, so L grows by about one per L
// successes; a vendor's push-back multiplies L by 0.7 (429), 0.8 (503 or 529) or 0.9 (a timeout, a
// slow first token, under 5% of the request quota left), at most once a second. Near the level
// where the last 429 came, growth slows to 0.1/L for 10 minutes: CUBIC's idea of probing slowly
// around the last loss point, in its simplest form. Both are written from their descriptions; no
// code is ported. Only the vendor's answers, headers and timings move L: bobr's own refusals, a
// caller's cancel and a timeout the route chose (a reserve_ms or first_answer_ms cut) never do.
type Learner struct {
	clock core.Clock

	mu      sync.Mutex
	start   float64 // where L started, clamped to [min, ceiling]
	min     float64
	ceiling float64
	l       float64

	lastDecrease time.Time // the one-second gate every decrease shares
	level        float64   // L just before the last 429 that lowered it
	levelAt      time.Time // when that 429 lowered L; zero when none has
	lastLimitAt  time.Time // the last vendor 429 seen, lowered or not

	ttft [ttftMinutes]ttftSlot // the lowest successful first token of each of the last minutes

	rpm   int // the stated request limit for this process's share
	rpmAt time.Time
	tpm   int64
	tpmAt time.Time
}

// ttftSlot is the lowest successful first token of one minute (Unix seconds / 60).
type ttftSlot struct {
	minute int64
	low    time.Duration
}

// LearnerState is what the pool saves and lists.
type LearnerState struct {
	Concurrency     float64    // L
	RPM             int        // header limit for this process's share; 0 when unknown or lapsed
	TPM             int64      // likewise for tokens
	Source          string     // "vendor_header" | "learned" | "config"
	LastRateLimitAt *time.Time // the last vendor 429 seen; nil when none
}

// wallClock is the clock a Learner uses when given none.
type wallClock struct{}

func (wallClock) Now() time.Time { return time.Now() }

// NewLearner starts at start, clamped to [min, ceiling]. ceiling 0 or less means 256, min 0 or
// less means 1, and min is never above ceiling. A nil clock uses the wall clock.
func NewLearner(start, min, ceiling float64, clock core.Clock) *Learner {
	// Written as !(x > y) so a NaN counts as unset too.
	if !(ceiling > 0) {
		ceiling = defaultCeiling
	}
	if !(min > 0) {
		min = 1
	}
	if min > ceiling {
		min = ceiling
	}
	if !(start >= min) {
		start = min
	}
	if start > ceiling {
		start = ceiling
	}
	if clock == nil {
		clock = wallClock{}
	}
	return &Learner{clock: clock, start: start, min: min, ceiling: ceiling, l: start}
}

// Widen lowers the learner's min to lo and raises its ceiling to hi, with NewLearner's defaults and
// clamps for each (0 or less means 1 and 256). It never narrows the bounds, so L stays inside them and
// does not move.
func (l *Learner) Widen(lo, hi float64) {
	w := NewLearner(lo, lo, hi, l.clock)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.min = min(l.min, w.min)
	l.ceiling = max(l.ceiling, w.ceiling)
}

// Limit answers L.
func (l *Learner) Limit() float64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.l
}

// Observe applies the rule to one sent attempt; inFlightAtStart is the member's tries in flight
// before this one started (not counting it).
func (l *Learner) Observe(att core.Attempt, inFlightAtStart int) {
	now := l.clock.Now()
	l.mu.Lock()
	defer l.mu.Unlock()

	if att.Err == nil {
		low, known := l.ttftLow(now)
		switch {
		case att.TTFT > 0 && known && att.TTFT > 3*low:
			l.decrease(now, 0.9)
		case float64(inFlightAtStart+1) >= l.l/2:
			step := 1 / l.l
			if !l.levelAt.IsZero() && now.Sub(l.levelAt) < probeWindow && l.l > 0.9*l.level {
				step = 0.1 / l.l
			}
			l.l = min(l.ceiling, l.l+step)
		}
		if att.TTFT > 0 {
			l.addTTFT(now, att.TTFT)
		}
		return
	}

	if att.Err.Reserve || att.Err.FirstAnswer {
		// The route's reserve_ms cut it, the caller's deadline, or its first_answer_ms did, the route's wish for a
		// faster start, thinking or silent: neither is the vendor's load.
		return
	}
	switch att.Err.Kind {
	case core.ErrLimited, core.ErrCircuitOpen, core.ErrBudget, core.ErrPrivacy, core.ErrCanceled:
		// bobr's own refusals and a caller's cancel say nothing about the vendor.
	case core.ErrRateLimit:
		l.lastLimitAt = now
		if level := l.l; l.decrease(now, 0.7) {
			l.level, l.levelAt = level, now
		}
	default:
		switch {
		case overloaded(att.Err.HTTPStatus) || overloaded(att.HTTPStatus):
			l.decrease(now, 0.8)
		case att.Err.Kind == core.ErrTimeout:
			l.decrease(now, 0.9)
		}
	}
}

// overloaded reports whether status is a vendor's "overloaded" answer: 503, or Anthropic's 529.
func overloaded(status int) bool { return status == 503 || status == 529 }

// decrease multiplies L by factor, not below min, unless another decrease came less than a second
// ago. It reports whether it did. The caller holds l.mu.
func (l *Learner) decrease(now time.Time, factor float64) bool {
	if !l.lastDecrease.IsZero() && now.Sub(l.lastDecrease) < decreaseGap {
		return false
	}
	l.l = max(l.min, factor*l.l)
	l.lastDecrease = now
	return true
}

// ttftLow is the lowest successful first token of the minutes within the last 5, this one
// included, and whether there is one. The caller holds l.mu.
func (l *Learner) ttftLow(now time.Time) (time.Duration, bool) {
	cur := now.Unix() / 60
	var low time.Duration
	for _, s := range l.ttft {
		if s.low > 0 && s.minute <= cur && cur-s.minute < ttftMinutes && (low == 0 || s.low < low) {
			low = s.low
		}
	}
	return low, low > 0
}

// addTTFT records a successful first token in this minute's slot. The caller holds l.mu.
func (l *Learner) addTTFT(now time.Time, d time.Duration) {
	cur := now.Unix() / 60
	s := &l.ttft[((cur%ttftMinutes)+ttftMinutes)%ttftMinutes]
	if s.minute != cur || d < s.low {
		s.minute, s.low = cur, d
	}
}

// RateLimit takes one answer's headers: RPM and TPM are the stated limits divided by liveProcesses
// (at least 1), and under 5% of the request quota left is a decrease.
//
// A stated limit is kept until 10 minutes after the last header that stated it. A process's share
// is at least 1 when the vendor states a limit. Remaining 0 means not stated (a missing or unreadable
// count reads as 0), so it is no decrease: a real "nothing left" comes back as a 429 on the next try.
func (l *Learner) RateLimit(rl core.VendorRateLimit, liveProcesses int) {
	n := max(1, liveProcesses)
	now := l.clock.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if rl.LimitRequests > 0 {
		l.rpm, l.rpmAt = max(1, rl.LimitRequests/n), now
	}
	if rl.LimitTokens > 0 {
		l.tpm, l.tpmAt = max(1, int64(rl.LimitTokens)/int64(n)), now
	}
	if rl.LimitRequests > 0 && rl.RemainingRequests > 0 && float64(rl.RemainingRequests) < lowQuota*float64(rl.LimitRequests) {
		l.decrease(now, 0.9)
	}
}

// State answers the learned values now.
func (l *Learner) State() LearnerState {
	now := l.clock.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	s := LearnerState{Concurrency: l.l, Source: sourceConfig}
	if l.rpm > 0 && now.Sub(l.rpmAt) < headerLife {
		s.RPM = l.rpm
	}
	if l.tpm > 0 && now.Sub(l.tpmAt) < headerLife {
		s.TPM = l.tpm
	}
	switch {
	case s.RPM > 0 || s.TPM > 0:
		s.Source = sourceVendorHeader
	case l.l != l.start:
		s.Source = sourceLearned
	}
	if !l.lastLimitAt.IsZero() {
		at := l.lastLimitAt
		s.LastRateLimitAt = &at
	}
	return s
}
