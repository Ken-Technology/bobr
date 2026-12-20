// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package thinking

import (
	"maps"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
)

// LevelSend is what one route entry is sent for one level asked.
type LevelSend struct {
	Level core.ThinkingLevel `json:"level"`
	Sent  core.ThinkingLevel `json:"sent"` // "" sends no thinking control
	Word  string             `json:"word"` // the vendor's word for Sent (WireOf); "" when nothing is sent
	Wire  string             `json:"wire"` // the request fields that carry it (WireText); "" when none
}

// VendorThinking is one entry of a model's route, with what it is sent for each of the six levels, in ladder order.
type VendorThinking struct {
	Vendor      string      `json:"vendor"`
	VendorModel string      `json:"vendor_model"`
	Tier        int         `json:"tier"` // 0 for the route's first tier, as call rows count it
	Lane        string      `json:"lane"`
	Sends       []LevelSend `json:"sends"`
}

// ModelThinking is one chat model or family: the levels its model has and each route entry's words.
type ModelThinking struct {
	Name    string               `json:"name"`   // the model's or the family's name
	Model   string               `json:"model"`  // the model it runs: a family's current model
	Levels  []core.ThinkingLevel `json:"levels"` // LevelsOf the model; empty for no thinking control
	Vendors []VendorThinking     `json:"vendors"`
}

// ModelsThinking is every chat model and family of reg, sorted by name, with what each route entry is sent for
// each level asked (SentAt with no max tokens of a call's own: only an entry's own max_tokens steps a level down)
// in its vendor's words (WireOf, by the vendor's adapter, the dialect the vendor and the entry merge to, and the
// budgets the entry runs by). A family whose current model is missing or serves no chat is left out.
func ModelsThinking(reg Registry, vendors map[string]core.VendorSpec) []ModelThinking {
	names := slices.Concat(slices.Collect(maps.Keys(reg.Models)), slices.Collect(maps.Keys(reg.Families)))
	slices.Sort(names)
	out := []ModelThinking{}
	for _, name := range slices.Compact(names) {
		model, spec, _, ok := reg.ModelOf(name)
		if !ok || !slices.Contains(spec.Types, core.TypeChat) {
			continue
		}
		mt := ModelThinking{Name: name, Model: model, Levels: LevelsOf(spec), Vendors: []VendorThinking{}}
		if mt.Levels == nil {
			mt.Levels = []core.ThinkingLevel{}
		}
		sent := make([][]Sent, len(core.ThinkingLadder))
		for i, l := range core.ThinkingLadder {
			sent[i] = SentAt(spec, l, 0)
		}
		k := 0 // the entry's index in SentAt's answer, which walks the route in this order
		for _, tier := range spec.Route {
			for _, rv := range tier.Vendors {
				at := sent[0][k]
				vt := VendorThinking{Vendor: at.Vendor, VendorModel: at.VendorModel, Tier: at.Tier, Lane: at.Lane,
					Sends: make([]LevelSend, 0, len(core.ThinkingLadder))}
				v := vendors[rv.Vendor]
				d := core.MergeDialect(v.Dialect, rv.Dialect)
				budgets := rv.CapabilitiesOf(spec.Capabilities).ThinkingBudgets
				for i, l := range core.ThinkingLadder {
					s := sent[i][k].Level
					w := WireOf(v.Adapter, d, budgets, s)
					vt.Sends = append(vt.Sends, LevelSend{Level: l, Sent: s, Word: w.Word, Wire: WireText(w.Fields)})
				}
				mt.Vendors = append(mt.Vendors, vt)
				k++
			}
		}
		out = append(out, mt)
	}
	return out
}
