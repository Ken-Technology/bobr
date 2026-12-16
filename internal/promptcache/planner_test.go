// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptcache

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/modelcat"
	"github.com/Ken-Technology/bobr/internal/promptcache/sim"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// planT0 is the planner tests' now.
var planT0 = time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)

type planClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *planClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *planClock) set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t
}

// planRegistry answers one snapshot for project demo.
type planRegistry struct {
	mu   sync.Mutex
	snap *core.Snapshot
}

func (r *planRegistry) Snapshot(project string) (*core.Snapshot, error) {
	if project != "demo" {
		return nil, core.Errorf(core.ErrNotFound, "no project %s", project)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.snap, nil
}

// setOp replaces one operation of the snapshot.
func (r *planRegistry) setOp(name string, op core.OperationSpec) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.snap.Operations[name] = op
}

// op reads one operation of the snapshot.
func (r *planRegistry) op(name string) core.OperationSpec {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.snap.Operations[name]
}

// planSnapshot is project demo: support.reply with variants a (70) and b (30), and support.long with none,
// both chat operations on small-1, which fake-a (openai) serves.
func planSnapshot() *core.Snapshot {
	chat := []core.OperationType{core.TypeChat}
	return &core.Snapshot{
		Project: "demo",
		Vendors: map[string]core.VendorSpec{"fake-a": {Adapter: "openai"}},
		Models: map[string]core.ModelSpec{
			"small-1": {Types: chat, Route: []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "small-1"}}}}},
		},
		Groups: map[string]core.GroupSpec{"support": {}},
		Operations: map[string]core.OperationSpec{
			"support.reply": {Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: "small-1"},
				Variants: []core.Variant{{Name: "a", Weight: 70}, {Name: "b", Weight: 30}}},
			"support.long": {Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: "small-1"}},
		},
	}
}

// planFakeSearch answers what each case says per operation variant ("support.reply/a"), and counts its calls.
type planFakeSearch struct {
	mu      sync.Mutex
	answers map[string]planChoice
	errs    map[string]error
	wait    map[string]bool // waits for its context to end
	late    map[string]bool // waits for its context to end, then answers anyway
	calls   map[string]int
	windows map[string][2]time.Time
}

func (f *planFakeSearch) search(ctx context.Context, project, operation, variant string, since, until time.Time) (planChoice, error) {
	key := operation + "/" + variant
	f.mu.Lock()
	f.calls[key]++
	f.windows[key] = [2]time.Time{since, until}
	c, err, wait, late := f.answers[key], f.errs[key], f.wait[key], f.late[key]
	f.mu.Unlock()
	if project != "demo" {
		return planChoice{}, fmt.Errorf("project %s", project)
	}
	if wait {
		<-ctx.Done()
		return planChoice{}, ctx.Err()
	}
	if late {
		<-ctx.Done()
	}
	return c, err
}

func (f *planFakeSearch) answer(key string, c planChoice) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answers[key] = c
}

func (f *planFakeSearch) count(key string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[key]
}

// planFakeAlerter records each event and the notifier it got. A context that has ended fails the raise, as it
// would fail a real claim.
type planFakeAlerter struct {
	mu        sync.Mutex
	events    []core.CacheAlert
	notifiers []core.Notifier
	err       error
}

func (a *planFakeAlerter) Raise(ctx context.Context, n core.Notifier, ev core.CacheAlert) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.events = append(a.events, ev)
	a.notifiers = append(a.notifiers, n)
	return a.err == nil, a.err
}

func (a *planFakeAlerter) all() ([]core.CacheAlert, []core.Notifier) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]core.CacheAlert(nil), a.events...), append([]core.Notifier(nil), a.notifiers...)
}

// planTestNotifier is a notifier the tests compare by identity.
type planTestNotifier struct{ name string }

func (*planTestNotifier) Notify(context.Context, string, string, core.Notification) error { return nil }

// planFixture is a planner on a fresh database with project demo, the fakes above and its logs.
type planFixture struct {
	pl     *Planner
	st     *store.PG
	reg    *planRegistry
	clock  *planClock
	search *planFakeSearch
	alerts *planFakeAlerter
	logs   *bytes.Buffer
}

