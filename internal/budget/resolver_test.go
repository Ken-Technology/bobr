// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package budget

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// stubResolver answers one fixed config, or err, and counts its calls.
type stubResolver struct {
	calls int
	res   *core.Resolved
	err   error
}

func (r *stubResolver) Resolve(context.Context, *core.Snapshot, core.ResolveInput) (*core.Resolved, error) {
	r.calls++
	if r.err != nil {
		return nil, r.err
	}
	return r.res, nil
}

// checkRoute is model m1's route: va, then vb.
func checkRoute() []core.Tier {
	return []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "va", VendorModel: "m1"}}}, {Vendors: []core.RouteVendor{{Vendor: "vb", VendorModel: "m1"}}}}
}

// checkSnap is project p1 with vendors va, vb and vz, model m1 routed va then vb, group g1, operations
// g1.op and g1.other on m1, and the budgets given.
func checkSnap(budgets map[string]core.BudgetSpec) *core.Snapshot {
	op := core.OperationSpec{Group: "g1", Type: core.TypeChat, Settings: core.Settings{Model: "m1"}}
	return &core.Snapshot{
		Project: "p1",
		Vendors: map[string]core.VendorSpec{
			"va": {Adapter: "openai", BaseURL: "http://127.0.0.1:9"},
			"vb": {Adapter: "openai", BaseURL: "http://127.0.0.1:9"},
			"vz": {Adapter: "openai", BaseURL: "http://127.0.0.1:9"},
		},
		Models:     map[string]core.ModelSpec{"m1": {Types: []core.OperationType{core.TypeChat}, Route: checkRoute()}},
		Groups:     map[string]core.GroupSpec{"g1": {}},
		Operations: map[string]core.OperationSpec{"g1.op": op, "g1.other": op},
		Budgets:    budgets,
	}
}

// checkResolved is the inner resolver's answer: operation g1.op on m1's route.
func checkResolved() *core.Resolved {
	return &core.Resolved{Operation: "g1.op", Group: "g1", Variant: "default", Type: core.TypeChat, ModelName: "m1",
		Model: core.ModelSpec{Types: []core.OperationType{core.TypeChat}, Route: checkRoute()}}
}

// checkService is a Service with a store, so its resolver wrapper does not pass everything through.
func checkService(t *testing.T) *Service {
	t.Helper()
	return New(Options{Store: testdb.Store(t), Node: "n1"})
}

// fallbackCases are the budgets the wrapper is tested with, each alone, and whether it sets no_direct_fallback.
var fallbackCases = []struct {
	name string
	spec core.BudgetSpec
	want bool
}{
	{"hard on the operation", core.BudgetSpec{Match: core.BudgetScope{Operation: []string{"g1.op"}}, Limit: 1, Hard: true}, true},
	{"hard on the model", core.BudgetSpec{Match: core.BudgetScope{Model: []string{"m1"}}, Limit: 1, Hard: true}, true},
	{"hard on the group", core.BudgetSpec{Match: core.BudgetScope{Group: []string{"g1"}}, Limit: 1, Hard: true}, true},
	{"hard on a vendor of the route", core.BudgetSpec{Match: core.BudgetScope{Vendor: []string{"vb"}}, Limit: 1, Hard: true}, true},
	{"hard on a vendor not in the route", core.BudgetSpec{Match: core.BudgetScope{Vendor: []string{"vz"}}, Limit: 1, Hard: true}, false},
	{"hard split by vendor with no match", core.BudgetSpec{SplitBy: []core.BudgetDim{core.BudgetDimVendor}, Limit: 1, Hard: true}, true},
	{"soft on the operation", core.BudgetSpec{Match: core.BudgetScope{Operation: []string{"g1.op"}}, Limit: 1}, false},
	{"hard on the group, the operation excluded", core.BudgetSpec{Match: core.BudgetScope{Group: []string{"g1"}},
		Exclude: core.BudgetScope{Operation: []string{"g1.op"}}, Limit: 1, Hard: true}, false},
	{"hard on a tenant", core.BudgetSpec{Match: core.BudgetScope{Tenant: []string{"t1"}}, Limit: 1, Hard: true}, true},
	{"hard excluding a tenant", core.BudgetSpec{Exclude: core.BudgetScope{Tenant: []string{"t1"}}, Limit: 1, Hard: true}, true},
	{"hard on tenant-paid calls", core.BudgetSpec{Match: core.BudgetScope{Payer: []string{core.PayerTenant}}, Limit: 1, Hard: true}, false},
	{"hard on another operation", core.BudgetSpec{Match: core.BudgetScope{Operation: []string{"g1.other"}}, Limit: 1, Hard: true}, false},
	{"hard on the operation, observe", core.BudgetSpec{Match: core.BudgetScope{Operation: []string{"g1.op"}}, Limit: 1, Hard: true,
		Mode: core.BudgetObserve}, false},
	{"no budgets", core.BudgetSpec{}, false},
}

