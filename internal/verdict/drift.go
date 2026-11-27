// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package verdict

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The drift report shows when an evaluation vendor starts answering differently. Per operation, question, kind
// and vendor, each day's value is compared with the 14 days before it, pooled, and with the other vendors of the
// same question on the same day. It is computed from verdict_daily rows each time it is asked for.
//
// A day's value is the share of true for a boolean question (0 to 1) and the mean level index for a score
// question (0 to levels - 1: verdict_daily keeps no level count, so the index is reported and compared as is).
// For a choice question it is the total variation distance between the day's distribution of options and the
// baseline's (0 to 1), and the baseline is 0.

const (
	BaselineDays = 14  // the days before a day that make its baseline
	AbstainRise  = 0.1 // the abstain flag's rise
	// MaxDriftSeries is the most series (operation, question, kind and vendor) one report reads. Question ids are
	// the caller's own strings, so an operation can hold any number of them.
	MaxDriftSeries = 10000
)

// ErrTooManySeries is Drift's error when the rows hold more than MaxDriftSeries series.
var ErrTooManySeries = fmt.Errorf("the report would hold more than %d question, kind and vendor series: ask for one question", MaxDriftSeries)

// driftTolerance is how far under a threshold a difference may fall and still reach it, so a move of 0.15 that
// floating point computes as 0.1499999999 is a move of 0.15.
const driftTolerance = 1e-9

// The flags of a drift row, in the order a row lists them.
const (
	flagShift    = "shift"
	flagAbstain  = "abstain"
	flagDisagree = "disagree"
)

// DriftOptions are a report's parameters. Today is the last day shown, at UTC midnight.
type DriftOptions struct {
	Today     time.Time
	Days      int     // days shown, 1 to 90
	Min       int64   // answers both sides need for a flag
	Threshold float64 // the shift and disagree distance
}

// DriftRow is one vendor's value for one question on one day.
type DriftRow struct {
	Operation            string             `json:"operation"`
	Question             string             `json:"question"`
	Kind                 string             `json:"kind"`
	Vendor               string             `json:"vendor"`
	Day                  string             `json:"day"`                             // YYYY-MM-DD, UTC
	N                    int64              `json:"n"`                               // answers that day, abstained ones included
	Abstained            int64              `json:"abstained"`                       // abstained answers that day
	Value                *float64           `json:"value"`                           // nil when every answer abstained
	BaselineN            int64              `json:"baseline_n"`                      // answers in the 14 days before, abstained ones included
	Baseline             *float64           `json:"baseline"`                        // nil when those days hold no answered verdict
	AbstainRate          float64            `json:"abstain_rate"`                    // abstained / n
	BaselineAbstainRate  *float64           `json:"baseline_abstain_rate"`           // nil when baseline_n is 0
	Distribution         map[string]float64 `json:"distribution,omitempty"`          // choice only
	BaselineDistribution map[string]float64 `json:"baseline_distribution,omitempty"` // choice only
	Flags                []string           `json:"flags"`                           // shift, abstain, disagree; never null
	DisagreeWith         []string           `json:"disagree_with,omitempty"`         // the vendors it disagrees with, sorted
}

// DriftWindow is the first and last day a report reads: Days days and the BaselineDays before them.
func DriftWindow(o DriftOptions) (first, last time.Time) {
	last = time.Unix(dayIndex(o.Today)*secondsPerDay, 0).UTC()
	return last.AddDate(0, 0, -(o.Days - 1 + BaselineDays)), last
}

const secondsPerDay = 24 * 60 * 60

// dayIndex is the UTC date of t as days since 1970-01-01.
func dayIndex(t time.Time) int64 {
	y, m, d := t.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix() / secondsPerDay
}

// driftSeries is what a report compares: one vendor's answers to one question of one kind. The vendor's models
// add up.
type driftSeries struct {
	operation, question, kind, vendor string
}

// driftSums are a series' counts on one day, or on a baseline's days pooled.
type driftSums struct {
	n, abstained int64
	sumNum       float64
	options      map[string]int64 // choice only: the answers that chose each option
}

