// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package stats_test

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/Ken-Technology/bobr/internal/ab/stats"
	"github.com/Ken-Technology/bobr/internal/core"
)

// TestAAPeeking proves that the sequential interval and the split check stay valid when someone looks often:
// 2,000 A/A experiments, each with 2,000 units at 50/50, looked at 50 times (every 40 units). Both arms draw
// from the same distribution, so every verdict is a false one, and so is every split mismatch.
//
// Each unit lands in an arm by a fair coin and makes 1 to 3 calls, each costing exp(N(-6, 0.5)) USD. At each
// look the running sums give each arm's cost per call, the comparison and its sequential interval (alpha 0.05,
// n* 5,000): better or worse when the interval excludes 0. From 100 units on, the split check reads the arm
// counts against 50/50. An experiment is decided when any look gave a verdict, and a mismatch when any look
// gave evidence of at least 1,000.
//
// The limits are 6% decided and 0.3% mismatch. A Python run of the same design gave about 0.7% decided and no
// mismatch: the interval is conservative at these sizes, so a share far above that is a bug even under 6%.
// The seed is fixed, so the test gives the same answer every run.
func TestAAPeeking(t *testing.T) {
	const (
		experiments = 2000
		units       = 2000
		every       = 40 // units between looks: 50 looks
		alpha       = 0.05
		nStar       = 5000
		splitFrom   = 100 // the split check reads nothing below it
		maxDecided  = 0.06
		maxMismatch = 0.003
	)
	rng := rand.New(rand.NewPCG(1, 2))
	shares := []float64{0.5, 0.5}
	counts := make([]int64, 2)
	decided, mismatch, looks := 0, 0, 0
	for range experiments {
		var sums [2]core.MetricSums // control, treatment: running sums, so a look costs no pass over the units
		var dec, mis bool
		for u := 1; u <= units; u++ {
			arm := rng.IntN(2)
			y := float64(1 + rng.IntN(3))
			x := 0.0
			for range int(y) {
				x += math.Exp(-6 + 0.5*rng.NormFloat64())
			}
			s := &sums[arm]
			s.N++
			s.SumX, s.SumY = s.SumX+x, s.SumY+y
			s.SumXX, s.SumYY, s.SumXY = s.SumXX+x*x, s.SumYY+y*y, s.SumXY+x*y
			if u%every != 0 {
				continue
			}
			looks++
			if !dec {
				if d, ok := stats.Compare(stats.RatioFromSums(sums[1]), stats.RatioFromSums(sums[0])); ok {
					h := stats.SeqHalfWidth(d.V, d.N, alpha, nStar)
					dec = d.D+h < 0 || d.D-h > 0
				}
			}
			if !mis && u >= splitFrom {
				counts[0], counts[1] = sums[0].N, sums[1].N
				mis = stats.SplitEvidence(counts, shares) >= 1000
			}
		}
		if dec {
			decided++
		}
		if mis {
			mismatch++
		}
	}
	if want := experiments * units / every; looks != want {
		t.Fatalf("%d looks, want %d", looks, want)
	}
	decidedShare, mismatchShare := float64(decided)/experiments, float64(mismatch)/experiments
	t.Logf("A/A over %d experiments of %d units, %d looks each: decided %.2f%% (%d), mismatch %.2f%% (%d)",
		experiments, units, units/every, 100*decidedShare, decided, 100*mismatchShare, mismatch)
	if decidedShare > maxDecided {
		t.Errorf("decided share %.2f%%, want at most %.0f%%: peeking breaks the sequential interval", 100*decidedShare, 100*maxDecided)
	}
	if mismatchShare > maxMismatch {
		t.Errorf("mismatch share %.2f%%, want at most %.1f%%: peeking breaks the split check", 100*mismatchShare, 100*maxMismatch)
	}
}
