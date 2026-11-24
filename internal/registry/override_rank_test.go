// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package registry_test

import (
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// TestOverrideRankOrder: for tenant t1 and entity e1 on support.reply in group support, overrides apply from the
// widest to the narrowest, a project-wide override below a group or operation override of the same tenant and
// entity. Each override sets max_tokens to its place in the order, so the narrowest one in force wins.
func TestOverrideRankOrder(t *testing.T) {
	order := []core.OverrideSpec{
		{Tenant: "t1"},
		{Tenant: "t1", Group: "support"},
		{Tenant: "t1", Operation: "support.reply"},
		{Entity: "e1"},
		{Entity: "e1", Group: "support"},
		{Entity: "e1", Operation: "support.reply"},
		{Tenant: "t1", Entity: "e1"},
		{Tenant: "t1", Entity: "e1", Group: "support"},
		{Tenant: "t1", Entity: "e1", Operation: "support.reply"},
	}
	for i := range order {
		order[i].Settings.MaxTokens = 10 + i
	}
	snap := resolveSnap()
	in := core.ResolveInput{Project: "demo", Operation: "support.reply", Type: core.TypeChat, Tenant: "t1", Entity: "e1"}
	// With the first n overrides in force, given narrowest first so the input order never decides, the n-th wins.
	for n := len(order); n > 0; n-- {
		snap.Overrides = nil
		for i := n - 1; i >= 0; i-- {
			snap.Overrides = append(snap.Overrides, order[i])
		}
		res, err := registry.ResolveFrom(snap, in)
		if err != nil {
			t.Fatal(err)
		}
		if want := 10 + n - 1; res.Settings.MaxTokens != want {
			t.Errorf("with the %d widest overrides: max_tokens %d, want %d", n, res.Settings.MaxTokens, want)
		}
	}

	// A project-wide override applies to an operation in no group, and to one the registry does not know.
	snap.Overrides = []core.OverrideSpec{{Tenant: "t1", Settings: core.Settings{MaxTokens: 77}}, {Tenant: "t1", Group: "support", Settings: core.Settings{MaxTokens: 88}}}
	snap.Operations["loose.op"] = core.OperationSpec{Type: core.TypeChat, Settings: core.Settings{Model: "small-2"}}
	for _, c := range []core.ResolveInput{
		{Project: "demo", Operation: "loose.op", Type: core.TypeChat, Tenant: "t1"},
		{Project: "demo", Operation: "new.op", RequestedModel: "small-2", Type: core.TypeChat, Tenant: "t1"},
	} {
		res, err := registry.ResolveFrom(snap, c)
		if err != nil {
			t.Fatal(err)
		}
		if res.Settings.MaxTokens != 77 {
			t.Errorf("%s: max_tokens %d, want the project-wide 77", c.Operation, res.Settings.MaxTokens)
		}
	}
	// Another tenant's call gets neither.
	res, err := registry.ResolveFrom(snap, core.ResolveInput{Project: "demo", Operation: "support.reply", Type: core.TypeChat, Tenant: "t2"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Settings.MaxTokens != 200 {
		t.Errorf("tenant t2: max_tokens %d, want the group's 200", res.Settings.MaxTokens)
	}
}