func (s *driftSums) add(o *driftSums) {
	s.n += o.n
	s.abstained += o.abstained
	s.sumNum += o.sumNum
	for option, n := range o.options {
		if s.options == nil {
			s.options = map[string]int64{}
		}
		s.options[option] += n
	}
}

// answered is the answers that did not abstain.
func (s *driftSums) answered() int64 { return s.n - s.abstained }

// mean is sum_num / answered: the share of true, or the mean level index. Nil when nothing was answered.
func (s *driftSums) mean() *float64 {
	if s.answered() <= 0 {
		return nil
	}
	v := s.sumNum / float64(s.answered())
	return &v
}

// distribution is each option's share of the answered verdicts. Nil when nothing was answered.
func (s *driftSums) distribution() map[string]float64 {
	if s.answered() <= 0 {
		return nil
	}
	out := make(map[string]float64, len(s.options))
	for option, n := range s.options {
		out[option] = float64(n) / float64(s.answered())
	}
	return out
}

// driftCell is a report row while it is computed: the row, and the day's own numbers the disagree flag compares.
type driftCell struct {
	row      DriftRow
	answered int64
	mean     *float64           // boolean and score
	dist     map[string]float64 // choice
	with     []string           // the vendors it disagrees with
}

// Drift computes the report from rollup rows. It reads no clock and no store. Its only error is
// ErrTooManySeries.
func Drift(rows []core.VerdictDaily, o DriftOptions) ([]DriftRow, error) {
	series := map[driftSeries]map[int64]*driftSums{}
	for _, r := range rows {
		k := driftSeries{r.Operation, r.QuestionID, r.Kind, r.Vendor}
		days := series[k]
		if days == nil {
			if len(series) == MaxDriftSeries {
				return nil, ErrTooManySeries
			}
			days = map[int64]*driftSums{}
			series[k] = days
		}
		d := dayIndex(r.Day)
		sums := days[d]
		if sums == nil {
			sums = &driftSums{}
			days[d] = sums
		}
		// A choice row with no choice holds the abstained answers: they count in n and abstained only.
		one := driftSums{n: r.N, abstained: r.Abstained, sumNum: r.SumNum}
		if r.Kind == core.EvalChoice && r.Choice != "" {
			one.options = map[string]int64{r.Choice: r.N}
		}
		sums.add(&one)
	}

	last := dayIndex(o.Today)
	var cells []*driftCell
	for k, days := range series {
		for d := last - int64(o.Days) + 1; d <= last; d++ {
			day := days[d]
			if day == nil || day.n <= 0 {
				continue
			}
			var base driftSums
			for b := d - BaselineDays; b < d; b++ {
				if x := days[b]; x != nil {
					base.add(x)
				}
			}
			cells = append(cells, driftDay(k, d, day, &base, o))
		}
	}
	driftDisagree(cells, o)

	slices.SortFunc(cells, func(a, b *driftCell) int {
		return cmp.Or(strings.Compare(a.row.Operation, b.row.Operation), strings.Compare(a.row.Question, b.row.Question),
			strings.Compare(a.row.Kind, b.row.Kind), strings.Compare(a.row.Vendor, b.row.Vendor), strings.Compare(a.row.Day, b.row.Day))
	})
	out := make([]DriftRow, 0, len(cells))
	for _, c := range cells {
		r := c.row
		if len(c.with) > 0 {
			slices.Sort(c.with)
			r.Flags = append(r.Flags, flagDisagree)
			r.DisagreeWith = slices.Compact(c.with)
		}
		if r.Flags == nil {
			r.Flags = []string{}
		}
		r.Value, r.Baseline, r.BaselineAbstainRate = roundPtr(r.Value), roundPtr(r.Baseline), roundPtr(r.BaselineAbstainRate)
		r.AbstainRate = round6(r.AbstainRate)
		r.Distribution, r.BaselineDistribution = roundMap(r.Distribution), roundMap(r.BaselineDistribution)
		out = append(out, r)
	}
	return out, nil
}