func planSetup(t *testing.T) *planFixture {
	t.Helper()
	st := testdb.Store(t)
	if _, err := st.Pool().Exec(context.Background(), `INSERT INTO projects (name) VALUES ('demo')`); err != nil {
		t.Fatal(err)
	}
	f := &planFixture{
		st: st, reg: &planRegistry{snap: planSnapshot()}, clock: &planClock{t: planT0},
		search: &planFakeSearch{answers: map[string]planChoice{}, errs: map[string]error{}, wait: map[string]bool{},
			late: map[string]bool{}, calls: map[string]int{}, windows: map[string][2]time.Time{}},
		alerts: &planFakeAlerter{}, logs: &bytes.Buffer{},
	}
	log := slog.New(slog.NewJSONHandler(f.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	f.pl = NewPlanner(st, f.reg, nil, f.alerts, f.clock, log)
	f.pl.search = f.search.search
	return f
}

// history is one variant's rows, newest first.
func (f *planFixture) history(t *testing.T, operation, variant string) []core.CachePlanRecord {
	t.Helper()
	rows, err := f.st.CachePlanHistory(context.Background(), "demo", operation, variant, 0)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

// active is one variant's active row, nil when it has none.
func (f *planFixture) active(t *testing.T, operation, variant string) *core.CachePlanRecord {
	t.Helper()
	for _, r := range f.history(t, operation, variant) {
		if r.Active {
			return &r
		}
	}
	return nil
}

// activate puts a plan in force for a variant, created at.
func (f *planFixture) activate(t *testing.T, operation, variant string, plan core.CachePlan, at time.Time, endReason string) int64 {
	t.Helper()
	id, err := f.st.ActivateCachePlan(context.Background(), core.CachePlanRecord{Project: "demo", Operation: operation,
		Variant: variant, Plan: plan, ExpectedReadShare: 0.5, SavingUSDDay: 1, Reason: "seeded", Active: true, CreatedAt: at}, endReason)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// round runs one Round with n.
func (f *planFixture) round(t *testing.T, n core.Notifier) {
	t.Helper()
	if err := f.pl.Round(context.Background(), n); err != nil {
		t.Fatalf("round: %v", err)
	}
}

// warns is the log lines at Warn.
func (f *planFixture) warns(t *testing.T) []map[string]any {
	t.Helper()
	return f.lines(t, "WARN")
}

// lines is the log lines at level ("DEBUG", "INFO", "WARN").
func (f *planFixture) lines(t *testing.T, level string) []map[string]any {
	t.Helper()
	var out []map[string]any
	sc := bufio.NewScanner(bytes.NewReader(f.logs.Bytes()))
	for sc.Scan() {
		m := map[string]any{}
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			t.Fatalf("log line %q: %v", sc.Text(), err)
		}
		if m["level"] == level {
			out = append(out, m)
		}
	}
	return out
}

// planCalls stores n ok ledger rows of support.reply's variant under planID, spread over [from, to), each of
// 100 prompt tokens with share of them read from the cache.
func planCalls(t *testing.T, st *store.PG, n int, variant string, planID int64, share float64, from, to time.Time) {
	t.Helper()
	planRows(t, st, n, func(i int, r *core.CallRow) {
		r.Variant, r.CachePlanID = variant, planID
		r.StartedAt = from.Add(time.Duration(i) * to.Sub(from) / time.Duration(n))
		read := int64(math.Round(share * 100))
		r.Usage = core.Usage{InputTokens: 100 - read, CacheReadTokens: read, OutputTokens: 10}
	})
}

// planRows stores n ledger rows of support.reply, each changed by edit.
func planRows(t *testing.T, st *store.PG, n int, edit func(i int, r *core.CallRow)) {
	t.Helper()
	rows := make([]core.CallRow, n)
	for i := range rows {
		id := core.NewID()
		rows[i] = core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "demo", StartedAt: planT0, Operation: "support.reply",
			Group: "support", Variant: "a", Type: core.TypeChat, Model: "small-1", Vendor: "fake-a", VendorModel: "small-1",
			Status: "ok", HTTPStatus: 200, FinishReason: "stop", CostSource: core.CostPriceTable, LatencyMS: 100,
			CacheStatus: "off", Trusted: true, Source: "gateway"}
		edit(i, &rows[i])
	}
	if _, err := st.InsertCalls(context.Background(), rows); err != nil {
		t.Fatal(err)
	}
}

// planBody is an event's body, decoded.
func planBody(t *testing.T, ev core.CacheAlert) map[string]any {
	t.Helper()
	m := map[string]any{}
	if err := json.Unmarshal(ev.Body, &m); err != nil {
		t.Fatalf("event body %s: %v", ev.Body, err)
	}
	return m
}

// planPassing is a search answer that passes the bar: $1.00 a day saved on $4.00.
func planPassing(plan core.CachePlan) planChoice {
	return planChoice{Calls: 120, Plan: plan, ReadShare: 0.7, USDDay: 3, BaselineUSDDay: 4,
		Levers: []core.CacheLeverResult{{Lever: "affinity", Value: "none", ReadShare: 0.1, USDDay: 4},
			{Lever: "affinity", Value: "signature", ReadShare: 0.7, USDDay: 3}}}
}

var (
	planSig  = core.CachePlan{Affinity: "signature", AffinitySplit: 1}
	planLong = core.CachePlan{TTL: core.CacheTTLLong, Breakpoints: []string{"system"}, AffinitySplit: 1}
)

func TestPlannerChooses(t *testing.T) {
	f := planSetup(t)
	choice := planPassing(planSig)
	f.search.answer("support.reply/a", choice)
	n := &planTestNotifier{name: "server"}
	f.round(t, n)

	for _, key := range []string{"support.reply/a", "support.reply/b", "support.long/default"} {
		if got := f.search.count(key); got != 1 {
			t.Errorf("%s searched %d times, want 1", key, got)
		}
	}
	if w := f.search.windows["support.reply/a"]; !w[0].Equal(planT0.Add(-7*24*time.Hour)) || !w[1].Equal(planT0) {
		t.Errorf("window %v, want the 7 days before now", w)
	}
	rows := f.history(t, "support.reply", "a")
	if len(rows) != 1 {
		t.Fatalf("variant a: %d rows, want 1", len(rows))
	}
	got := rows[0]
	if !got.Active || !reflect.DeepEqual(got.Plan, planSig) || got.ExpectedReadShare != 0.7 || got.SavingUSDDay != 1 ||
		!reflect.DeepEqual(got.Levers, choice.Levers) || !got.CreatedAt.Equal(planT0) ||
		got.Reason != "saves $1.00 a day (25% of input cost) on 120 calls over the last 7 days" {
		t.Errorf("plan %+v", got)
	}
	if b, l := f.history(t, "support.reply", "b"), f.history(t, "support.long", "default"); len(b) != 0 || len(l) != 0 {
		t.Errorf("variants without calls got plans: %+v %+v", b, l)
	}
	events, notifiers := f.alerts.all()
	if len(events) != 1 {
		t.Fatalf("events %+v, want 1", events)
	}
	ev := events[0]
	if ev.Project != "demo" || ev.Type != core.AlertPlanChanged || ev.Operation != "support.reply" || ev.Variant != "a" ||
		!ev.CreatedAt.Equal(planT0) || notifiers[0] != core.Notifier(n) {
		t.Errorf("event %+v, notifier %v", ev, notifiers[0])
	}
	if body, want := planBody(t, ev), map[string]any{"old_plan_id": 0.0, "new_plan_id": float64(got.ID), "expected_read_share": 0.7}; !reflect.DeepEqual(body, want) {
		t.Errorf("body %v, want %v", body, want)
	}

	// The same answer an hour later changes nothing. An operation that holds calls gets warm first.
	f.clock.set(planT0.Add(time.Hour))
	long := f.reg.op("support.long")
	long.Settings.Cache = &core.CachePolicy{HoldMS: 2000}
	f.reg.setOp("support.long", long)
	f.search.answer("support.long/default", planPassing(planLong))
	f.round(t, n)
	if rows := f.history(t, "support.reply", "a"); len(rows) != 1 || rows[0].ID != got.ID || !rows[0].Active {
		t.Errorf("variant a after the same answer: %+v", rows)
	}
	lp := f.active(t, "support.long", "default")
	if lp == nil || !lp.Plan.WarmFirst || lp.Plan.TTL != core.CacheTTLLong {
		t.Fatalf("support.long's plan %+v, want ttl long with warm first", lp)
	}
	if events, _ := f.alerts.all(); len(events) != 2 || events[1].Operation != "support.long" {
		t.Errorf("events %+v, want a second for support.long", events)
	}
}

func TestPlannerBar(t *testing.T) {
	f := planSetup(t)
	with := func(usd, baseline float64) planChoice {
		c := planPassing(planSig)
		c.USDDay, c.BaselineUSDDay = usd, baseline
		return c
	}
	f.search.answer("support.reply/a", with(3.85, 4.00))      // 3.75%: under 5%
	f.search.answer("support.reply/b", with(0.45, 0.50))      // 10%, but $0.05 a day
	f.search.answer("support.long/default", with(1.90, 2.00)) // 5% and $0.10 a day: in force
	f.round(t, nil)
	if a, b := f.history(t, "support.reply", "a"), f.history(t, "support.reply", "b"); len(a) != 0 || len(b) != 0 {
		t.Errorf("plans under the bar were put in force: %+v %+v", a, b)
	}
	old := f.active(t, "support.long", "default")
	if old == nil || math.Abs(old.SavingUSDDay-0.10) > 1e-9 {
		t.Fatalf("support.long: %+v, want a plan saving $0.10 a day", old)
	}

	// A better plan that passes the bar replaces the one in force.
	f.clock.set(planT0.Add(time.Hour))
	f.search.answer("support.long/default", planPassing(planLong))
	f.round(t, nil)
	rows := f.history(t, "support.long", "default")
	if len(rows) != 2 || !rows[0].Active || rows[0].Plan.TTL != core.CacheTTLLong || rows[1].ID != old.ID ||
		rows[1].Active || rows[1].EndReason != "replaced" || rows[1].EndedAt == nil || !rows[1].EndedAt.Equal(planT0.Add(time.Hour)) {
		t.Fatalf("support.long's history %+v", rows)
	}
	events, _ := f.alerts.all()
	if len(events) != 2 {
		t.Fatalf("events %+v, want 2", events)
	}
	if body := planBody(t, events[1]); body["old_plan_id"] != float64(old.ID) || body["new_plan_id"] != float64(rows[0].ID) {
		t.Errorf("replacing event's body %v, want old %d and new %d", body, old.ID, rows[0].ID)
	}
}

func TestPlannerSkips(t *testing.T) {
	t.Run("nothing to do", func(t *testing.T) {
		f := planSetup(t)
		f.reg.setOp("support.secret", core.OperationSpec{Group: "support", Type: core.TypeChat, Sensitive: true,
			Settings: core.Settings{Model: "small-1", Cache: &core.CachePolicy{Plan: core.CachePlanAuto}}})
		f.reg.setOp("support.embed", core.OperationSpec{Group: "support", Type: core.TypeEmbedding, Settings: core.Settings{Model: "small-1"}})
		long := f.reg.op("support.long")
		long.Settings.Cache = &core.CachePolicy{Plan: core.CachePlanOff}
		f.reg.setOp("support.long", long)

		before := planT0.Add(-time.Hour)
		inForce := core.CachePlan{TTL: core.CacheTTLShort, Affinity: "signature", AffinitySplit: 1, WarmFirst: true}
		b := f.activate(t, "support.reply", "b", inForce, before, "replaced")
		l := f.activate(t, "support.long", "default", planSig, before, "replaced")
		s := f.activate(t, "support.secret", "default", planSig, before, "replaced")

		few := planPassing(planSig)
		few.Calls = 49
		f.search.answer("support.reply/a", few)
		f.search.answer("support.reply/b", planPassing(planSig)) // the plan in force, warm first aside
		f.search.answer("support.long/default", planPassing(planLong))
		f.search.answer("support.secret/default", planPassing(planLong))
		f.round(t, nil)

		if rows := f.history(t, "support.reply", "a"); len(rows) != 0 {
			t.Errorf("49 calls: %+v, want no plan", rows)
		}
		if rows := f.history(t, "support.reply", "b"); len(rows) != 1 || rows[0].ID != b || !rows[0].Active {
			t.Errorf("the same plan: %+v, want %d still in force alone", rows, b)
		}
		for _, c := range []struct {
			op string
			id int64
		}{{"support.long", l}, {"support.secret", s}} {
			rows := f.history(t, c.op, "default")
			if len(rows) != 1 || rows[0].ID != c.id || rows[0].Active || rows[0].EndReason != "off" ||
				rows[0].EndedAt == nil || !rows[0].EndedAt.Equal(planT0) {
				t.Errorf("%s: %+v, want %d ended off now", c.op, rows, c.id)
			}
			if n := f.search.count(c.op + "/default"); n != 0 {
				t.Errorf("%s searched %d times, want 0", c.op, n)
			}
		}
		if n := f.search.count("support.embed/default"); n != 0 {
			t.Errorf("a non-chat operation searched %d times", n)
		}
		if events, _ := f.alerts.all(); len(events) != 0 {
			t.Errorf("events %+v, want none", events)
		}
		if w := f.warns(t); len(w) != 0 {
			t.Errorf("warnings %v, want none", w)
		}
	})

	t.Run("one variant fails", func(t *testing.T) {
		f := planSetup(t)
		f.search.errs["support.reply/a"] = errors.New("boom")
		f.search.answer("support.long/default", planPassing(planLong))
		f.round(t, nil)
		if p := f.active(t, "support.long", "default"); p == nil || p.Plan.TTL != core.CacheTTLLong {
			t.Errorf("support.long after a's failure: %+v, want its plan", p)
		}
		w := f.warns(t)
		if len(w) != 1 || w[0]["project"] != "demo" || w[0]["operation"] != "support.reply" || w[0]["variant"] != "a" || w[0]["err"] != "boom" {
			t.Errorf("warnings %v, want one for support.reply a", w)
		}
	})

	t.Run("operations that set no model", func(t *testing.T) {
		f := planSetup(t)
		f.reg.snap.Models["embed-1"] = core.ModelSpec{Types: []core.OperationType{core.TypeEmbedding},
			Route: []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "embed-1"}}}}}
		// Each call of these names its model: none has a model to plan for, and none is a fault.
		f.reg.setOp("support.pick", core.OperationSpec{Group: "support", Type: core.TypeChat})
		f.reg.setOp("support.ab", core.OperationSpec{Group: "support", Type: core.TypeChat,
			Variants: []core.Variant{{Name: "x", Weight: 50}, {Name: "y", Weight: 50}}})
		f.reg.setOp("triage", core.OperationSpec{Group: core.UnsortedGroup})
		// These name a model that cannot serve them: faults, each a warning.
		f.reg.setOp("support.gone", core.OperationSpec{Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: "gone-1"}})
		f.reg.setOp("support.mixed", core.OperationSpec{Group: "support", Type: core.TypeChat, Variants: []core.Variant{
			{Name: "x", Weight: 50, Settings: core.Settings{Model: "small-1"}},
			{Name: "y", Weight: 50, Settings: core.Settings{Model: "embed-1"}}}})
		f.search.answer("support.long/default", planPassing(planLong))
		f.round(t, nil)

		w := f.warns(t)
		got := map[string]bool{}
		for _, l := range w {
			got[fmt.Sprint(l["operation"], "/", l["variant"])] = l["msg"] == "cache plans: variant skipped"
		}
		if len(w) != 2 || !got["support.gone/default"] || !got["support.mixed/y"] {
			t.Errorf("warnings %v, want one each for support.gone and support.mixed y", w)
		}
		var skipped []string
		for _, l := range f.lines(t, "DEBUG") {
			if l["msg"] == "cache plans: variant skipped, its operation sets no model" {
				skipped = append(skipped, fmt.Sprint(l["operation"], "/", l["variant"]))
			}
		}
		slices.Sort(skipped)
		if want := []string{"support.ab/x", "support.ab/y", "support.pick/default", "triage/default"}; !slices.Equal(skipped, want) {
			t.Errorf("Debug skips %v, want %v", skipped, want)
		}
		var summary []map[string]any
		for _, l := range f.lines(t, "INFO") {
			if strings.HasPrefix(fmt.Sprint(l["msg"]), "cache plans: variants skipped because their operation sets no model") {
				summary = append(summary, l)
			}
		}
		if len(summary) != 1 || summary[0]["variants"] != float64(4) {
			t.Errorf("Info summaries %v, want one of 4 variants", summary)
		}
		for _, key := range []string{"support.pick/default", "support.ab/x", "support.ab/y", "triage/default"} {
			if n := f.search.count(key); n != 0 {
				t.Errorf("%s searched %d times, want 0", key, n)
			}
		}
		if p := f.active(t, "support.long", "default"); p == nil || p.Plan.TTL != core.CacheTTLLong {
			t.Errorf("support.long: %+v, want its plan", p)
		}
	})

	t.Run("a plan in force when its operation stops setting a model", func(t *testing.T) {
		f := planSetup(t)
		// Plans in force for support.long (no variants) and support.reply a; variant b has none.
		long := f.activate(t, "support.long", "default", planLong, planT0.Add(-2*time.Hour), "replaced")
		replyA := f.activate(t, "support.reply", "a", planLong, planT0.Add(-2*time.Hour), "replaced")
		chain := Chain{Fingerprint: NoFingerprint{}, Source: NewPlanCache(f.st, nil), Apply: NewApplier(applyTestMAC),
			Hold: NoHold{}, Record: NoRecord{}}
		// apply runs a call of operation's variant that names small-1 itself, as its callers do once the
		// operation sets no model, and answers the plan the chain applied and the hints it set.
		apply := func(operation, variant string) (int64, []string) {
			t.Helper()
			if err := chain.Source.(*PlanCache).Load(context.Background()); err != nil {
				t.Fatal(err)
			}
			snap, _ := f.reg.Snapshot("demo")
			rs, err := modelcat.ResolveFrom(snap, core.ResolveInput{Project: "demo", Operation: operation,
				Type: core.TypeChat, Variant: variant, RequestedModel: "small-1"})
			if err != nil {
				t.Fatal(err)
			}
			req := applyTestRequest()
			id, _ := chain.Plan(context.Background(), core.PlanInput{CallID: "call-1", Project: "demo", Resolved: rs}, req, &core.RouteHints{})
			return id, applyHints(req)
		}
		if id, hints := apply("support.long", "default"); id != long || len(hints) == 0 {
			t.Fatalf("support.long before: plan %d, hints %v; want plan %d with its hints", id, hints, long)
		}

		// The operator removes the model: each call now names its own.
		op := f.reg.op("support.long")
		op.Settings.Model = ""
		f.reg.setOp("support.long", op)
		op = f.reg.op("support.reply")
		op.Settings.Model = ""
		f.reg.setOp("support.reply", op)
		for i := range 3 {
			f.clock.set(planT0.Add(time.Duration(i) * time.Hour))
			f.round(t, nil)
		}

		for _, v := range []struct {
			operation, variant string
			id                 int64
		}{{"support.long", "default", long}, {"support.reply", "a", replyA}} {
			rows := f.history(t, v.operation, v.variant)
			if len(rows) == 0 || rows[0].ID != v.id || rows[0].Active || rows[0].EndReason != "no_model" ||
				rows[0].EndedAt == nil || !rows[0].EndedAt.Equal(planT0) {
				t.Errorf("%s %s: %+v, want plan %d ended no_model at %s", v.operation, v.variant, rows, v.id, planT0)
			}
			if id, hints := apply(v.operation, v.variant); id != 0 || len(hints) != 0 {
				t.Errorf("%s %s after: plan %d, hints %v; want no plan", v.operation, v.variant, id, hints)
			}
		}
		warned := map[string]int{}
		for _, l := range f.warns(t) {
			if l["msg"] != "cache plan ended, its operation sets no model" || l["reason"] != "no_model" {
				t.Errorf("warning %v, want only the plans that ended", l)
			}
			warned[fmt.Sprint(l["operation"], "/", l["variant"], "/", l["plan"])]++
		}
		want := map[string]int{fmt.Sprint("support.long/default/", long): 1, fmt.Sprint("support.reply/a/", replyA): 1}
		if !reflect.DeepEqual(warned, want) {
			t.Errorf("warnings %v, want one for each plan that ended, once", warned)
		}
		// Every round still skips the three variants quietly: Debug lines and one Info count each round.
		var counts []any
		for _, l := range f.lines(t, "INFO") {
			if strings.HasPrefix(fmt.Sprint(l["msg"]), "cache plans: variants skipped because their operation sets no model") {
				counts = append(counts, l["variants"])
			}
		}
		if !reflect.DeepEqual(counts, []any{float64(3), float64(3), float64(3)}) {
			t.Errorf("Info counts %v, want 3 in each of 3 rounds", counts)
		}
		if f.search.count("support.long/default")+f.search.count("support.reply/a")+f.search.count("support.reply/b") != 0 {
			t.Error("a variant whose operation sets no model was searched")
		}
	})

	t.Run("an alert that fails", func(t *testing.T) {
		f := planSetup(t)
		f.alerts.err = errors.New("no channel")
		f.search.answer("support.long/default", planPassing(planLong))
		f.round(t, nil)
		if p := f.active(t, "support.long", "default"); p == nil {
			t.Error("the plan was not kept when its alert failed")
		}
		if w := f.warns(t); len(w) != 1 || w[0]["type"] != string(core.AlertPlanChanged) {
			t.Errorf("warnings %v, want one for the alert", w)
		}
	})
}

