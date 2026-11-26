// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package plan

import (
	"math"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The margin is 30 s up to 10 minutes left, 5% of the time left above.
func TestMargin(t *testing.T) {
	for _, c := range []struct{ L, want time.Duration }{
		{-time.Hour, 30 * time.Second},
		{0, 30 * time.Second},
		{5 * time.Minute, 30 * time.Second},
		{10 * time.Minute, 30 * time.Second},
		{20 * time.Minute, time.Minute},
		{90 * time.Minute, 270 * time.Second},
		{6 * time.Hour, 18 * time.Minute},
	} {
		if got := Margin(c.L); got != c.want {
			t.Errorf("Margin(%s) = %s, want %s", c.L, got, c.want)
		}
	}
}

// The fast time comes from RowsPerMinute when set, else from the p50; the flex priors are twice sync's, so
// flex takes rows at half the rate; a p50 of 0 never gives an infinite rate.
func TestFastTime(t *testing.T) {
	s := fastTarget("fake-a", core.LaneSync, 0, modelPrice)
	f := fastTarget("fake-a", core.LaneFlex, 0, halfPrice)

	given := s
	given.Capacity.RowsPerMinute, given.Stats.LatencyP95MS = 400, 0
	if got := FastTime(given, 10_000); got != 25*time.Minute {
		t.Errorf("from RowsPerMinute: %s", got)
	}
	if rate(s) != 96 || rate(f) != 48 {
		t.Errorf("rates sync %v flex %v", rate(s), rate(f))
	}
	// 96 rows on sync: a minute plus the 20 s p95; 48 rows on flex: a minute plus 40 s; 100 on flex: 165 s.
	if got := FastTime(s, 96); got != 80*time.Second {
		t.Errorf("sync %s", got)
	}
	if got := FastTime(f, 48); got != 100*time.Second {
		t.Errorf("flex %s", got)
	}
	if got := FastTime(f, 100); got != 165*time.Second {
		t.Errorf("flex 100 rows %s", got)
	}

	for _, tg := range []core.PlanTarget{s, f} {
		zero := tg
		zero.Stats.LatencyP50MS = 0
		if r := rate(zero); math.IsInf(r, 0) || r != rate(tg) {
			t.Errorf("%s with p50 0: rate %v", tg.Key, r)
		}
		if got := FastTime(zero, 1_000); got <= 0 || got != FastTime(tg, 1_000) {
			t.Errorf("%s with p50 0: %s", tg.Key, got)
		}
	}

	if F, ok := fastest(demoTargets(), 100); !ok || F != FastTime(s, 100) {
		t.Errorf("fastest %s %v", F, ok)
	}
	if _, ok := fastest(demoTargets(core.LaneBatch), 100); ok {
		t.Error("batch targets have a fast time")
	}
}

// The batch budget and its waves.
func TestBatchWaves(t *testing.T) {
	b := batchTarget("fake-a", 0, halfPrice)
	b.Stats.TurnaroundS, b.Stats.TurnaroundP50S, b.Stats.CancelS = 3600, 1800, 600
	F := 10 * time.Minute
	w := func(d time.Duration) window { return newWindow(now, now.Add(d)) }
	for _, c := range []struct {
		name      string
		w         window
		t         core.PlanTarget
		hasFast   bool
		esc       core.Escalate
		waves     int
		unlimited bool
	}{
		{"no deadline", newWindow(now, time.Time{}), b, false, core.EscalateAuto, 0, true},
		// 3 h: m 9 min, B = 180 - 9 - 60 = 111 min: waves 0 to 3.
		{"never", w(3 * time.Hour), b, true, core.EscalateNever, 4, false},
		{"empty means never", w(3 * time.Hour), b, false, "", 4, false},
		// auto: B = 111 - 10 - 10 = 91 min: waves 0 to 3.
		{"auto", w(3 * time.Hour), b, true, core.EscalateAuto, 4, false},
		{"auto with nothing to escalate to", w(3 * time.Hour), b, false, core.EscalateAuto, 0, false},
		// 70 min: m 3.5 min, B = 6.5 min with never, below 0 with auto.
		{"never, one wave", w(70 * time.Minute), b, true, core.EscalateNever, 1, false},
		{"auto, too slow", w(70 * time.Minute), b, true, core.EscalateAuto, 0, false},
		{"past", w(-time.Minute), b, true, core.EscalateNever, 0, false},
		{"p50 0", w(3 * time.Hour), func() core.PlanTarget { t := b; t.Stats.TurnaroundP50S = 0; return t }(), true, core.EscalateNever, 0, true},
	} {
		waves, unlimited := batchWaves(c.w, c.t, F, c.hasFast, c.esc)
		if waves != c.waves || unlimited != c.unlimited {
			t.Errorf("%s: waves %d unlimited %v, want %d %v", c.name, waves, unlimited, c.waves, c.unlimited)
		}
	}
}

// A sync or flex target finishes floor((L - m - p95) x r_t) rows: none past the deadline, no cap without one.
func TestFastCap(t *testing.T) {
	s := fastTarget("fake-a", core.LaneSync, 0, modelPrice)
	f := fastTarget("fake-a", core.LaneFlex, 0, halfPrice)
	for _, c := range []struct {
		name string
		w    window
		t    core.PlanTarget
		want int
	}{
		{"no deadline", newWindow(now, time.Time{}), s, math.MaxInt},
		{"140 s on sync", newWindow(now, now.Add(140*time.Second)), s, 144}, // 1.5 min x 96
		{"5 minutes on flex", newWindow(now, now.Add(5*time.Minute)), f, 184},
		{"no time left", newWindow(now, now.Add(40*time.Second)), s, 0},
		{"past", newWindow(now, now.Add(-time.Hour)), s, 0},
	} {
		if got := fastCap(c.w, c.t); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
}
