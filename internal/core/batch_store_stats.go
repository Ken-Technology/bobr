// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"context"
	"time"
)

// BatchChunkStat is one batch target's measured numbers; durations in seconds. A percentile with no
// duration in its filter is 0.
type BatchChunkStat struct {
	Vendor, VendorModel                         string
	Samples                                     int     // submitted chunks that ended (cancelled or not) or failed
	TurnaroundSamples                           int     // of them, the ones that ended and were never cancelled
	TurnaroundS, TurnaroundP50S, TurnaroundP95S float64 // ended_at - submitted_at of those; TurnaroundS at the confidence asked
	CancelSamples                               int     // of them, ended after a cancel
	CancelS                                     float64 // ended_at - cancel_requested_at of those, at the confidence asked
	Attempts, Failed                            int64   // batch-lane ledger rows without kinds canceled and budget, and those with status error
}

// LaneStat is one sync or flex target's measured numbers.
type LaneStat struct {
	Vendor, VendorModel, Lane  string
	Samples                    int // ok rows since latencySince
	LatencyP50MS, LatencyP95MS float64
	FlexAttempts, FlexBusy     int64 // flex rows since busySince, and those of kind rate_limit or unavailable
}

// BatchStatsStore holds the measured numbers of each target: turnaround, cancel time, row failures and
// latency. Each method reads only the project's rows inside its window. Methods: task 09 (target stats).
// The vendor batches in flight per vendor are BatchSchedulerStore.ActiveChunks.
type BatchStatsStore interface {
	// BatchChunkStats is one BatchChunkStat per (vendor, vendor model) of the project's batch-lane chunks that
	// were submitted and ended or failed (state ended or failed) at or after since, merged with the batch-lane
	// ledger rows started at or after since. A failed chunk is a sample with no turnaround or cancel time. A
	// target with ledger rows and no chunk has Samples 0.
	BatchChunkStats(ctx context.Context, project string, since time.Time, confidence float64) ([]BatchChunkStat, error)
	// LaneStats is one LaneStat per (vendor, vendor model, lane) of the project's sync and flex ledger rows:
	// latency from ok rows started at or after latencySince, busy counts from flex rows at or after busySince.
	LaneStats(ctx context.Context, project string, latencySince, busySince time.Time) ([]LaneStat, error)
	// OutputTokensMedian is the median output_tokens of the operation's ok ledger rows started at or after
	// since, rounded; 0 when there are none.
	OutputTokensMedian(ctx context.Context, project, operation string, since time.Time) (int, error)
}