// planRevertSetup is P1 in force from 10 days ago to 30 hours ago, with 300 calls of variant a reading 60%, and
// P2 in force since p2Age ago, with p2Calls calls reading p2Share. Rows of variant b, response-cache hits and
// errors under P2 read nothing and must not count.
func planRevertSetup(t *testing.T, p2Age time.Duration, p2Calls int, p2Share float64) (f *planFixture, p1, p2 int64) {
	t.Helper()
	f = planSetup(t)
	p1Start, p2Start := planT0.Add(-10*24*time.Hour), planT0.Add(-p2Age)
	p1 = f.activate(t, "support.reply", "a", planLong, p1Start, "replaced")
	p2 = f.activate(t, "support.reply", "a", planSig, p2Start, "replaced")
	planCalls(t, f.st, 300, "a", p1, 0.6, p1Start, p2Start)
	planCalls(t, f.st, p2Calls, "a", p2, p2Share, p2Start, planT0.Add(-time.Minute))
	planCalls(t, f.st, 100, "b", p2, 0, p2Start, planT0)
	planRows(t, f.st, 100, func(i int, r *core.CallRow) {
		r.CachePlanID, r.StartedAt, r.Usage = p2, p2Start.Add(time.Duration(i)*time.Minute), core.Usage{InputTokens: 100}
		if i%2 == 0 {
			r.Vendor = "" // a response-cache hit
		} else {
			r.Status, r.ErrorKind = "error", core.ErrServer
		}
	})
	return f, p1, p2
}

