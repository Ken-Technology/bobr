// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package budget

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// swStub is the inner resolver of the switch tests: it answers g1.op on model m1, or on the model in
// in.Override.Model when set (through alias, when it names one, as a family resolves to its current
// model), with the model's route from the snapshot, and records each input. With errOverride set, it
// answers that error for an input with an Override. With preset set, its first answer carries it as the
// BudgetSwitch of a resolver inside the wrapper. With echoOp set, it answers under the input's operation.
type swStub struct {
	mu          sync.Mutex
	ins         []core.ResolveInput
	out         []*core.Resolved
	errOverride error
	alias       map[string]string
	preset      *core.BudgetSwitch
	echoOp      bool
}

func (r *swStub) Resolve(_ context.Context, snap *core.Snapshot, in core.ResolveInput) (*core.Resolved, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ins = append(r.ins, in)
	model := "m1"
	if in.Override != nil {
		if r.errOverride != nil {
			return nil, r.errOverride
		}
		model = in.Override.Model
		if a, ok := r.alias[model]; ok {
			model = a
		}
	}
	spec := snap.Models[model]
	res := &core.Resolved{Operation: "g1.op", Group: "g1", Variant: "v2", Type: core.TypeChat, ModelName: model, Model: spec,
		Settings: core.Settings{Model: model}, ConfigHash: "hash-" + model}
	if in.Override == nil {
		res.BudgetSwitch = r.preset
	}
	if r.echoOp {
		res.Operation = in.Operation
	}
	r.out = append(r.out, res)
	return res, nil
}

// swEnv is a Service on a stateStore holding project demo built by hand: vendors va and vb, models m1
// (routed va then vb) and m2 (routed va), group g1 and operation g1.op on m1.
type swEnv struct {
	st    *stateStore
	reg   *registry.Memory
	clock *fakeClock
	s     *Service
	logs  *bytes.Buffer
}

func swSnap(budgets map[string]core.BudgetSpec, budgetModel string) *core.Snapshot {
	route := func(vendors ...string) []core.Tier {
		var out []core.Tier
		for _, v := range vendors {
			out = append(out, core.Tier{Vendors: []core.RouteVendor{{Vendor: v, VendorModel: "x"}}})
		}
		return out
	}
	chat := []core.OperationType{core.TypeChat}
	return &core.Snapshot{
		Project: "demo",
		Vendors: map[string]core.VendorSpec{
			"va": {Adapter: "openai", BaseURL: "http://127.0.0.1:9"},
			"vb": {Adapter: "openai", BaseURL: "http://127.0.0.1:9"},
		},
		Models: map[string]core.ModelSpec{
			"m1": {Types: chat, Route: route("va", "vb")},
			"m2": {Types: chat, Route: route("va")},
			"m3": {Types: chat, Route: route("vb")},
		},
		Groups: map[string]core.GroupSpec{"g1": {}},
		Operations: map[string]core.OperationSpec{
			"g1.op": {Group: "g1", Type: core.TypeChat, Settings: core.Settings{Model: "m1"}, BudgetModel: budgetModel},
		},
		Budgets: budgets,
	}
}

// newSwEnv builds the env with the budgets given as JSON specs, defaults filled, and g1.op's budget_model.
// The floor cache reads as a round that found no QualityFloor.
func newSwEnv(t *testing.T, budgets map[string]string, budgetModel string) *swEnv {
	t.Helper()
	e := &swEnv{st: &stateStore{spent: map[string]map[string]float64{}, counting: map[string]bool{}},
		clock: &fakeClock{t: time.Date(2026, 3, 11, 12, 0, 0, 0, time.UTC)}, logs: &bytes.Buffer{}}
	e.reg = registry.New(e.st, time.Hour, slog.New(slog.DiscardHandler))
	e.setBudgets(t, budgets, budgetModel)
	e.s = New(Options{Store: e.st, Registry: e.reg, Clock: e.clock, Alerter: &recAlerter{}, Node: "n1",
		Log: slog.New(slog.NewTextHandler(e.logs, &slog.HandlerOptions{Level: slog.LevelWarn}))})
	e.s.setFloor(true, true, nil)
	return e
}

func (e *swEnv) setBudgets(t *testing.T, budgets map[string]string, budgetModel string) {
	t.Helper()
	specs := map[string]core.BudgetSpec{}
	for name, js := range budgets {
		var spec core.BudgetSpec
		if err := json.Unmarshal([]byte(js), &spec); err != nil {
			t.Fatalf("budget %s: %v", name, err)
		}
		specs[name] = spec.Defaults()
	}
	e.st.mu.Lock()
	e.st.snap = swSnap(specs, budgetModel)
	e.st.mu.Unlock()
	if err := e.reg.Refresh(context.Background(), "demo"); err != nil {
		t.Fatal(err)
	}
}

