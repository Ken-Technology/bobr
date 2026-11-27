// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package tenancy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// innerFunc is a fake inner resolver.
type innerFunc func(ctx context.Context, snap *core.Snapshot, in core.ResolveInput) (*core.Resolved, error)

func (f innerFunc) Resolve(ctx context.Context, snap *core.Snapshot, in core.ResolveInput) (*core.Resolved, error) {
	return f(ctx, snap, in)
}

// recorder is an inner resolver that runs registry.ResolveFrom and keeps its last answer and that answer's JSON
// as it was handed back, so a test can tell whether a step wrote into it.
type recorder struct {
	last *core.Resolved
	json []byte
}

func (r *recorder) Resolve(ctx context.Context, snap *core.Snapshot, in core.ResolveInput) (*core.Resolved, error) {
	res, err := registry.ResolveFrom(snap, in)
	if err != nil {
		return nil, err
	}
	r.last, r.json = res, mustJSON(res)
	return res, nil
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

// testSnap is a hand-built snapshot: vendors fake-a and fake-b; chat models small-1 (fake-a, then fake-b) and
// large-1 (fake-b, and a batch entry on fake-a), embedding model embed-1; operations support.reply on small-1 and
// secure.reply on small-1 with zero data retention required; tenant acme has a live key for fake-b, tenant beta
// one for fake-c, a vendor no route names.
func testSnap() *core.Snapshot {
	chat := []core.OperationType{core.TypeChat}
	entry := func(vendor, model string) core.RouteVendor {
		return core.RouteVendor{Vendor: vendor, VendorModel: model}
	}
	return &core.Snapshot{
		Project: "demo",
		Vendors: map[string]core.VendorSpec{
			"fake-a": {Adapter: "openai", BaseURL: "http://127.0.0.1:9/v1"},
			"fake-b": {Adapter: "anthropic", BaseURL: "http://127.0.0.1:9"},
		},
		Models: map[string]core.ModelSpec{
			"small-1": {Types: chat, Route: []core.Tier{{Vendors: []core.RouteVendor{entry("fake-a", "a-1")}}, {Vendors: []core.RouteVendor{entry("fake-b", "b-1")}}}},
			"large-1": {Types: chat, Route: []core.Tier{{Vendors: []core.RouteVendor{entry("fake-b", "b-2"),
				{Vendor: "fake-a", VendorModel: "a-2", Lane: core.LaneBatch}}}}},
			"embed-1": {Types: []core.OperationType{core.TypeEmbedding}, Route: []core.Tier{{Vendors: []core.RouteVendor{entry("fake-a", "e-1")}}}},
		},
		ModelVersion: map[string]int64{"small-1": 3, "large-1": 7, "embed-1": 1},
		Groups:       map[string]core.GroupSpec{"support": {}},
		Operations: map[string]core.OperationSpec{
			"support.reply": {Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: "small-1", Vendors: []string{"fake-a", "fake-b"}}},
			"secure.reply":  {Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: "small-1", Privacy: &core.PrivacyNeed{ZDR: true}}},
		},
		TenantKeys: map[string]core.TenantKey{
			"tk_1": {ID: "tk_1", Project: "demo", Tenant: "acme", Vendor: "fake-b", Mode: core.KeyModeFallback, Sealed: []byte{1}},
			"tk_2": {ID: "tk_2", Project: "demo", Tenant: "beta", Vendor: "fake-c", Mode: core.KeyModeFallback, Sealed: []byte{2}},
		},
		TenantKeyIDs: map[string]string{"acme\x00fake-b": "tk_1", "beta\x00fake-c": "tk_2"},
		Picks:        map[string]core.Pick{},
	}
}

// call is the input of a plain call to support.reply.
func call(edit ...func(*core.ResolveInput)) core.ResolveInput {
	in := core.ResolveInput{Project: "demo", Operation: "support.reply", Type: core.TypeChat, Tenant: "gamma", UnitKey: "u1"}
	for _, e := range edit {
		e(&in)
	}
	return in
}

// setSteps replaces steps until the test ends.
func setSteps(t *testing.T, s ...func(*state) error) {
	old := steps
	steps = s
	t.Cleanup(func() { steps = old })
}

