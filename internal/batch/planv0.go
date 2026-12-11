// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"slices"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// planV0 is the default Planner, until the real planner replaces it: every queued row goes to the first batch
// target of its group (tier order) that the row has not excluded, else the first such sync target, else the first
// such flex target (a row the executor sent back with every sync target excluded). Each target's
// rows are cut into chunks of at most its MaxRows rows and MaxBytes bytes (sync and flex: 1,000 rows); a batch
// target gets at most its free slots in chunks and the rest of its rows stay queued; a row with no target stays
// queued with a note no_capacity. It reads no clock but in.Now, and no map order reaches its answer.
type planV0 struct{}

var _ core.Planner = planV0{}

// syncChunkRows is the most rows of a sync or flex chunk.
const syncChunkRows = 1_000

func (planV0) Plan(in core.BatchPlanInput) core.BatchPlan {
	p := &planBuilder{in: in, totals: map[core.TargetKey]int{}, slots: map[string]int{},
		plan: core.BatchPlan{Assignments: []core.Assignment{}, Targets: []core.PlanTotal{}}}
	for _, g := range in.Groups {
		p.group(g)
	}
	return p.done()
}

// planBuilder is one plan being built.
type planBuilder struct {
	in     core.BatchPlanInput
	plan   core.BatchPlan
	totals map[core.TargetKey]int // the index of each target's total in plan.Targets
	slots  map[string]int         // the vendor batches this plan starts, by vendor
	used   []core.PlanTarget      // the targets used, in first-use order
}

// group places one group's rows.
func (p *planBuilder) group(g core.PlanGroup) {
	p.plan.Notes = append(p.plan.Notes, g.Notes...)
	var firstSync *core.PlanTarget
	for i := range g.Targets {
		if g.Targets[i].Key.Lane == core.LaneSync {
			firstSync = &g.Targets[i]
			break
		}
	}
	byTarget := make([][]core.PlanRow, len(g.Targets))
	unplaced := 0
	for _, r := range g.Rows {
		ti := pickTarget(g.Targets, r)
		if ti < 0 {
			unplaced++
			continue
		}
		byTarget[ti] = append(byTarget[ti], r)
	}
	if unplaced > 0 {
		p.plan.Notes = append(p.plan.Notes, core.PlanNote{Code: noteNoCapacity, Rows: unplaced,
			Detail: "no target can take these rows: they stay queued"})
	}
	for ti, rows := range byTarget {
		if len(rows) > 0 {
			p.assign(g, g.Targets[ti], rows, firstSync)
		}
	}
}

// pickTarget is the index of the first batch target the row has not excluded, else of the first such sync
// target, else of the first such flex target; -1 when there is none.
func pickTarget(targets []core.PlanTarget, r core.PlanRow) int {
	for _, lane := range []string{core.LaneBatch, core.LaneSync, core.LaneFlex} {
		for i, t := range targets {
			if t.Key.Lane == lane && !slices.Contains(r.Excluded, t.Key.String()) {
				return i
			}
		}
	}
	return -1
}

// assign cuts one target's rows into chunks and adds each as an assignment, a batch target only as many as it
// has free slots.
func (p *planBuilder) assign(g core.PlanGroup, t core.PlanTarget, rows []core.PlanRow, firstSync *core.PlanTarget) {
	maxRows, maxBytes := t.Capacity.MaxRows, t.Capacity.MaxBytes
	if t.Key.Lane != core.LaneBatch {
		maxRows, maxBytes = syncChunkRows, 0
	}
	chunks := cutChunks(rows, maxRows, maxBytes)
	if t.Key.Lane == core.LaneBatch {
		free := max(t.Capacity.FreeSlots-p.slots[t.Key.Vendor], 0)
		if len(chunks) > free {
			left := 0
			for _, c := range chunks[free:] {
				left += len(c)
			}
			key := t.Key
			p.plan.Notes = append(p.plan.Notes, core.PlanNote{Code: noteNoCapacity, Target: &key, Rows: left,
				Detail: "no free vendor batch slot: the rows stay queued"})
			chunks = chunks[:free]
		}
		p.slots[t.Key.Vendor] += len(chunks)
	}
	for _, c := range chunks {
		a := core.Assignment{Target: t.Key, Model: g.Model, Tier: t.Tier, Rows: make([]int64, len(c)),
			EstUSD: rowsUSD(c, t), EstFinish: estFinish(p.in.Now, t, len(c))}
		for i, r := range c {
			a.Rows[i] = r.Seq
			a.Bytes += r.Bytes
		}
		p.plan.Assignments = append(p.plan.Assignments, a)
		p.plan.Rows += len(c)
		p.plan.EstUSD += a.EstUSD
		if firstSync != nil {
			p.plan.SyncEquivalentUSD += rowsUSD(c, *firstSync)
		}
		p.total(t, a)
	}
}