func TestPlannerReverts(t *testing.T) {
	f, p1, p2 := planRevertSetup(t, 30*time.Hour, 250, 0.5)
	f.round(t, nil)
	if n := f.search.count("support.reply/a"); n != 0 {
		t.Errorf("searched %d times after a revert, want 0", n)
	}
	rows := f.history(t, "support.reply", "a")
	if len(rows) != 3 {
		t.Fatalf("history %+v, want 3 rows", rows)
	}
	p3 := rows[0]
	if !p3.Active || p3.ID <= p2 || !reflect.DeepEqual(p3.Plan, planLong) || !p3.CreatedAt.Equal(planT0) ||
		!strings.Contains(p3.Reason, "60%") || !strings.Contains(p3.Reason, "50%") || !strings.Contains(p3.Reason, fmt.Sprint(p2)) {
		t.Errorf("restored plan %+v, want P1's plan as a new active row naming both shares", p3)
	}
	if r := rows[1]; r.ID != p2 || r.Active || r.EndReason != "reverted" || r.EndedAt == nil || !r.EndedAt.Equal(planT0) {
		t.Errorf("P2 %+v, want ended reverted now", r)
	}
	if r := rows[2]; r.ID != p1 || r.EndReason != "replaced" {
		t.Errorf("P1 %+v, want untouched", r)
	}
	events, _ := f.alerts.all()
	if len(events) != 1 || events[0].Type != core.AlertPlanReverted || events[0].Operation != "support.reply" || events[0].Variant != "a" {
		t.Fatalf("events %+v, want one cache.plan_reverted", events)
	}
	want := map[string]any{"old_plan_id": float64(p2), "new_plan_id": float64(p3.ID), "achieved_read": 0.5, "before_read": 0.6}
	if body := planBody(t, events[0]); !reflect.DeepEqual(body, want) {
		t.Errorf("body %v, want %v", body, want)
	}

	for _, tc := range []struct {
		name    string
		age     time.Duration
		calls   int
		share   float64
		comment string
	}{
		{"share 0.56", 30 * time.Hour, 250, 0.56, "0.04 below"},
		{"20 hours", 20 * time.Hour, 250, 0.5, "not 24 hours yet"},
		{"150 calls", 30 * time.Hour, 150, 0.5, "not 200 calls yet"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, _, p2 := planRevertSetup(t, tc.age, tc.calls, tc.share)
			f.round(t, nil)
			if p := f.active(t, "support.reply", "a"); p == nil || p.ID != p2 {
				t.Errorf("%s: active %+v, want P2 (%d) in force", tc.comment, p, p2)
			}
			if events, _ := f.alerts.all(); len(events) != 0 {
				t.Errorf("%s: events %+v", tc.comment, events)
			}
			if n := f.search.count("support.reply/a"); n != 1 {
				t.Errorf("%s: searched %d times, want 1", tc.comment, n)
			}
		})
	}

	t.Run("first plan", func(t *testing.T) {
		f := planSetup(t)
		start := planT0.Add(-30 * time.Hour)
		p := f.activate(t, "support.reply", "a", planSig, start, "replaced")
		planCalls(t, f.st, 100, "a", 0, 0.6, start.Add(-7*24*time.Hour), start)
		planCalls(t, f.st, 250, "a", p, 0.5, start, planT0)
		f.round(t, nil)
		rows := f.history(t, "support.reply", "a")
		if len(rows) != 1 || rows[0].Active || rows[0].EndReason != "reverted" {
			t.Fatalf("history %+v, want the first plan ended reverted and no active row", rows)
		}
		events, _ := f.alerts.all()
		if len(events) != 1 {
			t.Fatalf("events %+v", events)
		}
		want := map[string]any{"old_plan_id": float64(p), "new_plan_id": 0.0, "achieved_read": 0.5, "before_read": 0.6}
		if body := planBody(t, events[0]); !reflect.DeepEqual(body, want) {
			t.Errorf("body %v, want %v", body, want)
		}
	})

	// P1 was a first plan, reverted to no plan 12 days ago. P2, put in force 30 hours ago, is compared with the
	// calls under no plan just before it (0.6), not with P1 (0.3), which it beats.
	t.Run("after a first plan was reverted", func(t *testing.T) {
		f := planSetup(t)
		p1Start, p1End, p2Start := planT0.Add(-20*24*time.Hour), planT0.Add(-12*24*time.Hour), planT0.Add(-30*time.Hour)
		p1 := f.activate(t, "support.reply", "a", planLong, p1Start, "replaced")
		if err := f.st.EndCachePlan(context.Background(), "demo", "support.reply", "a", "reverted", p1End); err != nil {
			t.Fatal(err)
		}
		p2 := f.activate(t, "support.reply", "a", planSig, p2Start, "replaced")
		planCalls(t, f.st, 100, "a", p1, 0.3, p1Start, p1End)
		planCalls(t, f.st, 100, "a", 0, 0.6, p2Start.Add(-7*24*time.Hour), p2Start)
		planCalls(t, f.st, 250, "a", p2, 0.35, p2Start, planT0)
		f.round(t, nil)
		rows := f.history(t, "support.reply", "a")
		if len(rows) != 2 || rows[0].ID != p2 || rows[0].Active || rows[0].EndReason != "reverted" || rows[1].ID != p1 {
			t.Fatalf("history %+v, want P2 ended reverted, P1 untouched and no active row", rows)
		}
		events, _ := f.alerts.all()
		if len(events) != 1 || events[0].Type != core.AlertPlanReverted {
			t.Fatalf("events %+v, want one cache.plan_reverted", events)
		}
		want := map[string]any{"old_plan_id": float64(p2), "new_plan_id": 0.0, "achieved_read": 0.35, "before_read": 0.6}
		if body := planBody(t, events[0]); !reflect.DeepEqual(body, want) {
			t.Errorf("body %v, want %v", body, want)
		}
	})

	// P1 ended off 20 days ago; P2 reads as much as the calls under no plan just before it. P1, which someone
	// turned off, is not the plan before P2 and is not restored.
	t.Run("after an off gap", func(t *testing.T) {
		f := planSetup(t)
		p1Start, p1End, p2Start := planT0.Add(-30*24*time.Hour), planT0.Add(-20*24*time.Hour), planT0.Add(-30*time.Hour)
		p1 := f.activate(t, "support.reply", "a", planLong, p1Start, "replaced")
		if err := f.st.EndCachePlan(context.Background(), "demo", "support.reply", "a", "off", p1End); err != nil {
			t.Fatal(err)
		}
		p2 := f.activate(t, "support.reply", "a", planSig, p2Start, "replaced")
		planCalls(t, f.st, 100, "a", p1, 0.6, p1Start, p1End)
		planCalls(t, f.st, 100, "a", 0, 0.5, p2Start.Add(-7*24*time.Hour), p2Start)
		planCalls(t, f.st, 250, "a", p2, 0.5, p2Start, planT0)
		f.round(t, nil)
		rows := f.history(t, "support.reply", "a")
		if len(rows) != 2 || rows[0].ID != p2 || !rows[0].Active || rows[1].ID != p1 || rows[1].EndReason != "off" {
			t.Fatalf("history %+v, want P2 still in force and P1 still off", rows)
		}
		if events, _ := f.alerts.all(); len(events) != 0 {
			t.Errorf("events %+v, want none", events)
		}
	})

	// P3 restored P1 30 hours ago and ended P2 reverted. P3 reads less than P2 did, but P2 is the plan P3 undid:
	// it is not restored in turn.
	t.Run("a restored plan does not flip back", func(t *testing.T) {
		f := planSetup(t)
		p1Start, p2Start, p3Start := planT0.Add(-10*24*time.Hour), planT0.Add(-4*24*time.Hour), planT0.Add(-30*time.Hour)
		p1 := f.activate(t, "support.reply", "a", planLong, p1Start, "replaced")
		p2 := f.activate(t, "support.reply", "a", planSig, p2Start, "replaced")
		p3 := f.activate(t, "support.reply", "a", planLong, p3Start, "reverted")
		planCalls(t, f.st, 100, "a", p1, 0.6, p1Start, p2Start)
		planCalls(t, f.st, 100, "a", p2, 0.6, p2Start, p3Start)
		planCalls(t, f.st, 250, "a", p3, 0.4, p3Start, planT0)
		f.round(t, nil)
		rows := f.history(t, "support.reply", "a")
		if len(rows) != 3 || rows[0].ID != p3 || !rows[0].Active || rows[1].ID != p2 || rows[1].EndReason != "reverted" {
			t.Fatalf("history %+v, want P3 still in force", rows)
		}
		if events, _ := f.alerts.all(); len(events) != 0 {
			t.Errorf("events %+v, want none", events)
		}
	})
}

