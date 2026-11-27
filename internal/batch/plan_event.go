// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import "github.com/Ken-Technology/bobr/internal/core"

// The planned event: the chunks a plan made, and the plan's cost and feasibility table, so explain shows each plan
// decision as bobr batch plan would have previewed it.

// planEventMax is the most targets, and the most notes, a planned event lists. A plan names each target once and
// each note once per target and code, so only a very large route reaches it; omitted counts what was left out.
const planEventMax = 50

// plannedChunk is one chunk in a planned event.
type plannedChunk struct {
	ChunkID string `json:"chunk_id"`
	Target  string `json:"target"`
	Rows    int    `json:"rows"`
}

// plannedEvent is a planned event's detail: the chunks made, each target's part of the plan (its rows, at-risk
// rows, estimated cost and finish, and whether its stats are measured), the notes on the targets the plan did not
// use (batch_too_slow, no_capacity and the rest), and the plan's estimated cost and stats source.
type plannedEvent struct {
	Chunks      []plannedChunk   `json:"chunks"`
	Targets     []core.PlanTotal `json:"targets"`
	Notes       []core.PlanNote  `json:"notes"`
	Omitted     int              `json:"omitted,omitempty"` // targets and notes past planEventMax
	EstUSD      float64          `json:"est_usd"`
	StatsSource string           `json:"stats_source"`
}

// plannedDetail is the planned event's detail for the chunks made from plan.
func plannedDetail(plan core.BatchPlan, made []plannedChunk) plannedEvent {
	targets, cutTargets := capList(plan.Targets)
	notes, cutNotes := capList(plan.Notes)
	return plannedEvent{Chunks: made, Targets: targets, Notes: notes, Omitted: cutTargets + cutNotes,
		EstUSD: plan.EstUSD, StatsSource: plan.StatsSource}
}

// capList is the first planEventMax items of list, never nil, and how many it left out.
func capList[T any](list []T) ([]T, int) {
	if len(list) > planEventMax {
		return list[:planEventMax], len(list) - planEventMax
	}
	if list == nil {
		return []T{}, 0
	}
	return list, 0
}
