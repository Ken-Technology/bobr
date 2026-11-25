// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package stats_test

import (
	"encoding/json"
	"math"
	"os"
	"strconv"
	"testing"

	"github.com/Ken-Technology/bobr/internal/ab/stats"
	"github.com/Ken-Technology/bobr/internal/core"
)

// vectors is testdata/vectors.json, which scripts/ab/stats-vectors.py writes.
type vectors struct {
	Ratio []struct {
		Sums struct {
			N     int64   `json:"n"`
			SumX  float64 `json:"sum_x"`
			SumY  float64 `json:"sum_y"`
			SumXX float64 `json:"sum_xx"`
			SumYY float64 `json:"sum_yy"`
			SumXY float64 `json:"sum_xy"`
		} `json:"sums"`
		HasMean bool     `json:"has_mean"`
		Mean    *float64 `json:"mean"`
		OK      bool     `json:"ok"`
		Var     *float64 `json:"var"`
	} `json:"ratio"`
	Seq         []halfWidthCase `json:"seq"`
	SeqOneSided []halfWidthCase `json:"seq_one_sided"`
	Split       []struct {
		N  []int64   `json:"n"`
		P  []float64 `json:"p"`
		BF float64   `json:"bf"`
	} `json:"split"`
	Fixed []struct {
		V     float64 `json:"v"`
		Alpha float64 `json:"alpha"`
		H     float64 `json:"h"`
	} `json:"fixed"`
	Equivalent []struct {
		Low  float64 `json:"low"`
		High float64 `json:"high"`
		MDE  float64 `json:"mde"`
		OK   bool    `json:"ok"`
	} `json:"equivalent"`
	Needed []struct {
		D       float64 `json:"d"`
		V       float64 `json:"v"`
		N       int64   `json:"n"`
		Alpha   float64 `json:"alpha"`
		NStar   float64 `json:"n_star"`
		Fixed   bool    `json:"fixed"`
		Units   int64   `json:"units"`
		Over10x bool    `json:"over10x"`
	} `json:"needed"`
}

type halfWidthCase struct {
	V     float64 `json:"v"`
	N     int64   `json:"n"`
	Alpha float64 `json:"alpha"`
	NStar float64 `json:"n_star"`
	H     float64 `json:"h"`
}