func TestResolverPassesPlainCall(t *testing.T) {
	snap := testSnap()
	before := mustJSON(snap)
	rec := &recorder{}
	r := New(rec)
	for _, in := range []core.ResolveInput{call(), call(func(in *core.ResolveInput) { in.Tenant = "" }),
		call(func(in *core.ResolveInput) { in.Tenant = "beta" }),
		call(func(in *core.ResolveInput) { in.Privacy = &core.PrivacyNeed{} })} {
		res, err := r.Resolve(context.Background(), snap, in)
		if err != nil {
			t.Fatalf("tenant %q: %v", in.Tenant, err)
		}
		if res == rec.last {
			t.Fatal("the wrapper handed back the inner answer itself, not a copy")
		}
		if got := mustJSON(res); !bytes.Equal(got, rec.json) {
			t.Errorf("tenant %q: the answer changed:\n got  %s\n want %s", in.Tenant, got, rec.json)
		}
		if res.ConfigHash != rec.last.ConfigHash || registry.ConfigHash(res) != rec.last.ConfigHash {
			t.Errorf("tenant %q: config hash %s (recomputed %s), the inner's %s", in.Tenant, res.ConfigHash, registry.ConfigHash(res), rec.last.ConfigHash)
		}
	}

	// A step writes only into the copy: the inner answer and the snapshot keep their routes and vendors. With no
	// vendor order (the second call), the inner answer's route is the snapshot's own.
	setSteps(t, func(st *state) error {
		st.res.Model.Route[0].Vendors[0].Weight = 99
		st.res.Model.Route[0].Vendors = append(st.res.Model.Route[0].Vendors[:0], core.RouteVendor{Vendor: "fake-b", VendorModel: "x"})
		st.res.Model.Route = st.res.Model.Route[:1]
		delete(st.res.Vendors, "fake-b")
		return nil
	})
	for _, in := range []core.ResolveInput{call(), call(func(in *core.ResolveInput) { in.Operation, in.RequestedModel = "", "small-1" })} {
		res, err := r.Resolve(context.Background(), snap, in)
		if err != nil {
			t.Fatal(err)
		}
		if res.Model.Route[0].Vendors[0].Vendor != "fake-b" || len(res.Vendors) != 1 {
			t.Fatalf("the step's writes are not in the answer: %+v", res)
		}
		if got := mustJSON(rec.last); !bytes.Equal(got, rec.json) {
			t.Errorf("a step wrote into the inner answer:\n got  %s\n want %s", got, rec.json)
		}
		if got := mustJSON(snap); !bytes.Equal(got, before) {
			t.Errorf("a step wrote into the snapshot:\n got  %s\n want %s", got, before)
		}
	}
}

func TestResolverInnerError(t *testing.T) {
	want := errors.New("inner failed")
	res, err := New(innerFunc(func(context.Context, *core.Snapshot, core.ResolveInput) (*core.Resolved, error) {
		return nil, want
	})).Resolve(context.Background(), testSnap(), call())
	if res != nil || err != want {
		t.Fatalf("Resolve = %v, %v; want the inner error as it is", res, err)
	}
	res, err = New(&recorder{}).Resolve(context.Background(), testSnap(), call(func(in *core.ResolveInput) { in.Operation = "Bad Name" }))
	if res != nil || !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("an invalid operation: %v, %v", res, err)
	}
}

