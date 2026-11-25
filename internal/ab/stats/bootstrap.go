// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package stats

import (
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"math/rand/v2"
	"slices"
	"strconv"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The latency percentiles of an arm, with a percentile bootstrap over units. A percentile never decides: the
// report shows it as descriptive.

// Percentiles is one arm's p50 and p95 of its call latencies, and p95 of its time to first token,
// each with a 95% percentile bootstrap interval over units.
type Percentiles struct {
	LatencyP50, LatencyP95, TTFTP95 Estimate
}

// Estimate is a point value with its interval. OK is false when there were no values.
type Estimate struct {
	Value, Low, High float64
	N                int64 // units that had values
	OK               bool
}

// BootstrapPercentiles resamples units with replacement (resamples times; 1,000 in the report) from
// rng and recomputes each percentile over the calls of the resampled units. The interval is the
// 2.5th and 97.5th percentile of the resampled values.
//
// Every percentile is a nearest rank: the smallest value whose cumulative weight reaches p times the total
// weight. The point value gives each call weight 1; a resample gives each call its unit's number of draws. A
// resample with no values of a measure (no unit drawn had a time to first token) adds no value to its
// interval. With fewer than 2 units there is nothing to resample: Low and High stay at the value, and the
// report shows no interval.
func BootstrapPercentiles(units []core.UnitSample, resamples int, rng *rand.Rand) Percentiles {
	n := len(units)
	lat := newSeries(units, func(u core.UnitSample) []float64 { return u.LatencyMS })
	ttft := newSeries(units, func(u core.UnitSample) []float64 { return u.TTFTMS })
	latPs, ttftPs := []int64{50, 95}, []int64{95}

	ones := make([]int64, n)
	for i := range ones {
		ones[i] = 1
	}
	var p Percentiles
	point := make([]float64, 2)
	if t := lat.total(ones); t > 0 {
		lat.walk(ones, t, latPs, point)
		p.LatencyP50 = Estimate{Value: point[0], Low: point[0], High: point[0], N: lat.units, OK: true}
		p.LatencyP95 = Estimate{Value: point[1], Low: point[1], High: point[1], N: lat.units, OK: true}
	}
	if t := ttft.total(ones); t > 0 {
		ttft.walk(ones, t, ttftPs, point)
		p.TTFTP95 = Estimate{Value: point[0], Low: point[0], High: point[0], N: ttft.units, OK: true}
	}
	if n < 2 || resamples < 1 {
		return p
	}

	// Each resample draws n units and counts each unit's draws; the walks read the counts as weights.
	counts := make([]int64, n)
	lat50, lat95, ttft95 := make([]float64, 0, resamples), make([]float64, 0, resamples), make([]float64, 0, resamples)
	got := make([]float64, 2)
	for range resamples {
		clear(counts)
		var latTotal, ttftTotal int64
		for range n {
			i := rng.IntN(n)
			counts[i]++
			latTotal += lat.per[i]
			ttftTotal += ttft.per[i]
		}
		if latTotal > 0 {
			lat.walk(counts, latTotal, latPs, got)
			lat50, lat95 = append(lat50, got[0]), append(lat95, got[1])
		}
		if ttftTotal > 0 {
			ttft.walk(counts, ttftTotal, ttftPs, got)
			ttft95 = append(ttft95, got[0])
		}
	}
	p.LatencyP50.interval(lat50)
	p.LatencyP95.interval(lat95)
	p.TTFTP95.interval(ttft95)
	return p
}

// Seed is the bootstrap's seed for one experiment and phase: the first 16 bytes of
// SHA-256(experiment + "\x00" + phase number in decimal), as the two words of rand.NewPCG.
// Each word reads 8 bytes big-endian.
func Seed(experiment string, phase int) (uint64, uint64) {
	sum := sha256.Sum256([]byte(experiment + "\x00" + strconv.Itoa(phase)))
	return binary.BigEndian.Uint64(sum[:8]), binary.BigEndian.Uint64(sum[8:16])
}

// tagged is one call's value and the index of its unit.
type tagged struct {
	v    float64
	unit int
}

// series is one measure's call values over an arm's units, sorted once.
type series struct {
	vals  []tagged // by value
	per   []int64  // values per unit, by unit index
	units int64    // units with at least one value
}

func newSeries(units []core.UnitSample, values func(core.UnitSample) []float64) series {
	s := series{per: make([]int64, len(units))}
	for i, u := range units {
		vs := values(u)
		for _, v := range vs {
			s.vals = append(s.vals, tagged{v: v, unit: i})
		}
		s.per[i] = int64(len(vs))
		if len(vs) > 0 {
			s.units++
		}
	}
	slices.SortFunc(s.vals, func(a, b tagged) int { return cmp.Compare(a.v, b.v) })
	return s
}

// total is the weight of every value when each unit's values weigh weights[unit].
func (s series) total(weights []int64) int64 {
	var t int64
	for i, n := range s.per {
		t += n * weights[i]
	}
	return t
}

// walk goes once over the sorted values, each of weight weights[unit], and puts into out[j] the smallest value
// whose cumulative weight reaches ps[j] hundredths of total. ps ascends; total is above 0.
func (s series) walk(weights []int64, total int64, ps []int64, out []float64) {
	j := 0
	var cum int64
	for _, t := range s.vals {
		w := weights[t.unit]
		if w == 0 {
			continue
		}
		cum += w
		for j < len(ps) && 100*cum >= ps[j]*total {
			out[j] = t.v
			j++
		}
		if j == len(ps) {
			return
		}
	}
}

// interval sets e's Low and High to the nearest-rank 2.5th and 97.5th percentiles of draws. With no draws, they
// stay where they are.
func (e *Estimate) interval(draws []float64) {
	if !e.OK || len(draws) == 0 {
		return
	}
	slices.Sort(draws)
	r := int64(len(draws))
	rank := func(permille int64) int64 { return max(1, (permille*r+999)/1000) } // the smallest k with k/r >= permille/1000
	e.Low, e.High = draws[rank(25)-1], draws[rank(975)-1]
}