func TestPlannerQuiet(t *testing.T) {
	f := planSetup(t)
	revertedAt := planT0
	p1 := f.activate(t, "support.reply", "a", planLong, revertedAt.Add(-10*24*time.Hour), "replaced")
	f.activate(t, "support.reply", "a", planSig, revertedAt.Add(-2*24*time.Hour), "replaced")
	f.activate(t, "support.reply", "a", planLong, revertedAt, "reverted") // P1 restored: P2 ended reverted
	f.search.answer("support.reply/a", planPassing(planSig))

	f.clock.set(revertedAt.Add(3 * 24 * time.Hour))
	f.round(t, nil)
	if n := f.search.count("support.reply/a"); n != 0 {
		t.Errorf("3 days after a revert: searched %d times, want 0", n)
	}
	if n := f.search.count("support.reply/b"); n != 1 {
		t.Errorf("variant b searched %d times, want 1", n)
	}
	got, err := f.pl.Compute(context.Background(), "demo", "support.reply", "a")
	if err != nil {
		t.Fatal(err)
	}
	if n := f.search.count("support.reply/a"); n != 1 || len(got) != 1 || got[0].Variant != "a" || !reflect.DeepEqual(got[0].Plan, planSig) {
		t.Fatalf("compute within the quiet days: searched %d, plans %+v; want the plan in force", n, got)
	}
	if p1 == got[0].ID {
		t.Fatal("compute answered the old plan")
	}

	f.clock.set(revertedAt.Add(8 * 24 * time.Hour))
	f.search.answer("support.reply/a", planPassing(planLong))
	f.round(t, nil)
	if n := f.search.count("support.reply/a"); n != 2 {
		t.Errorf("8 days after a revert: searched %d times, want 2", n)
	}
	if p := f.active(t, "support.reply", "a"); p == nil || p.Plan.TTL != core.CacheTTLLong {
		t.Errorf("8 days after: %+v, want the new plan", p)
	}
}