func TestResolverSetsNoDirectFallback(t *testing.T) {
	s := checkService(t)
	for _, tc := range fallbackCases {
		t.Run(tc.name, func(t *testing.T) {
			budgets := map[string]core.BudgetSpec{}
			if tc.name != "no budgets" {
				budgets["b1"] = tc.spec.Defaults()
			}
			inner := &stubResolver{res: checkResolved()}
			res, err := s.Resolver(inner).Resolve(context.Background(), checkSnap(budgets), core.ResolveInput{Project: "p1", Operation: "g1.op"})
			if err != nil {
				t.Fatal(err)
			}
			if res.NoDirectFallback != tc.want {
				t.Errorf("no_direct_fallback %v, want %v", res.NoDirectFallback, tc.want)
			}
			if !tc.want && res != inner.res {
				t.Error("with nothing to set, the wrapper answered a new value, want the inner one")
			}
		})
	}
}

func TestResolverKeepsTheField(t *testing.T) {
	s := checkService(t)
	in := checkResolved()
	in.NoDirectFallback = true // as the tenancy wrapper sets it
	snap := checkSnap(map[string]core.BudgetSpec{"b1": {Match: core.BudgetScope{Vendor: []string{"vz"}}, Limit: 1, Hard: true}})
	res, err := s.Resolver(&stubResolver{res: in}).Resolve(context.Background(), snap, core.ResolveInput{Project: "p1", Operation: "g1.op"})
	if err != nil {
		t.Fatal(err)
	}
	if !res.NoDirectFallback {
		t.Error("the wrapper cleared no_direct_fallback that the inner resolver set")
	}
}

func TestResolverCallsInnerOnce(t *testing.T) {
	s := checkService(t)
	snap := checkSnap(map[string]core.BudgetSpec{"b1": {Match: core.BudgetScope{Operation: []string{"g1.op"}}, Limit: 1, Hard: true}})
	inner := &stubResolver{res: checkResolved()}
	if _, err := s.Resolver(inner).Resolve(context.Background(), snap, core.ResolveInput{Project: "p1", Operation: "g1.op"}); err != nil {
		t.Fatal(err)
	}
	if inner.calls != 1 {
		t.Errorf("the inner resolver was called %d times, want 1", inner.calls)
	}
	if u, ok := s.Resolver(inner).(interface{ Unwrap() core.Resolver }); !ok || u.Unwrap() != core.Resolver(inner) {
		t.Error("the wrapper does not unwrap to the resolver it wraps")
	}

	boom := errors.New("boom")
	inner = &stubResolver{err: boom}
	res, err := s.Resolver(inner).Resolve(context.Background(), snap, core.ResolveInput{Project: "p1", Operation: "g1.op"})
	if err != boom || res != nil || inner.calls != 1 {
		t.Errorf("on an inner error: %v, %+v after %d calls; want the error as it is, nil and 1 call", err, res, inner.calls)
	}
}

func TestResolverDoesNotChangeTheInnerValue(t *testing.T) {
	s := checkService(t)
	snap := checkSnap(map[string]core.BudgetSpec{"b1": {Match: core.BudgetScope{Operation: []string{"g1.op"}}, Limit: 1, Hard: true}})
	inner := &stubResolver{res: checkResolved()}
	res, err := s.Resolver(inner).Resolve(context.Background(), snap, core.ResolveInput{Project: "p1", Operation: "g1.op"})
	if err != nil {
		t.Fatal(err)
	}
	if !res.NoDirectFallback || res == inner.res {
		t.Fatalf("answer %p no_direct_fallback %v; want a copy with the field set", res, res.NoDirectFallback)
	}
	if inner.res.NoDirectFallback {
		t.Error("the wrapper set the field on the inner resolver's value")
	}
}

