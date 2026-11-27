// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"context"
	"errors"
	"fmt"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/redact"
)

// msgCanceledBeforeSent is the error of a chunk the job's cancel ended before it was sent.
const msgCanceledBeforeSent = "the job was canceled before the chunk was sent"

// cancelJob does one round of a canceling job (the Spec's requirement 6), then ends it when no chunk is
// in flight: rows canceled, the job canceled with ended_at and results_expire_at, an event canceled,
// and Announcer.Announce once.
func cancelJob(ctx context.Context, tk *Tick, job *core.BatchJob) error {
	chunks, err := tk.store().ListChunks(ctx, job.ID, core.ChunkPlanned, core.ChunkRunning)
	if err != nil {
		return err
	}
	snap, err := tk.registry().Snapshot(job.Project)
	if err != nil {
		return err
	}
	var errs []error
	for _, c := range chunks {
		switch {
		case c.State == core.ChunkPlanned:
			errs = append(errs, endPlanned(ctx, tk, job, c))
		case c.Lane == core.LaneBatch && c.EndedAt == nil: // an ended vendor batch has nothing to cancel: its results are read
			errs = append(errs, cancelVendorBatch(ctx, tk, job, snap, c))
		}
	}
	// A cancelled vendor batch is polled and ingested like any other.
	errs = append(errs, tk.poll(ctx, job))
	if err := errors.Join(errs...); err != nil {
		return err
	}
	inFlight, err := tk.store().ListChunks(ctx, job.ID, core.ChunkSubmitting, core.ChunkRunning, core.ChunkCanceling)
	if err != nil || len(inFlight) > 0 {
		return err
	}
	return endCanceled(ctx, tk, job, snap)
}

// endPlanned ends a chunk that was never sent, at once, and cancels its rows. No ledger row: nothing was sent.
func endPlanned(ctx context.Context, tk *Tick, job *core.BatchJob, c core.BatchChunk) error {
	msg := msgCanceledBeforeSent
	if _, err := tk.store().MoveChunk(ctx, c.ID, core.ChunkPlanned, core.ChunkAbandoned, core.ChunkMove{Error: &msg, EndedAt: &tk.Now}); err != nil {
		return ignoreConflict(err)
	}
	rows, err := tk.store().ChunkRows(ctx, c.ID)
	if err != nil {
		return err
	}
	var moves []core.RowMove
	for _, r := range rows {
		if r.State == core.RowRunning && r.ChunkID == c.ID {
			moves = append(moves, core.RowMove{Seq: r.Seq, From: core.RowRunning, To: core.RowCanceled,
				ErrorKind: core.ErrCanceled, ErrorMessage: msgJobCanceled})
		}
	}
	_, err = tk.store().MoveRows(ctx, job.ID, moves)
	return err
}

// cancelVendorBatch cancels a running vendor batch at the vendor and moves its chunk to canceling, due for a poll
// at once: the poll that follows in this round reads it, so a cancel the vendor ended at once ends the job in this
// round. A cancel the vendor did not take is a Warn line, and is tried again next round.
func cancelVendorBatch(ctx context.Context, tk *Tick, job *core.BatchJob, snap *core.Snapshot, c core.BatchChunk) error {
	_, a := batchAPI(tk.Env, snap.Vendors[c.Vendor])
	if a == nil {
		return fmt.Errorf("chunk %s: vendor %s has no batch API bobr can use", c.ID, c.Vendor)
	}
	tg, err := vendorTarget(tk, snap, c)
	if err != nil {
		return fmt.Errorf("chunk %s: %w", c.ID, err)
	}
	if err := a.Cancel(ctx, tg, core.VendorBatchRef{ID: c.VendorBatchID, Files: c.VendorFiles}); err != nil {
		if ctx.Err() == nil {
			tk.log().Warn("batch: a vendor batch was not cancelled; it is tried again next round", "job", job.ID, "chunk", c.ID,
				"vendor", c.Vendor, "err", redact.Text(err.Error(), tg.APIKey))
		}
		return nil
	}
	every := int(pollFirst.Seconds())
	_, err = tk.store().MoveChunk(ctx, c.ID, core.ChunkRunning, core.ChunkCanceling,
		core.ChunkMove{CancelRequestedAt: &tk.Now, NextPollAt: &tk.Now, PollEveryS: &every})
	return ignoreConflict(err)
}

// endCanceled moves the job from canceling to canceled by compare-and-set, its unfinished rows canceled; only
// the process that wins the move writes the event and announces. The event's rows are every row the cancel
// ended: only a cancel cancels a row, here or earlier in it (a chunk never sent, a vendor batch's answers).
func endCanceled(ctx context.Context, tk *Tick, job *core.BatchJob, snap *core.Snapshot) error {
	expire := resultsExpire(snap, tk.Now)
	moved, err := tk.store().MoveBatchJob(ctx, job.Project, job.ID, core.JobCanceling, core.JobCanceled,
		core.JobMove{CancelRows: true, EndedAt: &tk.Now, ResultsExpireAt: &expire})
	if err != nil {
		return ignoreConflict(err)
	}
	tk.event(ctx, job.ID, eventCanceled, int(moved.Counts.Canceled), map[string]string{"reason": moved.CancelReason})
	*job = *moved
	tk.Env.Steps.Announcer.Announce(ctx, tk, moved)
	return nil
}
