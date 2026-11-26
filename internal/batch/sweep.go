// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"net/http"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Retention (task 19): the Cleaner step. A pass sets the results expiry of ended jobs that have none, deletes the
// rows of jobs whose results expired, deletes jobs that ended more than 90 days ago, and deletes the vendor files
// of chunks that ended without their cleanup once nothing will read them again. It never moves a job, chunk or
// row to another state and never touches calls. No log line holds row text, a file's contents or a key.

// Package-level so tests can shorten them.
var (
	sweepEvery      = 10 * time.Minute // the wait between two passes in one process
	sweepBudget     = 15 * time.Second // the most one pass runs
	sweepDeleteWait = 5 * time.Second  // the most one chunk's delete at the vendor waits
)

const (
	sweepRows       = 5000
	sweepJobs       = 500
	sweepChunks     = 100
	jobKeepDays     = 90
	lateWindowExtra = 6 * time.Hour // late answers are polled until the window plus 6 hours
	sweepLock       = "batch.sweep"
)

type sweeper struct {
	mu   sync.Mutex
	next time.Time // the earliest start of the next pass; zero runs at once
}

func init() {
	registerStep(func(s *Steps, _ Deps) { s.Cleaner = &sweeper{} })
}

// Clean runs a pass when one is due and this process holds the sweep lock. A pass that runs out of its budget
// stops between statements and leaves the next tick to go on at once.
func (s *sweeper) Clean(ctx context.Context, t *Tick) error {
	if !s.mu.TryLock() {
		return nil // a pass is running in this process
	}
	defer s.mu.Unlock()
	now := t.Now
	if now.Before(s.next) {
		return nil
	}
	unlock, ok, err := t.store().TryLock(ctx, sweepLock)
	if err != nil {
		return err
	}
	if !ok {
		s.next = now.Add(sweepEvery) // another process sweeps
		return nil
	}
	defer unlock()
	pctx, cancel := context.WithTimeout(ctx, sweepBudget)
	defer cancel()
	err = sweep(pctx, t, now)
	switch {
	case ctx.Err() != nil:
		return nil // the server stops
	case pctx.Err() != nil:
		t.log().Warn("batch: a retention pass ran out of its budget; the next tick goes on", "budget", sweepBudget.String())
		s.next = time.Time{}
	default:
		s.next = now.Add(sweepEvery)
	}
	return err
}

// sweep is one pass; it answers the first store error, and goes on past it.
func sweep(ctx context.Context, t *Tick, now time.Time) error {
	st := t.store()
	var first error
	keep := func(err error, msg string, args ...any) {
		if err == nil || ctx.Err() != nil { // an error once the budget ran out is the budget's
			return
		}
		if msg != "" {
			t.log().Warn(msg, append(args, "err", err)...)
		}
		if first == nil {
			first = err
		}
	}
	projects, err := st.ListProjects(ctx)
	if err != nil {
		keep(err, "")
		return first
	}

	// Expiry: each ended job's results are kept results_days after it ended.
	snaps := make([]*core.Snapshot, 0, len(projects))
	for _, p := range projects {
		if ctx.Err() != nil {
			return first
		}
		snap, err := t.registry().Snapshot(p)
		if err != nil {
			t.log().Warn("batch: retention skips a project with no registry snapshot", "project", p, "err", err)
			continue
		}
		snaps = append(snaps, snap)
		_, err = st.SetBatchResultsExpiry(ctx, p, snap.Settings.Batch.Effective().ResultsDays)
		keep(err, "batch: retention could not set the results expiry of a project's jobs", "project", p)
	}

	// Rows of expired results, then jobs past their keep, in statements of a bounded size.
	for ctx.Err() == nil {
		n, err := st.DeleteExpiredBatchRows(ctx, now, sweepRows)
		keep(err, "")
		if err != nil || n < sweepRows {
			break
		}
	}
	for ctx.Err() == nil {
		n, err := st.DeleteOldBatchJobs(ctx, now.AddDate(0, 0, -jobKeepDays), sweepJobs)
		keep(err, "")
		if err != nil || n < sweepJobs {
			break
		}
	}

	// Vendor files of chunks that ended without their cleanup.
	for _, snap := range snaps {
		for _, vendor := range slices.Sorted(maps.Keys(snap.Vendors)) {
			if ctx.Err() != nil {
				return first
			}
			sweepVendorFiles(ctx, t, snap, vendor, now, keep)
		}
	}
	return first
}