func TestPlannerTimeout(t *testing.T) {
	f := planSetup(t)
	f.pl.timeout = 50 * time.Millisecond
	a := f.activate(t, "support.reply", "a", planLong, planT0.Add(-time.Hour), "replaced")
	f.search.wait["support.reply/a"] = true
	f.search.answer("support.reply/b", planPassing(planSig))
	f.search.answer("support.long/default", planPassing(planSig))
	start := time.Now()
	if err := f.pl.Round(context.Background(), nil); err != nil {
		t.Fatalf("round: %v, want nil", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("round took %v", d)
	}
	if p := f.active(t, "support.reply", "a"); p == nil || p.ID != a {
		t.Errorf("variant a: %+v, want its plan %d kept", p, a)
	}
	if f.active(t, "support.reply", "b") == nil || f.active(t, "support.long", "default") == nil {
		t.Error("the other variants were not planned")
	}
	if w := f.warns(t); len(w) != 1 || w[0]["variant"] != "a" {
		t.Errorf("warnings %v, want one for variant a", w)
	}

	// A search that comes back as the deadline passes still puts its plan in force and raises its event: the
	// write and the alert do not run on the step's ended context.
	f.search.wait["support.reply/a"] = false
	f.search.late["support.reply/a"] = true
	f.search.answer("support.reply/a", planPassing(planSig))
	f.round(t, nil)
	if p := f.active(t, "support.reply", "a"); p == nil || p.ID == a || !reflect.DeepEqual(p.Plan, planSig) {
		t.Errorf("variant a after a late search: %+v, want the new plan in force", p)
	}
	if events, _ := f.alerts.all(); len(events) != 3 || events[2].Variant != "a" || events[2].Type != core.AlertPlanChanged {
		t.Errorf("events %+v, want a third, for variant a", events)
	}

	// A round whose own context ends returns its error.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := f.pl.Round(ctx, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("a cancelled round: %v, want context.Canceled", err)
	}
}

