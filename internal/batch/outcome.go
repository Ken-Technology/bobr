// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/redact"
	"github.com/Ken-Technology/bobr/internal/route"
)

// The Outcome step: what follows a failed attempt of a row, or of a whole vendor batch. A failed row follows its
// route entry's rule for the kind, as a live call does: it goes back to queued with the target excluded (or, when
// the rule says retry, with the target still allowed, at most twice), or it fails. The step also abandons a vendor
// batch that runs past its window, and releases the rows of one whose results cannot be read for 6 hours.

func init() {
	registerStep(func(s *Steps, _ Deps) { s.Outcome = &outcomeStep{} })
}

// The events this step writes.
const (
	eventVendorFailed   = "vendor_failed"
	eventRowsFailedOver = "rows_failed_over"
)

// The errors of a chunk this step and escalation write when bobr asked its cancel.
const (
	chunkStalled     = "stalled"      // this step: the vendor batch ran past its window plus one hour
	chunkCancelAhead = "cancel_ahead" // escalation: the rows run on a faster lane instead
)

const (
	msgStalled      = "vendor batch still running past its window plus one hour"
	msgUnread       = "results could not be read for 6 hours"
	stallGrace      = time.Hour     // past the window, before a running vendor batch is abandoned
	unreadRelease   = 6 * time.Hour // from the vendor's end, before unreadable results release their rows
	retriesOnTarget = 2             // the failures on one target a retry rule allows before it excludes the target
)

type outcomeStep struct{}

var _ Outcome = (*outcomeStep)(nil)

// move is what a failed row does next.
type move struct {
	state   core.RowState // queued or failed
	exclude []string      // target keys added to the row's excluded set
	kind    core.ErrorKind
	message string
}

// decide is a failed row's move. ch is the chunk it failed in, model the spec of the chunk's model, attempts the
// row's attempt log with this failure in it, verr the failure, targets the keys of the targets the plan offers the
// row's group (offers): a row none of them is left for fails.
func decide(job core.BatchJob, ch core.BatchChunk, model core.ModelSpec, row core.BatchRow, attempts []core.BatchAttempt, verr *core.VendorError,
	targets []string) move {
	t := core.TargetKey{Vendor: ch.Vendor, VendorModel: ch.VendorModel, Lane: ch.Lane}
	failed := move{state: core.RowFailed, kind: verr.Kind, message: verr.Message}
	m := move{state: core.RowQueued, exclude: []string{t.String()}, kind: verr.Kind, message: verr.Message}
	switch {
	case ch.CancelRequestedAt != nil && job.State == core.JobRunning && (verr.Kind == core.ErrCanceled || verr.Kind == core.ErrExpired):
		// bobr asked this cancel, not the caller: the row runs elsewhere; after cancel_ahead on a faster lane only.
		if ch.Error == chunkCancelAhead {
			for _, tier := range LaneRoute(model.Route, nil, core.LaneBatch) {
				for _, rv := range tier.Vendors {
					if k := (core.TargetKey{Vendor: rv.Vendor, VendorModel: rv.VendorModel, Lane: core.LaneBatch}).String(); !slices.Contains(m.exclude, k) {
						m.exclude = append(m.exclude, k)
					}
				}
			}
		}
	default:
		switch route.ActionFor(routeEntry(model.Route, t), verr.Kind) {
		case core.ActionStop:
			return failed
		case core.ActionRetry:
			if failedOnTarget(attempts, t) <= retriesOnTarget {
				m.exclude = nil
			}
		}
	}
	if len(attempts) >= core.BatchMaxAttempts {
		return failed
	}
	excluded := append(slices.Clone(row.Excluded), m.exclude...)
	if !targetLeft(targets, excluded) {
		return failed
	}
	return m
}

// routeEntry is the entry of route for target t; an empty entry, whose rules are the defaults, when there is none.
func routeEntry(route []core.Tier, t core.TargetKey) core.RouteVendor {
	for _, tier := range route {
		for _, rv := range tier.Vendors {
			if rv.Vendor == t.Vendor && rv.VendorModel == t.VendorModel && rv.LaneOf() == t.Lane {
				return rv
			}
		}
	}
	return core.RouteVendor{}
}

// failedOnTarget counts the attempts that failed on target t.
func failedOnTarget(attempts []core.BatchAttempt, t core.TargetKey) int {
	n := 0
	for _, a := range attempts {
		if a.Status != "ok" && a.Vendor == t.Vendor && a.VendorModel == t.VendorModel && a.Lane == t.Lane {
			n++
		}
	}
	return n
}

