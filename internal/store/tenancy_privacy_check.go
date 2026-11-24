// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// privacyCheckKinds are the kinds whose writes can change what an operation requires or which vendors meet it.
// A write of no other kind skips the privacy check.
var privacyCheckKinds = []core.Kind{
	core.KindVendor, core.KindModel, core.KindGroup, core.KindOperation, core.KindSettings,

	// catalog: a family stands for its current model
	core.KindFamily,
}

// checkPrivacyWrite refuses a registry write that leaves a privacy claim or requirement the project may not hold.
// before and after are the project's live objects without and with the write; changed are its puts. Only a
// problem the write adds refuses it, so one already there never blocks an unrelated write. It refuses, with
// ErrInvalid:
//
//   - a request claim, on a vendor or a route entry, whose vendor's adapter does not send request fields;
//   - an operation's or a variant's own requirement (from the project defaults, its group, the operation, the
//     variant) that no vendor of its route meets.
//
// Overrides are not checked here: they apply across operations, and a call fails closed on them. The privacy
// check lists each pair that would.
func checkPrivacyWrite(before, after map[objKey]json.RawMessage, changed []core.PutObject) error {
	if !slices.ContainsFunc(changed, func(p core.PutObject) bool { return slices.Contains(privacyCheckKinds, p.Kind) }) {
		return nil
	}
	was, is := privacySnapshot(before), privacySnapshot(after)

	known := map[string]bool{}
	for _, line := range core.RequestClaimProblems(was) {
		known[line] = true
	}
	var msgs []string
	for _, line := range core.RequestClaimProblems(is) {
		if !known[line] {
			msgs = append(msgs, line)
		}
	}
	if len(msgs) > 0 {
		return core.Errorf(core.ErrInvalid, "%s", strings.Join(msgs, "; "))
	}

	// A pair is the same problem while its operation and its requirement stay: a write that changes only its
	// reasons, such as a new unmet vendor on its route, adds none.
	key := func(p core.PrivacyUnmetPair) string { return p.Operation + "\x00" + p.Need }
	unmet := map[string]bool{}
	for _, p := range core.PrivacyCheck(was, nil, core.PrivacyCheckFilter{}).Unmet {
		unmet[key(p)] = true
	}
	for _, p := range core.PrivacyCheck(is, nil, core.PrivacyCheckFilter{}).Unmet {
		if p.Override != "" || unmet[key(p)] {
			continue
		}
		scope := "operation"
		if strings.Contains(p.Operation, "/") {
			scope = "variant"
		}
		msgs = append(msgs, fmt.Sprintf("%s %s requires %s; model %s has no vendor that meets it: %s",
			scope, p.Operation, p.Need, p.Model, strings.Join(p.Reasons, ", ")))
	}
	if len(msgs) > 0 {
		return core.Errorf(core.ErrInvalid, "%s", strings.Join(msgs, "; "))
	}
	return nil
}

// privacySnapshot decodes the objects the privacy check reads into a snapshot: the settings, vendors, models,
// families, groups and operations. Overrides are left out, since the write-time check skips them. An object that
// does not decode is left out too: another check refuses it.
func privacySnapshot(objs map[objKey]json.RawMessage) *core.Snapshot {
	snap := &core.Snapshot{Vendors: map[string]core.VendorSpec{}, Models: map[string]core.ModelSpec{},
		Families: map[string]core.FamilySpec{}, Groups: map[string]core.GroupSpec{}, Operations: map[string]core.OperationSpec{}}
	for k, spec := range objs {
		if !slices.Contains(privacyCheckKinds, k.Kind) {
			continue
		}
		decoded, err := core.DecodeSpec(k.Kind, spec)
		if err != nil {
			continue
		}
		switch v := decoded.(type) {
		case *core.SettingsSpec:
			snap.Settings = *v
		case *core.VendorSpec:
			snap.Vendors[k.Name] = *v
		case *core.ModelSpec:
			snap.Models[k.Name] = *v
		case *core.FamilySpec:
			snap.Families[k.Name] = *v
		case *core.GroupSpec:
			snap.Groups[k.Name] = *v
		case *core.OperationSpec:
			snap.Operations[k.Name] = *v
		}
	}
	return snap
}
