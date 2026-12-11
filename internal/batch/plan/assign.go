// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package plan

import (
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"math"
	"slices"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Assignment: each partition's candidates, their expected cost and order, the weighted split, the fill, the
// at-risk rows and the notes.

// The note codes.
const (
	noteLaneNotAllowed = "lane_not_allowed"
	noteExcluded       = "excluded"
	noteUnpricedLane   = "unpriced_lane"
	noteBatchTooSlow   = "batch_too_slow"
	noteNoCapacity     = "no_capacity"
)

// price is what row r costs at t, in USD: (EstInputTokens x Input + output x Output) / 1,000,000, where output is
// EstOutputTokens capped at the target's max tokens (core.PlanTarget.OutputTokens).
func price(t core.PlanTarget, r core.PlanRow) float64 {
	return (float64(r.EstInputTokens)*t.Price.Input + float64(t.OutputTokens(r.EstOutputTokens))*t.Price.Output) / 1e6
}

// rowsUSD is the sum of price over rows, in their order.
func rowsUSD(t core.PlanTarget, rows []core.PlanRow) float64 {
	usd := 0.0
	for _, r := range rows {
		usd += price(t, r)
	}
	return usd
}

// score is a row's weighted rendezvous score on a target: -ln(u) / weight, where u is the first 8 bytes of
// SHA-256(key NUL rowID) as a big-endian integer, shifted right 11 and divided by 2^53 (0 taken as 2^-53, so
// the score is finite), and a weight below 1 counts as 1. The least score wins.
func score(key, rowID string, weight int) float64 {
	sum := sha256.Sum256([]byte(key + "\x00" + rowID))
	u := float64(binary.BigEndian.Uint64(sum[:8])>>11) / (1 << 53)
	if u == 0 {
		u = 1.0 / (1 << 53)
	}
	return -math.Log(u) / float64(max(weight, 1))
}

// equalCost reports whether a and b differ by at most 1e-9 of the larger.
func equalCost(a, b float64) bool {
	return math.Abs(a-b) <= 1e-9*max(math.Abs(a), math.Abs(b))
}

// laneRank orders lanes: batch, flex, sync.
func laneRank(lane string) int {
	switch lane {
	case core.LaneBatch:
		return 0
	case core.LaneFlex:
		return 1
	}
	return 2
}

// failRate is the share of t's rows that come back failed and unbilled: RowFailRate on batch, FlexBusyRate on
// flex, 0 on sync; within [0, 1].
func failRate(t core.PlanTarget) float64 {
	f := 0.0
	switch t.Key.Lane {
	case core.LaneBatch:
		f = t.Stats.RowFailRate
	case core.LaneFlex:
		f = t.Stats.FlexBusyRate
	}
	return min(max(f, 0), 1)
}

// candidate is one target a partition may use.
type candidate struct {
	t         core.PlanTarget
	idx       int     // the target's index in its group
	usd       float64 // the partition's rows at t's price
	cost      float64 // expected cost: (1 - f) x usd + f x the cheapest other feasible candidate's usd
	feasible  bool
	waves     int  // batch: the waves it may use
	unlimited bool // batch: every wave
	fastCap   int  // sync and flex: n_max, the rows it can finish in time, for the whole plan
}

// compareCandidates orders candidates by expected cost, then tier, then lane (batch, flex, sync), then key.
func compareCandidates(a, b *candidate) int {
	if !equalCost(a.cost, b.cost) {
		return cmp.Compare(a.cost, b.cost)
	}
	return cmp.Or(cmp.Compare(a.t.Tier, b.t.Tier), cmp.Compare(laneRank(a.t.Key.Lane), laneRank(b.t.Key.Lane)),
		compareKeys(a.t.Key, b.t.Key))
}

// compareKeys orders target keys by vendor@lane, then vendor model.
func compareKeys(a, b core.TargetKey) int {
	return cmp.Or(cmp.Compare(a.String(), b.String()), cmp.Compare(a.VendorModel, b.VendorModel))
}

// sameSplit reports whether a and b share a split group: equal in cost, tier and lane.
func sameSplit(a, b *candidate) bool {
	return equalCost(a.cost, b.cost) && a.t.Tier == b.t.Tier && a.t.Key.Lane == b.t.Key.Lane
}

// laneAllowed reports whether the job allows lane; no lanes means all three.
func (p *planner) laneAllowed(lane string) bool {
	return len(p.in.Lanes) == 0 || slices.Contains(p.in.Lanes, lane)
}

// partition plans one partition of a group: its candidates (lane allowed, not excluded), their feasibility and
// expected cost, the fill in order, and the at-risk rows.
func (p *planner) partition(gp *groupPlan, part partition) {
	n := len(part.rows)
	var cands []*candidate
	var usable []core.PlanTarget
	for i, t := range gp.g.Targets {
		switch {
		case !p.laneAllowed(t.Key.Lane):
			p.notes.add(noteLaneNotAllowed, &t.Key, n, "the job's lanes leave this target out")
		case slices.Contains(part.excluded, t.Key.String()):
			p.notes.add(noteExcluded, &t.Key, n, "an earlier attempt of these rows failed on this target")
		default:
			cands = append(cands, &candidate{t: t, idx: i, usd: rowsUSD(t, part.rows)})
			usable = append(usable, t)
		}
	}
	if len(cands) == 0 {
		return // left out of the plan; the notes say why
	}
	F, hasFast := fastest(usable, n)
	for _, c := range cands {
		if isBatch(c.t) {
			c.waves, c.unlimited = batchWaves(p.w, c.t, F, hasFast, p.in.Escalate)
			switch {
			case c.waves == 0 && !c.unlimited:
				p.notes.add(noteBatchTooSlow, &c.t.Key, n, "its turnaround does not fit before the deadline")
			case !gp.cut(c.idx, false).fits(part.rows[0], p.slots(c.t), c.waves, c.unlimited):
				p.notes.add(noteNoCapacity, &c.t.Key, n, "no vendor batch slot is free in time")
			default:
				c.feasible = true
			}
			continue
		}
		c.fastCap = fastCap(p.w, c.t)
		if c.fastCap-p.fastUsed[c.t.Key] < 1 {
			p.notes.add(noteNoCapacity, &c.t.Key, n, "it cannot finish more rows before the deadline")
			continue
		}
		c.feasible = true
	}
	setCosts(cands)
	var feasible []*candidate
	for _, c := range cands {
		if c.feasible {
			feasible = append(feasible, c)
		}
	}
	slices.SortStableFunc(feasible, compareCandidates)
	rest := part.rows
	for i := 0; i < len(feasible) && len(rest) > 0; {
		j := i + 1
		for j < len(feasible) && sameSplit(feasible[i], feasible[j]) {
			j++
		}
		rest = p.fill(gp, feasible[i:j], rest)
		i = j
	}
	if len(rest) > 0 {
		p.atRisk(gp, cands, rest)
	}
}

// setCosts sets each candidate's expected cost: (1 - f) x p_t + f x p_next, with p_t its usd, f its failRate
// and p_next the usd of the cheapest other feasible candidate (p_t when there is none). A failed batch or flex
// row is not billed, so a failure costs the next target's price once.
func setCosts(cands []*candidate) {
	for _, c := range cands {
		next := math.Inf(1)
		for _, o := range cands {
			if o != c && o.feasible {
				next = min(next, o.usd)
			}
		}
		if math.IsInf(next, 1) {
			next = c.usd
		}
		f := failRate(c.t)
		c.cost = (1-f)*c.usd + f*next
	}
}

// fill gives each row, in order, to the member of the split group with the least score that has room; a row
// no member can take is returned for the next group. Each member that refused rows for lack of room is noted
// no_capacity with their count.
func (p *planner) fill(gp *groupPlan, members []*candidate, rows []core.PlanRow) (rest []core.PlanRow) {
	refused := make([]int, len(members))
	order := make([]int, len(members))
	scores := make([]float64, len(members))
	keys := make([]string, len(members))
	for i, m := range members {
		keys[i] = m.t.Key.String()
	}
	for _, r := range rows {
		for i := range order {
			order[i] = i
		}
		if len(members) > 1 {
			for i, m := range members {
				scores[i] = score(keys[i], r.ID, m.t.Weight)
			}
			slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(scores[a], scores[b]) })
		}
		placed := false
		for _, i := range order {
			if p.room(gp, members[i], r) {
				p.place(gp, members[i], r, false)
				placed = true
				break
			}
			refused[i]++
		}
		if !placed {
			rest = append(rest, r)
		}
	}
	for i, n := range refused {
		if n > 0 {
			p.notes.add(noteNoCapacity, &members[i].t.Key, n, "the target was full")
		}
	}
	return rest
}

