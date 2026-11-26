// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package budget

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// recRouter records what the budget wrapper hands it, and reports one attempt per entry of the route it
// got, in order, each with the mark arrive (nil for none), as an admitter would have set it.
type recRouter struct {
	calls  int
	got    *core.Resolved
	arrive *core.BudgetMark
}

func (rr *recRouter) Do(ctx context.Context, snap *core.Snapshot, r *core.Resolved, h core.RouteHints, send core.Send, onAttempt func(core.Attempt)) error {
	rr.calls++
	rr.got = r
	for i, tr := range r.Model.Route {
		for _, rv := range tr.Vendors {
			var m *core.BudgetMark
			if rr.arrive != nil {
				c := *rr.arrive
				m = &c
			}
			onAttempt(core.Attempt{Target: core.Target{Vendor: rv.Vendor, Tier: i}, Budget: m})
		}
	}
	return nil
}

// testResolved is a call of operation support.reply on small-1's route.
func (e *testEnv) resolved(t *testing.T) *core.Resolved {
	t.Helper()
	return &core.Resolved{Operation: "support.reply", Group: "support", Variant: "default", ModelName: "small-1", Model: e.snap(t).Models["small-1"]}
}

// do runs one call through the budget wrapper around inner and answers the attempts reported.
func (e *testEnv) do(t *testing.T, r *core.Resolved, inner *recRouter) ([]core.Attempt, error) {
	t.Helper()
	var atts []core.Attempt
	err := e.s.Router(inner).Do(context.Background(), e.snap(t), r, core.RouteHints{CallID: "c1"}, nil, func(a core.Attempt) { atts = append(atts, a) })
	return atts, err
}

func vendorsOf(route []core.Tier) [][]string {
	out := make([][]string, len(route))
	for i, tr := range route {
		out[i] = []string{}
		for _, rv := range tr.Vendors {
			out[i] = append(out[i], rv.Vendor)
		}
	}
	return out
}

func wantMarks(t *testing.T, atts []core.Attempt, action, budget string) {
	t.Helper()
	if len(atts) == 0 {
		t.Fatal("no attempt reported")
	}
	for _, a := range atts {
		if a.Budget == nil || a.Budget.Action != action || a.Budget.Budget != budget {
			t.Errorf("attempt on %s marked %+v, want %s by %s", a.Target.Vendor, a.Budget, action, budget)
		}
	}
}

func TestRerouted(t *testing.T) {
	e := newEnv(t, map[string]string{"a-cap": `{"match":{"vendor":["fake-a"]},"limit":3}`})
	e.spend(t, "a-cap", map[string]float64{"": 3})
	r, inner := e.resolved(t), &recRouter{}
	atts, err := e.do(t, r, inner)
	if err != nil || inner.calls != 1 {
		t.Fatalf("err %v, inner calls %d", err, inner.calls)
	}
	if got := vendorsOf(inner.got.Model.Route); !reflect.DeepEqual(got, [][]string{{}, {"fake-b"}}) {
		t.Fatalf("inner route %v, want [] [fake-b]", got)
	}
	if !reflect.DeepEqual(r.Model.Route, testRoute()) || inner.got == r {
		t.Fatalf("the original r changed: %+v", r.Model.Route)
	}
	wantMarks(t, atts, core.BudgetRerouted, "a-cap")
	if m := atts[0].Budget; m.Used != 1 || m.Remaining != 0 || m.ResetsAt == nil || !m.ResetsAt.Equal(time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("mark %+v, want used 1, remaining 0, resets on 1 April", m)
	}
	if alerts := e.alerts.Take(); len(alerts) != 0 {
		t.Errorf("a reroute fired %+v", alerts)
	}
}

