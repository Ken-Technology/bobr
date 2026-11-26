// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// Live calls on the flex lane: the rule for a native call (POST /v1/calls).
//  1. X-Bobr-Lane flex or sync runs the whole call on that lane; any other value is refused 400 invalid.
//  2. With no header, a call runs on flex first when its deadline is at least the operation's flex.min_deadline_ms,
//     its model's route has a flex entry, and the deadline is longer than the sync lane's p95 latency.
//  3. The flex run gets the deadline minus the sync p95. When it fails busy (rate_limit, unavailable, circuit_open,
//     timeout or privacy) and at least the sync p95 is left, the same call continues on sync with the time left.
//  4. A forced flex never continues on sync. The answer's X-Bobr-Lane is the lane of the call's last row.

// defaultSyncP95 is the sync lane's p95 latency when the batch target stats give none.
const defaultSyncP95 = 20 * time.Second

// syncP95Timeout bounds the read of the batch target stats.
const syncP95Timeout = 2 * time.Second

// callFlexFirst runs a native call on the lane its header asks for, or on flex first when its deadline allows, then on sync
// (see the rule in the file's comment). It returns one CallResult for the whole call.
func (a *API) callFlexFirst(ctx context.Context, in CallInput, lane string) *CallResult {
	switch strings.TrimSpace(lane) {
	case "":
	case core.LaneSync:
		in.Lane = core.LaneSync
		return a.Call(ctx, in)
	case core.LaneFlex:
		in.Lane = core.LaneFlex
		return a.Call(ctx, in)
	default:
		return a.refusedCall(ctx, in, core.Errorf(core.ErrInvalid, "%s must be flex or sync", core.HeaderLane))
	}
	ok, p95 := a.flexPlanned(ctx, in)
	if !ok {
		in.Lane = core.LaneSync
		return a.Call(ctx, in)
	}

	// Flex first, for the deadline minus the sync p95, so the whole call never runs past its deadline. A flex run
	// that spends all of its share leaves just under the p95 and ends the call; one that fails sooner goes on to sync.
	start := time.Now()
	fin := in
	fin.Lane, fin.DeadlineMS = core.LaneFlex, in.DeadlineMS-p95.Milliseconds()
	first := a.Call(ctx, fin)
	if first.Err == nil || !flexFallback(first.Err) {
		return first
	}
	left := ms(in.DeadlineMS) - time.Since(start)
	if left < p95 {
		return first
	}

	// Then sync, as the same call: its rows number on from the flex run's.
	sin := in
	sin.Lane, sin.CallID, sin.AttemptBase, sin.DeadlineMS = core.LaneSync, first.CallID, len(first.Rows), left.Milliseconds()
	second := a.Call(ctx, sin)
	second.Rows = append(first.Rows[:len(first.Rows):len(first.Rows)], second.Rows...)
	second.CostUSD = round9(first.CostUSD + second.CostUSD) // the answer's cost includes every billed attempt
	second.FellBack = true
	return second
}

// flexPlanned reports whether bobr runs a call on flex first, and the sync p95 it planned with. It reads the
// call's settings and model with registry.ResolveFrom on the project's snapshot, which registers nothing; any
// error there is false, and Call answers it on sync.
func (a *API) flexPlanned(ctx context.Context, in CallInput) (ok bool, syncP95 time.Duration) {
	if in.DeadlineMS <= 0 {
		return false, 0
	}
	project := in.Principal.Project
	snap, err := a.p.Registry.Snapshot(project)
	if err != nil {
		return false, 0
	}
	res, err := registry.ResolveFrom(snap, core.ResolveInput{Project: project, Operation: in.Operation,
		RequestedModel: in.Model, Type: cmp.Or(in.Type, core.TypeChat), Tenant: in.Tenant, Entity: in.Entity,
		UnitKey: in.Unit, Variant: in.Variant, Override: in.Override})
	if err != nil {
		return false, 0
	}
	f := res.Settings.Flex
	if f == nil || f.MinDeadlineMS <= 0 || in.DeadlineMS < int64(f.MinDeadlineMS) {
		return false, 0
	}
	model := res.ModelName
	if in.Pick != "" && (in.Override == nil || in.Override.Model == "") {
		model = in.Pick // tenancy: a per-call pick replaces the model (one the policy refuses is refused on either lane)
	}
	if !hasFlexEntry(snap.Models[model].Route, res.Settings.Vendors) {
		return false, 0
	}
	p95 := a.syncP95(ctx, project, model)
	return in.DeadlineMS > p95.Milliseconds(), p95
}

