// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package report computes the report of one phase of an experiment from the ledger: the counts per arm, the
// split check, each metric by arm with its comparisons, the guardrails and the verdict (spec section 7). It
// stores nothing: the report job (task 06) stores what it computes.
package report

import (
	"cmp"
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/Ken-Technology/bobr/internal/ab"
	abphase "github.com/Ken-Technology/bobr/internal/ab/phase"
	"github.com/Ken-Technology/bobr/internal/ab/replay"
	"github.com/Ken-Technology/bobr/internal/ab/stats"
	"github.com/Ken-Technology/bobr/internal/core"
)

// noteNotBuilt is the note of a metric no task has registered yet.
const noteNotBuilt = "not built yet"

// The latency percentiles: computed from a sample of units with a seeded bootstrap, not from sums. Descriptive,
// they never decide.
var percentileNames = []string{"latency_p50", "latency_p95", "ttft_p95"}

const (
	sampleUnits = 20000 // the most units per arm the percentiles read
	resamples   = 1000  // the bootstrap's resamples per arm
)

// Env is what Compute reads.
type Env struct {
	Store   core.Store
	Phases  ab.PhaseFinder
	Metrics *ab.MetricSet
	Now     func() time.Time
}

// Compute computes the report of one phase of experiment (0 means the current phase) from snap.
// It reads the ledger once for the sums of every call metric, once for what each arm sent (its models are the
// sums of that), once for the latency sample, plus once per unit metric. It stores nothing.
func Compute(ctx context.Context, env Env, snap *core.Snapshot, experiment string, phase int) (*core.Report, error) {
	stored, ok := snap.Experiments[experiment]
	if !ok {
		return nil, core.Errorf(core.ErrNotFound, "experiment %s does not exist", experiment)
	}
	sp := stored.WithDefaults()
	project := snap.Project

	phases, err := env.Phases.Phases(ctx, project, experiment, stored)
	if err != nil {
		return nil, err
	}
	if len(phases) == 0 {
		return nil, core.Errorf(core.ErrNotFound, "experiment %s has not started", experiment)
	}
	if phase == 0 {
		phase = len(phases)
	}
	if phase < 1 || phase > len(phases) {
		return nil, core.Errorf(core.ErrNotFound, "experiment %s has no phase %d", experiment, phase)
	}
	ph := phases[phase-1]
	now := env.Now()
	until := now
	if ph.End != nil {
		until = *ph.End
	}

	// The arms: the live ones, the control, the treatments, and alpha split over the treatments.
	var treatments []string
	for _, a := range ph.Arms {
		if a != sp.Control {
			treatments = append(treatments, a)
		}
	}
	c := &computation{ctx: ctx, env: env, project: project, sp: sp, treatments: treatments,
		alpha: sp.Alpha / float64(max(len(treatments), 1)), nStar: stats.NStar(sp.PlannedUnits, len(ph.Arms))}
	inForce, _ := snap.RunningExperiment(sp.Operation)

	// The sums: one read of the ledger for every call metric.
	c.q = core.SumsQuery{Experiment: experiment, Unit: sp.Unit, Since: ph.Start, Until: until,
		Window: time.Duration(sp.OutcomeWindowSeconds) * time.Second, Now: now}
	for _, m := range env.Metrics.Calls() {
		num, den := m.Columns()
		c.q.Metrics = append(c.q.Metrics, core.MetricPair{Name: m.Name(), Num: num, Den: den})
	}
	sums, err := env.Store.ArmSums(ctx, project, c.q)
	if err != nil {
		return nil, err
	}

	r := &core.Report{Project: project, Experiment: experiment, Operation: sp.Operation, Phase: ph.Number, Phases: len(phases),
		Start: ph.Start, End: ph.End, ComputedAt: now, State: sp.State, Control: sp.Control, Unit: sp.Unit, Mode: sp.Mode,
		Alpha: sp.Alpha, NotInForce: sp.State == core.ExperimentRunning && inForce != "" && inForce != experiment}
	r.Arms = c.armSummaries(ph, sums)
	// What each arm's calls sent, and so its calls per model: a scope override, a family move or a prompt label
	// that moved shows here.
	sent, err := env.Store.ArmSent(ctx, project, c.q)
	if err != nil {
		return nil, err
	}
	for i := range r.Arms {
		r.Arms[i].Sent = sent[r.Arms[i].Variant]
		r.Arms[i].Models = modelsOf(r.Arms[i].Sent)
	}
	r.NoControl = !slices.Contains(ph.Arms, sp.Control) || c.units[sp.Control] == 0
	c.noControl = r.NoControl
	c.extraCostPerDay(r.Arms, until.Sub(ph.Start))
	r.SplitCheck = splitCheck(ph, r.Arms)

	r.Metrics = []core.MetricResult{}
	after := 0 // where the percentiles go: after the last call metric
	for _, name := range metricNames(sp, env.Metrics) {
		if slices.Contains(percentileNames, name) {
			continue // computed below, once, wherever the spec names it
		}
		mr, err := c.metric(name)
		if err != nil {
			return nil, err
		}
		r.Metrics = append(r.Metrics, mr)
		m, _ := env.Metrics.Lookup(name)
		if _, call := m.(ab.CallMetric); call || slices.Contains(core.CallMetricNames, name) {
			after = len(r.Metrics)
		}
	}
	percentiles, err := c.percentiles(experiment, ph.Number)
	if err != nil {
		return nil, err
	}
	// Never before the primary: Decide reads the first metric.
	r.Metrics = slices.Insert(r.Metrics, max(after, min(1, len(r.Metrics))), percentiles...)
	r.Guardrails = c.guardrails(r.Metrics)

	events, err := abphase.Events(ctx, env.Store, project, experiment, stored, phases)
	if err != nil {
		return nil, err
	}
	for _, e := range events {
		if e.Phase == ph.Number {
			r.Events = append(r.Events, e)
		}
	}
	if r.Replay, err = replay.Latest(ctx, env.Store, project, experiment, ph); err != nil {
		return nil, err
	}
	r.Verdict = Decide(r)
	return r, nil
}

