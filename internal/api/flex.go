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
	"github.com/Ken-Technology/bobr/internal/modelcat"
)

// Live calls on the flex lane: the rule for a native call (POST /v1/calls).
//  1. X-Bobr-Lane flex or sync runs the whole call on that lane; any other value is refused 400 invalid.
//  2. With no header, a call runs on flex first when its deadline is at least the operation's flex.min_deadline_ms,
//     its model's route has a flex entry, and the deadline is longer than the sync lane's p95 latency plus 1 s.
//  3. The flex run gets the deadline minus the sync p95 and that 1 s. When it fails busy (rate_limit, limited,
//     unavailable, circuit_open, timeout or privacy), or the flex lane cannot resolve it, or its input is over every
//     flex entry's max_input_tokens, or the rate limit at entry of every flex entry is full for it, and at least the
//     sync p95 is left, the same call continues on sync with the time left. When the input is over every sync
//     entry's max_input_tokens instead, the flex run's error is the answer, unless the flex lane refused the call
//     before resolving it: then the sync lane's context_length is. When every sync entry's rate limit at entry is
//     full, the sync run's 429 is the answer: the caller may retry either lane after its Retry-After.
//  4. A forced flex never continues on sync. The answer's X-Bobr-Lane is the lane whose answer it is: the lane of the
//     call's last row, or flex when the flex run's error stands over a sync run that sent nothing.
//  5. The rate limits count the call once, whatever lane serves it: the first run that reaches them. A rate
//     limit's refusal is the call's answer, except when the flex run was refused only for its share of the deadline:
//     the wait it needed is longer than that share. The call then continues on sync, which takes from the limits
//     under the time left, as the same call on sync would.

// defaultSyncP95 is the sync lane's p95 latency when the batch target stats give none.
const defaultSyncP95 = 20 * time.Second

// flexMargin is what the flex run leaves of the deadline on top of the sync p95, so a flex run that its own
// deadline ends still leaves the sync run its p95.
const flexMargin = time.Second

// syncP95Timeout bounds the read of the batch target stats.
const syncP95Timeout = 2 * time.Second

// callFlexFirst runs a native call on the lane its header asks for, or on flex first when its deadline allows, then on sync
// (see the rule in the file's comment). It returns one CallResult for the whole call.
func (a *API) callFlexFirst(ctx context.Context, in CallInput, lane string) *CallResult {
	start := time.Now() // the deadline counts from here: flexPlanned's read is part of the call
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
	share := ms(in.DeadlineMS) - time.Since(start) - p95 - flexMargin // the flex run's time
	if !ok || share < time.Millisecond {
		in.Lane = core.LaneSync
		return a.Call(ctx, in)
	}

	// Flex first, for what the sync p95 and the margin leave of the deadline, so the whole call never runs past it
	// and a flex run that its own deadline ends still leaves sync its p95. A flex lane that cannot resolve the call
	// (the call's real resolve chose a model with no flex entry: a tenant's stored pick, an A/B arm) sent nothing
	// and goes on to sync too.
	fin := in
	fin.Lane, fin.DeadlineMS = core.LaneFlex, share.Milliseconds()
	first := a.Call(ctx, fin)
	left := ms(in.DeadlineMS) - time.Since(start)
	onSync := first.Err != nil && (flexFallback(first.Err) || first.Resolved == nil && errors.Is(first.Err, core.ErrInvalid) ||
		shareRateRefused(first, share, left) || first.overInput || first.rateFull)
	if !onSync || left < p95 {
		return first
	}

	// Then sync, as the same call: its rows number on from the flex run's. The rate limits count a call once: when
	// the flex run took from them, the sync run takes nothing, and the answer carries the flex run's wait and mark.
	sin := in
	sin.Lane, sin.CallID, sin.AttemptBase, sin.DeadlineMS = core.LaneSync, first.CallID, len(first.Rows), left.Milliseconds()
	sin.uncounted = sin.uncounted || first.counted
	second := a.Call(ctx, sin)
	second.Rows = append(first.Rows[:len(first.Rows):len(first.Rows)], second.Rows...)
	second.CostUSD = round9(first.CostUSD + second.CostUSD) // the answer's cost includes every billed attempt
	second.FellBack = true
	if first.counted {
		// Step 3b's mark, not the refusal of the flex entry's rate limit at entry: the sync run answers. A sync run
		// every sync entry's rate limit at entry refused keeps its own mark, with its 429.
		second.RateWait, second.counted = first.RateWait, true
		if !second.rateFull {
			second.RateLimit = first.callMark
		}
	}
	if second.overInput && !first.overInput && first.Resolved != nil {
		// The sync lane has no entry for the input's size, and flex resolved the call: a busy flex vendor or its share
		// of a rate limit might take it later, so the flex run's failure stands, as when no sync run is left. A flex
		// refusal before resolution (a privacy requirement, a tenant key, a pick with no flex entry) comes back on
		// every call: the sync lane's context_length is the answer.
		second.Err, second.Vendor, second.Budget, second.accountRefused = first.Err, first.Vendor, first.Budget, first.accountRefused
		second.RateLimit, second.lane = first.RateLimit, core.LaneFlex
	}
	return second
}

