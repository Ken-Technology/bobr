// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package registry_test

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// pickModels is the model names of a policy, "<nil>" for none.
func pickModels(p *core.PickPolicy) string {
	if p == nil {
		return "<nil>"
	}
	b, _ := json.Marshal(p.Models)
	return string(b)
}

func picks(models ...string) *core.PickPolicy {
	p := &core.PickPolicy{Models: []core.PickModel{}}
	for _, m := range models {
		p.Models = append(p.Models, core.PickModel{Model: m})
	}
	return p
}

func TestGroupSettings(t *testing.T) {
	snap := &core.Snapshot{
		Project:  "demo",
		Settings: core.SettingsSpec{Defaults: core.Settings{Model: "small-1", MaxTokens: 100, Picks: picks("default-1")}},
		Groups: map[string]core.GroupSpec{
			"support": {Settings: core.Settings{Picks: picks("alt-1")}},
			"billing": {},
		},
		Overrides: []core.OverrideSpec{
			{Group: "support", Tenant: "t5", Entity: "e1", Settings: core.Settings{Picks: picks("narrow-1")}},
			{Group: "support", Tenant: "t5", Settings: core.Settings{Picks: picks("byok-1"), MaxTokens: 50}},
			{Operation: "support.reply", Tenant: "t5", Settings: core.Settings{Picks: picks("op-1")}},
			{Group: "billing", Tenant: "t5", Settings: core.Settings{Picks: picks("billing-1")}},
			{Group: "support", Tenant: "t6", Settings: core.Settings{Picks: picks()}}, // picks off for t6
		},
	}
	before, _ := json.Marshal(snap)
	for _, c := range []struct {
		group, tenant, entity string
		want                  string
	}{
		{"support", "", "", `[{"model":"alt-1"}]`},        // the group's list over the defaults
		{"support", "t4", "", `[{"model":"alt-1"}]`},      // another tenant's overrides do not apply
		{"support", "t5", "", `[{"model":"byok-1"}]`},     // the tenant's override replaces it; the operation's is ignored
		{"support", "t5", "e1", `[{"model":"narrow-1"}]`}, // tenant and entity beat tenant alone
		{"support", "", "e1", `[{"model":"alt-1"}]`},      // the entity alone matches no override
		{"billing", "", "", `[{"model":"default-1"}]`},    // a group with no list inherits the defaults
		{"billing", "t5", "", `[{"model":"billing-1"}]`},  // its own override
		{"support", "t6", "", `[]`},                       // picks off for t6 everywhere
		{"nope", "", "", `[{"model":"default-1"}]`},       // a group that does not exist: the defaults
	} {
		s := registry.GroupSettings(snap, c.group, c.tenant, c.entity)
		if got := pickModels(s.Picks); got != c.want {
			t.Errorf("group %s, tenant %q, entity %q: picks %s, want %s", c.group, c.tenant, c.entity, got, c.want)
		}
		if s.Model != "small-1" {
			t.Errorf("group %s: model %q, want the default small-1", c.group, s.Model)
		}
	}
	if s := registry.GroupSettings(snap, "support", "t5", ""); s.MaxTokens != 50 {
		t.Errorf("the override's max tokens: %d, want 50", s.MaxTokens)
	}
	if after, _ := json.Marshal(snap); !bytes.Equal(after, before) {
		t.Errorf("GroupSettings wrote to the snapshot:\n got  %s\n want %s", after, before)
	}
}