func TestOver(t *testing.T) {
	e := newEnv(t, map[string]string{"op-soft": `{"match":{"operation":["support.reply"]},"limit":2}`})
	e.spend(t, "op-soft", map[string]float64{"": 2.5})
	for call := 1; call <= 2; call++ {
		r, inner := e.resolved(t), &recRouter{}
		atts, err := e.do(t, r, inner)
		if err != nil || inner.calls != 1 {
			t.Fatalf("call %d: err %v, inner calls %d", call, err, inner.calls)
		}
		if !reflect.DeepEqual(inner.got.Model.Route, testRoute()) {
			t.Fatalf("call %d: inner route %v, want it unchanged", call, vendorsOf(inner.got.Model.Route))
		}
		wantMarks(t, atts, core.BudgetOver, "op-soft")
		if m := atts[0].Budget; m.Used != 1.25 || m.Remaining != 0 {
			t.Errorf("mark %+v, want used 1.25", m)
		}
		alerts := e.alerts.Take()
		switch {
		case call == 1 && (len(alerts) != 1 || alerts[0].Kind != core.BudgetAlertOver || alerts[0].Budget != "op-soft" || alerts[0].Spent != 2.5 ||
			alerts[0].Limit != 2 || !alerts[0].WindowStart.Equal(time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)) || alerts[0].DefHash == ""):
			t.Errorf("call 1 fired %+v, want one over alert", alerts)
		case call == 2 && len(alerts) != 0:
			t.Errorf("call 2 fired %+v, want none", alerts)
		}
	}
}

func TestBlocked(t *testing.T) {
	e := newEnv(t, map[string]string{"op-cap": `{"match":{"operation":["support.reply"]},"limit":2,"hard":true}`})
	e.spend(t, "op-cap", map[string]float64{"": 2})
	inner := &recRouter{}
	atts, err := e.do(t, e.resolved(t), inner)
	if inner.calls != 0 {
		t.Fatalf("inner was called %d times", inner.calls)
	}
	if len(atts) != 1 {
		t.Fatalf("attempts %+v, want one", atts)
	}
	a := atts[0]
	wantRetry := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC).Sub(e.clock.Now())
	if a.Target.Vendor != "fake-a" || a.Target.Tier != 0 || a.Target.Adapter != "openai" || a.Err == nil || a.Err.Kind != core.ErrBudget ||
		a.Err.RetryAfter != wantRetry || a.Err.Message != "budget op-cap is spent" {
		t.Fatalf("attempt %+v err %+v, want fake-a tier 0 refused with kind budget, retry after %v", a.Target, a.Err, wantRetry)
	}
	wantMarks(t, atts, core.BudgetBlocked, "op-cap")
	var ve *core.VendorError
	if !errors.As(err, &ve) || ve != a.Err {
		t.Fatalf("returned %v, want the attempt's *core.VendorError", err)
	}
	if alerts := e.alerts.Take(); len(alerts) != 1 || alerts[0].Kind != core.BudgetAlertBlocked || alerts[0].Budget != "op-cap" {
		t.Errorf("alerts %+v, want one blocked", alerts)
	}

	// Split by tenant: the message names the bucket.
	e.setBudgets(t, map[string]string{"t-cap": `{"split_by":["tenant"],"limit":1,"hard":true}`})
	e.spend(t, "t-cap", map[string]float64{"tenant=": 1})
	if atts, err = e.do(t, e.resolved(t), &recRouter{}); err == nil || atts[0].Err.Message != "budget t-cap is spent for bucket tenant=" || atts[0].Budget.Bucket != "tenant=" {
		t.Fatalf("split block: %v %+v", err, atts)
	}
}

func TestHardDropKeepsOthers(t *testing.T) {
	e := newEnv(t, map[string]string{"a-hard": `{"match":{"vendor":["fake-a"]},"limit":1,"hard":true}`})
	e.spend(t, "a-hard", map[string]float64{"": 1})
	inner := &recRouter{}
	atts, err := e.do(t, e.resolved(t), inner)
	if err != nil || inner.calls != 1 {
		t.Fatalf("err %v, inner calls %d", err, inner.calls)
	}
	if got := vendorsOf(inner.got.Model.Route); !reflect.DeepEqual(got, [][]string{{}, {"fake-b"}}) {
		t.Fatalf("inner route %v, want [] [fake-b]", got)
	}
	wantMarks(t, atts, core.BudgetRerouted, "a-hard")
}

