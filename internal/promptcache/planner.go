// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptcache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/modelcat"
)

// Plans (cache spec 4.6): every hour, for each chat operation variant with enough traffic, the planner puts in
// force the cheapest plan the levers find, when it clearly saves money, and goes back to the plan before it when
// a new plan underdelivers. A plan is derived state: it is not a registry change and has no audit row.
const (
	planMinCalls      = 50                 // vendor calls in the window, to choose; calls before a plan, to revert
	planWindow        = 7 * 24 * time.Hour // the window the levers replay
	planTimeout       = 10 * time.Second   // per operation variant
	planMinSaving     = 0.05               // of the baseline's input cost a day
	planMinSavingUSD  = 0.10               // a day
	planRevertAfter   = 24 * time.Hour     // a plan's run before it can be reverted
	planRevertCalls   = 200                // a plan's calls before it can be reverted
	planRevertDrop    = 0.05               // the achieved share below the plan before it that reverts
	planQuiet         = 7 * 24 * time.Hour // no new plan this long after a revert, unless asked
	planHistoryRows   = 20                 // the rows of a variant's history a step reads
	planLedgerPages   = 20                 // pages of 500 ledger rows read for an achieved share
	planLedgerPage    = 500
	planHistoryLimit  = 100
	planWriteTimeout  = 5 * time.Second // a step's write, and its alert, each get this much past the step's deadline
	planSavingEpsilon = 1e-9            // a saving at the bar within float error passes it
)

// planChoice is what the search answers for one variant.
type planChoice struct {
	Calls          int64 // the window's vendor calls
	Plan           core.CachePlan
	ReadShare      float64 // the plan's simulated read share
	USDDay         float64 // the plan's simulated input cost a day
	BaselineUSDDay float64 // the calls as recorded, a day
	Levers         []core.CacheLeverResult
}

// planSearch finds the cheapest plan of one variant on [since, until).
type planSearch func(ctx context.Context, project, operation, variant string, since, until time.Time) (planChoice, error)

// Planner is the cache's core.CachePlans: it chooses, reverts and lists each operation variant's plan.
type Planner struct {
	store core.Store
	reg   interface {
		Snapshot(project string) (*core.Snapshot, error)
	}
	alerter Alerter
	clock   core.Clock
	log     *slog.Logger
	timeout time.Duration // per variant; planTimeout
	search  planSearch    // planSearchLevers; a test answers its own

	mu  sync.Mutex
	api *api.API // the bound API, nil before Bind
}

var _ core.CachePlans = (*Planner)(nil)

// NewPlanner builds the planner. reg is the registry (p.Registry in wire.go); lv is task 18's search
// (cacheLevers in wire.go); alerter raises its events.
func NewPlanner(st core.Store, reg interface {
	Snapshot(project string) (*core.Snapshot, error)
}, lv *Levers, alerter Alerter, clock core.Clock, log *slog.Logger) *Planner {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if alerter == nil {
		alerter = NoAlerter{}
	}
	return &Planner{store: st, reg: reg, alerter: alerter, clock: clock, log: log, timeout: planTimeout,
		search: planSearchLevers(lv)}
}

// planSearchLevers is the levers' Choose as a planSearch: the chosen plan (the zero plan when there were no
// calls), its read share and cost a day, the baseline's cost a day and the levers table.
func planSearchLevers(lv *Levers) planSearch {
	return func(ctx context.Context, project, operation, variant string, since, until time.Time) (planChoice, error) {
		ch, err := lv.Choose(ctx, project, operation, variant, since, until)
		if err != nil {
			return planChoice{}, err
		}
		c := planChoice{Calls: ch.Calls, ReadShare: ch.Best.ReadShare, USDDay: ch.Best.InputCostUSDDay,
			BaselineUSDDay: ch.Baseline.InputCostUSDDay, Levers: ch.Levers}
		if ch.Best.Plan != nil {
			c.Plan = leversClone(*ch.Best.Plan)
		}
		return c, nil
	}
}

// Job is the hourly job cache.plans: one Round with the notifier the server holds. It runs in one process at a time.
func (pl *Planner) Job() api.Job {
	return api.Job{
		Name:  "cache.plans",
		Every: time.Hour,
		Run: func(ctx context.Context, a *api.API) error {
			var n core.Notifier
			if a != nil {
				n = a.Parts().Notifier
			}
			return pl.Round(ctx, n)
		},
	}
}