func TestResolverRecoversAPanic(t *testing.T) {
	s := checkService(t)
	testResolverHook = func() { panic("boom") }
	t.Cleanup(func() { testResolverHook = nil })
	snap := checkSnap(map[string]core.BudgetSpec{"b1": {Match: core.BudgetScope{Operation: []string{"g1.op"}}, Limit: 1, Hard: true}})
	inner := &stubResolver{res: checkResolved()}
	res, err := s.Resolver(inner).Resolve(context.Background(), snap, core.ResolveInput{Project: "p1", Operation: "g1.op"})
	if err != nil || res != inner.res {
		t.Errorf("after a panic: %v, %p; want the inner answer %p unchanged", err, res, inner.res)
	}
}

func TestResolverWithNoStorePassesThrough(t *testing.T) {
	inner := &stubResolver{res: checkResolved()}
	if r := New(Options{}).Resolver(inner); r != core.Resolver(inner) {
		t.Errorf("with no store, Resolver answered %T, want the inner resolver", r)
	}
}

// TestCanMatchCaller: the caller is as unknown as the tenant when the call is planned, so a hard budget on one
// caller can match, and an exclude.caller rules out only the callers it names.
func TestCanMatchCaller(t *testing.T) {
	scope := core.CallScope{Project: "demo", Group: "support", Operation: "support.reply", Model: "small-1"}
	on := core.BudgetSpec{Match: core.BudgetScope{Caller: []string{"ci-bot"}}, Limit: 1, Hard: true}
	if !canMatch(on, scope, "fake-a", core.PayerOperator) {
		t.Error("a hard budget on caller ci-bot can match some call")
	}
	off := core.BudgetSpec{Exclude: core.BudgetScope{Caller: []string{""}}, Limit: 1, Hard: true}
	if !canMatch(off, scope, "fake-a", core.PayerOperator) {
		t.Error("a budget excluding the empty caller still matches a named caller")
	}
	both := core.BudgetSpec{Match: core.BudgetScope{Caller: []string{"ci-bot"}, Tenant: []string{"t-acme"}},
		Exclude: core.BudgetScope{Caller: []string{"ci-bot"}, Tenant: []string{"t-acme"}}, Limit: 1, Hard: true}
	if canMatch(both, scope, "fake-a", core.PayerOperator) {
		t.Error("a budget that excludes the only tenant and caller it matches can match")
	}
	other := core.BudgetSpec{Match: core.BudgetScope{Caller: []string{"ci-bot"}, Vendor: []string{"fake-b"}}, Limit: 1, Hard: true}
	if canMatch(other, scope, "fake-a", core.PayerOperator) {
		t.Error("a budget on caller ci-bot and vendor fake-b can match an entry on fake-a")
	}
}

// TestCanMatchAgreesWithMatchesCall holds the "can match" rule to MatchesCall: for a budget that names no
// tenant, it equals MatchesCall with any tenant; for every budget, it is true exactly when MatchesCall is
// true for some tenant, among the ones the budget names and a few it does not.
func TestCanMatchAgreesWithMatchesCall(t *testing.T) {
	res := checkResolved()
	scope := core.CallScope{Project: "p1", Group: res.Group, Operation: res.Operation, Variant: res.Variant, Model: res.ModelName}
	entries := []core.RouteVendor{{Vendor: "va"}, {Vendor: "vb"}, {Vendor: "vz"}, {Vendor: "va", Credential: "tk-1"}}
	for _, tc := range fallbackCases {
		for _, spec := range []core.BudgetSpec{tc.spec, tc.spec.Defaults()} {
			names := len(spec.Match.Tenant)+len(spec.Exclude.Tenant) > 0
			tenants := slices.Concat([]string{"t1", "t2", ""}, spec.Match.Tenant, spec.Exclude.Tenant)
			for _, rv := range entries {
				payer, _ := core.PayerOf(rv)
				got := canMatch(spec, scope, rv.Vendor, payer)
				some := false
				for _, tenant := range tenants {
					c := scope
					c.Tenant = tenant
					m := spec.MatchesCall(c, rv.Vendor, payer)
					some = some || m
					if !names && got != m {
						t.Errorf("%s, %s paid by %s, tenant %q: can match %v, MatchesCall %v", tc.name, rv.Vendor, payer, tenant, got, m)
					}
				}
				if got != some {
					t.Errorf("%s, %s paid by %s: can match %v, MatchesCall for some tenant %v", tc.name, rv.Vendor, payer, got, some)
				}
			}
		}
	}
}
