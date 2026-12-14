// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package budget

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/route"
	"github.com/Ken-Technology/bobr/internal/simple"
)

// Router wraps inner with the budget filter: it skips spent vendors, lets a call go ahead when
// nothing else is left, or blocks it for a hard budget. With no store it returns inner.
func (s *Service) Router(inner core.Router) core.Router {
	if s.store == nil {
		return inner
	}
	return &router{s: s, inner: inner}
}

// router is the budget filter around the route engine.
type router struct {
	s     *Service
	inner core.Router
}

// routePlan is what the budgets do to one call's route.
type routePlan struct {
	Route []core.Tier       // the copy for the inner router (step 7)
	Mark  *core.BudgetMark  // nil for none; rerouted, over or blocked
	Block *core.VendorError // set when no entry is left (step 5)
	// Cover is set when Mark is over or blocked: the spent budgets that match every entry of
	// the route, sorted by name. It is empty when any budget's state was unreadable for this call.
	Cover []string
	// Exempt is the enforced budgets the plan left out because they exempt the call's model and
	// match an entry of the route, sorted by name.
	Exempt []string
	// Later holds back the entries with more spent soft budgets than the least: one route per count,
	// fewest first. The call runs on the next one, marked over, only when every attempt before it
	// failed, so a soft budget never makes a call fail.
	Later []laterRoute
	// Dropped is set when a hard budget, spent or with its state unavailable, dropped an entry the call still
	// runs without: the entry may serve the call once the budget resets.
	Dropped bool

	alert    *core.BudgetAlert // the over or blocked alert Do fires; nil for none
	alertEnd time.Time         // the end of alert's window; zero for total
	first    *routeEntry       // the route's first entry: the refused attempt of a block names it
	exempt   *exemptBucket     // Exempt[0], with its bucket on the first route entry it matches
	// unbucketed is the hard budgets the call's values name no bucket of, whose unbucketed alert Do fires.
	unbucketed []bucketState
}

// laterRoute is a route of entries the plan held back, each with as many spent soft budgets.
type laterRoute struct {
	Route    []core.Tier
	Mark     *core.BudgetMark  // over
	alert    *core.BudgetAlert // the over alert Do fires when the call falls back to Route
	alertEnd time.Time
}

// exemptBucket is a budget that exempts the call, with the bucket it would add to.
type exemptBucket struct {
	planBudget
	bucket string
}

// routeEntry is one entry of a route, with its tier.
type routeEntry struct {
	tier int
	rv   core.RouteVendor
}

// testPlanHook, when set, is called with each matching budget's name, and whether planning treats every
// state as unavailable, before planning names the budget's bucket. Tests set it to make planning panic,
// or to make one budget's state unavailable by answering an error.
var testPlanHook func(budget string, unreadable bool) error