// spend sets what the store has counted for the budgets' buckets, and refreshes the state.
func (e *swEnv) spend(t *testing.T, spent map[string]map[string]float64) {
	t.Helper()
	e.st.mu.Lock()
	for name, buckets := range spent {
		e.st.spent[name] = buckets
	}
	e.st.mu.Unlock()
	if err := e.s.refresh(context.Background()); err != nil {
		t.Fatalf("refresh: %v", err)
	}
}

func (e *swEnv) snap(t *testing.T) *core.Snapshot {
	t.Helper()
	snap, err := e.reg.Snapshot("demo")
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

// resolve runs one resolve of g1.op for the tenant through the wrapper around inner.
func (e *swEnv) resolve(t *testing.T, inner core.Resolver, in core.ResolveInput) *core.Resolved {
	t.Helper()
	in.Project, in.Operation = "demo", "g1.op"
	res, err := e.s.Resolver(inner).Resolve(context.Background(), e.snap(t), in)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// setFloor sets the floor cache as a test needs it.
func (s *Service) setFloor(ran, noFloor bool, clears map[floorKey]bool) {
	s.floor.mu.Lock()
	defer s.floor.mu.Unlock()
	s.floor.ran, s.floor.noFloor, s.floor.clears = ran, noFloor, clears
}

// creditsSpec is a hard budget on g1.op split by tenant with limit 1, switching to the model given ("" for none).
func creditsSpec(switchTo string) string {
	js := `{"match":{"operation":["g1.op"]},"split_by":["tenant"],"limit":1,"hard":true`
	if switchTo != "" {
		js += `,"switch_to":"` + switchTo + `"`
	}
	return js + "}"
}

// wantFirst fails unless res is the inner resolver's first answer with no switch, after exactly calls calls.
func wantFirst(t *testing.T, res *core.Resolved, inner *swStub, calls int) {
	t.Helper()
	if len(inner.ins) != calls {
		t.Fatalf("the inner resolver ran %d times, want %d", len(inner.ins), calls)
	}
	if res.BudgetSwitch != nil || res.ModelName != "m1" {
		t.Fatalf("answer on %s with switch %+v, want the first answer on m1 with no switch", res.ModelName, res.BudgetSwitch)
	}
}

func TestSwitchToBudgetModel(t *testing.T) {
	e := newSwEnv(t, map[string]string{"credits": creditsSpec("m2")}, "")
	e.spend(t, map[string]map[string]float64{"credits": {"tenant=t1": 1}})

	inner := &swStub{}
	res := e.resolve(t, inner, core.ResolveInput{Tenant: "t1"})
	if res.ModelName != "m2" || !res.NoDirectFallback {
		t.Fatalf("answer on %s, no_direct_fallback %v; want m2 and true", res.ModelName, res.NoDirectFallback)
	}
	if want := (&core.BudgetSwitch{From: "m1", To: "m2", Budgets: []string{"credits"}}); !reflect.DeepEqual(res.BudgetSwitch, want) {
		t.Errorf("budget switch %+v, want %+v", res.BudgetSwitch, want)
	}
	if len(inner.ins) != 2 {
		t.Fatalf("the inner resolver ran %d times, want 2", len(inner.ins))
	}
	second := inner.ins[1]
	if second.Override == nil || second.Override.Model != "m2" || second.Variant != "v2" || second.Tenant != "t1" || second.Operation != "g1.op" {
		t.Errorf("second input %+v (override %+v), want override model m2, variant v2 and the call's tenant and operation", second, second.Override)
	}
	if inner.ins[0].Override != nil {
		t.Errorf("first input has override %+v", inner.ins[0].Override)
	}

	// Tenant t2 has spent nothing.
	inner = &swStub{}
	res = e.resolve(t, inner, core.ResolveInput{Tenant: "t2"})
	wantFirst(t, res, inner, 1)
}

func TestSwitchToOperationBudgetModel(t *testing.T) {
	e := newSwEnv(t, map[string]string{"credits": creditsSpec("")}, "m2")
	e.spend(t, map[string]map[string]float64{"credits": {"tenant=t1": 1}})
	inner := &swStub{}
	res := e.resolve(t, inner, core.ResolveInput{Tenant: "t1"})
	if want := (&core.BudgetSwitch{From: "m1", To: "m2", Budgets: []string{"credits"}}); res.ModelName != "m2" || !reflect.DeepEqual(res.BudgetSwitch, want) {
		t.Fatalf("answer on %s with switch %+v, want m2 with %+v", res.ModelName, res.BudgetSwitch, want)
	}
}

func TestSwitchSoftBudgetOver(t *testing.T) {
	e := newSwEnv(t, map[string]string{"soft": `{"match":{"operation":["g1.op"]},"limit":1,"switch_to":"m2"}`}, "")
	e.spend(t, map[string]map[string]float64{"soft": {"": 2}})
	inner := &swStub{}
	res := e.resolve(t, inner, core.ResolveInput{})
	if want := (&core.BudgetSwitch{From: "m1", To: "m2", Budgets: []string{"soft"}}); !reflect.DeepEqual(res.BudgetSwitch, want) {
		t.Fatalf("switch %+v, want %+v: a call that would go over switches too", res.BudgetSwitch, want)
	}
	if res.NoDirectFallback {
		t.Error("no_direct_fallback set with no hard budget")
	}
}

func TestNoSwitch(t *testing.T) {
	spentT1 := map[string]map[string]float64{"credits": {"tenant=t1": 1}}
	for _, tc := range []struct {
		name        string
		budgets     map[string]string
		budgetModel string
		spent       map[string]map[string]float64
		in          core.ResolveInput
		setup       func(e *swEnv)
		alias       map[string]string  // the stub's alias
		preset      *core.BudgetSwitch // the stub's preset
		calls       int                // the times the inner resolver runs; 0 means 1
	}{
		{name: "an entry is left", budgets: map[string]string{"va-cap": `{"match":{"vendor":["va"]},"limit":1,"hard":true,"switch_to":"m2"}`},
			spent: map[string]map[string]float64{"va-cap": {"": 1}}},
		{name: "two budgets give different models", budgets: map[string]string{
			"credits": creditsSpec("m2"),
			"plain":   `{"match":{"operation":["g1.op"]},"limit":1,"hard":true}`,
		}, spent: map[string]map[string]float64{"credits": {"tenant=t1": 1}, "plain": {"": 1}}},
		{name: "two budgets give two different models", budgets: map[string]string{
			"credits": creditsSpec("m2"),
			"other":   `{"match":{"operation":["g1.op"]},"limit":1,"hard":true,"switch_to":"m3"}`,
		}, spent: map[string]map[string]float64{"credits": {"tenant=t1": 1}, "other": {"": 1}}},
		{name: "the switch model is the call's own", budgets: map[string]string{"credits": creditsSpec("m1")}, spent: spentT1},
		// A switch_to that the second resolve turns into the call's own model (a family on it): a switch
		// there would only lift the hard budget's cap.
		{name: "the switch model resolves to the call's own", budgets: map[string]string{"credits": creditsSpec("fam")}, spent: spentT1,
			alias: map[string]string{"fam": "m1"}, calls: 2},
		// The soft budget's switch moves the call off vb onto m2, routed va only, where the hard va-cap
		// blocks: without the switch the call goes over on vb.
		{name: "another budget blocks the cheaper model's route", budgets: map[string]string{
			"va-cap": `{"match":{"vendor":["va"]},"limit":1,"hard":true}`,
			"soft":   `{"match":{"operation":["g1.op"]},"limit":1,"switch_to":"m2"}`,
		}, spent: map[string]map[string]float64{"va-cap": {"": 1}, "soft": {"": 1}}, calls: 2},
		{name: "a resolver already switched the call", budgets: map[string]string{"credits": creditsSpec("m2")}, spent: spentT1,
			preset: &core.BudgetSwitch{From: "m0", To: "m1", Budgets: []string{"elsewhere"}}},
		{name: "no switch model", budgets: map[string]string{"credits": creditsSpec("")}, spent: spentT1},
		{name: "the input has an override", budgets: map[string]string{"credits": creditsSpec("m2")}, spent: spentT1,
			in: core.ResolveInput{Override: &core.Settings{Model: "m1"}}},
		{name: "observe", budgets: map[string]string{
			"credits": `{"match":{"operation":["g1.op"]},"split_by":["tenant"],"limit":1,"hard":true,"mode":"observe","switch_to":"m2"}`,
		}, spent: spentT1},
		{name: "unreadable state", budgets: map[string]string{"credits": creditsSpec("m2")}, spent: spentT1, setup: func(e *swEnv) {
			e.st.mu.Lock()
			e.st.stateErr = errors.New("connection refused")
			e.st.mu.Unlock()
			_ = e.s.refresh(context.Background())
		}},
		{name: "the floor does not clear the model", budgets: map[string]string{"credits": creditsSpec("m2")}, spent: spentT1, setup: func(e *swEnv) {
			e.s.setFloor(true, false, map[floorKey]bool{{"demo", "g1.op", "m2"}: false, {"demo", "g1.op", "m3"}: true})
		}},
		{name: "before the floor's first round", budgets: map[string]string{"credits": creditsSpec("m2")}, spent: spentT1, setup: func(e *swEnv) {
			e.s.setFloor(false, false, nil)
		}},
		{name: "a pair the floor has not asked", budgets: map[string]string{"credits": creditsSpec("m2")}, spent: spentT1, setup: func(e *swEnv) {
			e.s.setFloor(true, false, map[floorKey]bool{{"demo", "g1.op", "m3"}: true})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newSwEnv(t, tc.budgets, tc.budgetModel)
			e.spend(t, tc.spent)
			if tc.setup != nil {
				tc.setup(e)
			}
			in := tc.in
			if in.Tenant == "" {
				in.Tenant = "t1"
			}
			inner := &swStub{alias: tc.alias, preset: tc.preset}
			res := e.resolve(t, inner, in)
			switch {
			case tc.in.Override != nil:
				if len(inner.ins) != 1 || res.BudgetSwitch != nil {
					t.Fatalf("ran inner %d times, switch %+v; want once and no switch", len(inner.ins), res.BudgetSwitch)
				}
			case tc.preset != nil:
				if len(inner.ins) != 1 || res.ModelName != "m1" || !reflect.DeepEqual(res.BudgetSwitch, tc.preset) {
					t.Fatalf("ran inner %d times, answer on %s with switch %+v; want once, on m1 with the inner switch %+v",
						len(inner.ins), res.ModelName, res.BudgetSwitch, tc.preset)
				}
			default:
				wantFirst(t, res, inner, max(tc.calls, 1))
			}
		})
	}
}

// setFamily adds family name on current to the snapshot.
func (e *swEnv) setFamily(t *testing.T, name, current string) {
	t.Helper()
	e.st.mu.Lock()
	e.st.snap.Families = map[string]core.FamilySpec{name: {CatalogFamily: "acme/" + name, Current: current}}
	e.st.mu.Unlock()
	if err := e.reg.Refresh(context.Background(), "demo"); err != nil {
		t.Fatal(err)
	}
}

// A switch_to naming a family runs the family's current model: the floor is asked about that model, and a
// family on the call's own model never switches.
func TestSwitchFamily(t *testing.T) {
	e := newSwEnv(t, map[string]string{"credits": creditsSpec("small")}, "")
	e.setFamily(t, "small", "m2")
	e.spend(t, map[string]map[string]float64{"credits": {"tenant=t1": 1}})
	if pairs := e.s.floorPairs(context.Background()); !slices.Equal(pairs, []floorKey{{"demo", "g1.op", "m2"}}) {
		t.Errorf("floor pairs %v, want (g1.op, m2) only: the family's current model", pairs)
	}
	e.s.setFloor(true, false, map[floorKey]bool{{"demo", "g1.op", "m2"}: true})
	inner := &swStub{alias: map[string]string{"small": "m2"}}
	res := e.resolve(t, inner, core.ResolveInput{Tenant: "t1"})
	if want := (&core.BudgetSwitch{From: "m1", To: "m2", Budgets: []string{"credits"}}); res.ModelName != "m2" || !reflect.DeepEqual(res.BudgetSwitch, want) {
		t.Fatalf("answer on %s with switch %+v, want m2 with %+v", res.ModelName, res.BudgetSwitch, want)
	}
	if inner.ins[1].Override.Model != "small" {
		t.Errorf("the second resolve asked for %q, want the family the budget names", inner.ins[1].Override.Model)
	}

	e.setFamily(t, "small", "m1")
	e.s.setFloor(true, true, nil)
	inner = &swStub{alias: map[string]string{"small": "m1"}}
	wantFirst(t, e.resolve(t, inner, core.ResolveInput{Tenant: "t1"}), inner, 1)
}

func TestSwitchFloorClears(t *testing.T) {
	e := newSwEnv(t, map[string]string{"credits": creditsSpec("m2")}, "")
	e.spend(t, map[string]map[string]float64{"credits": {"tenant=t1": 1}})
	e.s.setFloor(true, false, map[floorKey]bool{{"demo", "g1.op", "m2"}: true})
	if res := e.resolve(t, &swStub{}, core.ResolveInput{Tenant: "t1"}); res.ModelName != "m2" || res.BudgetSwitch == nil {
		t.Fatalf("answer on %s with switch %+v, want the switch to m2 the floor cleared", res.ModelName, res.BudgetSwitch)
	}
}

func TestSwitchSecondResolveFails(t *testing.T) {
	e := newSwEnv(t, map[string]string{"credits": creditsSpec("m2")}, "")
	e.spend(t, map[string]map[string]float64{"credits": {"tenant=t1": 1}})
	inner := &swStub{errOverride: core.Errorf(core.ErrInvalid, "operation g1.op: vendor vb is not in the route of m2")}
	for range 2 {
		res, err := e.s.Resolver(inner).Resolve(context.Background(), e.snap(t), core.ResolveInput{Project: "demo", Operation: "g1.op", Tenant: "t1"})
		if err != nil || res == nil || res.BudgetSwitch != nil || res.ModelName != "m1" || !res.NoDirectFallback {
			t.Fatalf("answer %+v, err %v; want the first answer, with no_direct_fallback and no error", res, err)
		}
	}
	logs := e.logs.String()
	if n := strings.Count(logs, "level=WARN"); n != 1 {
		t.Errorf("%d Warn lines, want 1 for two failures in a minute:\n%s", n, logs)
	}
	if !strings.Contains(logs, "budget switch for g1.op to m2 failed: invalid") || strings.Contains(logs, "vendor vb") {
		t.Errorf("logs:\n%s\nwant the operation, the model and the error class only", logs)
	}
}

// The once-a-minute Warn of a failed second resolve keys on the registered operation, and on one key for
// every operation the registry does not hold: a caller names those, so they never grow the key map.
func TestSwitchFailLogKeys(t *testing.T) {
	e := newSwEnv(t, map[string]string{"credits": `{"split_by":["tenant"],"limit":1,"hard":true,"switch_to":"m2"}`}, "")
	e.spend(t, map[string]map[string]float64{"credits": {"tenant=t1": 1}})
	inner := &swStub{errOverride: core.Errorf(core.ErrInvalid, "no route"), echoOp: true}
	keys := func() []string {
		e.s.logs.mu.Lock()
		defer e.s.logs.mu.Unlock()
		var out []string
		for k := range e.s.logs.last {
			if strings.HasPrefix(k, "switch ") {
				out = append(out, k)
			}
		}
		slices.Sort(out)
		return out
	}
	for _, op := range []string{"caller.a", "caller.b", "caller.c", "g1.op"} {
		res, err := e.s.Resolver(inner).Resolve(context.Background(), e.snap(t), core.ResolveInput{Project: "demo", Operation: op, Tenant: "t1"})
		if err != nil || res == nil || res.BudgetSwitch != nil || res.Operation != op {
			t.Fatalf("%s: answer %+v, err %v; want the first answer", op, res, err)
		}
	}
	if got, want := keys(), []string{"switch demo ", "switch demo g1.op"}; !slices.Equal(got, want) {
		t.Errorf("log keys %q, want %q: one for the three operations the registry does not hold", got, want)
	}
}

func TestSwitchKeepsInnerValues(t *testing.T) {
	e := newSwEnv(t, map[string]string{"credits": creditsSpec("m2")}, "")
	e.spend(t, map[string]map[string]float64{"credits": {"tenant=t1": 1}})
	inner := &swStub{}
	res := e.resolve(t, inner, core.ResolveInput{Tenant: "t1"})
	if len(inner.out) != 2 || res == inner.out[0] || res == inner.out[1] {
		t.Fatalf("answer %p, inner answers %v; want a copy", res, inner.out)
	}
	for i, out := range inner.out {
		if out.BudgetSwitch != nil || out.NoDirectFallback || out.ModelName != []string{"m1", "m2"}[i] {
			t.Errorf("inner answer %d changed: %+v", i, out)
		}
	}
}

func TestSwitchRecoversAPanic(t *testing.T) {
	e := newSwEnv(t, map[string]string{"credits": creditsSpec("m2")}, "")
	e.spend(t, map[string]map[string]float64{"credits": {"tenant=t1": 1}})
	testSwitchHook = func() { panic("boom") }
	t.Cleanup(func() { testSwitchHook = nil })
	inner := &swStub{}
	res := e.resolve(t, inner, core.ResolveInput{Tenant: "t1"})
	wantFirst(t, res, inner, 1)
	if !res.NoDirectFallback {
		t.Error("after a panic in the switch the answer lost task 09's no_direct_fallback")
	}
	if !strings.Contains(e.logs.String(), "level=WARN") {
		t.Errorf("no Warn line after a panic:\n%s", e.logs.String())
	}
}
