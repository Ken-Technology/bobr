// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"time"
)

// Job is work the server runs in the background, from start until stop.
type Job struct {
	// Name is unique in the server. A job that is not PerProcess runs under the lock
	// "job:"+Name, so one process at a time runs it among all processes on one database.
	// The lock only keeps two rounds from overlapping: each process's own timer still starts a
	// round, so with N processes a locked job can run up to N rounds per Every. A round checks
	// in the database whether its work is due.
	Name string
	// Every is the wait from the end of one round to the start of the next; at least a second.
	// The first round starts when Background starts.
	Every time.Duration
	// PerProcess runs the job in every process, with no lock: for work about the process itself,
	// such as renewing its own leases.
	PerProcess bool
	// Run does one round and returns when it is done or ctx ends. An error is logged and the next
	// round runs as planned. A part that does not need the API ignores a.
	Run func(ctx context.Context, a *API) error
	// Drain, when set, runs once at stop, after the job's last round has returned and before the
	// ledger closes, inside the stop window: for work a round started that outlives the round.
	Drain func(ctx context.Context)
}
