// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/redact"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/secretbox"
)

// Groups and targets: what the planner reads. Rows that resolve together (one tenant, entity and unit) are one
// group; each group's targets are the route entries of the lanes the job allows, with price, capacity and stats.

// The planner's defaults and the priors of a target with no measured numbers.
const (
	defaultConfidence     = 0.95
	defaultMaxConcurrency = 8
	defaultOutputTokens   = 256
	syncLatencyP50MS      = 5_000
	syncLatencyP95MS      = 20_000
	flexLatencyP50MS      = 10_000
	flexLatencyP95MS      = 40_000
	sourcePrior           = "prior"
	sourceMeasured        = "measured"
	sourceMixed           = "mixed"
	maxMessage            = 500 // the most characters of an error message a row or a chunk keeps
)

// The plan notes this file and plan v0 write.
const (
	notePrivacyUnmet = "privacy_unmet"
	noteNoCapacity   = "no_capacity"
)

// laneOrder is the order targets are built in: batch, flex, sync.
var laneOrder = []string{core.LaneBatch, core.LaneFlex, core.LaneSync}

// LaneRoute is a lane's route: the tiers of route with only that lane's entries (rv.LaneOf() == lane), empty
// tiers dropped. With vendors set (the resolved Settings.Vendors) it is each named vendor's entry in that lane,
// one per tier, in that order; a named vendor with no entry in the lane is left out.
func LaneRoute(route []core.Tier, vendors []string, lane string) []core.Tier {
	var out []core.Tier
	if len(vendors) > 0 {
		for _, name := range vendors {
			if rv, ok := laneEntry(route, name, lane); ok {
				out = append(out, core.Tier{Vendors: []core.RouteVendor{rv}})
			}
		}
		return out
	}
	for _, tier := range route {
		var kept []core.RouteVendor // a new slice per tier: no tier shares the route's entries
		for _, rv := range tier.Vendors {
			if rv.LaneOf() == lane {
				kept = append(kept, rv)
			}
		}
		if len(kept) > 0 {
			out = append(out, core.Tier{Vendors: kept})
		}
	}
	return out
}

// laneEntry is vendor's first entry in lane in route.
func laneEntry(route []core.Tier, vendor, lane string) (core.RouteVendor, bool) {
	for _, tier := range route {
		for _, rv := range tier.Vendors {
			if rv.Vendor == vendor && rv.LaneOf() == lane {
				return rv, true
			}
		}
	}
	return core.RouteVendor{}, false
}

// LaneAllowed refuses the flex and batch lanes to a config that carries a privacy requirement
// (Resolved.Privacy): no vendor batch store may hold its text, and no flex entry may skip tenancy's filter. It
// also refuses the batch lane to a config whose every route entry runs on a tenant's own key (an exclusive key,
// or tenant_keys required): a vendor batch runs on the operator's key, and that call never may. A fallback key's
// route keeps the operator's entries, so it may still batch. Both refusals have kind privacy. It answers nil for
// sync, and for every other config.
func LaneAllowed(res *core.Resolved, lane string) error {
	if res == nil || lane != core.LaneFlex && lane != core.LaneBatch {
		return nil
	}
	if !res.Privacy.Empty() {
		return &core.VendorError{Kind: core.ErrPrivacy, Message: "lane " + lane + " cannot meet a privacy requirement: the call runs on sync only"}
	}
	if lane == core.LaneBatch && tenantKeysOnly(res.Model.Route) {
		return &core.VendorError{Kind: core.ErrPrivacy, Message: msgBatchTenantKey}
	}
	return nil
}

// msgBatchTenantKey is LaneAllowed's refusal of batch to a call that runs on a tenant's own key only.
const msgBatchTenantKey = "lane batch runs on the operator's key: this call runs on the tenant's own key only"

// tenantKeysOnly reports whether route has an entry and every entry runs on a tenant's own key.
func tenantKeysOnly(route []core.Tier) bool {
	n := 0
	for _, tier := range route {
		for _, rv := range tier.Vendors {
			if rv.Credential == "" {
				return false
			}
			n++
		}
	}
	return n > 0
}

