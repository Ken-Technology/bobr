// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

// BatchStore is every store method of the batch workstream. core.Store embeds it under its batch slot,
// so every part reaches these methods through the wrapped store, with no type assertion. Each embedded
// interface belongs to one task, which adds its methods and implements them on *store.PG in its own
// file under internal/store/. A type that implements core.Store in full gets a stub answering
// store.ErrNotBuilt for each method added.
type BatchStore interface {
	BatchJobStore
	BatchSchedulerStore
	BatchStatsStore
	BatchFileStore
	BatchRecoveryStore
	BatchSweepStore
}

// BatchJobStore holds jobs, their rows and their events. Methods: task 02 (jobs).
type BatchJobStore interface{}

// BatchSchedulerStore holds what the scheduler moves: leases, chunks and row moves. Methods: task 04
// (scheduler); task 05 (submit and ingest) may add.
type BatchSchedulerStore interface{}
