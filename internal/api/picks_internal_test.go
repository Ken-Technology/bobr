// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

func TestPickTenantRules(t *testing.T) {
	bound := core.Principal{Project: "demo", Name: "app", Kind: "key", Role: core.RoleCall, Tenant: "acme"}
	for _, c := range []struct {
		in, want string
		ok       bool
	}{{"", "acme", true}, {"acme", "acme", true}, {"beta", "beta", false}} {
		if got, ok := pickTenant(bound, c.in); got != c.want || ok != c.ok {
			t.Errorf("bound to acme, tenant %q: %q %v, want %q %v", c.in, got, ok, c.want, c.ok)
		}
	}
	unbound := bound
	unbound.Tenant = ""
	for _, tenant := range []string{"", "acme", "beta"} {
		if got, ok := pickTenant(unbound, tenant); got != tenant || !ok {
			t.Errorf("unbound, tenant %q: %q %v", tenant, got, ok)
		}
	}
	// pickInput answers the 403 of a bound key acting for another tenant, and sets the key's tenant on "".
	pk := core.Pick{Operation: "support.pickable", Tenant: "beta", Model: "alt-1"}
	if bad := pickInput(bound, &pk); bad == nil || bad.status != 403 || bad.code != "forbidden" || bad.message != errTenantBound.Error() {
		t.Errorf("a bound key for beta: %+v", bad)
	}
	pk = core.Pick{Operation: "support.pickable", Model: "alt-1"}
	if bad := pickInput(bound, &pk); bad != nil || pk.Tenant != "acme" {
		t.Errorf("a bound key with no tenant: %+v, tenant %q", bad, pk.Tenant)
	}
}