// driftDay is one series' row for day d, with its shift and abstain flags.
func driftDay(k driftSeries, d int64, day, base *driftSums, o DriftOptions) *driftCell {
	c := &driftCell{answered: day.answered(), row: DriftRow{
		Operation: k.operation, Question: k.question, Kind: k.kind, Vendor: k.vendor,
		Day: time.Unix(d*secondsPerDay, 0).UTC().Format(time.DateOnly),
		N:   day.n, Abstained: day.abstained, BaselineN: base.n,
		AbstainRate: float64(day.abstained) / float64(day.n),
	}}
	if base.n > 0 {
		rate := float64(base.abstained) / float64(base.n)
		c.row.BaselineAbstainRate = &rate
	}
	if k.kind == core.EvalChoice {
		c.dist = day.distribution()
		baseDist := base.distribution()
		c.row.Distribution, c.row.BaselineDistribution = c.dist, baseDist
		if baseDist != nil {
			zero := 0.0
			c.row.Baseline = &zero
			if c.dist != nil {
				tvd := variationDistance(c.dist, baseDist)
				c.row.Value = &tvd
			}
		}
	} else {
		c.mean = day.mean()
		c.row.Value, c.row.Baseline = c.mean, base.mean()
	}

	if c.answered >= o.Min && base.answered() >= o.Min && c.row.Value != nil && c.row.Baseline != nil &&
		reaches(math.Abs(*c.row.Value-*c.row.Baseline), o.Threshold) {
		c.row.Flags = append(c.row.Flags, flagShift)
	}
	if day.n >= o.Min && base.n >= o.Min && c.row.BaselineAbstainRate != nil &&
		reaches(c.row.AbstainRate-*c.row.BaselineAbstainRate, AbstainRise) {
		c.row.Flags = append(c.row.Flags, flagAbstain)
	}
	return c
}

// driftDisagree compares, for each operation, question, kind and day, every two vendors that both have at least
// o.Min answered verdicts, and notes each pair whose values differ by o.Threshold or more on both cells. A choice
// question compares the two day distributions by their total variation distance.
func driftDisagree(cells []*driftCell, o DriftOptions) {
	type same struct{ operation, question, kind, day string }
	groups := map[same][]*driftCell{}
	for _, c := range cells {
		if c.answered > 0 && c.answered >= o.Min {
			g := same{c.row.Operation, c.row.Question, c.row.Kind, c.row.Day}
			groups[g] = append(groups[g], c)
		}
	}
	for _, g := range groups {
		for i, a := range g {
			for _, b := range g[i+1:] {
				var distance float64
				if a.row.Kind == core.EvalChoice {
					distance = variationDistance(a.dist, b.dist)
				} else {
					distance = math.Abs(*a.mean - *b.mean)
				}
				if reaches(distance, o.Threshold) {
					a.with = append(a.with, b.row.Vendor)
					b.with = append(b.with, a.row.Vendor)
				}
			}
		}
	}
}

// reaches reports whether x is at least limit, within driftTolerance.
func reaches(x, limit float64) bool { return x >= limit-driftTolerance }

// variationDistance is the total variation distance between two distributions: half the sum of the absolute
// differences, over every option either side has.
func variationDistance(a, b map[string]float64) float64 {
	var sum float64
	for option, x := range a {
		sum += math.Abs(x - b[option])
	}
	for option, y := range b {
		if _, ok := a[option]; !ok {
			sum += math.Abs(y)
		}
	}
	return sum / 2
}

// round6 is x rounded to 6 decimals.
func round6(x float64) float64 { return math.Round(x*1e6) / 1e6 }

func roundPtr(p *float64) *float64 {
	if p == nil {
		return nil
	}
	v := round6(*p)
	return &v
}

func roundMap(m map[string]float64) map[string]float64 {
	if m == nil {
		return nil
	}
	out := make(map[string]float64, len(m))
	for k, v := range m {
		out[k] = round6(v)
	}
	return out
}
