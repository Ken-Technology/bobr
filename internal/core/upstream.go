// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import "cmp"

// Upstream rules: what bobr does with each kind of change it finds upstream (a vendor's price, a newer version, a
// model new at a vendor, a change of limits). A project sets one rule per kind at settings.catalog.upstream, and a
// vendor may override any of them in its own upstream block. Retirements and ids a vendor no longer lists have no
// rule: they always show.

// The values of an upstream rule. An unset rule is ask, in every project, new or old.
const (
	UpstreamAsk    = "ask"    // the change waits in the inbox; nothing changes until a person applies it
	UpstreamAuto   = "auto"   // bobr applies it as an audited change and lists it with an undo
	UpstreamIgnore = "ignore" // bobr does nothing
)

// UpstreamRules is one rule per kind of upstream change; "" is unset.
type UpstreamRules struct {
	PriceChange  string `json:"price_change,omitempty"`  // a vendor's price for a model in use changed; a price set by hand always asks
	NewVersion   string `json:"new_version,omitempty"`   // a vendor lists a newer version of a model in use; auto adds the model, never moves an operation
	NewModel     string `json:"new_model,omitempty"`     // a vendor lists a model it did not list before
	LimitsChange string `json:"limits_change,omitempty"` // a model's context window or max output changed; a feature change always asks
}

// For is the rule of kind: price_change, new_version, new_model or limits_change. "" when that rule is unset or kind
// is none of the four.
func (r UpstreamRules) For(kind string) string {
	switch kind {
	case "price_change":
		return r.PriceChange
	case "new_version":
		return r.NewVersion
	case "new_model":
		return r.NewModel
	case "limits_change":
		return r.LimitsChange
	}
	return ""
}

// UpstreamRule is the rule bobr follows for a change of kind at vendor: the vendor's own rule for kind when it sets
// one, else the project's, else ask. A kind outside the four, and a nil snapshot, are ask.
func UpstreamRule(snap *Snapshot, kind, vendor string) string {
	if snap == nil {
		return UpstreamAsk
	}
	if v, ok := snap.Vendors[vendor]; ok && v.Upstream != nil {
		if r := v.Upstream.For(kind); r != "" {
			return r
		}
	}
	return cmp.Or(snap.Settings.Catalog.Upstream.For(kind), UpstreamAsk)
}

// validate checks that each rule is unset, ask, auto or ignore. field is where the block sits: "upstream" on a
// vendor, "catalog.upstream" on the settings.
func (r UpstreamRules) validate(p *problems, field string) {
	for _, f := range []struct{ name, rule string }{
		{"price_change", r.PriceChange}, {"new_version", r.NewVersion}, {"new_model", r.NewModel}, {"limits_change", r.LimitsChange},
	} {
		switch f.rule {
		case "", UpstreamAsk, UpstreamAuto, UpstreamIgnore:
		default:
			p.add(field+"."+f.name, "must be ask, auto or ignore, got %q", f.rule)
		}
	}
}