// Bind keeps the built API, so Compute raises its events through a.Parts().Notifier.
func (pl *Planner) Bind(a *api.API) {
	pl.mu.Lock()
	defer pl.mu.Unlock()
	pl.api = a
}

// planNotifier is the bound API's notifier; nil before Bind.
func (pl *Planner) planNotifier() core.Notifier {
	pl.mu.Lock()
	a := pl.api
	pl.mu.Unlock()
	if a == nil {
		return nil
	}
	return a.Parts().Notifier
}

// Round plans every chat operation variant of every project once. One variant's failure is logged and the round
// goes on; Round returns an error only when ctx ends (or the projects cannot be listed). The variants it skips
// because their operation sets no model are counted in one Info line at the end of the round.
func (pl *Planner) Round(ctx context.Context, n core.Notifier) error {
	noModel := 0
	defer func() {
		if noModel > 0 {
			pl.log.Info("cache plans: variants skipped because their operation sets no model; each call names its own",
				"variants", noModel)
		}
	}()
	projects, err := pl.store.ListProjects(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	for _, project := range projects {
		if err := ctx.Err(); err != nil {
			return err
		}
		snap, err := pl.reg.Snapshot(project)
		if err != nil {
			pl.log.Warn("cache plans: project skipped", "project", project, "err", err)
			continue
		}
		for _, operation := range slices.Sorted(maps.Keys(snap.Operations)) {
			if !planChat(snap.Operations[operation]) {
				continue
			}
			for _, variant := range planVariants(snap, operation) {
				err := pl.planStepTimed(ctx, n, snap, project, operation, variant, false)
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if err != nil && pl.planSkipped(project, operation, variant, err) {
					noModel++
				}
			}
		}
	}
	return ctx.Err()
}

// planSkipped logs one variant's failure and reports whether it is the expected one: a variant whose operation sets
// no model (core.ErrNoModel) runs the model each call names, so there is no route to plan for and the levers could
// not replay it either. That is logged at Debug, and the round counts it; planStep has already ended the plan of a
// variant that had one in force, with a warning. Any other failure, such as a model that is not registered or does
// not serve chat, is logged at Warn.
func (pl *Planner) planSkipped(project, operation, variant string, err error) (noModel bool) {
	if errors.Is(err, core.ErrNoModel) {
		pl.log.Debug("cache plans: variant skipped, its operation sets no model", "project", project,
			"operation", operation, "variant", variant)
		return true
	}
	pl.log.Warn("cache plans: variant skipped", "project", project, "operation", operation, "variant", variant, "err", err)
	return false
}

// planChat reports whether an operation is a chat operation: no type is chat.
func planChat(op core.OperationSpec) bool { return op.Type == "" || op.Type == core.TypeChat }

// planVariants is the names of the operation's variants; for one with none, core.DefaultVariant, the variant every
// call of it resolves to.
func planVariants(snap *core.Snapshot, operation string) []string {
	op := snap.Operations[operation]
	if len(op.Variants) == 0 {
		return []string{core.DefaultVariant}
	}
	out := make([]string, 0, len(op.Variants))
	for _, v := range op.Variants {
		out = append(out, v.Name)
	}
	return out
}

// planStepTimed is planStep under the planner's timeout: a variant that runs past it keeps its plan.
func (pl *Planner) planStepTimed(ctx context.Context, n core.Notifier, snap *core.Snapshot, project, operation, variant string, asked bool) error {
	ctx, cancel := context.WithTimeout(ctx, pl.timeout)
	defer cancel()
	return pl.planStep(ctx, n, snap, project, operation, variant, asked)
}

// planStep plans one variant: it ends its plan when plans are off for it or its operation no longer sets a model,
// reverts a plan that underdelivers, and otherwise puts the cheapest plan in force when it passes the bar. asked
// (compute) ignores the quiet days.
func (pl *Planner) planStep(ctx context.Context, n core.Notifier, snap *core.Snapshot, project, operation, variant string, asked bool) error {
	now := pl.clock.Now().UTC()
	rs, err := modelcat.ResolveFrom(snap, core.ResolveInput{Project: project, Operation: operation,
		Type: snap.Operations[operation].Type, Variant: variant})
	if errors.Is(err, core.ErrNoModel) {
		if endErr := pl.planEndNoModel(ctx, project, operation, variant, now); endErr != nil {
			return endErr
		}
		return err
	}
	if err != nil {
		return err
	}
	if rs.Type != core.TypeChat {
		return nil
	}
	pol := rs.Settings.Cache
	hist, err := pl.store.CachePlanHistory(ctx, project, operation, variant, planHistoryRows)
	if err != nil {
		return err
	}
	var cur *core.CachePlanRecord
	at := planInForce(hist)
	if at >= 0 {
		cur = &hist[at]
	}

	// Plans off, or a sensitive operation: bobr adds no markers of its own to its calls, so no plan could act.
	if !pol.PlanOn() || rs.Sensitive {
		if cur == nil {
			return nil
		}
		if err := pl.store.EndCachePlan(ctx, project, operation, variant, "off", now); err != nil {
			return err
		}
		pl.log.Info("cache plan ended", "project", project, "operation", operation, "variant", variant,
			"plan", cur.ID, "reason", "off")
		return nil
	}

	if cur != nil && !now.Before(cur.CreatedAt.Add(planRevertAfter)) {
		if reverted, err := pl.planRevert(ctx, n, project, operation, variant, hist[at:], now); err != nil || reverted {
			return err
		}
	}
	if !asked && planQuietSince(hist, now) {
		return nil
	}

	c, err := pl.search(ctx, project, operation, variant, now.Add(-planWindow), now)
	if err != nil {
		return err
	}
	if c.Calls < planMinCalls {
		return nil
	}
	c.Plan.WarmFirst = pol.Hold() > 0
	if (cur != nil && planSame(cur.Plan, c.Plan)) || (cur == nil && planSame(c.Plan, core.CachePlan{})) {
		return nil
	}
	saving := c.BaselineUSDDay - c.USDDay
	if saving+planSavingEpsilon < planMinSaving*c.BaselineUSDDay || saving+planSavingEpsilon < planMinSavingUSD {
		return nil
	}
	// The search is done: the write and its alert run past the step's deadline, so a plan put in force always
	// raises its event.
	wctx, cancel := planDetached(ctx)
	defer cancel()
	rec := core.CachePlanRecord{
		Project: project, Operation: operation, Variant: variant, Plan: c.Plan,
		ExpectedReadShare: c.ReadShare, SavingUSDDay: saving, Levers: c.Levers,
		Reason: fmt.Sprintf("saves $%.2f a day (%.0f%% of input cost) on %d calls over the last 7 days",
			saving, 100*saving/c.BaselineUSDDay, c.Calls),
		Active: true, CreatedAt: now,
	}
	id, err := pl.store.ActivateCachePlan(wctx, rec, "replaced")
	if err != nil {
		return err
	}
	var old int64
	if cur != nil {
		old = cur.ID
	}
	pl.log.Info("cache plan put in force", "project", project, "operation", operation, "variant", variant,
		"plan", id, "old_plan", old)
	pl.planRaise(wctx, n, project, operation, variant, core.AlertPlanChanged, now, struct {
		OldPlanID         int64   `json:"old_plan_id"`
		NewPlanID         int64   `json:"new_plan_id"`
		ExpectedReadShare float64 `json:"expected_read_share"`
	}{old, id, c.ReadShare})
	return nil
}

// planEndNoModel ends the variant's plan in force, if any, now that its operation sets no model. Each call then names
// its own model, and a plan put in force while the operation set one would go on adding its breakpoints to every call,
// whatever model it names, so the plan ends with reason no_model and one warning. A variant with no plan in force
// changes nothing and logs nothing here.
func (pl *Planner) planEndNoModel(ctx context.Context, project, operation, variant string, now time.Time) error {
	hist, err := pl.store.CachePlanHistory(ctx, project, operation, variant, planHistoryRows)
	if err != nil {
		return err
	}
	at := planInForce(hist)
	if at < 0 {
		return nil
	}
	if err := pl.store.EndCachePlan(ctx, project, operation, variant, "no_model", now); err != nil {
		return err
	}
	pl.log.Warn("cache plan ended, its operation sets no model", "project", project, "operation", operation,
		"variant", variant, "plan", hist[at].ID, "reason", "no_model")
	return nil
}

// planRevert goes back to the plan before the one in force (hist[0]) when that plan has run 200 calls and its
// achieved share is more than 0.05 below the plan before it: a copy of the plan before it becomes the active
// row, or with none before it the plan just ends. It reports whether it reverted.
//
// The plan before is hist[1] only when the activation of hist[0] ended it: ActivateCachePlan ends the old row at
// the new row's created_at. A row that ended earlier (off, or a first plan reverted to no plan) is not the plan
// before: the calls just before hist[0] ran under no plan, so hist[0] is compared with plan id 0 over the 7 days
// before it. A restored plan is not checked against the plan it undid, or the two could take turns every day.
func (pl *Planner) planRevert(ctx context.Context, n core.Notifier, project, operation, variant string,
	hist []core.CachePlanRecord, now time.Time) (bool, error) {
	cur := hist[0]
	var prev *core.CachePlanRecord
	if len(hist) > 1 && hist[1].EndedAt != nil && hist[1].EndedAt.Equal(cur.CreatedAt) {
		if hist[1].EndReason == "reverted" {
			return false, nil
		}
		prev = &hist[1]
	}
	achieved, calls, err := pl.planAchieved(ctx, project, operation, variant, cur.ID, cur.CreatedAt, now)
	if err != nil || calls < planRevertCalls {
		return false, err
	}
	var before float64
	var beforeCalls int64
	if prev != nil {
		before, beforeCalls, err = pl.planAchieved(ctx, project, operation, variant, prev.ID, prev.CreatedAt, cur.CreatedAt)
	} else {
		before, beforeCalls, err = pl.planAchieved(ctx, project, operation, variant, 0, cur.CreatedAt.Add(-planWindow), cur.CreatedAt)
	}
	if err != nil || beforeCalls < planMinCalls || !(achieved < before-planRevertDrop) {
		return false, err
	}

	wctx, cancel := planDetached(ctx)
	defer cancel()
	var restored int64
	if prev != nil {
		rec := *prev
		rec.ID, rec.Active, rec.CreatedAt, rec.EndedAt, rec.EndReason = 0, true, now, nil, ""
		rec.Plan = leversClone(prev.Plan)
		rec.Reason = fmt.Sprintf("restored: plan %d read %.0f%% of prompt tokens from the cache against %.0f%% under this plan",
			cur.ID, 100*achieved, 100*before)
		if restored, err = pl.store.ActivateCachePlan(wctx, rec, "reverted"); err != nil {
			return false, err
		}
	} else if err := pl.store.EndCachePlan(wctx, project, operation, variant, "reverted", now); err != nil {
		return false, err
	}
	pl.log.Info("cache plan reverted", "project", project, "operation", operation, "variant", variant,
		"plan", cur.ID, "restored_plan", restored)
	pl.planRaise(wctx, n, project, operation, variant, core.AlertPlanReverted, now, struct {
		OldPlanID    int64   `json:"old_plan_id"`
		NewPlanID    int64   `json:"new_plan_id"`
		AchievedRead float64 `json:"achieved_read"`
		BeforeRead   float64 `json:"before_read"`
	}{cur.ID, restored, achieved, before})
	return true, nil
}

// planAchieved is the share of prompt tokens read from the vendor's cache, and the calls, of the ledger's ok
// attempts with a vendor (a response-cache hit has none) of one variant that ran under planID in [since, until).
// It reads at most the newest 10,000 attempts of the operation.
func (pl *Planner) planAchieved(ctx context.Context, project, operation, variant string, planID int64,
	since, until time.Time) (float64, int64, error) {
	var read, prompt, calls int64
	cursor := ""
	for range planLedgerPages {
		rows, next, err := pl.store.ListCalls(ctx, project, core.CallFilter{Operation: operation, Status: "ok",
			Since: since, Until: until, Limit: planLedgerPage, Cursor: cursor})
		if err != nil {
			return 0, 0, err
		}
		for _, r := range rows {
			if r.Vendor == "" || r.Variant != variant || r.CachePlanID != planID {
				continue
			}
			u := r.Usage
			read += u.CacheReadTokens
			prompt += u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens + u.CacheWriteLongTokens
			calls++
		}
		if next == "" {
			break
		}
		cursor = next
	}
	if prompt <= 0 {
		return 0, calls, nil
	}
	return float64(read) / float64(prompt), calls, nil
}

// planInForce is the index in a variant's history (newest first) of its plan in force, the one active row, or -1
// with none. It is the newest row but after an operation's rename back over a plan a planner on an old snapshot put
// in force under the name: the rename ends that newer plan as replaced and keeps the operation's own
// (store.renameSideEnds).
func planInForce(hist []core.CachePlanRecord) int {
	return slices.IndexFunc(hist, func(r core.CachePlanRecord) bool { return r.Active })
}

// planQuietSince reports whether a plan of the history was reverted within the last 7 days.
func planQuietSince(hist []core.CachePlanRecord, now time.Time) bool {
	return slices.ContainsFunc(hist, func(r core.CachePlanRecord) bool {
		return r.EndReason == "reverted" && r.EndedAt != nil && now.Sub(*r.EndedAt) < planQuiet
	})
}

// planSame reports whether two plans do the same, warm first aside: a lifetime of "" is short, an affinity of
// "" is none, a split of 0 is 1, and no breakpoints is no breakpoints however it is written.
func planSame(a, b core.CachePlan) bool {
	norm := func(p core.CachePlan) core.CachePlan {
		if p.TTL == "" {
			p.TTL = core.CacheTTLShort
		}
		if p.Affinity == "" {
			p.Affinity = "none"
		}
		if p.AffinitySplit == 0 {
			p.AffinitySplit = 1
		}
		if len(p.Breakpoints) == 0 {
			p.Breakpoints = nil
		}
		p.WarmFirst = false
		return p
	}
	a, b = norm(a), norm(b)
	return a.TTL == b.TTL && a.Affinity == b.Affinity && a.AffinitySplit == b.AffinitySplit &&
		slices.Equal(a.Breakpoints, b.Breakpoints)
}

// planDetached is a context that outlives ctx's deadline by planWriteTimeout, for the writes and the alert of a
// step whose search is done.
func planDetached(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), planWriteTimeout)
}

