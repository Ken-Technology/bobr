// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// decideModel is small-1's route in decide's tests: tier 0 vendor-a on sync and on batch, tier 1 vendor-b on sync
// and on batch. on, when set, is vendor-a's batch entry's rules.
func decideModel(on map[core.ErrorKind]core.Action) core.ModelSpec {
	return core.ModelSpec{Route: []core.Tier{
		{Vendors: []core.RouteVendor{{Vendor: "vendor-a", VendorModel: "m-a"}, {Vendor: "vendor-a", VendorModel: "m-a", Lane: core.LaneBatch, On: on}}},
		{Vendors: []core.RouteVendor{{Vendor: "vendor-b", VendorModel: "m-b"}, {Vendor: "vendor-b", VendorModel: "m-b", Lane: core.LaneBatch}}},
	}}
}

// failedOn is a failed attempt on vendor-a@batch of kind.
func failedOn(n int, kind core.ErrorKind) core.BatchAttempt {
	return core.BatchAttempt{Attempt: n, Lane: core.LaneBatch, Vendor: "vendor-a", VendorModel: "m-a", Status: "error", ErrorKind: kind}
}

// failedOnB is a failed attempt on vendor-b@sync of kind.
func failedOnB(n int, kind core.ErrorKind) core.BatchAttempt {
	return core.BatchAttempt{Attempt: n, Lane: core.LaneSync, Vendor: "vendor-b", VendorModel: "m-b", Status: "error", ErrorKind: kind}
}

// offeredKeys are the keys of decideModel's entries on the job's lanes: what the plan offers when every vendor has a
// batch API and the operation names no vendors.
func offeredKeys(job core.BatchJob) []string {
	var out []string
	for _, lane := range jobLanes(&job) {
		for _, tier := range LaneRoute(decideModel(nil).Route, nil, lane) {
			for _, rv := range tier.Vendors {
				out = append(out, core.TargetKey{Vendor: rv.Vendor, VendorModel: rv.VendorModel, Lane: lane}.String())
			}
		}
	}
	return out
}