// total adds an assignment to its target's total.
func (p *planBuilder) total(t core.PlanTarget, a core.Assignment) {
	i, ok := p.totals[t.Key]
	if !ok {
		i = len(p.plan.Targets)
		p.totals[t.Key] = i
		p.plan.Targets = append(p.plan.Targets, core.PlanTotal{Target: t.Key, StatsSource: statsSource(t.Stats)})
		p.used = append(p.used, t)
	}
	tot := &p.plan.Targets[i]
	tot.Rows += len(a.Rows)
	tot.EstUSD += a.EstUSD
	if a.EstFinish.After(tot.EstFinish) {
		tot.EstFinish = a.EstFinish
	}
}

// done fills the plan's finish and stats source.
func (p *planBuilder) done() core.BatchPlan {
	for _, a := range p.plan.Assignments {
		if p.plan.EstFinish == nil || a.EstFinish.After(*p.plan.EstFinish) {
			f := a.EstFinish
			p.plan.EstFinish = &f
		}
	}
	prior, measured := false, false
	for _, t := range p.used {
		if statsSource(t.Stats) == sourceMeasured {
			measured = true
		} else {
			prior = true
		}
	}
	switch {
	case prior && measured:
		p.plan.StatsSource = sourceMixed
	case measured:
		p.plan.StatsSource = sourceMeasured
	default:
		p.plan.StatsSource = sourcePrior
	}
	return p.plan
}

// statsSource is the stats' source, prior when it names none.
func statsSource(st core.TargetStats) string {
	if st.Source == sourceMeasured {
		return sourceMeasured
	}
	return sourcePrior
}

// cutChunks cuts rows, in order, into chunks of at most maxRows rows and maxBytes bytes (0: no limit). A row
// over maxBytes on its own is a chunk of one.
func cutChunks(rows []core.PlanRow, maxRows int, maxBytes int64) [][]core.PlanRow {
	var out [][]core.PlanRow
	var cur []core.PlanRow
	var size int64
	for _, r := range rows {
		if len(cur) > 0 && (maxRows > 0 && len(cur) >= maxRows || maxBytes > 0 && size+r.Bytes > maxBytes) {
			out = append(out, cur)
			cur, size = nil, 0
		}
		cur = append(cur, r)
		size += r.Bytes
	}
	if len(cur) > 0 {
		out = append(out, cur)
	}
	return out
}

// rowsUSD is what rows cost at t: each row's estimated input and output tokens at its price per million, the
// output capped at the target's max tokens (core.PlanTarget.OutputTokens).
func rowsUSD(rows []core.PlanRow, t core.PlanTarget) float64 {
	usd := 0.0
	for _, r := range rows {
		usd += float64(r.EstInputTokens)*t.Price.Input/1e6 + float64(t.OutputTokens(r.EstOutputTokens))*t.Price.Output/1e6
	}
	return usd
}

// estFinish is when n rows on t are done: now plus the turnaround of a batch target, or the rows' time at the
// rows per minute of a sync or flex target.
func estFinish(now time.Time, t core.PlanTarget, n int) time.Time {
	if t.Key.Lane == core.LaneBatch {
		return now.Add(time.Duration(t.Stats.TurnaroundS * float64(time.Second)))
	}
	if t.Capacity.RowsPerMinute <= 0 {
		return now
	}
	return now.Add(time.Duration(float64(n) / t.Capacity.RowsPerMinute * float64(time.Minute)))
}
