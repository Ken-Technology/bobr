// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package stats_test

import (
	"fmt"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/ab/stats"
	"github.com/Ken-Technology/bobr/internal/core"
)

// TestPercentilePoint: the point values are nearest-rank percentiles over the calls, each call of weight 1.
func TestPercentilePoint(t *testing.T) {
	units := []core.UnitSample{
		{Unit: "a", LatencyMS: []float64{100}},
		{Unit: "b", LatencyMS: []float64{300, 200}},
		{Unit: "c", LatencyMS: []float64{400}},
	}
	p := stats.BootstrapPercentiles(units, 200, rand.New(rand.NewPCG(stats.Seed("e1", 1))))
	if e := p.LatencyP50; !e.OK || e.Value != 200 || e.N != 3 {
		t.Errorf("p50 = %+v, want 200 over 3 units", e)
	}
	if e := p.LatencyP95; !e.OK || e.Value != 400 || e.N != 3 {
		t.Errorf("p95 = %+v, want 400 over 3 units", e)
	}
	for _, e := range []stats.Estimate{p.LatencyP50, p.LatencyP95} {
		if e.Low > e.Value || e.High < e.Value || e.Low < 100 || e.High > 400 {
			t.Errorf("interval [%v, %v] around %v, want it inside the values and around the point", e.Low, e.High, e.Value)
		}
	}
	if p.TTFTP95.OK || p.TTFTP95.N != 0 {
		t.Errorf("ttft p95 with no ttft values = %+v, want not OK", p.TTFTP95)
	}

	// Nearest rank: the smallest value whose share of the calls reaches p. 20 values 1 to 20: p50 is the 10th,
	// p95 the 19th.
	var many []core.UnitSample
	for i := 20; i >= 1; i-- {
		many = append(many, core.UnitSample{Unit: fmt.Sprint(i), LatencyMS: []float64{float64(i)}, TTFTMS: []float64{float64(i)}})
	}
	p = stats.BootstrapPercentiles(many, 10, rand.New(rand.NewPCG(1, 2)))
	if p.LatencyP50.Value != 10 || p.LatencyP95.Value != 19 || p.TTFTP95.Value != 19 || p.TTFTP95.N != 20 {
		t.Errorf("1 to 20: p50 %v, p95 %v, ttft p95 %v (n %d); want 10, 19, 19 (n 20)",
			p.LatencyP50.Value, p.LatencyP95.Value, p.TTFTP95.Value, p.TTFTP95.N)
	}

	// No units at all.
	if p := stats.BootstrapPercentiles(nil, 10, rand.New(rand.NewPCG(1, 2))); p.LatencyP50.OK || p.LatencyP95.OK || p.TTFTP95.OK {
		t.Errorf("no units = %+v, want nothing OK", p)
	}
	// One unit: a value, and Low and High at the value (the report shows no interval under 2 units).
	if p := stats.BootstrapPercentiles(units[1:2], 10, rand.New(rand.NewPCG(1, 2))); !p.LatencyP50.OK || p.LatencyP50.N != 1 ||
		p.LatencyP50.Value != 200 || p.LatencyP50.Low != 200 || p.LatencyP50.High != 200 {
		t.Errorf("one unit = %+v, want p50 200 with Low and High at it", p.LatencyP50)
	}
}

// bootUnits is n units of 3 calls each: latency 100 to 1,099 ms and ttft a third of it, from a fixed generator.
func bootUnits(n int) []core.UnitSample {
	g := rand.New(rand.NewPCG(7, 7))
	units := make([]core.UnitSample, n)
	for i := range units {
		u := core.UnitSample{Unit: fmt.Sprintf("u%05d", i)}
		for range 3 {
			l := float64(100 + g.IntN(1000))
			u.LatencyMS = append(u.LatencyMS, l)
			u.TTFTMS = append(u.TTFTMS, l/3)
		}
		units[i] = u
	}
	return units
}

// TestBootstrapSeeded: the same seed gives the same intervals, another seed others; each interval holds its
// point value; and 1,000 resamples over 20,000 units of 3 calls run in about a second.
func TestBootstrapSeeded(t *testing.T) {
	units := bootUnits(500)
	run := func(experiment string, phase int) stats.Percentiles {
		return stats.BootstrapPercentiles(units, 1000, rand.New(rand.NewPCG(stats.Seed(experiment, phase))))
	}
	a, b, other := run("e1", 2), run("e1", 2), run("e1", 3)
	if a != b {
		t.Fatalf("two runs of one seed differ:\n%+v\n%+v", a, b)
	}
	if a == other {
		t.Errorf("phases 2 and 3 give the same intervals: %+v", a)
	}
	for name, e := range map[string]stats.Estimate{"latency p50": a.LatencyP50, "latency p95": a.LatencyP95, "ttft p95": a.TTFTP95} {
		if !e.OK || e.N != 500 || !(e.Low <= e.Value && e.Value <= e.High) || !(e.Low < e.High) {
			t.Errorf("%s = %+v, want an interval around the point over 500 units", name, e)
		}
	}
	t.Logf("500 units: p50 %v [%v, %v], p95 %v [%v, %v], ttft p95 %v [%v, %v]", a.LatencyP50.Value, a.LatencyP50.Low,
		a.LatencyP50.High, a.LatencyP95.Value, a.LatencyP95.Low, a.LatencyP95.High, a.TTFTP95.Value, a.TTFTP95.Low, a.TTFTP95.High)

	// The seed: the first 16 bytes of SHA-256 of the experiment, a zero byte and the phase in decimal.
	if s1, s2 := stats.Seed("e1", 2); s1 == 0 || s2 == 0 || s1 == s2 {
		t.Errorf("Seed(e1, 2) = %d, %d", s1, s2)
	}
	if x1, _ := stats.Seed("e1", 12); x1 == func() uint64 { v, _ := stats.Seed("e11", 2); return v }() {
		t.Error(`Seed("e1", 12) equals Seed("e11", 2): the zero byte must keep them apart`)
	}

	big := bootUnits(20000)
	start := time.Now()
	p := stats.BootstrapPercentiles(big, 1000, rand.New(rand.NewPCG(stats.Seed("e1", 2))))
	t.Logf("1,000 resamples over 20,000 units of 3 calls: %s (p95 %v [%v, %v])", time.Since(start), p.LatencyP95.Value,
		p.LatencyP95.Low, p.LatencyP95.High)
}