// Each failure kind follows its route entry's rule: the defaults' next vendor queues the row with the target
// excluded, stop fails it, retry allows the target twice; the 4th attempt (a limited refusal is none) and a row with
// no target left (among the targets the plan offers, not the model's whole route) fail with the kind and message; a cancel bobr asked queues
// the row (after cancel_ahead off every batch target), and the caller's cancel fails it.
func TestDecide(t *testing.T) {
	asked := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	running := core.BatchJob{State: core.JobRunning, Spec: core.BatchJobSpec{Lanes: []string{core.LaneBatch, core.LaneSync}}}
	canceling := running
	canceling.State = core.JobCanceling
	batchOnly := running
	batchOnly.Spec.Lanes = []string{core.LaneBatch}
	chunk := core.BatchChunk{ID: "c1", Lane: core.LaneBatch, Model: "small-1", Vendor: "vendor-a", VendorModel: "m-a"}
	stalled, ahead := chunk, chunk
	stalled.CancelRequestedAt, stalled.Error = &asked, chunkStalled
	ahead.CancelRequestedAt, ahead.Error = &asked, chunkCancelAhead
	retry := func(k core.ErrorKind) map[core.ErrorKind]core.Action {
		return map[core.ErrorKind]core.Action{k: core.ActionRetry}
	}

	queued := func(exclude ...string) move { return move{state: core.RowQueued, exclude: exclude} }
	failed := move{state: core.RowFailed}
	for _, c := range []struct {
		name     string
		job      core.BatchJob
		ch       core.BatchChunk
		on       map[core.ErrorKind]core.Action
		excluded []string
		targets  []string            // what the plan offers; offeredKeys(job) when nil
		attempts []core.BatchAttempt // before this failure, which decide gets appended
		kind     core.ErrorKind
		want     move
	}{
		{name: "expired", job: running, ch: chunk, kind: core.ErrExpired, want: queued("vendor-a@batch")},
		{name: "server_error", job: running, ch: chunk, kind: core.ErrServer, want: queued("vendor-a@batch")},
		{name: "budget", job: running, ch: chunk, kind: core.ErrBudget, want: queued("vendor-a@batch")},
		{name: "privacy", job: running, ch: chunk, kind: core.ErrPrivacy, want: queued("vendor-a@batch")},
		{name: "rate_limit", job: running, ch: chunk, kind: core.ErrRateLimit, want: queued("vendor-a@batch")},
		{name: "bad_request", job: running, ch: chunk, kind: core.ErrBadRequest, want: failed},
		{name: "refused", job: running, ch: chunk, kind: core.ErrRefused, want: failed},
		{name: "canceled by the caller", job: running, ch: chunk, kind: core.ErrCanceled, want: failed},
		{name: "on server_error stop", job: running, ch: chunk, on: map[core.ErrorKind]core.Action{core.ErrServer: core.ActionStop},
			kind: core.ErrServer, want: failed},
		{name: "on expired next_tier", job: running, ch: chunk, on: map[core.ErrorKind]core.Action{core.ErrExpired: core.ActionNextTier},
			kind: core.ErrExpired, want: queued("vendor-a@batch")},
		{name: "retry, first failure", job: running, ch: chunk, on: retry(core.ErrExpired), kind: core.ErrExpired, want: queued()},
		{name: "retry, second failure", job: running, ch: chunk, on: retry(core.ErrExpired),
			attempts: []core.BatchAttempt{failedOn(1, core.ErrExpired)}, kind: core.ErrExpired, want: queued()},
		{name: "retry, third failure excludes", job: running, ch: chunk, on: retry(core.ErrExpired),
			attempts: []core.BatchAttempt{failedOn(1, core.ErrExpired), failedOn(2, core.ErrExpired)}, kind: core.ErrExpired,
			want: queued("vendor-a@batch")},
		{name: "retry counts only this target", job: running, ch: chunk, on: retry(core.ErrExpired),
			attempts: []core.BatchAttempt{failedOnB(1, core.ErrServer), failedOn(2, core.ErrExpired)}, kind: core.ErrExpired, want: queued()},
		{name: "4th attempt", job: running, ch: chunk, attempts: []core.BatchAttempt{failedOnB(1, core.ErrServer), failedOnB(2, core.ErrServer),
			failedOnB(3, core.ErrServer)}, kind: core.ErrExpired, want: failed},
		{name: "retry, 4th attempt", job: running, ch: chunk, on: retry(core.ErrExpired), attempts: []core.BatchAttempt{failedOnB(1, core.ErrServer),
			failedOnB(2, core.ErrServer), failedOn(3, core.ErrExpired)}, kind: core.ErrExpired, want: failed},
		// bobr's own limiter refused attempt 2 with nothing sent: it is not one of the row's 4.
		{name: "a limited refusal is not an attempt", job: running, ch: chunk, attempts: []core.BatchAttempt{failedOnB(1, core.ErrServer),
			failedOnB(2, core.ErrLimited), failedOnB(3, core.ErrServer)}, kind: core.ErrExpired, want: queued("vendor-a@batch")},
		{name: "no target left", job: running, ch: chunk, excluded: []string{"vendor-a@sync", "vendor-b@batch", "vendor-b@sync"},
			kind: core.ErrExpired, want: failed},
		{name: "no target left in the job's lanes", job: batchOnly, ch: chunk, excluded: []string{"vendor-b@batch"},
			kind: core.ErrServer, want: failed},
		{name: "a target left in the job's lanes", job: batchOnly, ch: chunk, excluded: []string{"vendor-a@sync"},
			kind: core.ErrServer, want: queued("vendor-a@batch")},
		{name: "a target the plan does not offer is not left", job: running, ch: chunk, targets: []string{"vendor-a@batch", "vendor-a@sync"},
			excluded: []string{"vendor-a@sync"}, kind: core.ErrServer, want: failed},
		{name: "an offered target left", job: running, ch: chunk, targets: []string{"vendor-a@batch", "vendor-b@sync"},
			excluded: []string{"vendor-a@sync"}, kind: core.ErrServer, want: queued("vendor-a@batch")},
		{name: "nothing offered", job: running, ch: chunk, targets: []string{}, kind: core.ErrExpired, want: failed},
		{name: "retry with its own target no longer offered", job: running, ch: chunk, on: retry(core.ErrExpired),
			targets: []string{"vendor-b@batch"}, excluded: []string{"vendor-b@batch"}, kind: core.ErrExpired, want: failed},
		{name: "canceled after cancel_ahead", job: running, ch: ahead, kind: core.ErrCanceled, want: queued("vendor-a@batch", "vendor-b@batch")},
		{name: "unanswered after cancel_ahead", job: running, ch: ahead, kind: core.ErrExpired, want: queued("vendor-a@batch", "vendor-b@batch")},
		{name: "cancel_ahead with no fast lane", job: batchOnly, ch: ahead, kind: core.ErrCanceled, want: failed},
		{name: "canceled after stalled", job: running, ch: stalled, kind: core.ErrCanceled, want: queued("vendor-a@batch")},
		{name: "canceled in a canceling job", job: canceling, ch: ahead, kind: core.ErrCanceled, want: failed},
		{name: "on canceled retry does not keep bobr's cancel", job: running, ch: ahead, on: retry(core.ErrCanceled), kind: core.ErrCanceled,
			want: queued("vendor-a@batch", "vendor-b@batch")},
	} {
		t.Run(c.name, func(t *testing.T) {
			row := core.BatchRow{Seq: 7, State: core.RowRunning, Attempts: len(c.attempts), AttemptLog: c.attempts, Excluded: c.excluded}
			attempts := append(slices.Clone(c.attempts), core.BatchAttempt{Attempt: len(c.attempts) + 1, Lane: c.ch.Lane, Vendor: c.ch.Vendor,
				VendorModel: c.ch.VendorModel, Status: "error", ErrorKind: c.kind})
			targets := c.targets
			if targets == nil {
				targets = offeredKeys(c.job)
			}
			got := decide(c.job, c.ch, decideModel(c.on), row, attempts, &core.VendorError{Kind: c.kind, Message: "the vendor's words"}, targets)
			want := c.want
			want.kind, want.message = c.kind, "the vendor's words"
			if got.state != want.state || !slices.Equal(got.exclude, want.exclude) || got.kind != want.kind || got.message != want.message {
				t.Fatalf("decide = %+v, want %+v", got, want)
			}
		})
	}
}

// The steps the package builds hold this step, not the default.
func TestOutcomeStepRegistered(t *testing.T) {
	if _, ok := buildSteps(Deps{}).Outcome.(*outcomeStep); !ok {
		t.Fatalf("Outcome is %T", buildSteps(Deps{}).Outcome)
	}
}