// vendorTarget is the core.Target of a chunk's vendor and model, with the vendor's own key opened
// from the snapshot's sealed secrets. The key is "" when the vendor names no key_ref. Its error names
// the vendor, never the key.
func vendorTarget(t *Tick, snap *core.Snapshot, c core.BatchChunk) (core.Target, error) {
	vs, ok := snap.Vendors[c.Vendor]
	if !ok {
		return core.Target{}, &core.VendorError{Kind: core.ErrBadRequest, Message: "vendor " + c.Vendor + " is not registered"}
	}
	model := snap.Models[c.Model]
	tg := core.Target{Project: c.Project, Model: c.Model, Vendor: c.Vendor, Adapter: vs.Adapter, BaseURL: vs.BaseURL,
		KeyHeader: vs.KeyHeader, Headers: vs.Headers, MaxTokensField: vs.MaxTokensField, VendorModel: c.VendorModel, Tier: c.Tier,
		NoTemperature: model.Capabilities.NoTemperature}
	if rv, ok := laneEntry(model.Route, c.Vendor, c.Lane); ok {
		tg.Route, tg.ServiceTier, tg.NoTemperature = rv, rv.ServiceTier, rv.DropsTemperature(model.Capabilities)
	}
	sealed, ok := snap.Secrets[vs.KeyRef]
	if vs.KeyRef == "" || !ok {
		return tg, nil // as the call path: no key set
	}
	box := t.Parts.Box
	if box == nil {
		return core.Target{}, &core.VendorError{Kind: core.ErrAuth, Message: "the key of vendor " + c.Vendor + " cannot be opened: no secret box"}
	}
	plain, err := box.Open(sealed, secretbox.SecretAAD(snap.Project, vs.KeyRef))
	if err != nil {
		return core.Target{}, &core.VendorError{Kind: core.ErrAuth, Message: "the key of vendor " + c.Vendor + " does not open"}
	}
	tg.APIKey = string(plain)
	return tg, nil
}

// batchAPI is the effective batch block of a vendor and its adapter; nil adapter when the vendor has
// no batch block or no adapter is registered for its API.
func batchAPI(e *Env, vs core.VendorSpec) (core.VendorBatch, core.BatchAdapter) {
	if vs.Batch == nil {
		return core.VendorBatch{}, nil
	}
	a := e.Adapter(cmp.Or(vs.Batch.API, vs.Adapter))
	if a == nil {
		return core.VendorBatch{}, nil
	}
	return vs.Batch.Effective(vs.Adapter, a.Defaults()), a
}

// priorStats is a target's prior: batch turnaround (both quantiles too) at the block's expected minutes (the
// window when 0) and cancel time at its cancel minutes (10 when 0); sync latency p50 5 s and p95 20 s; flex 10 s
// and 40 s.
func priorStats(lane string, vb core.VendorBatch) core.TargetStats {
	st := core.TargetStats{Source: sourcePrior}
	switch lane {
	case core.LaneBatch:
		vb = vb.Effective(vb.API, core.VendorBatch{})
		turn := float64(vb.ExpectedMinutes * 60)
		st.TurnaroundS, st.TurnaroundP50S, st.TurnaroundP95S = turn, turn, turn
		st.CancelS = float64(vb.CancelMinutes * 60)
	case core.LaneFlex:
		st.LatencyP50MS, st.LatencyP95MS = flexLatencyP50MS, flexLatencyP95MS
	default:
		st.LatencyP50MS, st.LatencyP95MS = syncLatencyP50MS, syncLatencyP95MS
	}
	return st
}

// groupKey is a row's (tenant, entity, unit, privacy), privacy in the header form: rows resolve together only when
// all four match.
type groupKey struct{ Tenant, Entity, Unit, Privacy string }

// rowGroup is r's group.
func rowGroup(r core.BatchRow) groupKey { return groupKey{r.Tenant, r.Entity, r.Unit, r.Privacy} }

// need is the group's privacy requirement; nil for none. The rows' privacy was checked when they were added, so
// it parses; one that does not fails the group's resolve rather than plan the rows as needing nothing.
func (g groupKey) need() (*core.PrivacyNeed, error) {
	return core.ParsePrivacy(g.Privacy)
}

// resolveGroup is the sync resolve of the job's operation for one group, under its privacy requirement, under
// registry.WithoutRegistering, through t.Parts.Resolver.
func resolveGroup(ctx context.Context, t *Tick, job *core.BatchJob, snap *core.Snapshot, g groupKey) (*core.Resolved, error) {
	if t.Parts.Resolver == nil {
		return nil, core.Errorf(core.ErrInvalid, "batch: the scheduler has no resolver")
	}
	need, err := g.need()
	if err != nil {
		return nil, err
	}
	in := core.ResolveInput{Project: job.Project, Operation: job.Operation, Type: opType(snap.Operations[job.Operation]),
		Tenant: g.Tenant, Caller: job.CreatedBy, Entity: g.Entity, UnitKey: g.Unit, Privacy: need}
	return t.Parts.Resolver.Resolve(registry.WithoutRegistering(ctx), snap, in)
}

