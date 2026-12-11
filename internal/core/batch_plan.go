// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import "time"

// The batch planner's input and output. The planner is a pure function: these types hold no database or
// network handle. Its input is BatchPlanInput, never the prompt-cache planner's PlanInput (hooks.go).

// BatchPlanInput is what the planner reads.
type BatchPlanInput struct {
	Now        time.Time
	Deadline   time.Time // zero: no deadline
	Confidence float64   // 0.95 when the job set none
	Escalate   Escalate
	Lanes      []string // the lanes the job allows
	Groups     []PlanGroup
}

// PlanGroup is the rows that resolved together (one tenant, entity, unit and privacy requirement) and their targets.
type PlanGroup struct {
	Tenant, Entity, Unit, Privacy string       // Privacy in the header form
	Model                         string       // the resolved model
	Rows                          []PlanRow    // queued rows, in sequence order
	Targets                       []PlanTarget // every target of the allowed lanes: batch, then flex, then sync, each in tier order
	Notes                         []PlanNote   // decided before the plan, such as privacy_unmet
}

// PlanRow is one queued row as the planner sees it.
type PlanRow struct {
	Seq             int64
	ID              string
	EstInputTokens  int
	EstOutputTokens int
	Bytes           int64
	Excluded        []string // TargetKey.String() of each target that failed it
	Attempts        int      // toward BatchMaxAttempts: its ledger rows less its limited refusals, which sent nothing
}

// PlanTarget is one target with its price, capacity and stats.
type PlanTarget struct {
	Key      TargetKey
	Tier     int
	Weight   int   // 1 when the entry set none
	Price    Price // the entry's price, else the model's
	Unpriced bool  // a flex or batch entry with no price of its own
	Capacity Capacity
	Stats    TargetStats
	// MaxTokens is the most output tokens a row asks for at the target: its route entry's max_tokens bound
	// (RouteVendor.MaxTokensFor with no call value); 0 for none.
	MaxTokens int
}

// OutputTokens is the output tokens a row estimated at est is priced at on t: est, or MaxTokens when that is
// lower, since the entry never lets the row ask for more.
func (t PlanTarget) OutputTokens(est int) int {
	if t.MaxTokens > 0 && est > t.MaxTokens {
		return t.MaxTokens
	}
	return est
}

// Capacity is what a target can still take.
type Capacity struct {
	FreeSlots     int     // vendor batches it may still start: max_active minus in flight; 0 for sync and flex
	MaxActive     int     // batch: the vendor's effective max_active (0 in the vendor block means 20); 0 for sync and flex
	MaxRows       int     // rows per vendor batch
	MaxBytes      int64   // bytes per vendor batch
	QueuedTokens  int64   // input tokens it may still enqueue; -1 means no cap
	RowsPerMinute float64 // sync and flex; 0 for batch
}

// Assignment is one chunk to send: rows to one target.
type Assignment struct {
	Target    TargetKey `json:"target"`
	Model     string    `json:"model"`
	Tier      int       `json:"tier"`
	Rows      []int64   `json:"rows"` // sequence numbers, in send order
	Bytes     int64     `json:"bytes"`
	EstUSD    float64   `json:"est_usd"`
	EstFinish time.Time `json:"est_finish"`
	AtRisk    bool      `json:"at_risk,omitempty"` // no target could take these rows in time
}

// PlanTotal is one target's part of a plan.
type PlanTotal struct {
	Target      TargetKey `json:"target"`
	Rows        int       `json:"rows"`
	AtRisk      int       `json:"at_risk"`
	EstUSD      float64   `json:"est_usd"`
	EstFinish   time.Time `json:"est_finish"`
	StatsSource string    `json:"stats_source"` // the target's TargetStats.Source
}

// PlanNote says why a target was not used, or what a group needed.
type PlanNote struct {
	Code   string     `json:"code"` // batch_too_slow | no_capacity | unpriced_lane | lane_not_allowed | excluded | privacy_unmet
	Target *TargetKey `json:"target,omitempty"`
	Rows   int        `json:"rows,omitempty"`
	Detail string     `json:"detail,omitempty"`
}

// BatchPlan is the planner's answer, and the body of POST /v1/batch/plan.
type BatchPlan struct {
	Assignments       []Assignment `json:"assignments"` // never null
	Targets           []PlanTotal  `json:"targets"`     // never null
	Rows              int          `json:"rows"`
	AtRisk            int          `json:"at_risk"`
	EstUSD            float64      `json:"est_usd"`
	SyncEquivalentUSD float64      `json:"sync_equivalent_usd"` // the same rows on the first sync target
	EstFinish         *time.Time   `json:"est_finish,omitempty"`
	StatsSource       string       `json:"stats_source"` // "measured" | "prior" | "mixed"
	Notes             []PlanNote   `json:"notes,omitempty"`
}

// Planner assigns queued rows to targets. Plan is pure: same input, same answer.
type Planner interface {
	Plan(in BatchPlanInput) BatchPlan
}