func TestObserveMarksNothing(t *testing.T) {
	e := newEnv(t, map[string]string{"watch": `{"match":{"operation":["support.reply"]},"limit":1,"mode":"observe"}`})
	e.spend(t, "watch", map[string]float64{"": 5})
	r, inner := e.resolved(t), &recRouter{}
	atts, err := e.do(t, r, inner)
	if err != nil || inner.calls != 1 || !reflect.DeepEqual(inner.got.Model.Route, testRoute()) {
		t.Fatalf("err %v, inner calls %d, route %v", err, inner.calls, vendorsOf(inner.got.Model.Route))
	}
	for _, a := range atts {
		if a.Budget != nil {
			t.Errorf("attempt marked %+v", a.Budget)
		}
	}
	if alerts := e.alerts.Take(); len(alerts) != 0 {
		t.Errorf("alerts %+v, want none", alerts)
	}
}

func TestMarkPrecedence(t *testing.T) {
	e := newEnv(t, map[string]string{"a-cap": `{"match":{"vendor":["fake-a"]},"limit":3}`})
	e.spend(t, "a-cap", map[string]float64{"": 3})
	atts, _ := e.do(t, e.resolved(t), &recRouter{arrive: &core.BudgetMark{Action: core.BudgetBlocked, Budget: "admitted"}})
	wantMarks(t, atts, core.BudgetBlocked, "admitted")

	// A switched call with nothing spent: switched replaces an arriving rerouted, and an arriving over keeps its own.
	e.spend(t, "a-cap", map[string]float64{})
	r := e.resolved(t)
	r.BudgetSwitch = &core.BudgetSwitch{From: "metered-1", To: "small-1", Budgets: []string{"a-cap"}}
	atts, _ = e.do(t, r, &recRouter{arrive: &core.BudgetMark{Action: core.BudgetRerouted, Budget: "admitted"}})
	wantMarks(t, atts, core.BudgetSwitched, "a-cap")
	atts, _ = e.do(t, r, &recRouter{arrive: &core.BudgetMark{Action: core.BudgetOver, Budget: "admitted"}})
	wantMarks(t, atts, core.BudgetOver, "admitted")
}

func TestSwitchedExempt(t *testing.T) {
	e := newEnv(t, map[string]string{"op-cap": `{"match":{"operation":["support.reply"]},"limit":2,"hard":true}`})
	e.spend(t, "op-cap", map[string]float64{"": 2})
	sw := &core.BudgetSwitch{From: "metered-1", To: "small-1", Budgets: []string{"op-cap"}}
	for call := 1; call <= 2; call++ {
		r, inner := e.resolved(t), &recRouter{}
		r.BudgetSwitch = sw
		atts, err := e.do(t, r, inner)
		if err != nil || inner.calls != 1 || !reflect.DeepEqual(inner.got.Model.Route, testRoute()) {
			t.Fatalf("call %d: err %v, inner calls %d", call, err, inner.calls)
		}
		wantMarks(t, atts, core.BudgetSwitched, "op-cap")
		if m := atts[0].Budget; m.Used != 1 || m.Remaining != 0 {
			t.Errorf("mark %+v, want used 1 from the state", m)
		}
		alerts := e.alerts.Take()
		if call == 1 && (len(alerts) != 1 || alerts[0].Kind != core.BudgetAlertSwitched || alerts[0].Budget != "op-cap" || alerts[0].Model != "small-1") {
			t.Errorf("call 1 fired %+v, want one switched alert with model small-1", alerts)
		}
		if call == 2 && len(alerts) != 0 {
			t.Errorf("call 2 fired %+v, want none", alerts)
		}
	}

	// A second spent hard budget the switch is not for blocks the call.
	e.setBudgets(t, map[string]string{
		"op-cap":   `{"match":{"operation":["support.reply"]},"limit":2,"hard":true}`,
		"op-cap-2": `{"match":{"operation":["support.reply"]},"limit":5,"hard":true}`,
	})
	e.spend(t, "op-cap-2", map[string]float64{"": 5})
	r, inner := e.resolved(t), &recRouter{}
	r.BudgetSwitch = sw
	atts, err := e.do(t, r, inner)
	if err == nil || inner.calls != 0 || len(atts) != 1 {
		t.Fatalf("err %v, inner calls %d, attempts %+v; want a block", err, inner.calls, atts)
	}
	wantMarks(t, atts, core.BudgetBlocked, "op-cap-2")
}