func TestResolverStubsFailClosed(t *testing.T) {
	r := New(&recorder{})
	resolve := func(in core.ResolveInput) error {
		t.Helper()
		res, err := r.Resolve(context.Background(), testSnap(), in)
		if err != nil && res != nil {
			t.Errorf("an error with an answer: %+v", res)
		}
		return err
	}
	wantInvalid := func(name string, err error, msg string) {
		t.Helper()
		if !errors.Is(err, core.ErrInvalid) || err.Error() != msg {
			t.Errorf("%s: %v, want ErrInvalid %q", name, err, msg)
		}
	}
	wantPrivacy := func(name string, err error) {
		t.Helper()
		var ve *core.VendorError
		if !errors.As(err, &ve) || ve.Kind != core.ErrPrivacy {
			t.Errorf("%s: %v, want a vendor error of kind privacy", name, err)
		}
	}

	if err, rf := resolve(call(func(in *core.ResolveInput) { in.Pick = "large-1" })), (*core.Refusal)(nil); !errors.As(err, &rf) || rf.Code != core.CodePickNotAllowed {
		t.Errorf("a call pick the list does not allow: %v, want a %s refusal", err, core.CodePickNotAllowed)
	}
	wantPrivacy("the call's own requirement", resolve(call(func(in *core.ResolveInput) { in.Privacy = &core.PrivacyNeed{Regions: []string{"eu"}} })))
	wantPrivacy("the operation's requirement", resolve(call(func(in *core.ResolveInput) { in.Operation = "secure.reply" })))
	wantPrivacy("an override's requirement", resolve(call(func(in *core.ResolveInput) {
		in.Override = &core.Settings{Privacy: &core.PrivacyNeed{NoTraining: true}}
	})))
	settingsPrivacy := New(innerFunc(func(ctx context.Context, snap *core.Snapshot, in core.ResolveInput) (*core.Resolved, error) {
		res, err := registry.ResolveFrom(snap, in)
		if err == nil {
			res.Settings.Privacy = &core.PrivacyNeed{ZDR: true}
		}
		return res, err
	}))
	_, err := settingsPrivacy.Resolve(context.Background(), testSnap(), call())
	wantPrivacy("Settings.Privacy from the inner resolver", err)
	{ // tenancy 09: the key step's guard holds until the call path opens tenant keys (task 03)
		oldOpens := callPathOpensKeys
		t.Cleanup(func() { callPathOpensKeys = oldOpens })
		callPathOpensKeys = func() bool { return false }
		wantInvalid("a tenant with a key for a route vendor", resolve(call(func(in *core.ResolveInput) { in.Tenant = "acme" })),
			"tenant keys are not built yet")
	}
	if err := resolve(call(func(in *core.ResolveInput) { in.Tenant = "beta" })); err != nil {
		t.Errorf("a tenant whose key is for another vendor: %v", err)
	}
}

func TestResolverRecoversPanic(t *testing.T) {
	var logs bytes.Buffer
	prev := slog.Default()
	t.Cleanup(func() { slog.SetDefault(prev) })
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	setSteps(t, func(*state) error { panic("the panic value: customer text") })
	res, err := New(&recorder{}).Resolve(context.Background(), testSnap(), call())
	if res != nil || err == nil || err.Error() != "bobr: the tenancy checks failed; nothing was sent" {
		t.Fatalf("Resolve = %v, %v", res, err)
	}
	if strings.Contains(err.Error(), "customer text") {
		t.Fatalf("the error holds the panic value: %v", err)
	}
	// The log names the frame that panicked, never the panic value.
	if log := logs.String(); !strings.Contains(log, "TestResolverRecoversPanic.func") || strings.Contains(log, "customer text") {
		t.Fatalf("the log: %s", log)
	}
}

func TestUsePick(t *testing.T) {
	snap := testSnap()
	before := mustJSON(snap.Models)
	res, err := registry.ResolveFrom(snap, call())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Settings.Vendors) == 0 {
		t.Fatal("support.reply has no vendor order to clear")
	}
	cp := *res
	cp.Model.Route = cloneRoute(res.Model.Route)
	st := &state{in: call(), snap: snap, res: &cp}
	if err := st.usePick("large-1"); err != nil {
		t.Fatal(err)
	}
	want := []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "b-2"}}}}
	if !reflect.DeepEqual(st.res.Model.Route, want) {
		t.Errorf("route = %+v, want the sync route of large-1", st.res.Model.Route)
	}
	if st.res.ModelName != "large-1" || st.res.ModelVersion != 7 || st.res.Settings.Model != "large-1" ||
		st.res.Settings.Vendors != nil || st.res.Picked != "large-1" {
		t.Errorf("after the pick: %+v", st.res)
	}
	st.res.Model.Route[0].Vendors[0].Weight = 99 // the pick's route is the answer's own
	if got := mustJSON(snap.Models); !bytes.Equal(got, before) {
		t.Errorf("the snapshot's models changed:\n got  %s\n want %s", got, before)
	}

	for _, model := range []string{"nope-1", "embed-1"} {
		st := &state{in: call(), snap: snap, res: &cp}
		if err := st.usePick(model); !errors.Is(err, core.ErrInvalid) {
			t.Errorf("pick %s: %v, want ErrInvalid", model, err)
		}
	}
}