// Do plans the call's route with the budgets, then either reports one refused attempt and returns its
// error (a block), or runs inner on the planned copy of the route, with each attempt marked. When every
// attempt failed, and the last one's failure lets the call try another vendor (its rule is not stop, or it
// declined a field the caller set, or the engine skipped its entry for the input's size, either of which moves on
// whatever the rule), it runs inner again on each route the plan held back (Later), in turn, marked over. A run
// that only skipped entries for the input's size never replaces the error of an earlier run that reached a vendor
// otherwise: that vendor might take the input, so the call answers its error, not context_length.
//
// When the plan held an entry back or dropped one, the error's Declined is ruled on by every attempt of the
// call (route.Declines), not by the last run's alone: an entry a hard budget dropped counts as open, and so does
// a call whose time ran out, even after its last try, as the engine may have skipped a try for its time, which it
// reports to no one. A call the switch moved to a cheaper model (BudgetSwitch) counts as open too (route.Opened):
// its own model's vendors may serve it once the budgets reset.
func (rt *router) Do(ctx context.Context, snap *core.Snapshot, r *core.Resolved, h core.RouteHints, send core.Send, onAttempt func(core.Attempt)) error {
	if r != nil && r.BudgetSwitch != nil {
		route.Opened(ctx)
	}
	if r == nil || !hasEnforced(snap) {
		return rt.inner.Do(ctx, snap, r, h, send, onAttempt)
	}
	cp, mark, later, dropped, blocked, ok := rt.s.prepare(snap, r, h)
	if !ok {
		return rt.inner.Do(ctx, snap, r, h, send, onAttempt)
	}
	if blocked != nil {
		onAttempt(*blocked)
		return blocked.Err
	}
	var last *core.Attempt
	var declines route.Declines
	if dropped {
		declines.Open()
	}
	var tried error // the error of the last run that reported an attempt other than a skip for the input's size
	run := func(c *core.Resolved, mark *core.BudgetMark) error {
		reported, reached := false, false // the run reported an attempt; one the engine did not skip for the input's size
		wrapped := func(a core.Attempt) {
			if rank(a.Budget) < rank(mark) {
				m := *mark
				a.Budget = &m
			}
			if a.Err != nil {
				declines.Add(a.Err)
			}
			reported, reached = true, reached || a.Err == nil || !a.Err.OverInput
			last = &a
			onAttempt(a)
		}
		mctx := ctx
		if mark != nil {
			mctx = context.WithValue(ctx, routeMarkKey{}, mark)
		}
		err := rt.inner.Do(mctx, snap, c, h, send, wrapped)
		var ve *core.VendorError
		switch {
		case reached:
			tried = err
		case reported && tried != nil && errors.As(err, &ve) && ve.Kind == core.ErrContextLength && !route.SkipWins(tried):
			// The run only skipped: an earlier run's vendor failed for a reason that might let it take the input, so
			// its error stays the call's, as the engine keeps such an error over a skip.
			err = tried
		}
		return err
	}
	err := run(cp, mark)
	for _, l := range later {
		if err == nil || ctx.Err() != nil || last == nil || last.Committed || last.Err == nil ||
			last.Err.Declined == "" && !last.Err.OverInput && route.ActionFor(last.Target.Route, last.Err.Kind) == core.ActionStop {
			break
		}
		rt.s.fire(*l.alert, l.alertEnd)
		c := *cp
		c.Model.Route = l.Route
		err = run(&c, l.Mark)
	}
	if err == nil || len(later) == 0 && !dropped || last != nil && last.Committed {
		return err
	}
	if ctx.Err() != nil {
		declines.Open()
	}
	return declines.Apply(err)
}

// routeMarkKey is the context key of the budget router's mark for the attempts inner sends.
type routeMarkKey struct{}

// routeMark is the budget router's mark on ctx, nil for none. The admitter copies it onto an attempt it
// admits.
func routeMark(ctx context.Context) *core.BudgetMark {
	m, _ := ctx.Value(routeMarkKey{}).(*core.BudgetMark)
	return m
}

// prepare plans the call and fires its alerts. It answers the copy of r to run, the mark for its
// attempts, the routes held back for after it and whether a hard budget dropped an entry, or the one
// refused attempt of a block. ok is false when planning panicked twice: the call then runs unchanged.
func (s *Service) prepare(snap *core.Snapshot, r *core.Resolved, h core.RouteHints) (cp *core.Resolved, mark *core.BudgetMark, later []laterRoute, dropped bool, blocked *core.Attempt, ok bool) {
	defer func() {
		if p := recover(); p != nil {
			s.log.Error("budget: the router wrapper panicked; the call runs unchanged", "call_id", h.CallID, "panic", fmt.Sprint(p))
			cp, mark, later, dropped, blocked, ok = nil, nil, nil, false, nil, false
		}
	}()
	now := s.clock.Now()
	plan, err := s.planRoute(snap, r, h.Tenant, now)
	if err != nil {
		if s.logs.ok("plan-panic", now) {
			s.log.Error("budget: planning the route panicked; every budget's state counts as unavailable for this call",
				"project", snap.Project, "call_id", h.CallID)
		}
		if plan, err = s.planUnreadable(snap, r, h.Tenant, now); err != nil {
			return nil, nil, nil, false, nil, false
		}
	}
	if plan.alert != nil {
		s.fire(*plan.alert, plan.alertEnd)
	}
	for _, st := range plan.unbucketed {
		s.fire(unbucketedAlert(snap.Project, st.name, st.hash, st.spec, st.start), st.end)
	}
	if plan.Block != nil {
		return nil, nil, nil, false, &core.Attempt{Target: blockTarget(snap, r.ModelName, plan.first), Err: plan.Block, Budget: plan.Mark}, true
	}
	mark = plan.Mark
	if r.BudgetSwitch != nil && (mark == nil || mark.Action == core.BudgetRerouted) {
		mark = s.switched(snap, r, h.Tenant, now)
	}
	if mark == nil && plan.exempt != nil {
		mark = s.exemptMark(snap.Project, *plan.exempt, now)
	}
	c := *r
	c.Model.Route = plan.Route
	return &c, mark, plan.Later, plan.Dropped, nil, true
}