// planRaise raises one event, with planWriteTimeout of its own. A failure is logged at Warn and the plan stays in
// force.
func (pl *Planner) planRaise(ctx context.Context, n core.Notifier, project, operation, variant string,
	typ core.CacheAlertType, now time.Time, body any) {
	ctx, cancel := planDetached(ctx)
	defer cancel()
	raw, err := json.Marshal(body)
	if err == nil {
		_, err = pl.alerter.Raise(ctx, n, core.CacheAlert{Project: project, Type: typ, Operation: operation, Variant: variant,
			Day: now, Body: raw, CreatedAt: now})
	}
	if err != nil {
		pl.log.Warn("cache plans: alert not raised", "project", project, "operation", operation, "variant", variant,
			"type", string(typ), "err", err)
	}
}

// Compute plans one variant of an operation now, or each of its variants when variant is "", even within 7 days
// of a revert, and answers the operation's active plans (only the variant's when one is given). Its events go
// through the bound API's notifier.
func (pl *Planner) Compute(ctx context.Context, project, operation, variant string) ([]core.CachePlanRecord, error) {
	if !core.ValidName(operation) {
		return nil, core.Errorf(core.ErrInvalid,
			"operation must be 1-128 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit, got %q", operation)
	}
	snap, err := pl.reg.Snapshot(project)
	if err != nil {
		return nil, err
	}
	if _, ok := snap.Operations[operation]; !ok {
		return nil, core.Errorf(core.ErrNotFound, "operation %s not found", operation)
	}
	variants := []string{variant}
	if variant == "" {
		variants = planVariants(snap, operation)
	}
	n := pl.planNotifier()
	var first error
	for _, v := range variants {
		if err := pl.planStepTimed(ctx, n, snap, project, operation, v, true); err != nil && first == nil {
			first = err
		}
	}
	if first != nil {
		return nil, first
	}
	rows, err := pl.Active(ctx, project, operation)
	if err != nil || variant == "" {
		return rows, err
	}
	return slices.DeleteFunc(rows, func(r core.CachePlanRecord) bool { return r.Variant != variant }), nil
}

// Active is the project's plans in force, or one operation's when operation is set. It reads the active rows
// (one per variant), so a plan in force is listed however many rows came after it.
func (pl *Planner) Active(ctx context.Context, project, operation string) ([]core.CachePlanRecord, error) {
	rows, err := pl.store.ActiveCachePlans(ctx)
	if err != nil {
		return nil, err
	}
	out := []core.CachePlanRecord{}
	for _, r := range rows {
		if r.Project == project && (operation == "" || r.Operation == operation) {
			out = append(out, r)
		}
	}
	return out, nil
}

// History is one operation's plans, or one variant's, newest first, with how each ended.
func (pl *Planner) History(ctx context.Context, project, operation, variant string) ([]core.CachePlanRecord, error) {
	rows, err := pl.store.CachePlanHistory(ctx, project, operation, variant, planHistoryLimit)
	if err != nil {
		return nil, err
	}
	if rows == nil {
		rows = []core.CachePlanRecord{}
	}
	return rows, nil
}
