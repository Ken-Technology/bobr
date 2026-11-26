// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package plan

import (
	"math"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// What a deadline leaves: the margin, the fast time of sync and flex targets, the waves a batch target fits in,
// and the rows a sync or flex target can still finish.

const (
	minMargin = 30 * time.Second
	// workersPerTarget is the calls at once a rate is counted with when a target names no rows per minute.
	workersPerTarget = 8
	// The latency p50 a target with none counts with, so a rate is never infinite.
	syncP50S = 5.0
	flexP50S = 10.0
	// maxCount bounds a count computed in float64 before it becomes an int.
	maxCount = 1 << 40
)

// Margin is the time a plan keeps free before the deadline: m = max(30 s, 5% of L), L the time left. A time
// left at or below 0 gives 30 s.
func Margin(L time.Duration) time.Duration {
	return max(minMargin, L/20)
}

// rate is t's rows a minute: r_t = Capacity.RowsPerMinute when above 0, else 8 x 60 / p50, p50 the target's
// LatencyP50MS in seconds (5 s on sync and 10 s on flex when 0).
func rate(t core.PlanTarget) float64 {
	if t.Capacity.RowsPerMinute > 0 {
		return t.Capacity.RowsPerMinute
	}
	p50 := t.Stats.LatencyP50MS / 1000
	if p50 <= 0 {
		p50 = syncP50S
		if t.Key.Lane == core.LaneFlex {
			p50 = flexP50S
		}
	}
	return workersPerTarget * 60 / p50
}

// FastTime is how long n rows take on the sync or flex target t: F_t(n) = n / r_t + p95, where r_t is its rate
// in rows a minute (Capacity.RowsPerMinute when above 0, else 8 x 60 / p50 with p50 its LatencyP50MS in seconds,
// taken as 5 s on sync and 10 s on flex when 0) and p95 its LatencyP95MS.
func FastTime(t core.PlanTarget, n int) time.Duration {
	return secs(float64(n)/rate(t)*60 + t.Stats.LatencyP95MS/1000)
}

// fastest is F(n): the least FastTime of n rows over the sync and flex targets in ts; false when ts holds none.
func fastest(ts []core.PlanTarget, n int) (time.Duration, bool) {
	var best time.Duration
	found := false
	for _, t := range ts {
		if t.Key.Lane != core.LaneSync && t.Key.Lane != core.LaneFlex {
			continue
		}
		if f := FastTime(t, n); !found || f < best {
			best, found = f, true
		}
	}
	return best, found
}

// window is the plan's time: whether the job has a deadline, the time left L and the margin m.
type window struct {
	deadline bool
	L, m     time.Duration
}

// newWindow is the window of a plan made at now for deadline (zero: none).
func newWindow(now, deadline time.Time) window {
	if deadline.IsZero() {
		return window{}
	}
	L := deadline.Sub(now)
	return window{deadline: true, L: L, m: Margin(L)}
}

// batchWaves is the waves the batch target t may use: waves 0 to waves-1, or every wave when unlimited. Its
// budget is B = L - m - T, and with escalate auto also minus F + C, so a late batch can still be cancelled and
// its rows run fast (F the fast time of the rows, C the target's cancel time); with never (or "") nothing is
// kept for that. Wave w fits when w x TurnaroundP50S <= B. No deadline, or a TurnaroundP50S of 0 with B at
// least 0, gives every wave; B below 0, or auto with no sync or flex target to escalate to, gives none.
func batchWaves(w window, t core.PlanTarget, F time.Duration, hasFast bool, escalate core.Escalate) (waves int, unlimited bool) {
	if !w.deadline {
		return 0, true
	}
	auto := escalate == core.EscalateAuto
	if auto && !hasFast {
		return 0, false
	}
	// In seconds, so a fast time near the longest duration cannot overflow.
	B := w.L.Seconds() - w.m.Seconds() - t.Stats.TurnaroundS
	if auto {
		B -= F.Seconds() + t.Stats.CancelS
	}
	if B < 0 {
		return 0, false
	}
	p50 := t.Stats.TurnaroundP50S
	if p50 <= 0 {
		return 0, true
	}
	n := math.Floor(B/p50) + 1
	if n >= maxCount {
		return 0, true
	}
	return int(n), false
}

// fastCap is the rows the sync or flex target t can finish before the deadline: n_max = floor((L - m - p95) x
// r_t), the time in minutes and r_t its rate; at least 0. No deadline gives math.MaxInt.
func fastCap(w window, t core.PlanTarget) int {
	if !w.deadline {
		return math.MaxInt
	}
	left := w.L - w.m - secs(t.Stats.LatencyP95MS/1000)
	if left <= 0 {
		return 0
	}
	// A hair over the product, so a time and rate whose product is a whole number of rows is not cut to one less.
	n := math.Floor(left.Minutes()*rate(t) + 1e-9)
	if n >= maxCount {
		return maxCount
	}
	return int(n)
}

// secs is s seconds as a duration, rounded to the nanosecond and at most the longest duration.
func secs(s float64) time.Duration {
	if s >= float64(math.MaxInt64)/float64(time.Second) {
		return math.MaxInt64
	}
	return time.Duration(math.Round(s * float64(time.Second)))
}