// planRoute is what the budgets do to one call's route, with no side effect: it fires nothing,
// reports no attempt, and logs only the once-a-minute Warn of a soft budget whose state is
// unavailable. A panic answers errUnreadable.
func (s *Service) planRoute(snap *core.Snapshot, r *core.Resolved, tenant string, now time.Time) (p routePlan, err error) {
	defer func() {
		if v := recover(); v != nil {
			p, err = routePlan{}, errUnreadable
		}
	}()
	return s.plan(snap, r, tenant, now, false), nil
}

// planUnreadable is planRoute with every budget's state unavailable: soft budgets pass, and a hard one
// follows its fail setting.
func (s *Service) planUnreadable(snap *core.Snapshot, r *core.Resolved, tenant string, now time.Time) (p routePlan, err error) {
	defer func() {
		if v := recover(); v != nil {
			p, err = routePlan{}, errUnreadable
		}
	}()
	return s.plan(snap, r, tenant, now, true), nil
}

// planBudget is one budget the plan reads.
type planBudget struct {
	name, hash string
	spec       core.BudgetSpec
}

// bucketState is one budget's bucket on one route entry, when it acts there: spent, or unavailable
// for a hard budget that fails closed.
type bucketState struct {
	planBudget
	bucket       string
	spent, limit float64
	start, end   time.Time
	unavailable  bool
	unbucketed   bool // a hard budget the call's values name no bucket of: it refuses the entry
}

func (b bucketState) used() float64 {
	if b.unavailable || b.unbucketed || !(b.limit > 0) {
		return 0
	}
	return b.spent / b.limit
}

// closer reports whether b is closer to its limit than o: a higher used share, then the lower name and bucket.
func (b bucketState) closer(o bucketState) bool {
	return cmp.Or(cmp.Compare(o.used(), b.used()), strings.Compare(b.name, o.name), strings.Compare(b.bucket, o.bucket)) < 0
}

// planEntry is one route entry as the budgets see it.
type planEntry struct {
	tier, idx   int
	rv          core.RouteVendor
	hard        bool // a hard budget is spent, or the call's values name no bucket of it
	unavailable bool // a hard budget's state is unavailable and it fails closed
	soft        int  // soft budgets spent
	acting      []bucketState
}