// targetLeft reports whether one of targets is not in excluded.
func targetLeft(targets, excluded []string) bool {
	return slices.ContainsFunc(targets, func(k string) bool { return !slices.Contains(excluded, k) })
}

// offeredTo are the keys of the targets the plan offers a row's group on the job's lanes (offers), resolved once
// per group and kept in seen; none for a group that no longer resolves, whose rows then have no target left.
func offeredTo(ctx context.Context, t *Tick, job *core.BatchJob, snap *core.Snapshot, row core.BatchRow, seen map[groupKey][]string) ([]string, error) {
	k := groupKey{row.Tenant, row.Entity, row.Unit}
	if keys, ok := seen[k]; ok {
		return keys, nil
	}
	res, err := resolveGroup(ctx, t, job, snap, k)
	if err != nil && ctx.Err() != nil {
		return nil, ctx.Err() // shutting down: no row moves, and the next read hands them again
	}
	var keys []string
	if err == nil {
		offered, _ := offers(t.Env, job, snap, res, jobLanes(job))
		for _, o := range offered {
			keys = append(keys, core.TargetKey{Vendor: o.rv.Vendor, VendorModel: o.rv.VendorModel, Lane: o.lane}.String())
		}
	}
	seen[k] = keys
	return keys, nil
}

// failedOver is the detail of a rows_failed_over event.
type failedOver struct {
	From string         `json:"from"`
	Kind core.ErrorKind `json:"kind"`
	Rows int            `json:"rows"`
}

// vendorFailed is the detail of a vendor_failed event.
type vendorFailed struct {
	Target  string         `json:"target"`
	Kind    core.ErrorKind `json:"kind"`
	Message string         `json:"message"`
	Rows    int            `json:"rows"`
}

// overKey is one rows_failed_over event of a call: the rows of one chunk (or target) that went back with one kind.
type overKey struct {
	chunk, from string
	kind        core.ErrorKind
}

// RowsFailed decides each failed row's move and applies them in one write, by compare-and-set from the row's
// state and chunk: a row handed twice moves once, and a row that left the chunk it failed in is not moved. Each row
// arrives with its failed attempt in its attempt log (the recorder's). A whole vendor batch that failed writes
// vendor_failed first, once per chunk. The rows that went back to queued write one rows_failed_over event per chunk
// and kind.
func (o *outcomeStep) RowsFailed(ctx context.Context, t *Tick, job *core.BatchJob, failed []RowFailure) error {
	if len(failed) == 0 {
		return nil
	}
	snap, err := t.registry().Snapshot(job.Project)
	if err != nil {
		return err
	}
	o.vendorFailed(ctx, t, job, failed)
	offered := map[groupKey][]string{}
	moves := make([]core.RowMove, 0, len(failed))
	var extra [][]core.RowMove // the k-th exclusion past the first of each row, as running -> running moves
	over := map[int64]overKey{}
	for _, f := range failed {
		from := f.Row.State
		if from == "" {
			from = core.RowRunning
		}
		ch := chunkOfFailure(f)
		if ch.Vendor == "" { // no target to exclude: the row fails as it is
			moves = append(moves, core.RowMove{Seq: f.Row.Seq, From: from, To: core.RowFailed, ErrorKind: f.Kind, ErrorMessage: cut(f.Message, maxMessage)})
			continue
		}
		targets, err := offeredTo(ctx, t, job, snap, f.Row, offered)
		if err != nil {
			return err
		}
		m := decide(*job, ch, snap.Models[ch.Model], f.Row, f.Row.AttemptLog, &core.VendorError{Kind: f.Kind, Message: f.Message}, targets)
		if m.state != core.RowQueued {
			moves = append(moves, core.RowMove{Seq: f.Row.Seq, From: from, FromChunk: ch.ID, To: core.RowFailed, ErrorKind: m.kind,
				ErrorMessage: cut(m.message, maxMessage)})
			continue
		}
		rm := core.RowMove{Seq: f.Row.Seq, From: from, FromChunk: ch.ID, To: core.RowQueued}
		if len(m.exclude) > 0 {
			rm.Exclude = m.exclude[0]
		}
		for i, k := range m.exclude[min(1, len(m.exclude)):] {
			if i == len(extra) {
				extra = append(extra, nil)
			}
			extra[i] = append(extra[i], core.RowMove{Seq: f.Row.Seq, From: from, FromChunk: ch.ID, To: from, Exclude: k})
		}
		moves = append(moves, rm)
		over[f.Row.Seq] = overKey{chunk: ch.ID, from: core.TargetKey{Vendor: ch.Vendor, VendorModel: ch.VendorModel, Lane: ch.Lane}.String(), kind: f.Kind}
	}
	// The other exclusions go first, the row still where it failed, so no plan sees it queued without them.
	for _, ms := range extra {
		if _, err := t.store().MoveRows(ctx, job.ID, ms); err != nil {
			return err
		}
	}
	moved, err := t.store().AppendAttempts(ctx, job.ID, moves)
	if err != nil {
		return err
	}
	o.failedOver(ctx, t, job, moved, over)
	return nil
}