// jobLanes are the lanes the job allows, in target order: batch, flex, sync; all three when the spec names none.
func jobLanes(job *core.BatchJob) []string {
	if len(job.Spec.Lanes) == 0 {
		return slices.Clone(laneOrder)
	}
	var out []string
	for _, lane := range laneOrder {
		if slices.Contains(job.Spec.Lanes, lane) {
			out = append(out, lane)
		}
	}
	return out
}

// planInput is planGroups with the project's vendor batches in flight read from the store. When they cannot be
// read, no batch target has a free slot, so no vendor batch starts this round.
func planInput(ctx context.Context, t *Tick, job *core.BatchJob, snap *core.Snapshot, rows []core.BatchRow) (in core.BatchPlanInput, groups map[groupKey]*core.Resolved, failed []RowFailure, sensitive map[int64]bool) {
	active, err := t.store().ActiveChunks(ctx, job.Project)
	if err != nil {
		t.log().Warn("batch: the vendor batches in flight could not be counted", "job", job.ID, "err", err)
	}
	return planGroups(ctx, t, job, snap, rows, active, err == nil)
}

// planGroups resolves each (tenant, entity, unit) group of rows once and builds the planner's input, with active
// the project's vendor batches in flight by vendor (slotsKnown false: unknown, so no batch target has a free slot).
// Rows of a group whose resolve failed come back in failed. The seqs of rows of a group that resolves
// Sensitive and are not marked sensitive yet come back in sensitive: they are planned, and moved into
// their chunks with Sensitive true.
func planGroups(ctx context.Context, t *Tick, job *core.BatchJob, snap *core.Snapshot, rows []core.BatchRow, active map[string]int, slotsKnown bool) (in core.BatchPlanInput, groups map[groupKey]*core.Resolved, failed []RowFailure, sensitive map[int64]bool) {
	in = core.BatchPlanInput{Now: t.Now, Confidence: cmp.Or(job.Spec.Confidence, defaultConfidence),
		Escalate: cmp.Or(job.Spec.Escalate, core.EscalateNever), Lanes: jobLanes(job)}
	if job.DeadlineAt != nil {
		in.Deadline = *job.DeadlineAt
	}
	groups, sensitive = map[groupKey]*core.Resolved{}, map[int64]bool{}

	// Groups in the order of their first row, so no map order reaches the plan.
	var order []groupKey
	members := map[groupKey][]core.BatchRow{}
	for _, r := range rows {
		k := rowGroup(r)
		if _, ok := members[k]; !ok {
			order = append(order, k)
		}
		members[k] = append(members[k], r)
	}
	b := targetBuilder{t: t, job: job, snap: snap, active: active, slotsKnown: slotsKnown, conf: in.Confidence}
	outTokens := t.Env.Steps.Stats.OutputTokens(ctx, job.Project, job.Operation)

	for _, k := range order {
		res, err := resolveGroup(ctx, t, job, snap, k)
		if err != nil {
			msg := cut(redact.Text(errText(err)), maxMessage)
			for _, r := range members[k] {
				failed = append(failed, RowFailure{Row: r, Kind: core.ErrBadRequest, Message: msg})
			}
			continue
		}
		groups[k] = res
		out := outTokens
		if out <= 0 {
			out = res.Settings.MaxTokens / 4
		}
		if out <= 0 {
			out = defaultOutputTokens
		}
		g := core.PlanGroup{Tenant: k.Tenant, Entity: k.Entity, Unit: k.Unit, Privacy: k.Privacy, Model: res.ModelName}
		for _, r := range members[k] {
			if res.Sensitive && !r.Sensitive {
				sensitive[r.Seq] = true
			}
			g.Rows = append(g.Rows, core.PlanRow{Seq: r.Seq, ID: r.ID, EstInputTokens: r.EstInputTokens, EstOutputTokens: out,
				Bytes: r.Bytes, Excluded: r.Excluded, Attempts: placements(r)})
		}
		g.Targets, g.Notes = b.targets(ctx, res, in.Lanes, len(g.Rows))
		g.Targets = cacheLanes.apply(ctx, t, job, res.Variant, g.Targets)
		in.Groups = append(in.Groups, g)
	}
	return in, groups, failed, sensitive
}

// targetBuilder builds the targets of one job's groups.
type targetBuilder struct {
	t          *Tick
	job        *core.BatchJob
	snap       *core.Snapshot
	active     map[string]int // the project's vendor batches in flight, by vendor
	slotsKnown bool           // false when active could not be read: no batch target has a free slot
	conf       float64
}