// computation is what the steps of one Compute share.
type computation struct {
	ctx        context.Context
	env        Env
	project    string
	sp         core.ExperimentSpec // defaults applied
	q          core.SumsQuery
	treatments []string // the live arms other than the control, by name
	alpha      float64  // after the Bonferroni split
	nStar      float64
	noControl  bool

	arms  []string                         // every arm the report shows: control first, then by name
	units map[string]int64                 // by arm
	sums  map[string]core.ArmSums          // by arm
	diffs map[string]map[string]stats.Diff // by metric, then treatment: the comparisons that have an interval
}

// armSummaries is one summary per variant that is live in the phase or has rows: the control first, then by name.
func (c *computation) armSummaries(ph core.Phase, sums []core.ArmSums) []core.ArmSummary {
	c.sums, c.units = map[string]core.ArmSums{}, map[string]int64{}
	names := slices.Clone(ph.Arms)
	for _, s := range sums {
		c.sums[s.Variant], c.units[s.Variant] = s, s.Units
		names = append(names, s.Variant)
	}
	slices.SortFunc(names, func(a, b string) int {
		return cmp.Or(-cmp.Compare(btoi(a == c.sp.Control), btoi(b == c.sp.Control)), cmp.Compare(a, b))
	})
	c.arms = slices.Compact(names)
	out := make([]core.ArmSummary, 0, len(c.arms))
	for _, a := range c.arms {
		s := c.sums[a]
		out = append(out, core.ArmSummary{Variant: a, Weight: ph.Weights[a], Control: a == c.sp.Control, Units: s.Units,
			Calls: s.Calls, SpendUSD: s.SpendUSD, Crossovers: s.Crossovers, NoUnitCalls: s.NoUnitCalls})
	}
	return out
}