// flexPlanned reports whether a call's settings and model let it run on flex first, and the sync p95 to plan
// with; callFlexFirst checks the deadline leaves time for both. It reads the call's settings and model with
// modelcat.ResolveFrom on the project's snapshot, which registers nothing and turns a family into its current
// model; any error there, or in the call's input, is false, and Call answers it on sync. The model and the pick
// are read as Call reads them, an alias as its model (canonicalNames on this function's copy).
func (a *API) flexPlanned(ctx context.Context, in CallInput) (ok bool, syncP95 time.Duration) {
	if cp := in; in.DeadlineMS <= 0 || checkCallInput(&cp) != nil {
		return false, 0
	}
	project := in.Principal.Project
	snap, err := a.p.Registry.Snapshot(project)
	if err != nil || canonicalNames(snap, &in) != nil {
		return false, 0
	}
	res, err := modelcat.ResolveFrom(snap, core.ResolveInput{Project: project, Operation: in.Operation,
		RequestedModel: in.Model, Type: cmp.Or(in.Type, core.TypeChat), Tenant: in.Tenant, Entity: in.Entity,
		UnitKey: in.Unit, Variant: in.Variant, Override: in.Override})
	if err != nil {
		return false, 0
	}
	f := res.Settings.Flex
	if f == nil || f.MinDeadlineMS <= 0 || in.DeadlineMS < int64(f.MinDeadlineMS) {
		return false, 0
	}
	if !res.Settings.Privacy.Empty() {
		return false, 0 // the operation's own privacy requirement runs on sync only: no refused flex row first
	}
	model, vendors := res.ModelName, res.Settings.Vendors
	if in.Pick != "" && in.Pick != model && (in.Override == nil || in.Override.Model == "") {
		// tenancy: a per-call pick of another model switches the call to it and clears the vendor order (one the
		// policy refuses is refused on either lane)
		model, vendors = in.Pick, nil
	}
	if !hasFlexEntry(snap.Models[model].Route, vendors) {
		return false, 0
	}
	return true, a.syncP95(ctx, project, model)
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
// unavailable, circuit_open, which the gate answers while the circuit a rate_limit with Retry-After opened is
// open, as the batch lane's busy rule has it, or limited, bobr's own cap on the flex entry, which leaves the sync
// entries theirs), the run's own deadline ended it (Call answers that as timeout, from the router, the attempt or
// the adapter), or the lane resolver refused flex with kind privacy: the call has a privacy requirement, or runs
// on a tenant's own key. A committed error (VendorError.Committed) never goes on: the vendor already made and billed
// part of the answer.
func flexFallback(err error) bool {
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve.Committed {
		return false
	}
	switch ve.Kind {
	case core.ErrRateLimit, core.ErrLimited, core.ErrUnavailable, core.ErrCircuitOpen, core.ErrTimeout, core.ErrPrivacy:
		return true
	}
	return false
}

// shareRateRefused reports whether a rate limit refused the flex run res only for its share of the deadline: the
// run took nothing, and the wait it needed is longer than share, so the flex run's deadline could not hold it, but
// not longer than left, the time the call has, so a sync run might. A wait refused by the limit's wait_ms fits the
// share and is the call's answer. share bounds the time the flex run had left when it reached the limits.
func shareRateRefused(res *CallResult, share, left time.Duration) bool {
	var rf *core.Refusal
	return !res.counted && errors.As(res.Err, &rf) && rf.Code == core.CodeRateLimited &&
		rf.RetryAfter > share && rf.RetryAfter <= left
}

// servedLane is the lane whose answer res is: res.lane when callFlexFirst set it, else the lane of the call's last
// row: "flex" or "sync".
func servedLane(res *CallResult) string {
	if res.lane != "" {
		return res.lane
	}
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
	res.Attempts = in.Attempts == 1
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