// chunkOfFailure is the chunk a row failed in; outside a chunk, one standing for its target.
func chunkOfFailure(f RowFailure) core.BatchChunk {
	if f.Chunk != nil {
		return *f.Chunk
	}
	return core.BatchChunk{Vendor: f.Target.Vendor, VendorModel: f.Target.VendorModel, Lane: f.Target.Lane}
}

// failedOver writes one rows_failed_over event per chunk and kind for the rows that went back to queued, in the
// order of their first row.
func (o *outcomeStep) failedOver(ctx context.Context, t *Tick, job *core.BatchJob, moved []int64, over map[int64]overKey) {
	counts := map[overKey]int{}
	var order []overKey
	for _, seq := range moved {
		k, ok := over[seq]
		if !ok {
			continue
		}
		if counts[k] == 0 {
			order = append(order, k)
		}
		counts[k]++
	}
	for _, k := range order {
		chunk := []string{}
		if k.chunk != "" {
			chunk = append(chunk, k.chunk)
		}
		t.event(ctx, job.ID, eventRowsFailedOver, counts[k], failedOver{From: k.from, Kind: k.kind, Rows: counts[k]}, chunk...)
	}
}

// vendorFailed writes one vendor_failed event for each failed vendor batch among the rows' chunks that has none
// yet: its target, the kind, the vendor's message as its rows keep it, and the chunk's rows.
func (o *outcomeStep) vendorFailed(ctx context.Context, t *Tick, job *core.BatchJob, failed []RowFailure) {
	var chunks []RowFailure
	for _, f := range failed {
		if f.Chunk != nil && f.Chunk.State == core.ChunkFailed && !slices.ContainsFunc(chunks, func(g RowFailure) bool { return g.Chunk.ID == f.Chunk.ID }) {
			chunks = append(chunks, f)
		}
	}
	if len(chunks) == 0 {
		return
	}
	events, err := t.store().ListBatchEvents(ctx, job.Project, job.ID)
	if err != nil {
		t.log().Warn("batch: the job's events could not be read", "job", job.ID, "err", err)
	}
	for _, f := range chunks {
		c := f.Chunk
		if slices.ContainsFunc(events, func(e core.BatchEvent) bool { return e.Kind == eventVendorFailed && e.ChunkID == c.ID }) {
			continue // a repeat of the same failure
		}
		target := core.TargetKey{Vendor: c.Vendor, VendorModel: c.VendorModel, Lane: c.Lane}.String()
		t.event(ctx, job.ID, eventVendorFailed, c.Rows, vendorFailed{Target: target, Kind: f.Kind, Message: f.Message, Rows: c.Rows}, c.ID)
	}
}

// IngestFailed retries an ended vendor batch's results at each poll for 6 hours from the vendor's end (the chunk's
// ended_at): one Warn line at the read that saw the vendor end, a Debug line at each retry. Then the chunk's
// unanswered rows are released, each with a failed attempt of kind bad_output that follows its rule, and the chunk
// is abandoned.
func (o *outcomeStep) IngestFailed(ctx context.Context, t *Tick, job *core.BatchJob, c core.BatchChunk, readErr error) error {
	if c.EndedAt == nil || t.Now.Before(c.EndedAt.Add(unreadRelease)) {
		log := t.log().Debug
		if c.EndedAt == nil || t.Now.Sub(*c.EndedAt) < pollFirst/2 { // ended_at is stamped in the round of the first read
			log = t.log().Warn
		}
		log("batch: the results of a vendor batch could not be read; they are read again at the next poll", "job", job.ID, "chunk", c.ID, "err", readErr)
		return t.store().SetChunkPoll(ctx, c.ID, t.Now.Add(pollFirst), int(pollFirst/time.Second))
	}
	snap, err := t.registry().Snapshot(job.Project)
	if err != nil {
		return err
	}
	rows, err := runningRows(ctx, t, c.ID)
	if err != nil {
		return err
	}
	if err := release(ctx, t, job, snap, &c, rows, core.ErrBadOutput, msgUnread); err != nil {
		return err
	}
	if len(rows) > 0 {
		t.log().Warn(fmt.Sprintf("batch: chunk %s: results could not be read for 6 hours; %d rows released: %s", c.ID, len(rows),
			strings.TrimPrefix(readErr.Error(), "chunk "+c.ID+": ")), "job", job.ID)
	}
	_, err = t.store().MoveChunk(ctx, c.ID, c.State, core.ChunkAbandoned, core.ChunkMove{})
	return ignoreConflict(err) // another process moved it first
}