// TestPickChangeShapes: the dry run's change has the name, JSON and version the store writes for the same pick.
func TestPickChangeShapes(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	admin := core.APIKey{ID: core.NewID(), Project: "demo", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_demo"}
	if _, err := st.CreateProject(ctx, "demo", admin, "hash-demo", false); err != nil {
		t.Fatal(err)
	}
	a := New(Parts{Log: slog.New(slog.DiscardHandler), Clock: fixedClock{}, Store: st})
	audit := core.Audit{Reason: "test", Actor: "app", ActorKind: "key", OnBehalfOf: "OPS-1"}
	same := func(what string, dry, real *core.Change) {
		t.Helper()
		if dry.ID != 0 || dry.Project != real.Project || dry.Kind != real.Kind || dry.Name != real.Name || dry.Version != real.Version ||
			!bytes.Equal(dry.Before, real.Before) || !bytes.Equal(dry.After, real.After) || dry.Reason != real.Reason ||
			dry.Actor != real.Actor || dry.ActorKind != real.ActorKind || dry.OnBehalfOf != real.OnBehalfOf ||
			!dry.CreatedAt.Equal(fixedClock{}.Now()) {
			t.Errorf("%s:\n dry run %+v\n store   %+v", what, dry, real)
		}
	}
	for _, pk := range []core.Pick{
		{Project: "demo", Operation: "support.pickable", Tenant: "t2", Entity: "e9", Model: "alt-1"},
		{Project: "demo", Group: "support", Tenant: "t7", Model: "alt-1"},
	} {
		dry, err := a.pickDryRun(ctx, "demo", nil, &pk, audit)
		if err != nil {
			t.Fatal(err)
		}
		stored, real, err := st.PutPick(ctx, pk, audit)
		if err != nil {
			t.Fatal(err)
		}
		same("a new pick", dry, real)

		next := pk
		next.Model = "own-1"
		if dry, err = a.pickDryRun(ctx, "demo", stored, &next, audit); err != nil {
			t.Fatal(err)
		}
		if stored, real, err = st.PutPick(ctx, next, audit); err != nil {
			t.Fatal(err)
		}
		same("another model", dry, real)

		if dry, err = a.pickDryRun(ctx, "demo", stored, nil, audit); err != nil {
			t.Fatal(err)
		}
		if _, real, err = st.DeletePick(ctx, pk, audit); err != nil {
			t.Fatal(err)
		}
		same("a delete", dry, real)
	}
}

// pickPolicy is an allow-list of models, none of them own_key.
func pickPolicy(models ...string) *core.PickPolicy {
	p := &core.PickPolicy{Models: []core.PickModel{}}
	for _, m := range models {
		p.Models = append(p.Models, core.PickModel{Model: m})
	}
	return p
}

// TestPickAllowed checks every answer of the write check on a hand-built snapshot, the registry's own write checks
// aside.
func TestPickAllowed(t *testing.T) {
	chat, emb := []core.OperationType{core.TypeChat}, []core.OperationType{core.TypeEmbedding}
	route := []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "m"}}}}
	snap := &core.Snapshot{
		Project: "demo",
		Vendors: map[string]core.VendorSpec{"fake-a": {Adapter: "openai", BaseURL: "http://127.0.0.1:9/v1"}},
		Models: map[string]core.ModelSpec{
			"small-1": {Types: chat, Route: route}, "alt-1": {Types: chat, Route: route}, "own-1": {Types: chat, Route: route},
			"private-1": {Types: chat, Route: route}, "emb-1": {Types: emb, Route: route}, "emb-2": {Types: emb, Route: route},
		},
		Groups: map[string]core.GroupSpec{"support": {Settings: core.Settings{Picks: pickPolicy("alt-1", "emb-1", "alt-9")}}, "empty": {}},
		Operations: map[string]core.OperationSpec{
			"support.pickable": {Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: "small-1",
				Picks: pickPolicy("alt-1", "small-1", "own-1", "emb-1", "alt-9")}},
			"support.private": {Group: "empty", Type: core.TypeChat, Settings: core.Settings{Model: "private-1"}},
			"support.off":     {Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: "small-1", Picks: pickPolicy()}},
			"support.embed":   {Group: "empty", Type: core.TypeEmbedding, Settings: core.Settings{Model: "emb-1", Picks: pickPolicy("emb-2")}},
		},
		Overrides: []core.OverrideSpec{{Operation: "support.pickable", Tenant: "t5", Settings: core.Settings{Picks: pickPolicy("private-1")}}},
		Picks:     map[string]core.Pick{},
	}
	a := &API{}
	for _, c := range []struct {
		pk  core.Pick
		msg string
	}{
		{core.Pick{Operation: "support.pickable", Tenant: "t2", Model: "alt-1"}, ""},
		{core.Pick{Operation: "support.pickable", Tenant: "t2", Model: "small-1"}, ""},
		{core.Pick{Operation: "support.pickable", Tenant: "t2", Model: "byok-1"},
			"model byok-1 is not allowed for operation support.pickable; allowed: small-1, alt-1, own-1, emb-1, alt-9"},
		{core.Pick{Operation: "support.pickable", Tenant: "t2", Model: "alt-9"}, "model alt-9 is not registered"},
		{core.Pick{Operation: "support.pickable", Tenant: "t2", Model: "emb-1"}, "model emb-1 does not serve chat calls"},
		{core.Pick{Operation: "support.pickable", Tenant: "t5", Model: "private-1"}, ""},
		{core.Pick{Operation: "support.pickable", Tenant: "t5", Model: "alt-1"},
			"model alt-1 is not allowed for operation support.pickable; allowed: small-1, private-1"},
		{core.Pick{Operation: "support.private", Entity: "e1", Model: "alt-1"}, "operation support.private allows no picks"},
		{core.Pick{Operation: "support.private", Entity: "e1", Model: "private-1"}, ""},
		{core.Pick{Operation: "support.off", Tenant: "t2", Model: "alt-1"}, "operation support.off allows no picks"},
		{core.Pick{Operation: "support.embed", Tenant: "t2", Model: "emb-2"}, ""},
		{core.Pick{Operation: "support.embed", Tenant: "t2", Model: "alt-1"},
			"model alt-1 is not allowed for operation support.embed; allowed: emb-1, emb-2"},
		// A group pick checks only that the model is registered: the group's operations may be of any type.
		{core.Pick{Group: "support", Tenant: "t2", Model: "emb-1"}, ""},
		{core.Pick{Group: "support", Tenant: "t2", Model: "alt-9"}, "model alt-9 is not registered"},
		{core.Pick{Group: "support", Tenant: "t2", Model: "own-1"}, "model own-1 is not allowed for group support; allowed: alt-1, emb-1, alt-9"},
		{core.Pick{Group: "empty", Tenant: "t2", Model: "alt-1"}, "group empty allows no picks"},
	} {
		c.pk.Project = "demo"
		msg, err := a.pickAllowed(snap, c.pk)
		if err != nil || msg != c.msg {
			t.Errorf("%+v: %q, %v; want %q", c.pk, msg, err, c.msg)
		}
	}
	for _, pk := range []core.Pick{{Operation: "support.nope", Tenant: "t2", Model: "alt-1"}, {Group: "nope", Tenant: "t2", Model: "alt-1"}} {
		if _, err := a.pickAllowed(snap, pk); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("%+v: %v, want ErrNotFound", pk, err)
		}
	}
}

// TestPickAllowedFamily: on an operation that names a family, a pick is checked against the family's current model,
// the model its calls run, as a call's own check is.
func TestPickAllowedFamily(t *testing.T) {
	chat := []core.OperationType{core.TypeChat}
	route := []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "m"}}}}
	snap := &core.Snapshot{
		Project: "demo",
		Vendors: map[string]core.VendorSpec{"fake-a": {Adapter: "openai", BaseURL: "http://127.0.0.1:9/v1"}},
		Models:  map[string]core.ModelSpec{"swift-2": {Types: chat, Route: route}, "alt-1": {Types: chat, Route: route}},
		Groups:  map[string]core.GroupSpec{"support": {}},
		Operations: map[string]core.OperationSpec{"support.reply": {Group: "support", Type: core.TypeChat,
			Settings: core.Settings{Model: "swift", Picks: pickPolicy("alt-1")}}},
		Families: map[string]core.FamilySpec{"swift": {CatalogFamily: "acme/swift", Current: "swift-2", Follow: "latest"}},
		Picks:    map[string]core.Pick{},
	}
	a := &API{}
	for _, c := range []struct {
		model, msg string
	}{
		{"alt-1", ""},
		{"swift-2", ""},
		{"byok-1", "model byok-1 is not allowed for operation support.reply; allowed: swift-2, alt-1"},
	} {
		msg, err := a.pickAllowed(snap, core.Pick{Project: "demo", Operation: "support.reply", Tenant: "t2", Model: c.model})
		if err != nil || msg != c.msg {
			t.Errorf("pick %s: %q, %v; want %q", c.model, msg, err, c.msg)
		}
	}
}