// TestExemptionEnds: a spent hard budget that exempts the call's model until T lets the call through
// unmarked by it and uncounted until T, marking it exempt when no budget acts on it; from T on it blocks.
func TestExemptionEnds(t *testing.T) {
	e := newEnv(t, map[string]string{
		"op-cap": `{"match":{"operation":["support.reply"]},"limit":2,"hard":true,"exempt":[{"models":["small-1"],"until":"2026-03-11T12:00:01Z"}]}`,
	})
	e.spend(t, "op-cap", map[string]float64{"": 2})
	r := e.resolved(t) // the clock is at T - 1s

	p, err := e.s.planRoute(e.snap(t), r, "", e.clock.Now())
	if err != nil || p.Mark != nil || p.Block != nil || len(p.Cover) != 0 || !slices.Equal(p.Exempt, []string{"op-cap"}) {
		t.Fatalf("at T - 1s: plan %+v %v, want no mark, no block and exempt [op-cap]", p, err)
	}
	if !reflect.DeepEqual(p.Route, testRoute()) {
		t.Fatalf("at T - 1s: route %v, want it unchanged", vendorsOf(p.Route))
	}
	inner := &recRouter{}
	atts, err := e.do(t, r, inner)
	if err != nil || inner.calls != 1 || !reflect.DeepEqual(inner.got.Model.Route, testRoute()) {
		t.Fatalf("at T - 1s: err %v, inner calls %d", err, inner.calls)
	}
	wantMarks(t, atts, core.BudgetExempt, "op-cap")
	if m := atts[0].Budget; m.Used != 1 || m.Remaining != 0 || m.Bucket != "" || m.ResetsAt == nil ||
		!m.ResetsAt.Equal(time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("mark %+v, want used 1 from the state, remaining 0, resets on 1 April", m)
	}
	if alerts := e.alerts.Take(); len(alerts) != 0 {
		t.Errorf("an exempt call fired %+v", alerts)
	}
	// Exempt ranks below every other action: a mark another budget set on the attempt wins.
	atts, _ = e.do(t, r, &recRouter{arrive: &core.BudgetMark{Action: core.BudgetRerouted, Budget: "other"}})
	wantMarks(t, atts, core.BudgetRerouted, "other")
	// Another model is not exempt.
	other := e.resolved(t)
	other.ModelName = "small-2"
	if p, err := e.s.planRoute(e.snap(t), other, "", e.clock.Now()); err != nil || p.Block == nil || len(p.Exempt) != 0 {
		t.Errorf("small-2 at T - 1s: plan %+v %v, want a block", p, err)
	}

	e.clock.add(2 * time.Second) // T + 1s
	e.spend(t, "op-cap", map[string]float64{"": 2})
	p, err = e.s.planRoute(e.snap(t), r, "", e.clock.Now())
	if err != nil || p.Block == nil || p.Mark == nil || p.Mark.Action != core.BudgetBlocked || p.Mark.Budget != "op-cap" || len(p.Exempt) != 0 {
		t.Fatalf("at T + 1s: plan %+v %v, want blocked by op-cap", p, err)
	}
}

