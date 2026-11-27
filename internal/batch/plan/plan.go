// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package plan is the batch planner: it assigns a job's queued rows to targets (sync, flex or a vendor's batch
// API) and cuts them into chunks. It is pure: rows, targets, their stats and the clock come in through
// core.BatchPlanInput and the plan goes out as core.BatchPlan. It reads no database, network, clock or random
// source, logs nothing, and no map order reaches its answer, so the same input always gives the same plan.
package plan

import (
	"cmp"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The stats sources.
const (
	sourcePrior    = "prior"
	sourceMeasured = "measured"
	sourceMixed    = "mixed"
)

// Planner is the batch planner. Its zero value plans every wave: what a plan preview shows. With StartNow set
// it is the scheduler's Planner step, which turns each assignment into a chunk and sends it at once: the plan
// then holds only the vendor batches that can start now (wave 0), and the rows of later waves stay queued for a
// later tick, so no vendor ever has more than its max_active batches in flight.
type Planner struct {
	StartNow bool
}

var _ core.Planner = Planner{}

// Plan assigns the input's queued rows, group by group and, within a group, partition by partition (rows with
// the same excluded targets). For each partition the candidates are the group's targets whose lane the job
// allows (no lanes: all three) and that the partition has not excluded. A candidate is feasible when it can
// still take rows in time (see Margin, FastTime and the batch budget B = L - m - T, minus F + C with escalate
// auto); feasible candidates are sorted by expected cost, (1 - f) x p_t + f x p_next summed over the rows, then
// tier, then lane (batch, flex, sync), then key. Candidates equal in all three but key split their rows by
// weighted rendezvous hashing; each fills up to its capacity in that order. Rows no candidate can take in time
// are at risk: with escalate auto they go to the candidate that finishes them first, with never to the cheapest.
// Rows with core.BatchMaxAttempts attempts or more are not planned. Each target's rows are cut into chunks, one
// assignment each, and the plan sums them: rows, at-risk rows, EstUSD, SyncEquivalentUSD (each group's rows at
// its first sync target's price, else their own), EstFinish (the latest assignment's) and StatsSource.
func (pl Planner) Plan(in core.BatchPlanInput) core.BatchPlan {
	p := &planner{in: in, startNow: pl.StartNow, w: newWindow(in.Now, in.Deadline), fastUsed: map[core.TargetKey]int{},
		fastSent: map[core.TargetKey]int{}, waves: map[string]*waveState{}, totals: map[core.TargetKey]int{},
		out: core.BatchPlan{Assignments: []core.Assignment{}, Targets: []core.PlanTotal{}}}
	for _, g := range in.Groups {
		p.group(g)
	}
	return p.done()
}

// planner is one plan being made.
type planner struct {
	in       core.BatchPlanInput
	startNow bool
	w        window
	fastUsed map[core.TargetKey]int // sync and flex rows placed so far, shared by every group and partition
	fastSent map[core.TargetKey]int // sync and flex rows in assignments so far, for EstFinish
	waves    map[string]*waveState  // each vendor's batch chunks so far
	totals   map[core.TargetKey]int // each target's index in out.Targets
	notes    notes
	syncEq   float64
	out      core.BatchPlan
}

// groupPlan is one group's cuts, by target index: in time, and at risk.
type groupPlan struct {
	g          core.PlanGroup
	cuts, risk []*cut
}

// cut is the target's cut in the group, made when first asked for.
func (gp *groupPlan) cut(i int, atRisk bool) *cut {
	cuts := gp.cuts
	if atRisk {
		cuts = gp.risk
	}
	if cuts[i] == nil {
		cuts[i] = &cut{t: gp.g.Targets[i], atRisk: atRisk}
	}
	return cuts[i]
}

// slots is the batch target's vendor's wave state.
func (p *planner) slots(t core.PlanTarget) *waveState {
	s, ok := p.waves[t.Key.Vendor]
	if !ok {
		s = &waveState{tokens0: map[string]int64{}}
		p.waves[t.Key.Vendor] = s
	}
	return s
}

// group copies the group's own notes, plans each partition and adds the group's chunks.
func (p *planner) group(g core.PlanGroup) {
	for _, n := range g.Notes {
		p.notes.add(n.Code, n.Target, n.Rows, n.Detail)
	}
	gp := &groupPlan{g: g, cuts: make([]*cut, len(g.Targets)), risk: make([]*cut, len(g.Targets))}
	for _, part := range partitions(g.Rows) {
		p.partition(gp, part)
	}
	p.syncEq += p.emit(gp)
}

// partition is the rows of a group that excluded the same targets.
type partition struct {
	excluded []string // sorted, without repeats
	rows     []core.PlanRow
}

// partitions splits rows by their excluded set, in the order of each partition's first row, each partition's
// rows in sequence order. Rows with core.BatchMaxAttempts attempts or more are left out.
func partitions(rows []core.PlanRow) []partition {
	rows = slices.Clone(rows)
	slices.SortStableFunc(rows, func(a, b core.PlanRow) int { return cmp.Compare(a.Seq, b.Seq) })
	var out []partition
	at := map[string]int{}
	for _, r := range rows {
		if r.Attempts >= core.BatchMaxAttempts {
			continue
		}
		ex := slices.Compact(slices.Sorted(slices.Values(r.Excluded)))
		k := strings.Join(ex, "\x00")
		i, ok := at[k]
		if !ok {
			i = len(out)
			at[k] = i
			out = append(out, partition{excluded: ex})
		}
		out[i].rows = append(out[i].rows, r)
	}
	return out
}

// done sums the plan: rows, at-risk rows, EstUSD, SyncEquivalentUSD, EstFinish, StatsSource and the notes.
func (p *planner) done() core.BatchPlan {
	out := p.out
	for _, a := range out.Assignments {
		out.Rows += len(a.Rows)
		if a.AtRisk {
			out.AtRisk += len(a.Rows)
		}
		out.EstUSD += a.EstUSD
		if out.EstFinish == nil || a.EstFinish.After(*out.EstFinish) {
			f := a.EstFinish
			out.EstFinish = &f
		}
	}
	out.SyncEquivalentUSD = p.syncEq
	sources := make([]string, len(out.Targets))
	for i, t := range out.Targets {
		sources[i] = t.StatsSource
	}
	out.StatsSource = statsSource(sources)
	out.Notes = p.notes.sorted()
	return out
}

// statsSource is a plan's stats source from the sources of the targets that got rows: measured when every one
// is measured, prior when none is (or there are none), mixed otherwise.
func statsSource(sources []string) string {
	measured := 0
	for _, s := range sources {
		if s == sourceMeasured {
			measured++
		}
	}
	switch {
	case measured == 0:
		return sourcePrior
	case measured == len(sources):
		return sourceMeasured
	}
	return sourceMixed
}

// sourceOf is a target's stats source: measured, else prior.
func sourceOf(st core.TargetStats) string {
	if st.Source == sourceMeasured {
		return sourceMeasured
	}
	return sourcePrior
}
