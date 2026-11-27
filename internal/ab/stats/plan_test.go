// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package stats_test

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
	"testing"

	"github.com/Ken-Technology/bobr/internal/ab/stats"
	"github.com/Ken-Technology/bobr/internal/core"
)

// acceptanceSums are the per-unit sums of cost_per_call for acceptance step 2: units u9001 to u9200, one call
// each, each costing (400 × 3 + (150 + h mod 100) × 15) / 1e6 USD, where h is the first 4 bytes of
// SHA-256("Draft for uNNNN") as a big-endian integer.
func acceptanceSums() core.MetricSums {
	var s core.MetricSums
	for n := 9001; n <= 9200; n++ {
		sum := sha256.Sum256([]byte(fmt.Sprintf("Draft for u%04d", n)))
		h := binary.BigEndian.Uint32(sum[:4])
		x := (400*3 + float64(150+h%100)*15) / 1e6
		s.N++
		s.SumX += x
		s.SumY++
		s.SumXX += x * x
		s.SumYY++
		s.SumXY += x
	}
	return s
}

func TestPlanAcceptanceNumbers(t *testing.T) {
	r := stats.RatioFromSums(acceptanceSums())
	if !r.OK || r.N != 200 {
		t.Fatalf("ratio = %+v, want an interval over 200 units", r)
	}
	if math.Abs(r.Mean-0.0041976) > 5e-8 {
		t.Errorf("baseline %.10f, want 0.0041976 to 7 places", r.Mean)
	}
	sigma2 := float64(r.N) * r.Var
	if math.Abs(sigma2-1.9066e-7) > 5e-12 {
		t.Errorf("per-unit variance %.6g, want 1.9066e-07", sigma2)
	}
	delta := 0.05 * r.Mean
	fixed, err := stats.PlanUnits(stats.PlanFixed, delta, sigma2, 0.05, 0.8)
	if err != nil || fixed != 68 {
		t.Errorf("fixed units per arm %d, %v; want 68", fixed, err)
	}
	seq, err := stats.PlanUnits(stats.PlanSequential, delta, sigma2, 0.05, 0.8)
	if err != nil || seq != 207 {
		t.Errorf("sequential units per arm %d, %v; want 207", seq, err)
	}
	if d := stats.PlanDays(seq, 200, 1); d != 3 {
		t.Errorf("sequential days %d, want 3", d)
	}
	if d := stats.PlanDays(fixed, 200, 1); d != 1 {
		t.Errorf("fixed days %d, want 1", d)
	}
}

// TestPlanZ: the planner's quantiles come from Z, the fixed interval's.
func TestPlanZ(t *testing.T) {
	for p, want := range map[float64]float64{0.975: 1.959964, 0.8: 0.841621, 0.5: 0, 0.025: -1.959964} {
		if got := stats.Z(p); math.Abs(got-want) > 1e-6 {
			t.Errorf("Z(%v) = %.7f, want %v", p, got, want)
		}
	}
}