// hasFlexEntry reports whether route has an entry in lane flex, of one of vendors when the vendor order names any:
// the entries the lane resolver builds a flex route from.
func hasFlexEntry(route []core.Tier, vendors []string) bool {
	for _, tier := range route {
		for _, rv := range tier.Vendors {
			if rv.LaneOf() == core.LaneFlex && (len(vendors) == 0 || slices.Contains(vendors, rv.Vendor)) {
				return true
			}
		}
	}
	return false
}

// syncP95 is the sync lane's p95 latency for model: the largest sync-lane latency p95 among the model's sync targets
// in the batch target stats, never below 1 ms. It is 20 seconds when the part is not built, answers an error, or
// has no sync target with a p95 for the model.
func (a *API) syncP95(ctx context.Context, project, model string) time.Duration {
	if a.p.Batch.Targets == nil {
		return defaultSyncP95
	}
	ctx, cancel := context.WithTimeout(ctx, syncP95Timeout)
	defer cancel()
	views, err := a.p.Batch.Targets.Targets(ctx, project, core.TargetFilter{Model: model})
	if err != nil {
		// Expected while the part is being built or the store is slow: the default is safe.
		a.p.Log.Debug("sync p95 not read, using the default", "project", project, "model", model, "err", err)
		return defaultSyncP95
	}
	var p95 float64
	for _, v := range views {
		if v.Target.Lane == core.LaneSync && v.Stats.LatencyP95MS > p95 {
			p95 = v.Stats.LatencyP95MS
		}
	}
	if p95 <= 0 {
		return defaultSyncP95
	}
	p95 = min(p95, maxDeadlineMS) // no deadline is longer, and an infinite p95 must not wrap
	return max(time.Duration(p95*float64(time.Millisecond)), time.Millisecond)
}

// flexFallback reports whether a flex run that failed with err continues on sync: flex was busy (rate_limit,
// unavailable, or circuit_open, which the gate answers while the circuit a rate_limit with Retry-After opened is
// open, as the batch lane's busy rule has it), the run's own deadline ended it (Call answers that as timeout, from
// the router, the attempt or the adapter), or the call has a privacy requirement, which the lane resolver refuses
// on flex.
func flexFallback(err error) bool {
	var ve *core.VendorError
	if !errors.As(err, &ve) {
		return false
	}
	switch ve.Kind {
	case core.ErrRateLimit, core.ErrUnavailable, core.ErrCircuitOpen, core.ErrTimeout, core.ErrPrivacy:
		return true
	}
	return false
}

// servedLane is the lane of the call's last row: "flex" or "sync".
func servedLane(res *CallResult) string {
	if n := len(res.Rows); n > 0 && res.Rows[n-1].Lane != "" {
		return res.Rows[n-1].Lane
	}
	return core.LaneSync
}

// refusedCall refuses a call before the pipeline, as refuse does, without writing the answer: a new call id, one
// refused row, recorded, and the observer told once. res.Err is err.
func (a *API) refusedCall(ctx context.Context, in CallInput, err error) *CallResult {
	startedAt := a.p.Clock.Now()
	res := &CallResult{CallID: core.NewID()}
	res.Trace = callTrace(in.Trace, res.CallID)
	_ = checkCallInput(&in) // only to empty a field the row must not store
	row := a.refusedRow(ctx, res, in, "", err)
	snap, _ := a.p.Registry.Snapshot(in.Principal.Project) // only for the row's group
	row.Group = refusedGroup(snap, in.Operation)
	a.p.Ledger.Record(row)
	res.Rows = []core.CallRow{row}
	a.p.Observer.CallEnded(core.CallEnd{CallID: res.CallID, Project: in.Principal.Project, Trace: res.Trace,
		StartedAt: startedAt, EndedAt: a.p.Clock.Now(), Rows: res.Rows})
	res.Err = err
	return res
}