func readVectors(t *testing.T) vectors {
	t.Helper()
	b, err := os.ReadFile("testdata/vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v vectors
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// near reports whether got is want to a relative 1e-9, or within 1e-15 of it near 0.
func near(got, want float64) bool {
	return math.Abs(got-want) <= 1e-15 || math.Abs(got-want) <= 1e-9*math.Abs(want)
}

// TestRatioVectors: the delta method matches the reference, and n = 1 or ΣY = 0 has no interval at all.
func TestRatioVectors(t *testing.T) {
	v := readVectors(t)
	if len(v.Ratio) < 8 {
		t.Fatalf("%d ratio cases, want at least 8", len(v.Ratio))
	}
	for i, c := range v.Ratio {
		s := c.Sums
		r := stats.RatioFromSums(core.MetricSums{N: s.N, SumX: s.SumX, SumY: s.SumY, SumXX: s.SumXX, SumYY: s.SumYY, SumXY: s.SumXY})
		if r.N != s.N || r.HasMean != c.HasMean || r.OK != c.OK {
			t.Errorf("case %d: %+v, want has_mean %v, ok %v", i, r, c.HasMean, c.OK)
			continue
		}
		if c.HasMean && !near(r.Mean, *c.Mean) {
			t.Errorf("case %d: mean %v, want %v", i, r.Mean, *c.Mean)
		}
		if c.OK && !near(r.Var, *c.Var) {
			t.Errorf("case %d: var %v, want %v", i, r.Var, *c.Var)
		}
		if (s.N < 2 || s.SumY == 0) && r.OK {
			t.Errorf("case %d: n %d, ΣY %v has an interval", i, s.N, s.SumY)
		}
	}

	// Compare needs an interval in both arms.
	one := stats.RatioFromSums(core.MetricSums{N: 1, SumX: 1, SumY: 1, SumXX: 1, SumYY: 1, SumXY: 1})
	two := stats.RatioFromSums(core.MetricSums{N: 2, SumX: 0.004, SumY: 2, SumXX: 1e-5, SumYY: 2, SumXY: 0.004})
	if _, ok := stats.Compare(two, one); ok {
		t.Error("Compare with a one-unit arm has an interval")
	}
	zero := stats.RatioFromSums(core.MetricSums{N: 2, SumY: 2, SumYY: 2})
	d, ok := stats.Compare(two, zero)
	if !ok || d.HasR || d.N != 4 || !near(d.D, 0.002) || !near(d.V, 1e-6) {
		t.Errorf("Compare against a control of mean 0 = %+v, %v; want d 0.002, V 1e-6, N 4 and no relative change", d, ok)
	}
	// A treatment of mean 0 against a control of 0.002: r = -1, and Var(r) = Var(m_t)/m_c² = 0, as m_t is 0.
	d, ok = stats.Compare(zero, two)
	if !ok || !d.HasR || !near(d.R, -1) || !near(d.VR, 0) {
		t.Errorf("Compare(zero, two) = %+v, %v", d, ok)
	}
}

// TestSeqVectors: both half-widths match the reference, and the spec's check value holds.
func TestSeqVectors(t *testing.T) {
	v := readVectors(t)
	for name, cases := range map[string][]halfWidthCase{"seq": v.Seq, "seq_one_sided": v.SeqOneSided} {
		if len(cases) < 8 {
			t.Fatalf("%s: %d cases, want at least 8", name, len(cases))
		}
		f := stats.SeqHalfWidth
		if name == "seq_one_sided" {
			f = stats.SeqHalfWidthOneSided
		}
		for _, c := range cases {
			if got := f(c.V, c.N, c.Alpha, c.NStar); !near(got, c.H) {
				t.Errorf("%s(%v, %d, %v, %v) = %v, want %v", name, c.V, c.N, c.Alpha, c.NStar, got, c.H)
			}
		}
	}
	if got := strconv.FormatFloat(stats.SeqHalfWidth(1, 1000, 0.05, 5000), 'f', 4, 64); got != "3.3639" {
		t.Errorf("SeqHalfWidth(1, 1000, 0.05, 5000) = %s, want 3.3639", got)
	}
	if !math.IsInf(stats.SeqHalfWidth(1, 0, 0.05, 5000), 1) || !math.IsInf(stats.SeqHalfWidthOneSided(1, 0, 0.05, 5000), 1) {
		t.Error("a half-width over no units is not +Inf")
	}
	if stats.NStar(0, 2) != 5000 || stats.NStar(1000, 2) != 2000 {
		t.Errorf("NStar(0, 2) = %v, NStar(1000, 2) = %v; want 5000 and 2000", stats.NStar(0, 2), stats.NStar(1000, 2))
	}
}

// TestSplitEvidence: the Bayes factor matches the reference, and the acceptance values hold to four digits.
func TestSplitEvidence(t *testing.T) {
	v := readVectors(t)
	if len(v.Split) < 8 {
		t.Fatalf("%d split cases, want at least 8", len(v.Split))
	}
	for _, c := range v.Split {
		if got := stats.SplitEvidence(c.N, c.P); !near(got, c.BF) {
			t.Errorf("SplitEvidence(%v, %v) = %v, want %v", c.N, c.P, got, c.BF)
		}
	}
	for _, c := range []struct {
		n    []int64
		p    []float64
		want string
	}{
		{[]int64{1010, 990}, []float64{0.5, 0.5}, "0.2395"},
		{[]int64{1791, 209}, []float64{0.9, 0.1}, "0.2626"},
		{[]int64{1194, 990}, []float64{0.5, 0.5}, "1920"},
	} {
		if got := strconv.FormatFloat(stats.SplitEvidence(c.n, c.p), 'g', 4, 64); got != c.want {
			t.Errorf("SplitEvidence(%v, %v) = %s, want %s", c.n, c.p, got, c.want)
		}
	}
	if got := strconv.FormatFloat(stats.SplitEvidence([]int64{1194, 990}, []float64{0.5, 0.5}), 'f', 1, 64); got != "1919.5" {
		t.Errorf("SplitEvidence([1194 990]) = %s, want 1919.5", got)
	}

	// A split far off: log BF is about 984, past what exp can hold in a float64. The evidence stays finite,
	// so the report can still be written as JSON, and still reads mismatch.
	bf := stats.SplitEvidence([]int64{1000, 1000}, []float64{0.9, 0.1})
	if math.IsInf(bf, 0) || math.IsNaN(bf) || bf < 1000 {
		t.Errorf("SplitEvidence([1000 1000] at 90/10) = %v, want a finite value of at least 1000", bf)
	}
	if _, err := json.Marshal(bf); err != nil {
		t.Errorf("the evidence %v cannot be written as JSON: %v", bf, err)
	}
}

// TestSplitStatus: the rules apply in order: too_few, leak, mismatch, ok.
func TestSplitStatus(t *testing.T) {
	for _, c := range []struct {
		units, leak, crossovers int64
		bf                      float64
		want                    string
	}{
		{99, 5, 50, 1e9, core.SplitTooFew},
		{2000, 1, 0, 0.2, core.SplitLeak},
		{2000, 0, 21, 0.2, core.SplitLeak},
		{2000, 0, 20, 0.2, core.SplitOK},
		{2000, 0, 21, 1e6, core.SplitLeak},
		{2000, 0, 0, 1000, core.SplitMismatch},
		{2000, 0, 0, 999, core.SplitOK},
		{100, 0, 0, 0.5, core.SplitOK},
	} {
		if got := stats.SplitStatus(c.units, c.leak, c.crossovers, c.bf); got != c.want {
			t.Errorf("SplitStatus(%d, %d, %d, %v) = %s, want %s", c.units, c.leak, c.crossovers, c.bf, got, c.want)
		}
	}
}

// TestFixedEquivNeededVectors: the fixed half-width, the equivalence check and the units still needed match the
// reference, whole numbers exactly, and Z(0.975) is 1.959964.
func TestFixedEquivNeededVectors(t *testing.T) {
	v := readVectors(t)
	if len(v.Fixed) < 6 || len(v.Equivalent) < 6 || len(v.Needed) < 6 {
		t.Fatalf("%d fixed, %d equivalent and %d needed cases, want at least 6 each", len(v.Fixed), len(v.Equivalent), len(v.Needed))
	}
	for _, c := range v.Fixed {
		if got := stats.FixedHalfWidth(c.V, c.Alpha); !near(got, c.H) {
			t.Errorf("FixedHalfWidth(%v, %v) = %v, want %v", c.V, c.Alpha, got, c.H)
		}
	}
	for _, c := range v.Equivalent {
		if got := stats.Equivalent(c.Low, c.High, c.MDE); got != c.OK {
			t.Errorf("Equivalent(%v, %v, %v) = %v, want %v", c.Low, c.High, c.MDE, got, c.OK)
		}
	}
	modes := map[bool]int{}
	for _, c := range v.Needed {
		units, over := stats.UnitsNeeded(c.D, c.V, c.N, c.Alpha, c.NStar, c.Fixed)
		if units != c.Units || over != c.Over10x {
			t.Errorf("UnitsNeeded(%v, %v, %d, %v, %v, fixed %v) = %d, %v; want %d, %v",
				c.D, c.V, c.N, c.Alpha, c.NStar, c.Fixed, units, over, c.Units, c.Over10x)
		}
		if c.Units > 0 {
			modes[c.Fixed]++
		}
	}
	if modes[true] == 0 || modes[false] == 0 {
		t.Errorf("the needed cases with an answer by mode (fixed true/false): %v, want both", modes)
	}

	if got := strconv.FormatFloat(stats.Z(0.975), 'f', 6, 64); got != "1.959964" {
		t.Errorf("Z(0.975) = %s, want 1.959964", got)
	}
	if got := stats.Z(0.5); got != 0 {
		t.Errorf("Z(0.5) = %v, want 0", got)
	}
	if got, want := stats.FixedHalfWidth(4, 0.05), 2*stats.Z(0.975); got != want {
		t.Errorf("FixedHalfWidth(4, 0.05) = %v, want 2·Z(0.975) = %v", got, want)
	}
}