func TestPlannerJob(t *testing.T) {
	f := planSetup(t)
	j := f.pl.Job()
	if j.Name != "cache.plans" || j.Every != time.Hour || j.PerProcess || j.Run == nil || j.Drain != nil {
		t.Fatalf("job %+v", j)
	}
	n := &planTestNotifier{name: "bound"}
	a := api.New(api.Parts{Notifier: n})
	f.search.answer("support.long/default", planPassing(planLong))
	if err := j.Run(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	if _, notifiers := f.alerts.all(); len(notifiers) != 1 || notifiers[0] != core.Notifier(n) {
		t.Errorf("notifiers %v, want the API's", notifiers)
	}
}

func TestPlannerServices(t *testing.T) {
	f := planSetup(t)
	ctx := context.Background()
	f.search.answer("support.reply/a", planPassing(planSig))
	f.search.answer("support.reply/b", planPassing(planLong))
	got, err := f.pl.Compute(ctx, "demo", "support.reply", "")
	if err != nil {
		t.Fatal(err)
	}
	variants := map[string]bool{}
	for _, r := range got {
		variants[r.Variant] = r.Active && r.Operation == "support.reply"
	}
	if len(got) != 2 || !variants["a"] || !variants["b"] || f.search.count("support.reply/a") != 1 ||
		f.search.count("support.reply/b") != 1 || f.search.count("support.long/default") != 0 {
		t.Fatalf("compute every variant: %+v, searches %v", got, f.search.calls)
	}
	got, err = f.pl.Compute(ctx, "demo", "support.reply", "b")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Variant != "b" || f.search.count("support.reply/a") != 1 || f.search.count("support.reply/b") != 2 {
		t.Fatalf("compute variant b: %+v, searches %v", got, f.search.calls)
	}
	if _, err := f.pl.Compute(ctx, "demo", "support.nope", ""); !errors.Is(err, core.ErrNotFound) || err.Error() != "operation support.nope not found" {
		t.Errorf("unknown operation: %v, want ErrNotFound", err)
	}
	if _, err := f.pl.Compute(ctx, "demo", "Support Reply!", ""); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("a name that is not valid: %v, want ErrInvalid", err)
	}
	if _, err := f.pl.Compute(ctx, "demo", "support.reply", "c"); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("an unknown variant: %v, want ErrNotFound", err)
	}

	// Before Bind, events carry no notifier; after it, the API's.
	events, notifiers := f.alerts.all()
	if len(events) != 2 || notifiers[0] != nil || notifiers[1] != nil {
		t.Fatalf("events %+v, notifiers %v; want 2 with none", events, notifiers)
	}
	n := &planTestNotifier{name: "bound"}
	f.pl.Bind(api.New(api.Parts{Notifier: n}))
	f.search.answer("support.long/default", planPassing(planLong))
	if got, err := f.pl.Compute(ctx, "demo", "support.long", ""); err != nil || len(got) != 1 || got[0].Variant != "default" {
		t.Fatalf("compute support.long: %+v %v", got, err)
	}
	if _, notifiers := f.alerts.all(); len(notifiers) != 3 || notifiers[2] != core.Notifier(n) {
		t.Errorf("notifiers %v, want the bound API's last", notifiers)
	}

	all, err := f.pl.Active(ctx, "demo", "")
	if err != nil || len(all) != 3 {
		t.Errorf("active: %+v %v, want 3", all, err)
	}
	long, err := f.pl.Active(ctx, "demo", "support.long")
	if err != nil || len(long) != 1 || long[0].Operation != "support.long" {
		t.Errorf("active support.long: %+v %v", long, err)
	}
	none, err := f.pl.Active(ctx, "other", "")
	if err != nil || none == nil || len(none) != 0 {
		t.Errorf("active of another project: %+v %v, want []", none, err)
	}

	f.clock.set(planT0.Add(time.Hour))
	f.search.answer("support.reply/a", planPassing(planLong))
	if _, err := f.pl.Compute(ctx, "demo", "support.reply", "a"); err != nil {
		t.Fatal(err)
	}
	hist, err := f.pl.History(ctx, "demo", "support.reply", "a")
	if err != nil || len(hist) != 2 || !hist[0].Active || hist[0].Plan.TTL != core.CacheTTLLong || hist[1].EndReason != "replaced" {
		t.Errorf("history of a: %+v %v", hist, err)
	}
	empty, err := f.pl.History(ctx, "demo", "support.long", "x")
	if err != nil || empty == nil || len(empty) != 0 {
		t.Errorf("empty history: %+v %v, want []", empty, err)
	}
}

// Active lists a plan in force however many rows of the project came after it.
func TestPlannerActivePastManyRows(t *testing.T) {
	f := planSetup(t)
	ctx := context.Background()
	id := f.activate(t, "support.long", "default", planLong, planT0.Add(-time.Hour), "replaced")
	if _, err := f.st.Pool().Exec(ctx, `INSERT INTO cache_plans (project, operation, variant, plan, expected_read_share,
			saving_usd_day, levers, reason, active, created_at, ended_at, end_reason)
		SELECT 'demo', 'support.reply', 'a', '{"affinity_split":1}', 0, 0, '[]', 'seeded', false,
			$1::timestamptz + i * interval '1 second', $1::timestamptz + (i + 1) * interval '1 second', 'replaced'
		FROM generate_series(1, 10001) AS i`, planT0); err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"", "support.long"} {
		rows, err := f.pl.Active(ctx, "demo", op)
		if err != nil || len(rows) != 1 || rows[0].ID != id {
			t.Errorf("active %q: %+v %v, want plan %d", op, rows, err, id)
		}
	}
}

