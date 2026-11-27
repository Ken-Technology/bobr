// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"fmt"
	"maps"
	"slices"
)

// tenancy: the privacy check. It lists the requirements the registry sets, the vendors that meet each, and every
// pair no vendor meets, so a requirement that would fail closed on every call is found before a call makes it.
// The store runs it at write time on the operations' own requirements; GET /admin/v1/privacy/check answers it.

// PrivacyRequirement is one operation's or variant's merged requirement and the vendors of its route that meet it.
type PrivacyRequirement struct {
	Scope string   `json:"scope"`  // "operation support.private" or "variant support.private/b"
	Need  string   `json:"need"`   // header form
	MetBy []string `json:"met_by"` // vendor names, sorted; [] when none
}

// PrivacyUnmetPair is a requirement no vendor of the route meets: an override and an operation it reaches, or an
// operation's (or variant's) own requirement.
type PrivacyUnmetPair struct {
	Override  string   `json:"override"` // "" for the operation's own requirement
	Operation string   `json:"operation"`
	Need      string   `json:"need"`
	Reasons   []string `json:"reasons"` // "fake-a (region: none declared)", one per route entry
	// Model is the model whose route was checked. Not in the answer: the store's refusal names it.
	Model string `json:"-"`
}

// PrivacyReport is the answer of the privacy check.
type PrivacyReport struct {
	Requirements []PrivacyRequirement `json:"requirements"` // never null
	Unmet        []PrivacyUnmetPair   `json:"unmet"`        // never null
	// Skipped names each settings, group, operation and override object this server cannot read, as
	// "<kind> <name>", whatever the filter: the check cannot see what it requires. Never null.
	Skipped []string `json:"skipped"`
}

// PrivacyCheckFilter narrows the privacy check; "" does not filter.
type PrivacyCheckFilter struct{ Operation, Tenant string }

// PrivacyCheck lists the requirements of snap and every pair no vendor meets. overrides are the snapshot's
// overrides by name (the snapshot keeps them without names).
//
// Each operation (sorted by name) with a merged requirement lists one requirement, and each of its variants one
// more; one that nothing meets is also an unmet pair with override "". Then each override (sorted by name) is
// merged on top of each operation it reaches, and a requirement that nothing meets is an unmet pair. An override
// that sets no privacy, model or vendor order changes nothing the operation's own entry has not said, so it adds
// no pair. An operation whose model or route cannot be built is the refs check's business and is skipped. Last,
// each object of a kind that can set a requirement and that the snapshot skipped (snap.SkippedNames) is listed in
// Skipped.
func PrivacyCheck(snap *Snapshot, overrides map[string]OverrideSpec, f PrivacyCheckFilter) PrivacyReport {
	rep := PrivacyReport{Requirements: []PrivacyRequirement{}, Unmet: []PrivacyUnmetPair{}, Skipped: []string{}}
	for _, kind := range []Kind{KindSettings, KindGroup, KindOperation, KindOverride} {
		for _, name := range snap.SkippedNames[kind] {
			rep.Skipped = append(rep.Skipped, string(kind)+" "+name)
		}
	}
	var ops []string
	for _, name := range slices.Sorted(maps.Keys(snap.Operations)) {
		if f.Operation == "" || name == f.Operation {
			ops = append(ops, name)
		}
	}
	for _, name := range ops {
		op := snap.Operations[name]
		own := func(scope, label string, variant *Variant) {
			need, model, route, ok := operationNeed(snap, name, variant, nil)
			if !ok || need.Empty() {
				return
			}
			metBy, reasons := meets(snap, need, route)
			rep.Requirements = append(rep.Requirements, PrivacyRequirement{Scope: scope + " " + label, Need: need.String(), MetBy: metBy})
			if len(metBy) == 0 {
				rep.Unmet = append(rep.Unmet, PrivacyUnmetPair{Operation: label, Need: need.String(), Reasons: reasons, Model: model})
			}
		}
		own("operation", name, nil)
		for i := range op.Variants {
			own("variant", name+"/"+op.Variants[i].Name, &op.Variants[i])
		}
	}
	for _, oname := range slices.Sorted(maps.Keys(overrides)) {
		o := overrides[oname]
		if f.Tenant != "" && o.Tenant != f.Tenant {
			continue
		}
		if o.Settings.Privacy.Empty() && o.Settings.Model == "" && len(o.Settings.Vendors) == 0 {
			continue
		}
		for _, name := range ops {
			if !overrideReaches(o, name, snap.Operations[name].Group) {
				continue
			}
			need, model, route, ok := operationNeed(snap, name, nil, &o.Settings)
			if !ok || need.Empty() {
				continue
			}
			if metBy, reasons := meets(snap, need, route); len(metBy) == 0 {
				rep.Unmet = append(rep.Unmet, PrivacyUnmetPair{Override: oname, Operation: name, Need: need.String(), Reasons: reasons, Model: model})
			}
		}
	}
	return rep
}