func TestPlanRouteCover(t *testing.T) {
	e := newEnv(t, map[string]string{
		"op-1": `{"match":{"operation":["support.reply"]},"limit":2}`,
		"op-2": `{"match":{"operation":["support.reply"]},"limit":4}`,
		"a-1":  `{"match":{"vendor":["fake-a"]},"limit":1}`,
	})
	e.spend(t, "op-1", map[string]float64{"": 2})
	e.spend(t, "op-2", map[string]float64{"": 6})
	e.spend(t, "a-1", map[string]float64{"": 1})
	r := e.resolved(t)
	p, err := e.s.planRoute(e.snap(t), r, "", e.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	if p.Mark == nil || p.Mark.Action != core.BudgetOver || p.Mark.Budget != "op-2" || p.Block != nil {
		t.Fatalf("mark %+v block %v, want over by op-2, the closest to its limit", p.Mark, p.Block)
	}
	if !slices.Equal(p.Cover, []string{"op-1", "op-2"}) {
		t.Errorf("cover %v, want [op-1 op-2]", p.Cover)
	}
	if got := vendorsOf(p.Route); !reflect.DeepEqual(got, [][]string{{}, {"fake-b"}}) {
		t.Errorf("route %v, want [] [fake-b]: fake-a has one more spent budget", got)
	}
	if alerts := e.alerts.Take(); len(alerts) != 0 {
		t.Errorf("planRoute fired %+v", alerts)
	}

	// One operation budget unreadable: the cover is empty.
	testPlanHook = func(budget string, unreadable bool) error {
		if budget == "op-2" {
			return errUnreadable
		}
		return nil
	}
	t.Cleanup(func() { testPlanHook = nil })
	p, err = e.s.planRoute(e.snap(t), r, "", e.clock.Now())
	if err != nil || p.Mark == nil || p.Mark.Action != core.BudgetOver || p.Mark.Budget != "op-1" || len(p.Cover) != 0 {
		t.Fatalf("with op-2 unreadable: %+v %v, want over by op-1 and no cover", p, err)
	}
}

func TestUnreadable(t *testing.T) {
	for _, c := range []struct {
		name, spec string
		block      bool
	}{
		{"soft", `{"match":{"operation":["support.reply"]},"limit":1}`, false},
		{"hard", `{"match":{"operation":["support.reply"]},"limit":1,"hard":true}`, true},
		{"hard-open", `{"match":{"operation":["support.reply"]},"limit":1,"hard":true,"fail":"open"}`, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t, map[string]string{"b": c.spec})
			var logs bytes.Buffer
			e.s.log = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn}))
			e.spend(t, "b", map[string]float64{"": 5})
			e.st.mu.Lock()
			e.st.stateErr = errors.New("connection refused")
			e.st.mu.Unlock()
			if err := e.s.refresh(context.Background()); err == nil {
				t.Fatal("the refresh did not fail")
			}
			inner := &recRouter{}
			atts, err := e.do(t, e.resolved(t), inner)
			if !c.block {
				if err != nil || inner.calls != 1 || !reflect.DeepEqual(inner.got.Model.Route, testRoute()) || atts[0].Budget != nil {
					t.Fatalf("err %v, inner calls %d, attempts %+v; want the call to pass unmarked", err, inner.calls, atts)
				}
				if c.name == "soft" && !strings.Contains(logs.String(), "budget b: state is unavailable, letting calls through") {
					t.Errorf("logs:\n%s", logs.String())
				}
				return
			}
			if inner.calls != 0 || len(atts) != 1 || err == nil || atts[0].Err.Message != "budget state is unavailable" ||
				atts[0].Err.RetryAfter != 5*time.Second || atts[0].Err.Kind != core.ErrBudget {
				t.Fatalf("err %v, inner calls %d, attempts %+v; want a block for unavailable state", err, inner.calls, atts)
			}
			wantMarks(t, atts, core.BudgetBlocked, "b")
		})
	}
}

func TestPanicRecovered(t *testing.T) {
	e := newEnv(t, map[string]string{
		"boom": `{"match":{"operation":["support.reply"]},"limit":1}`,
		"a":    `{"match":{"vendor":["fake-a"]},"limit":1}`,
	})
	var logs bytes.Buffer
	e.s.log = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn}))
	e.spend(t, "boom", map[string]float64{"": 5})
	e.spend(t, "a", map[string]float64{"": 5})
	t.Cleanup(func() { testPlanHook = nil })

	// Planning panics: every budget then counts as unavailable, and the soft ones let the call through unchanged.
	testPlanHook = func(budget string, unreadable bool) error {
		if budget == "boom" && !unreadable {
			panic("bucket path")
		}
		return nil
	}
	r, inner := e.resolved(t), &recRouter{}
	atts, err := e.do(t, r, inner)
	if err != nil || inner.calls != 1 || !reflect.DeepEqual(inner.got.Model.Route, testRoute()) || atts[0].Budget != nil {
		t.Fatalf("err %v, inner calls %d, attempts %+v; want the call through unmarked", err, inner.calls, atts)
	}
	if !strings.Contains(logs.String(), "planning the route panicked") {
		t.Errorf("logs:\n%s", logs.String())
	}

	// Planning panics again with every state unavailable: inner gets the call unchanged.
	testPlanHook = func(string, bool) error { panic("bucket path") }
	inner = &recRouter{}
	if _, err := e.do(t, r, inner); err != nil || inner.calls != 1 || inner.got != r {
		t.Fatalf("err %v, inner calls %d, got the same r %v", err, inner.calls, inner.got == r)
	}
}