// plan is planRoute's body; unreadable treats every budget's state as unavailable.
func (s *Service) plan(snap *core.Snapshot, r *core.Resolved, tenant string, now time.Time, unreadable bool) routePlan {
	route := r.Model.Route
	budgets, exempt := s.actingBudgets(snap, r, now)
	scope := core.CallScope{Project: snap.Project, Group: r.Group, Operation: r.Operation, Variant: r.Variant, Model: r.ModelName, Tenant: tenant}
	exemptNames, firstExempt := exemptOf(exempt, route, scope)
	var entries []planEntry
	var unbucketed []bucketState
	anyUnreadable := false
	for i, tr := range route {
		for j, rv := range tr.Vendors {
			e := planEntry{tier: i, idx: j, rv: rv}
			payer, _ := core.PayerOf(rv)
			for _, b := range budgets {
				if !b.spec.MatchesCall(scope, rv.Vendor, payer) {
					continue
				}
				var hookErr error
				if testPlanHook != nil {
					hookErr = testPlanHook(b.name, unreadable)
				}
				bucket, ok := b.spec.BucketOf(scope, rv.Vendor)
				start, end := b.spec.WindowAt(now)
				if !ok {
					if b.spec.Hard { // the admitter refuses the entry: treat it as spent
						st := bucketState{planBudget: b, limit: b.spec.Limit, start: start, end: end, unbucketed: true}
						e.hard, e.acting, unbucketed = true, append(e.acting, st), append(unbucketed, st)
					}
					continue
				}
				st := bucketState{planBudget: b, bucket: bucket, limit: b.spec.LimitFor(bucket), start: start, end: end}
				err := errUnreadable
				if !unreadable && hookErr == nil {
					var v bucketView
					v, err = s.viewOf(snap.Project, b.name, b.spec, b.hash, bucket, now)
					st.spent = v.Spent()
				}
				if err != nil {
					anyUnreadable = true
					switch {
					case !b.spec.Hard:
						if s.logs.ok("unreadable "+snap.Project+" "+b.name, now) {
							s.log.Warn("budget "+b.name+": state is unavailable, letting calls through", "project", snap.Project)
						}
					case b.spec.Fail == core.BudgetFailOpen:
					default:
						st.spent, st.unavailable, e.unavailable = 0, true, true
						e.acting = append(e.acting, st)
					}
					continue
				}
				if st.spent < st.limit {
					continue
				}
				if b.spec.Hard {
					e.hard = true
				} else {
					e.soft++
				}
				e.acting = append(e.acting, st)
			}
			entries = append(entries, e)
		}
	}
	if len(entries) == 0 {
		return routePlan{Route: copyRoute(route, func(int, int) bool { return true }), Exempt: exemptNames, exempt: firstExempt}
	}
	p := routePlan{first: &routeEntry{tier: entries[0].tier, rv: entries[0].rv}, Exempt: exemptNames, exempt: firstExempt, unbucketed: unbucketed}

	// Cover: the budgets spent on every entry, when every state was readable.
	cover := func() []string {
		if anyUnreadable {
			return nil
		}
		n := map[string]int{}
		for _, e := range entries {
			for _, st := range e.acting {
				if !st.unavailable && !st.unbucketed {
					n[st.name]++
				}
			}
		}
		var out []string
		for name, c := range n {
			if c == len(entries) {
				out = append(out, name)
			}
		}
		slices.Sort(out)
		return out
	}
	// best is the acting state closest to its limit among the entries, of those keep accepts.
	best := func(es []planEntry, keep func(bucketState) bool) (bucketState, bool) {
		var b bucketState
		found := false
		for _, e := range es {
			for _, st := range e.acting {
				if keep(st) && (!found || st.closer(b)) {
					b, found = st, true
				}
			}
		}
		return b, found
	}
	spent := func(st bucketState) bool { return !st.unavailable }

	// Drop every entry with a spent or unavailable hard budget; nothing left blocks the call.
	var left, dropped []planEntry
	for _, e := range entries {
		if e.hard || e.unavailable {
			dropped = append(dropped, e)
		} else {
			left = append(left, e)
		}
	}
	p.Dropped = len(dropped) > 0
	if len(left) == 0 {
		p.Route = copyRoute(route, func(int, int) bool { return false })
		if act, ok := best(entries, func(st bucketState) bool { return st.spec.Hard && !st.unavailable }); ok && act.unbucketed {
			// As the admitter refuses it, with its unbucketed alert: no window reset makes the value fit, so
			// no time to retry.
			p.Block = &core.VendorError{Kind: core.ErrBudget, Message: "budget " + act.name + " cannot name a bucket for this call"}
			p.Mark = markOf(core.BudgetBlocked, act)
		} else if ok {
			msg := "budget " + act.name + " is spent"
			if act.bucket != "" {
				msg += " for bucket " + act.bucket
			}
			var retry time.Duration
			if !act.end.IsZero() {
				retry = max(0, act.end.Sub(now))
			}
			p.Block = &core.VendorError{Kind: core.ErrBudget, Message: msg, RetryAfter: retry}
			p.Mark, p.alert, p.alertEnd = markOf(core.BudgetBlocked, act), alertOf(snap.Project, core.BudgetAlertBlocked, act), act.end
		} else {
			act, _ = best(entries, func(st bucketState) bool { return st.unavailable })
			p.Block = &core.VendorError{Kind: core.ErrBudget, Message: errUnreadable.Error(), RetryAfter: 5 * time.Second}
			p.Mark, p.alert, p.alertEnd = markOf(core.BudgetBlocked, act), alertOf(snap.Project, core.BudgetAlertBlocked, act), act.end
		}
		p.Cover = cover()
		return p
	}

	// Keep the least soft-spent entries, and hold back the rest for after them, fewest spent first.
	m := left[0].soft
	for _, e := range left {
		m = min(m, e.soft)
	}
	var kept []planEntry
	held := map[int][]planEntry{} // by soft budgets spent
	for _, e := range left {
		if e.soft == m {
			kept = append(kept, e)
		} else {
			dropped = append(dropped, e)
			held[e.soft] = append(held[e.soft], e)
		}
	}
	p.Route = routeOf(route, kept)
	for _, n := range slices.Sorted(maps.Keys(held)) {
		act, _ := best(held[n], func(st bucketState) bool { return !st.spec.Hard && spent(st) })
		p.Later = append(p.Later, laterRoute{Route: routeOf(route, held[n]), Mark: markOf(core.BudgetOver, act),
			alert: alertOf(snap.Project, core.BudgetAlertOver, act), alertEnd: act.end})
	}
	switch {
	case m > 0:
		act, _ := best(kept, func(st bucketState) bool { return !st.spec.Hard && spent(st) })
		p.Mark, p.alert, p.alertEnd = markOf(core.BudgetOver, act), alertOf(snap.Project, core.BudgetAlertOver, act), act.end
		p.Cover = cover()
	case len(dropped) > 0:
		act, ok := best(dropped, spent)
		if !ok {
			act, _ = best(dropped, func(bucketState) bool { return true })
		}
		p.Mark = markOf(core.BudgetRerouted, act)
	}
	return p
}