// overrideReaches reports whether o applies to the operation op of group: one that names an operation reaches
// it, one that names a group each operation of that group, and one that names neither every operation.
func overrideReaches(o OverrideSpec, op, group string) bool {
	switch {
	case o.Operation != "":
		return o.Operation == op
	case o.Group != "":
		return o.Group == group
	}
	return true
}

// operationNeed merges the settings of op as a call would, without a resolver: the project defaults, its group,
// the operation, then variant and then extra (one override's settings) when they are not nil. It answers the
// merged requirement, the model and the route a live call runs on. ok is false when the model or the route
// cannot be built. A family name stands for the family's current model, as on the call path. An operation in
// group unsorted runs the model each call names unless the operation, variant or extra sets one, so its model
// is not known here: ok is false.
func operationNeed(snap *Snapshot, op string, variant *Variant, extra *Settings) (need *PrivacyNeed, model string, route []Tier, ok bool) {
	spec, found := snap.Operations[op]
	if !found {
		return nil, "", nil, false
	}
	s := mergeOperation(snap, spec, variant, extra)
	need, model = s.Privacy, s.Model
	if spec.Group == UnsortedGroup && spec.Settings.Model == "" && (variant == nil || variant.Settings.Model == "") &&
		(extra == nil || extra.Model == "") {
		return need, model, nil, false
	}
	m, found := snap.Models[model]
	if !found {
		fam, isFamily := snap.Families[model]
		if m, found = snap.Models[fam.Current]; !isFamily || !found {
			return need, model, nil, false
		}
	}
	route, err := EffectiveRoute(model, m.Route, s.Vendors)
	if err != nil {
		return need, model, nil, false
	}
	return need, model, route, true
}

// mergeOperation is the settings a call to the operation spec runs with: the project defaults, its group, the
// operation, then variant and then extra when they are not nil.
func mergeOperation(snap *Snapshot, spec OperationSpec, variant *Variant, extra *Settings) Settings {
	s := snap.Settings.Defaults
	if g, found := snap.Groups[spec.Group]; found {
		s = MergeSettings(s, g.Settings)
	}
	s = MergeSettings(s, spec.Settings)
	if variant != nil {
		s = MergeSettings(s, variant.Settings)
	}
	if extra != nil {
		s = MergeSettings(s, *extra)
	}
	return s
}

// meets checks each entry of route against need: an entry's own claims, else its vendor's, on its vendor's
// adapter. A met entry adds its vendor to metBy (sorted, no duplicates, [] when none); a failed one adds
// "<vendor> (<reason>)" to reasons, in route order.
func meets(snap *Snapshot, need *PrivacyNeed, route []Tier) (metBy []string, reasons []string) {
	metBy = []string{}
	for _, tier := range route {
		for _, rv := range tier.Vendors {
			v := snap.Vendors[rv.Vendor]
			claims := rv.Privacy
			if claims == nil {
				claims = v.Privacy
			}
			if _, reason, ok := CheckPrivacy(need, claims, v.Adapter); ok {
				metBy = append(metBy, rv.Vendor)
			} else {
				reasons = append(reasons, fmt.Sprintf("%s (%s)", rv.Vendor, reason))
			}
		}
	}
	slices.Sort(metBy)
	return slices.Compact(metBy), reasons
}

// RequestClaimProblems lists each vendor and route entry whose request claim its adapter does not send, sorted.
// A call that relies on such a claim would never get the fields it needs. A route entry whose vendor does not
// exist is the refs check's business and is skipped.
func RequestClaimProblems(snap *Snapshot) []string {
	byRequest := func(p *VendorPrivacy) bool {
		return p != nil && (p.ZDR == PrivacyRequest || p.NoTraining == PrivacyRequest)
	}
	const problem = "a request claim needs adapter %s to send request fields, and it does not declare that"
	var out []string
	for name, v := range snap.Vendors {
		if byRequest(v.Privacy) && !SendsPrivacyRequest(v.Adapter) {
			out = append(out, fmt.Sprintf("vendor %s: "+problem, name, v.Adapter))
		}
	}
	for name, m := range snap.Models {
		for _, tier := range m.Route {
			for _, rv := range tier.Vendors {
				v, found := snap.Vendors[rv.Vendor]
				if found && byRequest(rv.Privacy) && !SendsPrivacyRequest(v.Adapter) {
					out = append(out, fmt.Sprintf("model %s, vendor %s: "+problem, name, rv.Vendor, v.Adapter))
				}
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}