// sweepVendorFiles deletes, at the vendor, the files of the project's chunks on vendor that nothing reads again:
// submitted more than the vendor's completion window plus 6 hours ago. Each chunk is its own failure boundary.
func sweepVendorFiles(ctx context.Context, t *Tick, snap *core.Snapshot, vendor string, now time.Time,
	keep func(err error, msg string, args ...any)) {
	vs := snap.Vendors[vendor]
	if vs.Batch == nil {
		return
	}
	window := time.Duration(cmp.Or(vs.Batch.WindowHours, 24)) * time.Hour
	chunks, err := t.store().SweepableBatchChunks(ctx, snap.Project, vendor, now.Add(-(window + lateWindowExtra)), sweepChunks)
	if err != nil || len(chunks) == 0 {
		keep(err, "batch: retention could not list a vendor's chunks", "project", snap.Project, "vendor", vendor)
		return
	}
	_, a := batchAPI(t.Env, vs)
	if a == nil {
		t.log().Warn("batch: retention cannot delete a vendor's batch files: it has no batch API bobr can use",
			"project", snap.Project, "vendor", vendor)
		return
	}
	for _, ch := range chunks {
		if ctx.Err() != nil {
			return
		}
		if !sweepChunkFiles(ctx, t, snap, a, ch, keep) {
			return
		}
	}
}

// sweepChunkFiles deletes one chunk's files at the vendor and empties its vendor_files. A delete that fails keeps
// the files for the next pass. A delete waits at most sweepDeleteWait, so a vendor that does not answer never holds
// the pass. It answers false when the vendor's key cannot be had or its delete timed out, so the vendor's other
// chunks are skipped this pass and the other vendors still get theirs.
func sweepChunkFiles(ctx context.Context, t *Tick, snap *core.Snapshot, a core.BatchAdapter, ch core.BatchChunk,
	keep func(err error, msg string, args ...any)) (goOn bool) {
	defer func() {
		if recover() != nil {
			// The panic value is never logged, as it might hold vendor text.
			t.log().Warn("batch: retention panicked on a chunk", "chunk", ch.ID, "vendor", ch.Vendor, "stack", string(debug.Stack()))
			goOn = true
		}
	}()
	tg, err := vendorTarget(t, snap, ch)
	if err != nil {
		t.log().Warn("batch: retention cannot delete a vendor's batch files: its key cannot be had",
			"project", snap.Project, "vendor", ch.Vendor, "kind", kindOf(err))
		return false
	}
	dctx, cancel := context.WithTimeout(ctx, sweepDeleteWait)
	err = a.Delete(dctx, tg, core.VendorBatchRef{ID: ch.VendorBatchID, Files: ch.VendorFiles})
	cancel()
	if err != nil && !vendorGone(err) {
		if ctx.Err() != nil {
			return true // the pass's budget ran out: Clean says so
		}
		kind := kindOf(err)
		if kind == core.ErrTimeout {
			t.log().Warn("batch: a vendor did not answer a batch file delete in time; retention skips its other chunks this pass",
				"chunk", ch.ID, "vendor", ch.Vendor, "kind", kind)
			return false
		}
		t.log().Warn("batch: a vendor batch's files were not deleted; the next pass tries again",
			"chunk", ch.ID, "vendor", ch.Vendor, "kind", kind)
		return true
	}
	_, err = t.store().ClearBatchChunkFiles(ctx, ch.ID, ch.VendorFiles)
	keep(err, "batch: retention could not empty a chunk's vendor files", "chunk", ch.ID)
	return true
}

// vendorGone reports whether err is the vendor's 404: the file is gone already, which counts as deleted.
func vendorGone(err error) bool {
	var ve *core.VendorError
	return errors.As(err, &ve) && ve.HTTPStatus == http.StatusNotFound
}