// room reports whether the candidate can take r in time.
func (p *planner) room(gp *groupPlan, c *candidate, r core.PlanRow) bool {
	if isBatch(c.t) {
		return gp.cut(c.idx, false).fits(r, p.slots(c.t), c.waves, c.unlimited)
	}
	return p.fastUsed[c.t.Key] < c.fastCap
}

// place adds r to the candidate's cut: its in-time cut, or its at-risk cut.
func (p *planner) place(gp *groupPlan, c *candidate, r core.PlanRow, atRisk bool) {
	if isBatch(c.t) {
		gp.cut(c.idx, atRisk).add(r, p.slots(c.t))
		return
	}
	gp.cut(c.idx, atRisk).add(r, nil)
	p.fastUsed[c.t.Key]++
}

// atRisk places the rows no candidate can take in time, all on one candidate, as at-risk rows. With escalate
// auto it is the one that finishes them first (batch: its next free wave x TurnaroundP50S + T; sync or flex:
// F_t of its rows in the plan with these), then the cheaper; with never the one with the lowest expected cost,
// then the earlier finish. Ties keep the candidate order: cost, tier, lane, key.
func (p *planner) atRisk(gp *groupPlan, cands []*candidate, rows []core.PlanRow) {
	sorted := slices.Clone(cands)
	slices.SortStableFunc(sorted, compareCandidates)
	auto := p.in.Escalate == core.EscalateAuto
	var best *candidate
	var bestFinish time.Duration
	for _, c := range sorted {
		finish := p.finish(gp, c, rows)
		if best == nil {
			best, bestFinish = c, finish
			continue
		}
		sooner, cheaper := finish < bestFinish, c.cost < best.cost && !equalCost(c.cost, best.cost)
		sameCost := equalCost(c.cost, best.cost)
		if auto && (sooner || finish == bestFinish && cheaper) || !auto && (cheaper || sameCost && sooner) {
			best, bestFinish = c, finish
		}
	}
	for _, r := range rows {
		p.place(gp, best, r, true)
	}
}

