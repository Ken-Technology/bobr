// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"encoding/json"
	"slices"
	"testing"
)

// TestTenancyNeedsAdminLoosen: adding or narrowing a requirement needs change; removing or widening one, and any
// route entry claim change, needs admin.
func TestTenancyNeedsAdminLoosen(t *testing.T) {
	op := func(settings string) string {
		return `{"group":"support","type":"chat","settings":{"model":"private-1"` + settings + `}}`
	}
	const (
		plainModel = `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a"}]}]}`
		claimModel = `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a","privacy":{"zdr":"account","evidence":"x"}}]}]}`
		override   = `{"tenant":"t-eu","settings":{"privacy":{"regions":["eu"]}}}`
	)
	tests := []struct {
		name          string
		kind          Kind
		before, after string
		want          bool
	}{
		{"none to zdr", KindOperation, op(``), op(`,"privacy":{"zdr":true}`), false},
		{"zdr to none", KindOperation, op(`,"privacy":{"zdr":true}`), op(``), true},
		{"zdr to {}", KindOperation, op(`,"privacy":{"zdr":true}`), op(`,"privacy":{}`), true},
		{"zdr to zdr, no-training", KindOperation, op(`,"privacy":{"zdr":true}`), op(`,"privacy":{"zdr":true,"no_training":true}`), false},
		{"zdr to no-training", KindOperation, op(`,"privacy":{"zdr":true}`), op(`,"privacy":{"no_training":true}`), true},
		{"[eu] to [eu-west-1]", KindOperation, op(`,"privacy":{"regions":["eu"]}`), op(`,"privacy":{"regions":["eu-west-1"]}`), false},
		{"[eu-west-1] to [eu]", KindOperation, op(`,"privacy":{"regions":["eu-west-1"]}`), op(`,"privacy":{"regions":["eu"]}`), true},
		{"[eu] to none", KindOperation, op(`,"privacy":{"regions":["eu"]}`), op(``), true},
		{"[eu] to [eu, us]", KindOperation, op(`,"privacy":{"regions":["eu"]}`), op(`,"privacy":{"regions":["eu","us"]}`), true},
		{"[eu, us] to [eu]", KindOperation, op(`,"privacy":{"regions":["eu","us"]}`), op(`,"privacy":{"regions":["eu"]}`), false},
		{"an operation created with zdr", KindOperation, ``, op(`,"privacy":{"zdr":true}`), false},
		{"an operation with zdr deleted", KindOperation, op(`,"privacy":{"zdr":true}`), `null`, true},
		{"only the model changed", KindOperation, op(`,"privacy":{"zdr":true}`),
			`{"group":"support","type":"chat","settings":{"model":"alt-1","privacy":{"zdr":true}}}`, false},
		{"a variant with zdr removed", KindOperation,
			`{"group":"support","type":"chat","variants":[{"name":"a","weight":1,"settings":{"privacy":{"zdr":true}}},{"name":"b","weight":1}]}`,
			`{"group":"support","type":"chat","variants":[{"name":"b","weight":1}]}`, true},
		{"a variant gains zdr", KindOperation,
			`{"group":"support","type":"chat","variants":[{"name":"a","weight":1},{"name":"b","weight":1}]}`,
			`{"group":"support","type":"chat","variants":[{"name":"a","weight":1,"settings":{"privacy":{"zdr":true}}},{"name":"b","weight":1}]}`, false},
		{"a variant's zdr moved to the operation", KindOperation,
			`{"group":"support","type":"chat","variants":[{"name":"a","weight":1,"settings":{"privacy":{"zdr":true}}}]}`,
			`{"group":"support","type":"chat","settings":{"privacy":{"zdr":true}},"variants":[{"name":"a","weight":1}]}`, true},
		{"a group's requirement dropped", KindGroup, `{"settings":{"privacy":{"no_training":true}}}`, `{}`, true},
		{"a group's requirement added", KindGroup, `{}`, `{"settings":{"privacy":{"no_training":true}}}`, false},
		{"an override created with privacy", KindOverride, ``, override, false},
		{"an override with privacy deleted", KindOverride, override, `null`, true},
		{"an override with privacy deleted (empty)", KindOverride, override, ``, true},
		{"an override narrowed", KindOverride, override, `{"tenant":"t-eu","settings":{"privacy":{"zdr":true,"regions":["eu-west-1"]}}}`, false},
		{"an override moved to another tenant", KindOverride, override, `{"tenant":"t-us","settings":{"privacy":{"regions":["eu"]}}}`, true},
		{"an override moved to a group", KindOverride, override, `{"tenant":"t-eu","group":"support","settings":{"privacy":{"regions":["eu"]}}}`, true},
		{"an override without privacy moved", KindOverride, `{"tenant":"t1","settings":{"max_tokens":5}}`, `{"tenant":"t2","settings":{"max_tokens":5}}`, false},
		{"tenant_keys none to required", KindOperation, op(``), op(`,"tenant_keys":"required"`), false},
		{"tenant_keys none to off", KindOperation, op(``), op(`,"tenant_keys":"off"`), false},
		{"tenant_keys none to use", KindOperation, op(``), op(`,"tenant_keys":"use"`), false},
		{"tenant_keys required to none", KindOperation, op(`,"tenant_keys":"required"`), op(``), false},
		{"tenant_keys off to use on a group", KindGroup, `{"settings":{"tenant_keys":"off"}}`, `{"settings":{"tenant_keys":"use"}}`, false},
		{"an allow-list changed", KindOperation, op(``), op(`,"picks":{"models":[{"model":"alt-1"}]}`), false},
		{"a route entry gains privacy", KindModel, plainModel, claimModel, true},
		{"a route entry's privacy changed", KindModel, claimModel,
			`{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a","privacy":{"zdr":"account","evidence":"y"}}]}]}`, true},
		{"a route entry's claim moved to the batch lane", KindModel, claimModel,
			`{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a","lane":"batch","privacy":{"zdr":"account","evidence":"x"}}]}]}`, true},
		{"a route entry's lane spelled out", KindModel, claimModel,
			`{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a","lane":"sync","privacy":{"zdr":"account","evidence":"x"}}]}]}`, false},
		{"a model gains a plain tier", KindModel, plainModel,
			`{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a"}]},{"vendors":[{"vendor":"fake-b","vendor_model":"b"}]}]}`, false},
		{"a requirement that does not decode", KindOperation, op(``), op(`,"privacy":{"regions":"eu"}`), true},
		// The capture rules of NeedsAdmin still hold.
		{"capture turned off", KindOperation, op(``), op(`,"capture":false`), true},
		{"sensitive set", KindOperation, op(``), `{"group":"support","type":"chat","sensitive":true,"settings":{"model":"private-1"}}`, true},
	}
	for _, tc := range tests {
		if got := NeedsAdmin(tc.kind, json.RawMessage(tc.before), json.RawMessage(tc.after)); got != tc.want {
			t.Errorf("%s: NeedsAdmin = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestLooser(t *testing.T) {
	for _, c := range []struct {
		before, after string
		want          bool
	}{
		{"", "zdr", false},
		{"zdr", "", true},
		{"zdr, no-training", "zdr", true},
		{"no-training", "zdr", true},
		{"region=eu", "region=eu-west-1", false},
		{"region=eu", "region=eu-west-1, region=eu-central-1", false},
		{"region=eu-west-1", "region=eu", true},
		{"region=eu", "zdr", true},
		{"region=eu, region=us", "region=us", false},
	} {
		b, _ := ParsePrivacy(c.before)
		a, _ := ParsePrivacy(c.after)
		if got := looser(b, a); got != c.want {
			t.Errorf("looser(%q, %q) = %v, want %v", c.before, c.after, got, c.want)
		}
	}
	// Two region lists with nothing in common narrow to none, which allows no vendor: tighter, not looser.
	eu := &PrivacyNeed{Regions: []string{"eu"}}
	if looser(eu, Narrow(eu, &PrivacyNeed{Regions: []string{"us"}})) {
		t.Error("region=eu narrowed to none counts as looser")
	}
	if !looser(Narrow(eu, &PrivacyNeed{Regions: []string{"us"}}), eu) {
		t.Error("none widened to region=eu does not count as looser")
	}
}

// TestLoosenedOperations: the merged requirement an operation loses by leaving its group, or by being deleted,
// needs admin, which NeedsAdmin cannot see from the one object written.
func TestLoosenedOperations(t *testing.T) {
	zdr := &PrivacyNeed{ZDR: true}
	eu := &PrivacyNeed{Regions: []string{"eu"}}
	// was is checkSnap with group support requiring zdr; each case changes a copy of it.
	was := func() *Snapshot {
		snap := checkSnap()
		snap.Groups["support"] = GroupSpec{Settings: Settings{Privacy: zdr}}
		return snap
	}
	setOp := func(snap *Snapshot, name string, edit func(*OperationSpec)) *Snapshot {
		op := snap.Operations[name]
		edit(&op)
		snap.Operations[name] = op
		return snap
	}
	toBilling := func(op *OperationSpec) { op.Group = "billing" }
	deleted := func(snap *Snapshot, name string) *Snapshot { delete(snap.Operations, name); return snap }
	groupEU := map[string]OverrideSpec{"eu-support": {Tenant: "t-eu", Group: "support", Settings: Settings{Privacy: eu}}}
	opEU := map[string]OverrideSpec{"eu-mixed": {Tenant: "t-eu", Operation: "support.mixed", Settings: Settings{Privacy: eu}}}

	tests := []struct {
		name            string
		was, is         *Snapshot
		wasOver, isOver map[string]OverrideSpec
		want            []string
	}{
		{"nothing changed", was(), was(), nil, nil, nil},
		{"an operation leaves a group that requires zdr", was(), setOp(was(), "support.mixed", toBilling), nil, nil, []string{"support.mixed"}},
		{"an operation with its own zdr leaves it", was(), setOp(was(), "support.private", toBilling), nil, nil, nil},
		{"an operation is deleted", was(), deleted(was(), "support.mixed"), nil, nil, []string{"support.mixed"}},
		{"the group's requirement goes", was(), func() *Snapshot { s := was(); s.Groups["support"] = GroupSpec{}; return s }(), nil, nil,
			[]string{"support.mixed"}},
		{"to a group that requires the same", was(), func() *Snapshot {
			s := setOp(was(), "support.mixed", toBilling)
			s.Groups["billing"] = GroupSpec{Settings: Settings{Privacy: zdr}}
			return s
		}(), nil, nil, nil},
		{"only the model changes", was(), setOp(was(), "support.mixed", func(op *OperationSpec) { op.Settings.Model = "private-1" }), nil, nil, nil},
		{"a region nothing meets is tighter", func() *Snapshot {
			s := checkSnap()
			s.Groups["support"] = GroupSpec{Settings: Settings{Privacy: eu}}
			return s
		}(),
			func() *Snapshot {
				s := checkSnap()
				s.Groups["support"] = GroupSpec{Settings: Settings{Privacy: eu}}
				return setOp(s, "support.mixed", func(op *OperationSpec) { op.Settings.Privacy = &PrivacyNeed{Regions: []string{"us"}} })
			}(), nil, nil, nil},
		{"a deleted operation keeps the project defaults", func() *Snapshot { s := checkSnap(); s.Settings.Defaults.Privacy = zdr; return s }(),
			func() *Snapshot {
				s := deleted(checkSnap(), "support.mixed")
				s.Settings.Defaults.Privacy = zdr
				return s
			}(), nil, nil, nil},
		{"a variant with its own requirement is removed", setOp(checkSnap(), "billing.run", func(op *OperationSpec) {
			op.Variants = []Variant{{Name: "a", Weight: 1}, {Name: "b", Weight: 1, Settings: Settings{Privacy: zdr}}}
		}), setOp(checkSnap(), "billing.run", func(op *OperationSpec) { op.Variants = []Variant{{Name: "a", Weight: 1}} }), nil, nil,
			[]string{"billing.run"}},
		{"a variant with no requirement of its own is removed", setOp(was(), "support.mixed", func(op *OperationSpec) {
			op.Variants = []Variant{{Name: "a", Weight: 1}, {Name: "b", Weight: 1}}
		}), setOp(was(), "support.mixed", func(op *OperationSpec) { op.Variants = []Variant{{Name: "a", Weight: 1}} }), nil, nil, nil},
		{"an operation leaves the group of a group override", checkSnap(), setOp(checkSnap(), "support.mixed", toBilling), groupEU, groupEU,
			[]string{"support.mixed"}},
		{"a deleted operation keeps the overrides that name it", checkSnap(), deleted(checkSnap(), "support.mixed"), opEU, opEU, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := LoosenedOperations(tt.was, tt.is, tt.wasOver, tt.isOver)
			if !slices.Equal(got, tt.want) {
				t.Errorf("LoosenedOperations = %q, want %q", got, tt.want)
			}
		})
	}
}