func TestResolverOverrideModelSkipsPick(t *testing.T) {
	ran := map[string]int{}
	oldCall, oldStored := pickCallStep, pickStoredStep
	t.Cleanup(func() { pickCallStep, pickStoredStep = oldCall, oldStored })
	pickCallStep = func(*state) error { ran["call"]++; return errors.New("pickCall ran") }
	pickStoredStep = func(*state) error { ran["stored"]++; return errors.New("pickStored ran") }

	snap := testSnap()
	snap.Picks[core.PickKey("support.reply", "", "gamma", "")] = core.Pick{Project: "demo", Operation: "support.reply", Tenant: "gamma", Model: "small-1"}
	r := New(&recorder{})
	for _, in := range []core.ResolveInput{
		call(func(in *core.ResolveInput) { in.Override, in.Pick = &core.Settings{Model: "large-1"}, "small-1" }),
		call(func(in *core.ResolveInput) { in.Override = &core.Settings{Model: "large-1"} }),
	} {
		res, err := r.Resolve(context.Background(), snap, in)
		if err != nil || res.ModelName != "large-1" || res.Picked != "" {
			t.Fatalf("pick %q with an override model: %+v, %v", in.Pick, res, err)
		}
	}
	if len(ran) != 0 {
		t.Fatalf("a pick step ran under an override that names a model: %v", ran)
	}

	if _, err := r.Resolve(context.Background(), snap, call(func(in *core.ResolveInput) {
		in.Override, in.Pick = &core.Settings{MaxTokens: 5}, "small-1"
	})); err == nil || err.Error() != "pickCall ran" || ran["call"] != 1 {
		t.Fatalf("an override with no model and a call pick: %v, ran %v", err, ran)
	}
	if _, err := r.Resolve(context.Background(), snap, call(func(in *core.ResolveInput) {
		in.Override = &core.Settings{MaxTokens: 5}
	})); err == nil || err.Error() != "pickStored ran" || ran["stored"] != 1 {
		t.Fatalf("an override with no model and a stored pick: %v, ran %v", err, ran)
	}
}

func TestTenantHasKey(t *testing.T) {
	route := []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "a-1"}}}, {Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "b-1"}}}}
	for _, c := range []struct {
		tenant string
		route  []core.Tier
		want   bool
	}{
		{"acme", route, true},
		{"acme", route[:1], false}, // acme's key is for fake-b
		{"beta", route, false},     // beta's key is for fake-c
		{"gamma", route, false},    // no key
		{"", route, false},
	} {
		st := &state{in: core.ResolveInput{Tenant: c.tenant}, snap: testSnap()}
		if got := st.tenantHasKey(c.route); got != c.want {
			t.Errorf("tenant %q, %d tiers: %v, want %v", c.tenant, len(c.route), got, c.want)
		}
	}
	if (&state{in: core.ResolveInput{Tenant: "acme"}, snap: &core.Snapshot{}}).tenantHasKey(route) {
		t.Error("a snapshot with no keys has a key")
	}
}

// TestFailClosed: a route left with no entry is a refusal, of kind privacy when the call has a requirement.
func TestFailClosed(t *testing.T) {
	empty := &core.Resolved{ModelName: "small-1", Model: core.ModelSpec{Route: []core.Tier{{Vendors: nil}, {}}}}
	if err := (&state{res: empty}).failClosed(); !errors.Is(err, core.ErrInvalid) || err.Error() != "no vendor is left in the route of model small-1" {
		t.Errorf("no requirement: %v", err)
	}
	withNeed := *empty
	withNeed.Privacy = &core.PrivacyNeed{ZDR: true}
	var ve *core.VendorError
	if err := (&state{res: &withNeed}).failClosed(); !errors.As(err, &ve) || ve.Kind != core.ErrPrivacy {
		t.Errorf("a requirement: %v", err)
	}
	left := &core.Resolved{Model: core.ModelSpec{Route: []core.Tier{{}, {Vendors: []core.RouteVendor{{Vendor: "fake-a"}}}}}}
	if err := (&state{res: left}).failClosed(); err != nil {
		t.Errorf("an entry left: %v", err)
	}
}