// finish is how long after now the candidate would finish rows as at-risk rows.
func (p *planner) finish(gp *groupPlan, c *candidate, rows []core.PlanRow) time.Duration {
	if isBatch(c.t) {
		_, w := gp.cut(c.idx, true).slotFor(rows[0], p.slots(c.t))
		return secs(float64(w)*c.t.Stats.TurnaroundP50S + c.t.Stats.TurnaroundS)
	}
	return FastTime(c.t, p.fastUsed[c.t.Key]+len(rows))
}

// noteKey is a note's (target, code).
type noteKey struct {
	target    core.TargetKey
	hasTarget bool
	code      string
}

// notes are the plan's notes, one per (target, code), with their rows summed.
type notes struct {
	at   map[noteKey]int
	list []core.PlanNote
}

// add adds rows to the note (target, code), making it with detail when it is new. target may be nil.
func (ns *notes) add(code string, target *core.TargetKey, rows int, detail string) {
	k := noteKey{code: code}
	if target != nil {
		k.target, k.hasTarget = *target, true
	}
	if i, ok := ns.at[k]; ok {
		ns.list[i].Rows += rows
		return
	}
	if ns.at == nil {
		ns.at = map[noteKey]int{}
	}
	ns.at[k] = len(ns.list)
	n := core.PlanNote{Code: code, Rows: rows, Detail: detail}
	if target != nil {
		t := *target
		n.Target = &t
	}
	ns.list = append(ns.list, n)
}

// sorted is the notes by target key (notes with no target first), then code; nil when there are none.
func (ns *notes) sorted() []core.PlanNote {
	if len(ns.list) == 0 {
		return nil
	}
	out := slices.Clone(ns.list)
	slices.SortStableFunc(out, func(a, b core.PlanNote) int {
		switch {
		case a.Target == nil && b.Target != nil:
			return -1
		case a.Target != nil && b.Target == nil:
			return 1
		case a.Target != nil:
			if c := compareKeys(*a.Target, *b.Target); c != 0 {
				return c
			}
		}
		return cmp.Compare(a.Code, b.Code)
	})
	return out
}