// actingBudgets answers the budgets the plan reads, by name: the enforced budgets of snap less the
// ones the resolver switched the call for, which count the call's rows and never act on it, and less
// the ones that exempt the call's model now, answered as exempt, which neither count nor act on it.
func (s *Service) actingBudgets(snap *core.Snapshot, r *core.Resolved, now time.Time) (acting, exempt []planBudget) {
	var switched []string
	if r.BudgetSwitch != nil {
		switched = r.BudgetSwitch.Budgets
	}
	hashes := s.hashesOf(snap)
	for name, spec := range snap.Budgets {
		if !enforced(spec) || slices.Contains(switched, name) {
			continue
		}
		b := planBudget{name: name, hash: hashes[name], spec: spec}
		if spec.ExemptAt(r.ModelName, now) {
			exempt = append(exempt, b)
		} else {
			acting = append(acting, b)
		}
	}
	byName := func(a, b planBudget) int { return strings.Compare(a.name, b.name) }
	slices.SortFunc(acting, byName)
	slices.SortFunc(exempt, byName)
	return acting, exempt
}

// exemptOf answers the names of the exempt budgets that match an entry of the route with a bucket, sorted
// as exempt is, and the first of them with its bucket on the first entry it matches.
func exemptOf(exempt []planBudget, route []core.Tier, scope core.CallScope) (names []string, first *exemptBucket) {
	for _, b := range exempt {
	entries:
		for _, tr := range route {
			for _, rv := range tr.Vendors {
				payer, _ := core.PayerOf(rv)
				if !b.spec.MatchesCall(scope, rv.Vendor, payer) {
					continue
				}
				bucket, ok := b.spec.BucketOf(scope, rv.Vendor)
				if !ok {
					continue
				}
				names = append(names, b.name)
				if first == nil {
					first = &exemptBucket{planBudget: b, bucket: bucket}
				}
				break entries
			}
		}
	}
	return names, first
}

// exemptMark is the mark of a call no budget acted on and b exempted: it names b and its bucket, with
// its numbers from the state as a switch reads them (left zero when the state cannot be read). It fires
// nothing.
func (s *Service) exemptMark(project string, b exemptBucket, now time.Time) *core.BudgetMark {
	mark := &core.BudgetMark{Action: core.BudgetExempt, Budget: b.name, Bucket: b.bucket}
	v, err := s.viewOf(project, b.name, b.spec, b.hash, b.bucket, now)
	if err == nil && v.Limit > 0 {
		mark.Used, mark.Remaining = v.Spent()/v.Limit, max(0, v.Limit-v.Spent())
	}
	if _, end := b.spec.WindowAt(now); !end.IsZero() {
		mark.ResetsAt = &end
	}
	return mark
}

// routeOf is a copy of route with only the entries es.
func routeOf(route []core.Tier, es []planEntry) []core.Tier {
	type at struct{ tier, idx int }
	keep := map[at]bool{}
	for _, e := range es {
		keep[at{e.tier, e.idx}] = true
	}
	return copyRoute(route, func(tier, idx int) bool { return keep[at{tier, idx}] })
}