// Polled is the stall guard: a vendor batch the vendor still runs at its submit time plus its window plus one hour
// is cancelled at the vendor, its unanswered rows released with a failed attempt of kind timeout, and its chunk
// abandoned (error stalled). A cancel the vendor refuses is a Warn line; the rest goes on. A late answer is
// escalation's to take.
//
// Here and in IngestFailed the rows go before the chunk: every write is idempotent, and a failure between them
// leaves the chunk running for the next poll to finish, where an abandoned chunk is never polled again and would
// hold its rows running for good.
func (o *outcomeStep) Polled(ctx context.Context, t *Tick, job *core.BatchJob, c core.BatchChunk, st core.VendorBatchStatus) error {
	switch st.State {
	case "ended", "expired", "canceled", "failed":
		return nil
	}
	if c.State != core.ChunkRunning || c.SubmittedAt == nil {
		return nil
	}
	snap, err := t.registry().Snapshot(job.Project)
	if err != nil {
		return err
	}
	vb, a := batchAPI(t.Env, snap.Vendors[c.Vendor])
	window := time.Duration(vb.Effective(vb.API, core.VendorBatch{}).WindowHours) * time.Hour
	if t.Now.Before(c.SubmittedAt.Add(window + stallGrace)) {
		return nil
	}
	tg, tErr := vendorTarget(t, snap, c)
	switch {
	case a == nil:
		t.log().Warn("batch: a stalled vendor batch was not cancelled: its vendor has no batch API bobr can use", "job", job.ID, "chunk", c.ID)
	case tErr != nil:
		t.log().Warn("batch: a stalled vendor batch was not cancelled", "job", job.ID, "chunk", c.ID, "err", tErr)
	default:
		if err := a.Cancel(ctx, tg, core.VendorBatchRef{ID: c.VendorBatchID, Files: c.VendorFiles}); err != nil && ctx.Err() == nil {
			t.log().Warn("batch: a stalled vendor batch was not cancelled", "job", job.ID, "chunk", c.ID, "vendor", c.Vendor,
				"err", redact.Text(err.Error(), tg.APIKey))
		}
	}
	rows, err := runningRows(ctx, t, c.ID)
	if err != nil {
		return err
	}
	asked, stalled := t.Now, chunkStalled
	c.CancelRequestedAt, c.Error = &asked, stalled
	if err := release(ctx, t, job, snap, &c, rows, core.ErrTimeout, msgStalled); err != nil {
		return err
	}
	_, err = t.store().MoveChunk(ctx, c.ID, core.ChunkRunning, core.ChunkAbandoned, core.ChunkMove{CancelRequestedAt: &asked, Error: &stalled})
	return ignoreConflict(err) // another process moved it first
}

// runningRows are the rows still running in a chunk.
func runningRows(ctx context.Context, t *Tick, chunkID string) ([]core.BatchRow, error) {
	all, err := t.store().ChunkRows(ctx, chunkID)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(all, func(r core.BatchRow) bool { return r.State != core.RowRunning || r.ChunkID != chunkID }), nil
}

// release records a failed attempt of kind, with msg and cost 0, for each of rows, through the slice's ledger
// function, and hands them to this step's RowsFailed (in a canceling job they are canceled). Every admission left
// for the chunk is settled with 0.
func release(ctx context.Context, t *Tick, job *core.BatchJob, snap *core.Snapshot, c *core.BatchChunk, rows []core.BatchRow,
	kind core.ErrorKind, msg string) error {
	defer settleRest(c.ID)
	if len(rows) == 0 {
		return nil
	}
	tg, err := vendorTarget(t, snap, *c)
	if err != nil {
		tg = core.Target{} // the attempts bill nothing: no key is needed to record them
	}
	return newRecorder(t, job, snap, c, tg, rows).failRows(ctx, rows, kind, msg, nil)
}
