// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/redact"
)

// Recovery after a crash, a restart or a lost lease. The scheduler writes taken_over when this process takes a
// job another node held; the recoverer then, for every job this process holds, each round: cancels a running job
// whose creating key was revoked, looks up at the vendor each chunk left half-submitted, and puts sync and flex
// rows a dead process left running back in the queue. Every move is a compare-and-set, so a writer with an old
// view changes nothing.

func init() {
	registerStep(func(s *Steps, _ Deps) { s.Recoverer = recoverer{} })
}

// staleRow is measured from the row's updated_at, so the Executor must touch it when it starts each call: a call
// still in flight is then never counted stale and sent again.
const (
	submitGrace = 5 * time.Minute  // a chunk submitting for longer is looked up at the vendor
	staleRow    = 15 * time.Minute // a sync or flex row running for longer goes back to the queue
	findSlack   = time.Minute      // Find looks from the chunk's creation minus this
)

// The events the recoverer writes; taken_over is the scheduler's, cancel_requested is in jobs.go.
const (
	eventRecovered    = "recovered"
	eventResubmitted  = "resubmitted"
	eventRowsRequeued = "rows_requeued"
)

// reasonKeyRevoked is the cancel reason of a job whose creating key was revoked.
const reasonKeyRevoked = "key_revoked"

// recoverer: taken_over, half-submitted chunks found again, stale live rows re-queued, a revoked key's jobs
// cancelled.
type recoverer struct{}

// Taken runs the recovery at once for a job taken from another node; the scheduler wrote taken_over already.
// The scheduler calls Each right after, which finds nothing left to do: every move is a compare-and-set.
func (r recoverer) Taken(ctx context.Context, t *Tick, job *core.BatchJob, from string) error {
	return r.Each(ctx, t, job)
}

// Each runs the recovery of one job: a revoked key, then half-submitted chunks, then stale live rows. It answers
// an error only for a store error; a vendor that cannot be reached is a Warn line, and the next round tries again.
func (recoverer) Each(ctx context.Context, t *Tick, job *core.BatchJob) error {
	snap, err := t.registry().Snapshot(job.Project)
	if err != nil {
		return err
	}
	if job.State == core.JobRunning && !keyLive(snap, *job) {
		if err := cancelRevoked(ctx, t, job); err != nil {
			return err
		}
	}
	// A canceling job is recovered too: a chunk left submitting or a row left running would hold its end.
	return errors.Join(findHalfSubmitted(ctx, t, job, snap), requeueStale(ctx, t, job))
}

// keyLive reports whether the job's creating key is still live in snap: a job created by a user is always live.
// A snapshot with no key list at all cannot say a key was revoked, so the job is live.
func keyLive(snap *core.Snapshot, job core.BatchJob) bool {
	if job.CreatedByKind != "key" || snap == nil || snap.Keys == nil {
		return true
	}
	for _, k := range snap.Keys {
		if k.Name == job.CreatedBy && k.Project == job.Project && k.RevokedAt == nil {
			return true
		}
	}
	return false
}

// cancelRevoked moves a running job whose key was revoked to canceling, due now; the scheduler's cancel path then
// cancels its vendor batches, in this round.
func cancelRevoked(ctx context.Context, t *Tick, job *core.BatchJob) error {
	reason := reasonKeyRevoked
	moved, err := t.store().MoveBatchJob(ctx, job.Project, job.ID, core.JobRunning, core.JobCanceling,
		core.JobMove{CancelReason: &reason, NextTickAt: &t.Now})
	if err != nil {
		return ignoreConflict(err) // another writer moved it first
	}
	t.log().Info("batch: the job's key was revoked; the job is cancelled", "job", job.ID, "key", job.CreatedBy)
	t.event(ctx, job.ID, eventCancelRequested, 0, map[string]string{"reason": reasonKeyRevoked, "key": job.CreatedBy})
	*job = *moved
	return nil
}

// findHalfSubmitted looks up each chunk left submitting for longer than submitGrace at its vendor, with the
// vendor's own key: found, the chunk runs with that vendor batch; not found, or found but held by another chunk,
// it goes back to planned and the next submit sends it again.
func findHalfSubmitted(ctx context.Context, t *Tick, job *core.BatchJob, snap *core.Snapshot) error {
	chunks, err := t.store().StaleSubmitting(ctx, job.ID, t.Now.Add(-submitGrace))
	if err != nil {
		return err
	}
	var errs []error
	for _, c := range chunks {
		errs = append(errs, findChunk(ctx, t, job, snap, c))
	}
	return errors.Join(errs...)
}