// copyRoute is a new route with the same tiers, each with its pool and a new slice of the entries keep
// accepts. A tier keep empties stays, so tier numbers hold.
func copyRoute(route []core.Tier, keep func(tier, idx int) bool) []core.Tier {
	out := make([]core.Tier, len(route))
	for i, tr := range route {
		vs := make([]core.RouteVendor, 0, len(tr.Vendors))
		for j, rv := range tr.Vendors {
			if keep(i, j) {
				vs = append(vs, rv)
			}
		}
		out[i] = core.Tier{Vendors: vs, Pool: tr.Pool}
	}
	return out
}

// markOf is the mark of a budget acting on a call.
func markOf(action string, st bucketState) *core.BudgetMark {
	m := &core.BudgetMark{Action: action, Budget: st.name, Bucket: st.bucket}
	if !st.unavailable && !st.unbucketed {
		m.Used, m.Remaining = st.used(), max(0, st.limit-st.spent)
	}
	if !st.end.IsZero() {
		end := st.end
		m.ResetsAt = &end
	}
	return m
}

// alertOf is the alert of a budget acting on a call.
func alertOf(project string, kind core.BudgetAlertKind, st bucketState) *core.BudgetAlert {
	return &core.BudgetAlert{Project: project, Budget: st.name, DefHash: st.hash, Bucket: st.bucket, WindowStart: st.start,
		Kind: kind, Spent: st.spent, Limit: st.limit, Metric: st.spec.Metric, Mode: st.spec.Mode}
}

// switched is the mark of a call the resolver switched to a cheaper model: it names the first budget
// switched for, with its bucket for the route's first entry. It fires one switched alert per budget.
func (s *Service) switched(snap *core.Snapshot, r *core.Resolved, tenant string, now time.Time) *core.BudgetMark {
	sw := r.BudgetSwitch
	scope := core.CallScope{Project: snap.Project, Group: r.Group, Operation: r.Operation, Variant: r.Variant, Model: r.ModelName, Tenant: tenant}
	vendor := ""
	for _, tr := range r.Model.Route {
		if len(tr.Vendors) > 0 {
			vendor = tr.Vendors[0].Vendor
			break
		}
	}
	hashes := s.hashesOf(snap)
	mark := &core.BudgetMark{Action: core.BudgetSwitched}
	for i, name := range sw.Budgets {
		spec, ok := snap.Budgets[name]
		if !ok {
			if i == 0 {
				mark.Budget = name
			}
			continue
		}
		bucket, ok := spec.BucketOf(scope, vendor)
		if !ok {
			bucket = ""
		}
		v, err := s.viewOf(snap.Project, name, spec, hashes[name], bucket, now)
		s.fire(core.BudgetAlert{Project: snap.Project, Budget: name, DefHash: hashes[name], Bucket: bucket, WindowStart: v.WindowStart,
			Kind: core.BudgetAlertSwitched, Spent: v.Spent(), Limit: v.Limit, Metric: spec.Metric, Mode: spec.Mode, Model: sw.To}, v.WindowEnd)
		if i > 0 {
			continue
		}
		mark.Budget, mark.Bucket = name, bucket
		if err == nil && v.Limit > 0 {
			mark.Used, mark.Remaining = v.Spent()/v.Limit, max(0, v.Limit-v.Spent())
		}
		if !v.WindowEnd.IsZero() {
			end := v.WindowEnd
			mark.ResetsAt = &end
		}
	}
	return mark
}

// blockTarget is the target of a block's one refused attempt: the route's first entry, built as the
// route engine builds it, or as it reports a vendor that is not registered.
func blockTarget(snap *core.Snapshot, model string, e *routeEntry) core.Target {
	t, err := simple.TargetFor(snap, model, e.tier, e.rv)
	if err != nil {
		return core.Target{Project: snap.Project, Model: model, Vendor: e.rv.Vendor, VendorModel: e.rv.VendorModel, Route: e.rv, Tier: e.tier}
	}
	return t
}

// rank orders the marks: none 0, exempt 1, rerouted 2, switched 3, over 4, blocked 5.
func rank(m *core.BudgetMark) int {
	if m == nil {
		return 0
	}
	switch m.Action {
	case core.BudgetExempt:
		return 1
	case core.BudgetRerouted:
		return 2
	case core.BudgetSwitched:
		return 3
	case core.BudgetOver:
		return 4
	case core.BudgetBlocked:
		return 5
	}
	return 0
}
