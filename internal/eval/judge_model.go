// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// A judge's calibration holds while its model answers as it did when the calibration measured it. Every write of a
// model gives it a new version, a change of its limits or its price too, so a version that differs only says that
// something was written. judgeModelChange then reads the model at both versions from the change rows that wrote them
// (Store.GetObjectVersions: no change row is ever deleted, a rename relabels them to the new name, and a delete and
// create again continue the versions) and compares only the fields that change what a call sends or which models
// may answer it (answerFields). The judge's status (versionStatus) and the demote loop (demoteJudge) both ask it.

// judgeModelChange reports whether the judge's model answers differently now (its versions in snap) from when cal
// measured it, or cannot be compared, with a demotion's reason when it does (modelReason).
func judgeModelChange(ctx context.Context, s *Service, project, judge string, spec core.JudgeSpec, cal *core.Calibration,
	snap *core.Snapshot) (bool, string, error) {
	changed, what, known, err := modelDiffs(ctx, s, project, judge, spec, cal, snap)
	if err != nil || (known && len(changed) == 0) {
		return false, "", err
	}
	return true, modelReason(changed, what, known), nil
}

// modelDiffs answers the judge's models that answer differently now from when cal measured them, in panel order,
// with what changed in words by model (none for a model it cannot read at either version), and known false when it
// cannot tell: a panel whose calibration run, which holds each panel model's measured version, cannot be read. A
// model judge was measured at cal's model version; a panel's models at the versions cal's run copied, which a copy
// carried forward keeps. A vendor renamed since is compared under its name now.
func modelDiffs(ctx context.Context, s *Service, project, judge string, spec core.JudgeSpec, cal *core.Calibration,
	snap *core.Snapshot) (changed []string, what map[string][]string, known bool, err error) {
	if cal.JudgeModelVersion == judgeModelVersion(spec, snap) {
		return nil, nil, true, nil
	}
	models, measured := []string{spec.Model}, map[string]int64{spec.Model: cal.JudgeModelVersion}
	if spec.Model == "" {
		if measured = copiedVersions(ctx, s, project, judge, cal.RunID); measured == nil {
			return nil, nil, false, nil
		}
		models = spec.Panel
	}
	var refs []core.ObjectVersionRef
	for _, m := range models {
		if then, now := measured[m], snap.ModelVersion[m]; then != now {
			refs = append(refs, core.ObjectVersionRef{Name: m, Version: then}, core.ObjectVersionRef{Name: m, Version: now})
		}
	}
	rows, err := s.store.GetObjectVersions(ctx, project, core.KindModel, refs)
	if err != nil {
		return nil, nil, false, err
	}
	specs := map[core.ObjectVersionRef]core.ModelSpec{}
	for _, r := range rows {
		var m core.ModelSpec
		if json.Unmarshal(r.After, &m) == nil {
			specs[core.ObjectVersionRef{Name: r.Name, Version: r.Version}] = m
		}
	}
	what = map[string][]string{}
	for _, m := range models {
		then, now := measured[m], snap.ModelVersion[m]
		if then == now {
			continue
		}
		old, okOld := specs[core.ObjectVersionRef{Name: m, Version: then}]
		cur, okCur := specs[core.ObjectVersionRef{Name: m, Version: now}]
		var words []string
		if okOld && okCur {
			if words = modelChanges(renamedVendors(old, snap.FormerNames), cur); words == nil {
				continue
			}
		}
		changed, what[m] = append(changed, m), words
	}
	return changed, what, true, nil
}

// modelReason is a demotion's reason for a model change: "model judge-1 changed", then what changed when it is known
// ("model judge-1 changed: the vendor model at fake-a is now judge-1-v2"), for a model judge or a panel with one
// changed model; "models judge-3, judge-1 changed" for a panel with more, in panel order; "panel models changed" when
// a panel cannot be compared. changed is not empty when known.
func modelReason(changed []string, what map[string][]string, known bool) string {
	switch {
	case !known || len(changed) == 0:
		return "panel models changed"
	case len(changed) > 1:
		return "models " + strings.Join(changed, ", ") + " changed"
	}
	reason := "model " + changed[0] + " changed"
	if ws := what[changed[0]]; len(ws) > 0 {
		reason += ": " + sayList(ws)
	}
	return reason
}

// sayList joins words as a sentence lists them, three at most: "a", "a and b", "a, b and c", "a, b, c and 2 more".
func sayList(ws []string) string {
	switch {
	case len(ws) > 3:
		return strings.Join(ws[:3], ", ") + fmt.Sprintf(" and %d more", len(ws)-3)
	case len(ws) <= 1:
		return strings.Join(ws, "")
	}
	return strings.Join(ws[:len(ws)-1], ", ") + " and " + ws[len(ws)-1]
}