func TestPlanUnitsShape(t *testing.T) {
	units := func(mode string, delta, sigma2, alpha, power float64) int {
		t.Helper()
		n, err := stats.PlanUnits(mode, delta, sigma2, alpha, power)
		if err != nil {
			t.Fatalf("PlanUnits(%s, %v, %v, %v, %v): %v", mode, delta, sigma2, alpha, power, err)
		}
		return n
	}
	for _, mode := range []string{stats.PlanFixed, stats.PlanSequential} {
		base := units(mode, 0.1, 1, 0.05, 0.8)
		if n := units(mode, 0.2, 1, 0.05, 0.8); n >= base {
			t.Errorf("%s: delta 0.2 needs %d units, delta 0.1 %d; want fewer", mode, n, base)
		}
		if n := units(mode, 0.1, 1, 0.01, 0.8); n <= base {
			t.Errorf("%s: alpha 0.01 needs %d units, alpha 0.05 %d; want more", mode, n, base)
		}
		if n := units(mode, 0.1, 1, 0.05, 0.9); n <= base {
			t.Errorf("%s: power 0.9 needs %d units, power 0.8 %d; want more", mode, n, base)
		}
		if n := units(mode, 0.1, 0, 0.05, 0.8); n != 2 {
			t.Errorf("%s: variance 0 needs %d units, want 2", mode, n)
		}
	}
	for _, c := range []struct{ delta, sigma2, alpha, power float64 }{
		{0.1, 1, 0.05, 0.8}, {0.5, 3, 0.01, 0.9}, {0.002, 1e-4, 0.2, 0.5}, {1, 1, 0.05, 0.99},
	} {
		f, s := units(stats.PlanFixed, c.delta, c.sigma2, c.alpha, c.power), units(stats.PlanSequential, c.delta, c.sigma2, c.alpha, c.power)
		if s <= f {
			t.Errorf("%+v: sequential %d units, fixed %d; want sequential to need more", c, s, f)
		}
	}
	if _, err := stats.PlanUnits("bayes", 0.1, 1, 0.05, 0.8); err == nil {
		t.Error("an unknown mode answers no error")
	}
	for _, c := range []struct{ delta, sigma2, alpha, power float64 }{
		{0, 1, 0.05, 0.8}, {-0.1, 1, 0.05, 0.8}, {math.NaN(), 1, 0.05, 0.8}, {0.1, -1, 0.05, 0.8},
		{0.1, 1, 0, 0.8}, {0.1, 1, 1, 0.8}, {0.1, 1, 0.05, 0}, {0.1, 1, 0.05, 1},
	} {
		if _, err := stats.PlanUnits(stats.PlanFixed, c.delta, c.sigma2, c.alpha, c.power); err == nil {
			t.Errorf("%+v answers no error", c)
		}
	}
}

// TestPlanUnitsSmallest: the answer is the smallest n that finds delta, so the bisection never stops early.
func TestPlanUnitsSmallest(t *testing.T) {
	const alpha, power, sigma2 = 0.05, 0.8, 1.0
	z := stats.Z(1-alpha/2) + stats.Z(power)
	for _, delta := range []float64{0.9, 0.31, 0.1, 0.037, 0.011} {
		n, err := stats.PlanUnits(stats.PlanFixed, delta, sigma2, alpha, power)
		if err != nil {
			t.Fatal(err)
		}
		finds := func(n int) bool { return delta >= z*math.Sqrt(2*sigma2/float64(n)) }
		if !finds(n) || (n > 2 && finds(n-1)) {
			t.Errorf("delta %v: %d units, which is not the smallest that finds it", delta, n)
		}
	}
}

func TestPlanUnitsTooSmall(t *testing.T) {
	for _, mode := range []string{stats.PlanFixed, stats.PlanSequential} {
		if n, err := stats.PlanUnits(mode, 1e-12, 1, 0.05, 0.8); err == nil {
			t.Errorf("%s: a delta of 1e-12 answers %d units, want an error", mode, n)
		}
	}
}

func TestPlanDaysShare(t *testing.T) {
	for _, c := range []struct {
		n           int
		unitsPerDay float64
	}{{207, 200}, {68, 200}, {1000, 37}, {50, 1000}} {
		full := 2 * float64(c.n) / c.unitsPerDay
		if got, want := stats.PlanDays(c.n, c.unitsPerDay, 0.1), int(math.Ceil(10*full-1e-9)); got != want {
			t.Errorf("PlanDays(%d, %v, 0.1) = %d, want %d", c.n, c.unitsPerDay, got, want)
		}
	}
	if got := stats.PlanDays(207, 200, 0.5); got != 5 {
		t.Errorf("PlanDays(207, 200, 0.5) = %d, want 5", got)
	}
	for _, upd := range []float64{0, 0.5, 1} {
		if got := stats.PlanDays(3, upd, 1); got != 6 {
			t.Errorf("PlanDays(3, %v, 1) = %d, want 6: under 1 unit a day counts as 1", upd, got)
		}
	}
	// 0.29 × 100 is 28.999999999999996 in floating point: 58 units still take 2 days, not 3.
	if got := stats.PlanDays(29, 100, 0.29); got != 2 {
		t.Errorf("PlanDays(29, 100, 0.29) = %d, want 2", got)
	}
	// A tiny share: more days than an int holds is the largest int, never a negative count.
	if got := stats.PlanDays(207, 200, 1e-300); got != math.MaxInt {
		t.Errorf("PlanDays(207, 200, 1e-300) = %d, want %d", got, math.MaxInt)
	}
}
