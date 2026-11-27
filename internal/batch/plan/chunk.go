// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package plan

import (
	"cmp"
	"slices"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The cut into chunks. Each target of a group has one cut for the rows it takes in time and one for its at-risk
// rows; rows join a cut in the order the plan places them (sequence order within a partition), so the cut that
// decides whether a batch target has room is the cut the plan sends. A batch target's rows are cut at MaxRows
// rows and MaxBytes bytes (0: no cap), each chunk in a wave: the vendor's first FreeSlots chunks of the plan are
// wave 0, the next MaxActive wave 1, and so on; wave 0 closes early to a vendor model once its chunks of that
// vendor model would pass QueuedTokens input tokens (-1: no cap). A sync or flex target's rows are cut every
// 1,000 rows.

// syncChunkRows is the most rows of a sync or flex chunk.
const syncChunkRows = 1_000

// chunk is one future assignment's rows.
type chunk struct {
	rows  []core.PlanRow
	bytes int64
	wave  int // batch only
}

// cut is one target's chunks in one group: the rows it takes in time, or its at-risk rows.
type cut struct {
	t      core.PlanTarget
	atRisk bool
	chunks []chunk
}

// waveState is one vendor's batch chunks in the plan so far: the wave of the last chunk opened and the chunks
// opened in that wave, counted per vendor as max_active is; and the input tokens in wave 0's chunks, per vendor
// model as queued_tokens is.
type waveState struct {
	wave, inWave int
	tokens0      map[string]int64
}

func isBatch(t core.PlanTarget) bool { return t.Key.Lane == core.LaneBatch }

// tokensFit reports whether r's input tokens still fit in wave 0's token budget of t's vendor model.
func (s *waveState) tokensFit(t core.PlanTarget, r core.PlanRow) bool {
	q := t.Capacity.QueuedTokens
	return q < 0 || s.tokens0[t.Key.VendorModel]+int64(r.EstInputTokens) <= q
}

// next is the wave a new chunk for row r opens in: the current wave while it has a free chunk (wave 0:
// FreeSlots, and r's tokens within its budget; later waves: MaxActive, at least 1), else the first later one.
func (s *waveState) next(t core.PlanTarget, r core.PlanRow) int {
	w, n := s.wave, s.inWave
	for {
		limit := max(t.Capacity.MaxActive, 1)
		if w == 0 {
			limit = t.Capacity.FreeSlots
			if !s.tokensFit(t, r) {
				limit = 0
			}
		}
		if n < limit {
			return w
		}
		w, n = w+1, 0
	}
}

// open counts a new chunk in wave w.
func (s *waveState) open(w int) {
	if w != s.wave {
		s.wave, s.inWave = w, 0
	}
	s.inWave++
}

// roomIn reports whether r still fits in ch: under MaxRows and MaxBytes on batch, under 1,000 rows otherwise.
func (c *cut) roomIn(ch *chunk, r core.PlanRow) bool {
	if !isBatch(c.t) {
		return len(ch.rows) < syncChunkRows
	}
	maxRows, maxBytes := c.t.Capacity.MaxRows, c.t.Capacity.MaxBytes
	return (maxRows <= 0 || len(ch.rows) < maxRows) && (maxBytes <= 0 || ch.bytes+r.Bytes <= maxBytes)
}

// slotFor is where r would go: the last chunk when it has room (open true), else a new chunk in wave. A batch
// row only joins a wave 0 chunk within its vendor model's token budget. s is nil for sync and flex.
func (c *cut) slotFor(r core.PlanRow, s *waveState) (open bool, wave int) {
	if n := len(c.chunks); n > 0 {
		ch := &c.chunks[n-1]
		if c.roomIn(ch, r) && (s == nil || ch.wave != 0 || s.tokensFit(c.t, r)) {
			return true, ch.wave
		}
	}
	if s == nil {
		return false, 0
	}
	return false, s.next(c.t, r)
}

// fits reports whether r lands in one of the first waves waves (any wave when unlimited).
func (c *cut) fits(r core.PlanRow, s *waveState, waves int, unlimited bool) bool {
	_, w := c.slotFor(r, s)
	return unlimited || w < waves
}

// add puts r in the cut: in the last chunk when it has room, else in a new one.
func (c *cut) add(r core.PlanRow, s *waveState) {
	open, w := c.slotFor(r, s)
	if !open {
		if s != nil {
			s.open(w)
		}
		c.chunks = append(c.chunks, chunk{wave: w})
	}
	ch := &c.chunks[len(c.chunks)-1]
	ch.rows = append(ch.rows, r)
	ch.bytes += r.Bytes
	if s != nil && ch.wave == 0 {
		s.tokens0[c.t.Key.VendorModel] += int64(r.EstInputTokens)
	}
}

// batchFinish is when a batch chunk of wave w is done: now + w x TurnaroundP50S + TurnaroundS.
func batchFinish(now time.Time, t core.PlanTarget, w int) time.Time {
	return now.Add(secs(float64(w)*t.Stats.TurnaroundP50S + t.Stats.TurnaroundS))
}

// emit adds a group's chunks to the plan as assignments: target by target in the group's order, each target's
// chunks in time before its at-risk ones. With StartNow, a batch chunk of a wave after 0 is left out. It returns
// the group's rows priced at its first sync target, or at their own price when it has none.
func (p *planner) emit(gp *groupPlan) float64 {
	var firstSync *core.PlanTarget
	for i := range gp.g.Targets {
		if gp.g.Targets[i].Key.Lane == core.LaneSync {
			firstSync = &gp.g.Targets[i]
			break
		}
	}
	syncEq := 0.0
	for i, t := range gp.g.Targets {
		placed := 0
		for _, c := range []*cut{gp.cuts[i], gp.risk[i]} {
			if c == nil {
				continue
			}
			for _, ch := range c.chunks {
				if p.startNow && isBatch(t) && ch.wave > 0 {
					continue // its rows stay queued; a later tick plans them again
				}
				placed += len(ch.rows)
				a := p.assignment(gp.g, t, ch, c.atRisk)
				if firstSync != nil {
					syncEq += rowsUSD(firstSync.Price, ch.rows)
				} else {
					syncEq += a.EstUSD
				}
			}
		}
		if t.Unpriced && placed > 0 {
			p.notes.add(noteUnpricedLane, &t.Key, placed, "no price of its own: priced at the model's price, so it shows no saving")
		}
	}
	return syncEq
}

// assignment adds one chunk as an assignment, with its rows in sequence order, and adds it to its target's total.
// A batch chunk finishes at now + wave x TurnaroundP50S + T; a sync or flex chunk at now + F_t of the target's
// rows in the plan up to and including this chunk.
func (p *planner) assignment(g core.PlanGroup, t core.PlanTarget, ch chunk, atRisk bool) core.Assignment {
	rows := slices.Clone(ch.rows)
	slices.SortStableFunc(rows, func(a, b core.PlanRow) int { return cmp.Compare(a.Seq, b.Seq) })
	a := core.Assignment{Target: t.Key, Model: g.Model, Tier: t.Tier, Rows: make([]int64, len(rows)), Bytes: ch.bytes,
		EstUSD: rowsUSD(t.Price, rows), AtRisk: atRisk}
	for i, r := range rows {
		a.Rows[i] = r.Seq
	}
	if isBatch(t) {
		a.EstFinish = batchFinish(p.in.Now, t, ch.wave)
	} else {
		p.fastSent[t.Key] += len(rows)
		a.EstFinish = p.in.Now.Add(FastTime(t, p.fastSent[t.Key]))
	}
	p.out.Assignments = append(p.out.Assignments, a)
	p.total(t, a)
	return a
}

// total adds a to its target's PlanTotal, made at the target's first assignment.
func (p *planner) total(t core.PlanTarget, a core.Assignment) {
	i, ok := p.totals[t.Key]
	if !ok {
		i = len(p.out.Targets)
		p.totals[t.Key] = i
		p.out.Targets = append(p.out.Targets, core.PlanTotal{Target: t.Key, StatsSource: sourceOf(t.Stats)})
	}
	tot := &p.out.Targets[i]
	tot.Rows += len(a.Rows)
	if a.AtRisk {
		tot.AtRisk += len(a.Rows)
	}
	tot.EstUSD += a.EstUSD
	if a.EstFinish.After(tot.EstFinish) {
		tot.EstFinish = a.EstFinish
	}
}