func TestUnverified(t *testing.T) {
	got, err := Unverified{}.Verify(context.Background(), core.VendorSpec{Adapter: "openai"}, "sk-test")
	if got != "unverified" || err != nil {
		t.Fatalf("Verify = %q, %v", got, err)
	}
}

// TestResolverKeepsThePool: a pool tier keeps its pool block through the wrapper, so the pool router downstream
// sees it, and the config hash stays the inner's. A privacy requirement that drops an entry keeps the pool too.
func TestResolverKeepsThePool(t *testing.T) {
	snap := privacySnap()
	pool := &core.PoolSpec{Initial: 2, QueueMS: 500}
	snap.Models["pooled-1"] = core.ModelSpec{Types: []core.OperationType{core.TypeChat}, Route: []core.Tier{{Pool: pool,
		Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "m-1"}, {Vendor: "fake-z", VendorModel: "m-1"}}}}}
	snap.ModelVersion["pooled-1"] = 1
	snap.Operations["support.pooled"] = core.OperationSpec{Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: "pooled-1"}}
	rec := &recorder{}
	in := core.ResolveInput{Project: "demo", Operation: "support.pooled", Type: core.TypeChat}

	res, err := New(rec).Resolve(context.Background(), snap, in)
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Model.Route[0].Pool; got != pool {
		t.Errorf("pool = %+v, want the model's %+v", got, pool)
	}
	if got := mustJSON(res); !bytes.Equal(got, rec.json) {
		t.Errorf("the answer changed:\n got  %s\n want %s", got, rec.json)
	}
	if res.ConfigHash != rec.last.ConfigHash {
		t.Errorf("config hash %s, the inner's %s", res.ConfigHash, rec.last.ConfigHash)
	}

	in.Privacy = &core.PrivacyNeed{ZDR: true}
	res, err = New(rec).Resolve(context.Background(), snap, in)
	if err != nil {
		t.Fatal(err)
	}
	if v := res.Model.Route[0].Vendors; len(v) != 1 || v[0].Vendor != "fake-z" || res.Model.Route[0].Pool != pool {
		t.Errorf("with zdr required, tier = %+v, want fake-z alone, still the pool", res.Model.Route[0])
	}
}

// A tenant key never splits a config: support.byok for acme, on a fallback key, hashes as for gamma, which has no
// key. So does support.k on an exclusive key alone, whatever claims the key carries and with the route entry's own
// claims, so a rotation that changes the key's claims does not split it either.
func TestResolverHashIgnoresTenantKey(t *testing.T) {
	opensKeys(t, true)
	resolve := func(snap *core.Snapshot, operation, tenant string) *core.Resolved {
		t.Helper()
		res, err := New(&recorder{}).Resolve(context.Background(), snap, keysCall(operation, tenant, nil))
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	snap := keysSnap(core.KeyModeFallback, nil)
	keyed, plain := resolve(snap, "support.byok", "acme"), resolve(snap, "support.byok", "gamma")
	if got := credentials(keyed.Model.Route); !reflect.DeepEqual(got, [][]string{{"fake-k/tk_1"}, {"fake-k/"}, {"fake-a/"}}) {
		t.Fatalf("acme's route %v", got)
	}
	if keyed.ConfigHash == "" || keyed.ConfigHash != plain.ConfigHash {
		t.Errorf("a fallback key split the config: %s, %s with no key", keyed.ConfigHash, plain.ConfigHash)
	}
	for _, claims := range []*core.VendorPrivacy{nil, {ZDR: core.PrivacyAccount, Evidence: "the tenant's DPA"}} {
		snap := keysSnap(core.KeyModeExclusive, claims)
		snap.Models["konly-1"].Route[0].Vendors[0].Privacy = &core.VendorPrivacy{NoTraining: core.PrivacyAccount, Evidence: "the entry's"}
		keyed, plain := resolve(snap, "support.k", "acme"), resolve(snap, "support.k", "gamma")
		if got := credentials(keyed.Model.Route); !reflect.DeepEqual(got, [][]string{{"fake-k/tk_1"}}) {
			t.Fatalf("acme's route %v", got)
		}
		if keyed.ConfigHash != plain.ConfigHash {
			t.Errorf("an exclusive key with claims %+v split the config: %s, %s with no key", claims, keyed.ConfigHash, plain.ConfigHash)
		}
	}
}