// findChunk looks one chunk up. A lookup that fails changes nothing: a Warn line, and the next round tries again.
func findChunk(ctx context.Context, t *Tick, job *core.BatchJob, snap *core.Snapshot, c core.BatchChunk) error {
	warn := func(msg string, err error) {
		if lookupWarned.allow(c.ID, t.Now, submitGrace) {
			t.log().Warn("batch: "+msg+"; the next round looks again", "job", job.ID, "chunk", c.ID, "vendor", c.Vendor, "err", err)
		}
	}
	_, a := batchAPI(t.Env, snap.Vendors[c.Vendor])
	if a == nil {
		warn("a chunk left submitting cannot be looked up", errors.New("vendor "+c.Vendor+" has no batch API bobr can use"))
		return nil
	}
	tg, err := vendorTarget(t, snap, c)
	if err != nil {
		warn("a chunk left submitting cannot be looked up", err)
		return nil
	}
	ref, err := a.Find(ctx, tg, c.ID, c.CreatedAt.Add(-findSlack), c.Rows)
	if err != nil {
		if ctx.Err() == nil {
			warn("a chunk left submitting was not looked up at the vendor", errors.New(redact.Text(err.Error(), tg.APIKey)))
		}
		return nil
	}
	msg := "batch: a chunk left submitting is not at its vendor; it is sent again"
	if ref != nil && ref.ID != "" {
		moved, err := t.store().AdoptChunk(ctx, c.ID, *ref, t.Now)
		if err != nil {
			return err
		}
		if moved {
			t.log().Info("batch: a chunk left submitting was found at its vendor", "job", job.ID, "chunk", c.ID, "vendor_batch_id", ref.ID)
			t.event(ctx, job.ID, eventRecovered, c.Rows, map[string]string{"vendor_batch_id": ref.ID}, c.ID)
			return nil
		}
		// Refused: another chunk holds that batch, so it is not this chunk's, and the chunk is sent again; or the
		// chunk is no longer submitting, and the reset below changes nothing.
		msg = "batch: the vendor batch found for a chunk left submitting is another chunk's; the chunk is sent again"
	}
	moved, err := t.store().ResetChunk(ctx, c.ID)
	if err != nil || !moved {
		return err
	}
	// No vendor batch holds its rows: the admissions of a submit that got no answer are settled with 0
	// before the next submit admits the rows again.
	settleRest(c.ID)
	t.log().Warn(msg, "job", job.ID, "chunk", c.ID, "vendor", c.Vendor)
	t.event(ctx, job.ID, eventResubmitted, c.Rows, nil, c.ID)
	return nil
}

// lookupWarned keeps a chunk that cannot be looked up to one Warn line per submitGrace: a vendor with no batch API,
// or one that stays down, would otherwise log it every round.
var lookupWarned = warnLimit{last: map[string]time.Time{}}

// warnLimit lets each key log once per period.
type warnLimit struct {
	mu   sync.Mutex
	last map[string]time.Time
}

// allow reports whether key may log at now: not when it logged less than every before. Keys that logged longer
// ago are dropped, so the map holds only the last period's.
func (w *warnLimit) allow(key string, now time.Time, every time.Duration) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	for k, at := range w.last {
		if now.Sub(at) >= every {
			delete(w.last, k)
		}
	}
	if _, ok := w.last[key]; ok {
		return false
	}
	w.last[key] = now
	return true
}

// requeueStale puts the job's sync and flex rows running for longer than staleRow back in the queue, their
// attempts after every attempt the ledger holds, and writes one rows_requeued event with how many had an answer.
// The bound is on the wall clock, not the tick's: a row's updated_at is the database's now(), and a tick's clock
// that runs ahead of it (as a test's does) would take every row a live executor holds for one left running.
func requeueStale(ctx context.Context, t *Tick, job *core.BatchJob) error {
	n, answered, err := t.store().RequeueStaleRows(ctx, job.Project, job.ID, time.Now().Add(-staleRow))
	if err != nil || n == 0 {
		return err
	}
	t.log().Warn("batch: sync and flex rows left running went back to the queue", "job", job.ID, "rows", n, "answered", answered)
	t.event(ctx, job.ID, eventRowsRequeued, n, map[string]int{"answered": answered})
	return nil
}