// TestPlannerActiveUnderNewerEndedPlan: an operation renamed back over a plan that a planner on an old snapshot put
// in force under its old name keeps its own plan, and the stale plan ends as replaced (the store's rename). The
// stale plan is then the variant's newest row though it is not in force. The planner still reads the operation's
// own plan as the one in force: it keeps a plan it would choose again, and ends it when the operation sets no model
// or turns plans off.
func TestPlannerActiveUnderNewerEndedPlan(t *testing.T) {
	setup := func(t *testing.T) (*planFixture, int64) {
		t.Helper()
		f := planSetup(t)
		own := f.activate(t, "support.reply", "a", planSig, planT0.Add(-48*time.Hour), "replaced")
		if _, err := f.st.Pool().Exec(context.Background(), `INSERT INTO cache_plans (project, operation, variant, plan,
				expected_read_share, saving_usd_day, levers, reason, active, created_at, ended_at, end_reason)
			VALUES ('demo', 'support.reply', 'a', '{"ttl":"long","affinity_split":1}', 0.5, 1, '[]', 'stale', false, $1, $2, 'replaced')`,
			planT0.Add(-24*time.Hour), planT0.Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
		return f, own
	}
	ended := func(t *testing.T, f *planFixture, own int64, reason string) {
		t.Helper()
		if p := f.active(t, "support.reply", "a"); p != nil {
			t.Errorf("plan %d still in force, want it ended %s", p.ID, reason)
		}
		for _, r := range f.history(t, "support.reply", "a") {
			if r.ID == own && (r.EndReason != reason || r.EndedAt == nil || !r.EndedAt.Equal(planT0)) {
				t.Errorf("plan %d: %+v, want ended %s now", own, r, reason)
			}
		}
	}

	t.Run("the same plan", func(t *testing.T) {
		f, own := setup(t)
		f.search.answer("support.reply/a", planPassing(planSig))
		f.round(t, nil)
		if p := f.active(t, "support.reply", "a"); p == nil || p.ID != own {
			t.Errorf("in force %+v, want plan %d", p, own)
		}
		if rows := f.history(t, "support.reply", "a"); len(rows) != 2 {
			t.Errorf("history %+v, want the two rows it had", rows)
		}
		if events, _ := f.alerts.all(); len(events) != 0 {
			t.Errorf("events %+v, want none", events)
		}
	})

	t.Run("no model", func(t *testing.T) {
		f, own := setup(t)
		op := f.reg.op("support.reply")
		op.Settings.Model = ""
		f.reg.setOp("support.reply", op)
		f.round(t, nil)
		ended(t, f, own, "no_model")
	})

	t.Run("plans off", func(t *testing.T) {
		f, own := setup(t)
		op := f.reg.op("support.reply")
		op.Settings.Cache = &core.CachePolicy{Plan: core.CachePlanOff}
		f.reg.setOp("support.reply", op)
		f.round(t, nil)
		ended(t, f, own, "off")
	})
}

// planSearchLevers maps the real levers' choice: its calls, best plan, best and baseline costs and table.
func TestPlannerSearchLevers(t *testing.T) {
	ctx := context.Background()
	l, st, reg := leversNew()
	st.calls = leversCalls(600, 20, 30*time.Millisecond, "fake-a")
	leversFit(st, "fake-a", "small-1", 4, 1)
	pl := NewPlanner(st, reg, l, nil, &planClock{t: leversT0.Add(24 * time.Hour)}, nil)
	since, until := leversT0.Add(-time.Hour), leversT0.Add(24*time.Hour)
	got, err := pl.search(ctx, "demo", "support.reply", core.DefaultVariant, since, until)
	if err != nil {
		t.Fatal(err)
	}
	ch, err := l.Choose(ctx, "demo", "support.reply", core.DefaultVariant, since, until)
	if err != nil {
		t.Fatal(err)
	}
	want := core.CachePlan{TTL: core.CacheTTLShort, Affinity: "signature", AffinitySplit: 1}
	if got.Calls != 600 || got.Calls != ch.Calls || !reflect.DeepEqual(got.Plan, want) || ch.Best.Plan == nil ||
		!reflect.DeepEqual(got.Plan, *ch.Best.Plan) || !reflect.DeepEqual(got.Levers, ch.Levers) {
		t.Fatalf("choice %+v, want the levers' %+v", got, ch)
	}
	if got.ReadShare != ch.Best.ReadShare || got.USDDay != ch.Best.InputCostUSDDay ||
		got.BaselineUSDDay != ch.Baseline.InputCostUSDDay || !(got.USDDay < got.BaselineUSDDay) {
		t.Errorf("read %v, cost %v, baseline %v; want the best run's %v and %v and the baseline's %v",
			got.ReadShare, got.USDDay, got.BaselineUSDDay, ch.Best.ReadShare, ch.Best.InputCostUSDDay, ch.Baseline.InputCostUSDDay)
	}

	// No calls in the window: the zero plan.
	got, err = pl.search(ctx, "demo", "support.reply", core.DefaultVariant, since.Add(-48*time.Hour), since)
	if err != nil || got.Calls != 0 || !reflect.DeepEqual(got.Plan, core.CachePlan{}) {
		t.Errorf("no calls: %+v %v, want the zero plan", got, err)
	}
}

// Step 17 of the acceptance test: 50 calls 2 s apart, all the traffic of a 7-day window, span one day, not seven.
// Spread over seven days the saving of a long lifetime at the system part, $0.26, is under the $0.10 a day bar.
func TestPlannerShortHistory(t *testing.T) {
	f := planSetup(t)
	lv, st, _ := leversNew()
	f.pl.search = planSearchLevers(lv)
	// fake-b's calls of support.long, each 8,400 bytes (2,100 tokens), the first 8,000 the same system part.
	st.calls = leversCalls(50, 1, 2*time.Second, "fake-b")
	start := planT0.Add(-100 * time.Second)
	for i := range st.calls {
		pc := &st.calls[i]
		pc.Marks = sim.SyntheticMarks(8000, 400, 1, uint64(i)+1)
		pc.Signature = pc.Marks[slices.IndexFunc(pc.Marks, func(m core.Mark) bool { return m.PartEnd && m.Offset == 8000 })].Hash
		pc.PromptBytes, pc.Usage = 8400, core.Usage{InputTokens: 2100}
		pc.StartedAt = start.Add(time.Duration(i) * 2 * time.Second)
		pc.AttemptAt = pc.StartedAt
	}
	got, err := f.pl.Compute(context.Background(), "demo", "support.long", "")
	if err != nil {
		t.Fatal(err)
	}
	want := core.CachePlan{TTL: core.CacheTTLLong, Breakpoints: []string{"system"}, AffinitySplit: 1}
	if len(got) != 1 || !reflect.DeepEqual(got[0].Plan, want) || got[0].SavingUSDDay < planMinSavingUSD {
		t.Fatalf("plans %+v, want %+v saving at least $0.10 a day", got, want)
	}
}