// targets are a group's targets on each lane the job allows (offers), and its notes. A config LaneAllowed keeps
// off a lane (a privacy requirement, or a route on a tenant's own key only) gets a note privacy_unmet.
func (b *targetBuilder) targets(ctx context.Context, res *core.Resolved, lanes []string, rows int) ([]core.PlanTarget, []core.PlanNote) {
	offered, privacy := offers(b.t.Env, b.job, b.snap, res, lanes)
	var notes []core.PlanNote
	if privacy {
		detail := "the rows carry a privacy requirement: they run on sync only"
		if res.Privacy.Empty() {
			detail = "the rows run on the tenant's own key only: they never go to a vendor batch"
		}
		notes = append(notes, core.PlanNote{Code: notePrivacyUnmet, Rows: rows, Detail: detail})
	}
	var out []core.PlanTarget
	for _, o := range offered {
		out = append(out, b.target(ctx, res, o))
	}
	return out, notes
}

// offer is one route entry the plan offers a group: its lane, and its tier in that lane's route.
type offer struct {
	lane string
	tier int
	rv   core.RouteVendor
}

// offers are the route entries the plan offers a group resolved as res, on each of lanes in order, each lane's
// entries in tier order; privacy is true when LaneAllowed kept the group off a lane (a privacy requirement, or a
// route on a tenant's own key only).
// The sync lane is the resolved route (res.Model.Route: Settings.Vendors and every resolver wrapper's filter
// applied); flex and batch are read from the snapshot's model, which holds them, in Settings.Vendors' order; a batch
// entry is offered only when its vendor has a batch API bobr can use for the operation's type. The plan's targets
// and the Outcome step's "no target left" both read it, so they never differ.
func offers(e *Env, job *core.BatchJob, snap *core.Snapshot, res *core.Resolved, lanes []string) (out []offer, privacy bool) {
	for _, lane := range lanes {
		if LaneAllowed(res, lane) != nil {
			privacy = true
			continue
		}
		route := res.Model.Route
		if lane != core.LaneSync {
			route = snap.Models[res.ModelName].Route
		}
		for tier, tr := range LaneRoute(route, laneVendors(res, lane), lane) {
			for _, rv := range tr.Vendors {
				if lane == core.LaneBatch {
					if _, a := batchAPI(e, snap.Vendors[rv.Vendor]); a == nil || !slices.Contains(a.Types(), opType(snap.Operations[job.Operation])) {
						continue
					}
				}
				out = append(out, offer{lane: lane, tier: tier, rv: rv})
			}
		}
	}
	return out, privacy
}

// laneVendors is the vendor order LaneRoute applies on lane: none on sync, whose resolved route already has it.
func laneVendors(res *core.Resolved, lane string) []string {
	if lane == core.LaneSync {
		return nil
	}
	return res.Settings.Vendors
}

// target is one offered route entry as a target.
func (b *targetBuilder) target(ctx context.Context, res *core.Resolved, o offer) core.PlanTarget {
	lane, rv := o.lane, o.rv
	pt := core.PlanTarget{Key: core.TargetKey{Vendor: rv.Vendor, VendorModel: rv.VendorModel, Lane: lane}, Tier: o.tier,
		Weight: max(rv.Weight, 1), Price: res.Model.Price, MaxTokens: rv.MaxTokensFor(rv.CapabilitiesOf(res.Model.Capabilities), 0)}
	if rv.Price != nil {
		pt.Price = *rv.Price
	} else if lane != core.LaneSync {
		pt.Unpriced = true
	}
	var prior core.TargetStats
	if lane == core.LaneBatch {
		vb, _ := batchAPI(b.t.Env, b.snap.Vendors[rv.Vendor])
		free := 0
		if b.slotsKnown {
			free = max(vb.MaxActive-b.active[rv.Vendor], 0)
		}
		queued := vb.QueuedTokens
		if queued == 0 {
			queued = -1
		}
		pt.Capacity = core.Capacity{FreeSlots: free, MaxActive: vb.MaxActive, MaxRows: vb.MaxRows, MaxBytes: vb.MaxBytes, QueuedTokens: queued}
		prior = priorStats(lane, vb)
	} else {
		prior = priorStats(lane, core.VendorBatch{})
	}
	pt.Stats = b.t.Env.Steps.Stats.Stats(ctx, b.job.Project, pt.Key, res.ModelName, b.conf, prior)
	if lane != core.LaneBatch {
		p50 := pt.Stats.LatencyP50MS
		if p50 <= 0 {
			p50 = prior.LatencyP50MS
		}
		conc := cmp.Or(b.job.Spec.MaxConcurrency, defaultMaxConcurrency)
		pt.Capacity = core.Capacity{RowsPerMinute: float64(conc) * 60_000 / p50}
	}
	return pt
}

// errText is an error's message for a row or a chunk: a vendor error's own message, else the error's text.
func errText(err error) string {
	var ve *core.VendorError
	if errors.As(err, &ve) && ve.Message != "" {
		return ve.Message
	}
	return err.Error()
}

// cut is s at most n characters.
func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