// extraCostPerDay sets each treatment arm's extra cost per day at its current traffic: its cost_per_call mean
// less the control's, times the arm's calls, over the phase's days (at least one hour). It stays nil for the
// control, when either arm has no cost_per_call mean, and when the report has no control.
func (c *computation) extraCostPerDay(arms []core.ArmSummary, phase time.Duration) {
	days := max(phase, time.Hour).Hours() / 24
	control := stats.RatioFromSums(c.sums[c.sp.Control].Metrics["cost_per_call"])
	if c.noControl || !control.HasMean {
		return
	}
	for i, a := range arms {
		if !slices.Contains(c.treatments, a.Variant) {
			continue
		}
		if m := stats.RatioFromSums(c.sums[a.Variant].Metrics["cost_per_call"]); m.HasMean {
			arms[i].ExtraCostPerDayUSD = ptr((m.Mean - control.Mean) * float64(a.Calls) / days)
		}
	}
}

// percentiles is latency_p50, latency_p95 and ttft_p95 of each arm, over at most sampleUnits units per arm,
// with bootstrap intervals from one generator seeded by the experiment and phase, the arms in the report's
// order. They are descriptive: each comparison is the difference of the point values, with no interval and no
// verdict. An arm under 2 units has no interval. It stops before an arm's bootstrap once ctx is done.
func (c *computation) percentiles(experiment string, phase int) ([]core.MetricResult, error) {
	sample, err := c.env.Store.LatencySample(c.ctx, c.project, c.q, sampleUnits)
	if err != nil {
		return nil, err
	}
	rng := rand.New(rand.NewPCG(stats.Seed(experiment, phase)))
	byArm := map[string]stats.Percentiles{}
	for _, a := range c.arms {
		if err := c.ctx.Err(); err != nil {
			return nil, err
		}
		byArm[a] = stats.BootstrapPercentiles(sample[a], resamples, rng)
	}
	// est is arm's estimate of the i-th of percentileNames.
	est := func(arm string, i int) stats.Estimate {
		p := byArm[arm]
		return [...]stats.Estimate{p.LatencyP50, p.LatencyP95, p.TTFTP95}[i]
	}
	out := make([]core.MetricResult, 0, len(percentileNames))
	for i, name := range percentileNames {
		mr := core.MetricResult{Metric: name, Better: core.BetterLower, Role: core.MetricDescriptive, Arms: []core.ArmValue{}}
		for _, a := range c.arms {
			e := est(a, i)
			v := core.ArmValue{Variant: a, N: e.N}
			if e.OK {
				v.Value = ptr(e.Value)
				if e.N >= 2 {
					v.Low, v.High = ptr(e.Low), ptr(e.High)
				}
			}
			mr.Arms = append(mr.Arms, v)
		}
		if !c.noControl {
			control := est(c.sp.Control, i)
			for _, t := range c.treatments {
				cm := core.Comparison{Variant: t, Verdict: core.VerdictUndecided, Alpha: c.alpha}
				if e := est(t, i); e.OK && control.OK {
					cm.Change = ptr(e.Value - control.Value)
				}
				mr.Comparisons = append(mr.Comparisons, cm)
			}
		}
		out = append(out, mr)
	}
	return out, nil
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// splitCheck checks the live arms' units against their shares of the weights. An arm of weight 0 with units
// is a leak.
func splitCheck(ph core.Phase, arms []core.ArmSummary) core.SplitCheck {
	sc := core.SplitCheck{Units: map[string]int64{}, Expected: map[string]float64{}}
	weights := 0
	for _, a := range ph.Arms {
		weights += ph.Weights[a]
	}
	var n []int64
	var p []float64
	var total int64
	for _, a := range arms {
		sc.Units[a.Variant] = a.Units
		sc.Crossovers += a.Crossovers
		sc.NoUnitCalls += a.NoUnitCalls
		if a.Weight <= 0 || !slices.Contains(ph.Arms, a.Variant) {
			sc.Expected[a.Variant] = 0
			sc.LeakUnits += a.Units
			continue
		}
		share := float64(a.Weight) / float64(weights)
		sc.Expected[a.Variant] = share
		n, p, total = append(n, a.Units), append(p, share), total+a.Units
	}
	var bf float64
	if total >= 100 {
		bf = stats.SplitEvidence(n, p)
		sc.Evidence = &bf
	}
	sc.Status = stats.SplitStatus(total, sc.LeakUnits, sc.Crossovers, bf)
	return sc
}

// metricNames is the report's metrics, each once, in this order: the primary, each guardrail's metric, every
// registered call metric in core.CallMetricNames order (any other after them, by name), then the spec's own.
func metricNames(sp core.ExperimentSpec, set *ab.MetricSet) []string {
	names := []string{sp.Primary.Metric}
	for _, g := range sp.Guardrails {
		names = append(names, g.Metric)
	}
	calls := set.Calls() // by name
	rank := func(name string) int {
		if i := slices.Index(core.CallMetricNames, name); i >= 0 {
			return i
		}
		return len(core.CallMetricNames)
	}
	slices.SortStableFunc(calls, func(a, b ab.CallMetric) int { return cmp.Compare(rank(a.Name()), rank(b.Name())) })
	for _, m := range calls {
		names = append(names, m.Name())
	}
	names = append(names, sp.Metrics...)
	var out []string
	for _, n := range names {
		if n != "" && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

// metric is one metric across the arms, with one comparison per treatment unless the report has no control.
func (c *computation) metric(name string) (core.MetricResult, error) {
	m, ok := c.env.Metrics.Lookup(name)
	better := core.BetterNone
	if ok {
		better = m.Better()
	}
	if name == c.sp.Primary.Metric && c.sp.Primary.Better != "" {
		better = c.sp.Primary.Better
	}
	mr := core.MetricResult{Metric: name, Better: better, Role: core.MetricDecides, Arms: []core.ArmValue{}}

	sums := map[string]core.MetricSums{}
	switch mm := m.(type) {
	case ab.CallMetric:
		for _, a := range c.arms {
			sums[a] = c.sums[a].Metrics[name]
		}
	case ab.UnitMetric:
		res, err := mm.UnitValues(c.ctx, c.env.Store, c.project, c.q)
		if err != nil {
			return core.MetricResult{}, fmt.Errorf("metric %s: %w", name, err)
		}
		for _, v := range res.Values {
			if !v.Matured || !slices.Contains(c.arms, v.Variant) {
				continue
			}
			s := sums[v.Variant]
			s.N++
			s.SumX, s.SumY = s.SumX+v.X, s.SumY+v.Y
			s.SumXX, s.SumYY, s.SumXY = s.SumXX+v.X*v.X, s.SumYY+v.Y*v.Y, s.SumXY+v.X*v.Y
			sums[v.Variant] = s
		}
		mr.Note = res.Note
		mr.Scores = res.Scores // a score metric says which scores it read
		if res.Advisory {
			mr.Role = core.MetricAdvisory
		}
	default:
		// Not registered: shown, never deciding, with no arms until its task registers it.
		mr.Note, mr.Role = noteNotBuilt, core.MetricAdvisory
		if slices.Contains(core.DescriptiveMetricNames, name) {
			mr.Role = core.MetricDescriptive
		}
		return mr, nil
	}
	if m.Descriptive() {
		mr.Role = core.MetricDescriptive
	}

	ratios := map[string]stats.Ratio{}
	for _, a := range c.arms {
		r := stats.RatioFromSums(sums[a])
		ratios[a] = r
		v := core.ArmValue{Variant: a, N: r.N}
		if r.HasMean {
			v.Value = ptr(r.Mean)
		}
		if r.OK {
			h := halfWidth(c.sp, r.Var, r.N, c.alpha, c.nStar)
			v.Low, v.High = ptr(r.Mean-h), ptr(r.Mean+h)
		}
		mr.Arms = append(mr.Arms, v)
	}
	if c.noControl {
		return mr, nil
	}

	control := c.sp.Control
	var wait string // judge's note when fixed mode holds a comparison back
	for _, t := range c.treatments {
		cmpn := core.Comparison{Variant: t, Verdict: core.VerdictUndecided, Alpha: c.alpha}
		d, ok := stats.Compare(ratios[t], ratios[control])
		if ok {
			h := halfWidth(c.sp, d.V, d.N, c.alpha, c.nStar)
			cmpn.Change, cmpn.Low, cmpn.High = ptr(d.D), ptr(d.D-h), ptr(d.D+h)
			if d.HasR {
				hr := halfWidth(c.sp, d.VR, d.N, c.alpha, c.nStar)
				cmpn.Relative, cmpn.RelativeLow, cmpn.RelativeHigh = ptr(d.R), ptr(d.R-hr), ptr(d.R+hr)
			}
			if c.diffs == nil {
				c.diffs = map[string]map[string]stats.Diff{}
			}
			if c.diffs[name] == nil {
				c.diffs[name] = map[string]stats.Diff{}
			}
			c.diffs[name][t] = d
		}
		if note := judge(c.sp, m, better, d, &cmpn, min(c.units[t], c.units[control]), c.alpha, c.nStar); note != "" {
			wait = note
		}
		if mr.Role == core.MetricAdvisory {
			cmpn.Verdict = core.VerdictUndecided // an advisory metric never decides
		}
		mr.Comparisons = append(mr.Comparisons, cmpn)
	}
	// Fixed mode before its planned size: the metric says why it waits, after any note of its own.
	switch {
	case wait == "":
	case mr.Note == "":
		mr.Note = wait
	default:
		mr.Note += "; " + wait
	}
	return mr, nil
}

// guardrails checks each guardrail on each treatment arm, from its metric's comparison: broken when even the
// one-sided bound in the bad direction is worse than the limit. With no comparison, or on a metric that does
// not decide (advisory or descriptive), it is not broken.
func (c *computation) guardrails(results []core.MetricResult) []core.GuardrailResult {
	var out []core.GuardrailResult
	for _, g := range c.sp.Guardrails {
		i := slices.IndexFunc(results, func(mr core.MetricResult) bool { return mr.Metric == g.Metric })
		for _, t := range c.treatments {
			gr := core.GuardrailResult{Metric: g.Metric, MaxWorse: g.MaxWorse, Relative: g.Relative, Variant: t}
			d, ok := c.diffs[g.Metric][t]
			var mr core.MetricResult
			if i >= 0 {
				mr = results[i]
			}
			j := slices.IndexFunc(mr.Comparisons, func(cm core.Comparison) bool { return cm.Variant == t })
			directed := mr.Better == core.BetterLower || mr.Better == core.BetterHigher
			if !ok || j < 0 || !directed || mr.Role != core.MetricDecides || (g.Relative && !d.HasR) {
				out = append(out, gr)
				continue
			}
			cm := mr.Comparisons[j]
			bad, v := d.D, d.V
			gr.Change, gr.Low, gr.High = cm.Change, cm.Low, cm.High
			if g.Relative {
				bad, v = d.R, d.VR
				gr.Change, gr.Low, gr.High = cm.Relative, cm.RelativeLow, cm.RelativeHigh
			}
			if mr.Better == core.BetterHigher {
				bad = -bad
			}
			bound := bad - stats.SeqHalfWidthOneSided(v, d.N, c.alpha, c.nStar)
			gr.Bound, gr.Broken = &bound, bound > g.MaxWorse
			out = append(out, gr)
		}
	}
	return out
}

func ptr(v float64) *float64 { return &v }

// modelsOf is the calls per model of an arm's sent groups; nil for none, as an arm with no calls had before.
func modelsOf(sent []core.ArmSent) map[string]int64 {
	if len(sent) == 0 {
		return nil
	}
	out := make(map[string]int64, len(sent))
	for _, s := range sent {
		out[s.Model] += s.Calls
	}
	return out
}