// answerFields is spec with only what changes what a call sends or which models may answer it: its types, its
// capabilities, and its route entries in order with what each is sent. Cleared, as what a call costs, how the route
// spreads, waits on and retries the same entries, or a label: the price, the family, the catalog link, the aliases,
// the context window, the reserve, each tier's pool, and each entry's weight, limits, error rules, price, input cap,
// rate limit, timeouts and retry budget. A field not cleared here counts, so a field added to the spec later ends a
// judge's trust until it is sorted.
func answerFields(spec core.ModelSpec) core.ModelSpec {
	spec.Family, spec.Catalog, spec.Aliases, spec.Price, spec.ReserveMS = "", "", nil, core.Price{}, 0
	spec.Capabilities.ContextWindow = 0
	route := make([]core.Tier, len(spec.Route))
	for i, t := range spec.Route {
		route[i] = t
		route[i].Pool, route[i].Vendors = nil, make([]core.RouteVendor, len(t.Vendors))
		for j, rv := range t.Vendors {
			rv.Lane = rv.LaneOf()
			rv.Weight, rv.Limits, rv.On, rv.Price, rv.MaxInputTokens, rv.RateLimit = 0, core.Limits{}, nil, nil, nil, ""
			rv.TimeoutMS, rv.FirstTokenMS, rv.FirstAnswerMS, rv.IdleMS, rv.RetryMS = 0, 0, 0, 0, 0
			if rv.Capabilities != nil {
				caps := *rv.Capabilities
				caps.ContextWindow = 0
				rv.Capabilities = &caps
			}
			route[i].Vendors[j] = rv
		}
	}
	spec.Route = route
	return spec
}

// renamedVendors is spec with each route entry's vendor under its name now (former), so a vendor's rename, which
// writes the model again, is no change. spec itself is left as it was.
func renamedVendors(spec core.ModelSpec, former core.FormerNames) core.ModelSpec {
	route := make([]core.Tier, len(spec.Route))
	for i, t := range spec.Route {
		route[i] = core.Tier{Vendors: slices.Clone(t.Vendors), Pool: t.Pool}
		for j, rv := range route[i].Vendors {
			if now, ok := former.Current(core.KindVendor, rv.Vendor); ok {
				route[i].Vendors[j].Vendor = now
			}
		}
	}
	spec.Route = route
	return spec
}

// routeEntry is a route entry with its tier and its key: its vendor, and its lane off the sync lane ("fake-a on the
// flex lane"). A route holds each vendor once per lane.
type routeEntry struct {
	tier int
	key  string
	rv   core.RouteVendor
}

// routeEntries is spec's route entries, tier by tier and in order within a tier.
func routeEntries(spec core.ModelSpec) []routeEntry {
	var out []routeEntry
	for i, t := range spec.Route {
		for _, rv := range t.Vendors {
			key := rv.Vendor
			if lane := rv.LaneOf(); lane != core.LaneSync {
				key += " on the " + lane + " lane"
			}
			out = append(out, routeEntry{tier: i, key: key, rv: rv})
		}
	}
	return out
}

// tiersOf is the keys of the entries held holds, tier by tier, the tiers left empty dropped.
func tiersOf(entries []routeEntry, held map[string]bool) [][]string {
	var out [][]string
	last := -1
	for _, e := range entries {
		if !held[e.key] {
			continue
		}
		if e.tier != last {
			out, last = append(out, nil), e.tier
		}
		out[len(out)-1] = append(out[len(out)-1], e.key)
	}
	return out
}

// modelChanges says in words what changed from old to now among the answer fields (answerFields), nil when nothing
// did: its types, its capabilities, then each entry of now's route in order (added, its vendor model, its thinking
// level, the rest of what it is sent), the entries taken out, and the order of the entries both hold.
func modelChanges(old, now core.ModelSpec) []string {
	a, b := answerFields(old), answerFields(now)
	if sameJSON(a, b) {
		return nil
	}
	var out []string
	if !sameJSON(a.Types, b.Types) {
		out = append(out, "its types changed")
	}
	if !sameJSON(a.Capabilities, b.Capabilities) {
		out = append(out, "its capabilities changed")
	}
	before, after := routeEntries(a), routeEntries(b)
	was := map[string]core.RouteVendor{}
	for _, e := range before {
		was[e.key] = e.rv
	}
	held := map[string]bool{}
	for _, e := range after {
		w, ok := was[e.key]
		if !ok {
			out = append(out, e.key+" was added to its route")
			continue
		}
		held[e.key] = true
		if w.VendorModel != e.rv.VendorModel {
			out = append(out, "the vendor model at "+e.key+" is now "+cmp.Or(e.rv.VendorModel, "the model's name"))
		}
		switch {
		case w.Reasoning == e.rv.Reasoning:
		case e.rv.Reasoning == core.ThinkingUnset:
			out = append(out, "the thinking level at "+e.key+" is no longer set")
		default:
			out = append(out, "the thinking level at "+e.key+" is now "+string(e.rv.Reasoning))
		}
		w.VendorModel, w.Reasoning = e.rv.VendorModel, e.rv.Reasoning
		if !sameJSON(w, e.rv) {
			out = append(out, "what bobr sends to "+e.key+" changed")
		}
	}
	for _, e := range before {
		if !held[e.key] {
			out = append(out, e.key+" was taken out of its route")
		}
	}
	if !slices.EqualFunc(tiersOf(before, held), tiersOf(after, held), slices.Equal) {
		out = append(out, "its route order changed")
	}
	if len(out) == 0 {
		out = append(out, "its route changed")
	}
	return out
}

// sameJSON reports whether a and b encode to the same JSON: a field left out and an empty one are alike.
func sameJSON(a, b any) bool {
	x, errX := json.Marshal(a)
	y, errY := json.Marshal(b)
	return errX == nil && errY == nil && bytes.Equal(x, y)
}
