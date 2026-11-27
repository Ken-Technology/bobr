// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// Gate 50: the candidate keeps every call that resolves through the family working. A loss is a hold, which the
// planner's holdOrWait turns into one hold review item and one family.held notice; the gate only answers. Holds
// never come from price, and the gate makes no call.

func init() {
	registerGate(50, "capability", capabilityGate)
}

// capabilityLookback is how far back the ledger's input percentile reads.
const capabilityLookback = 30 * 24 * time.Hour

// capabilityFlags are the capabilities a call can ask for that the gate checks, by the names its reasons use: a model
// that has one, then a model or vendor that lacks it, fails the calls that use it.
var capabilityFlags = []struct {
	name string
	has  func(core.Capabilities) bool
}{
	{"tools", func(c core.Capabilities) bool { return c.Tools }},
	{"JSON schema", func(c core.Capabilities) bool { return c.JSONSchema }},
	{"streaming", func(c core.Capabilities) bool { return c.Streaming }},
}

// capabilityPercentile is the family's input percentile as gate 50 read it once for a plan, or the error reading it.
type capabilityPercentile struct {
	tokens int64
	err    error
}

// capabilityNeed is the modality an operation type needs, and on which side.
type capabilityNeed struct{ modality, side string }

// capabilityNeeds is the modality each operation type needs. A type it does not name is not checked.
var capabilityNeeds = map[core.OperationType]capabilityNeed{
	core.TypeChat:          {"text", "output"},
	core.TypeImage:         {"image", "output"},
	core.TypeSpeech:        {"audio", "output"},
	core.TypeTranscription: {"audio", "input"},
	core.TypeOCR:           {"image", "input"},
	core.TypeVideo:         {"video", "output"},
}

// capabilityUse is one way calls resolve through a family: an operation, or one of its variants, whose merged
// settings name the family; or an override that sets a vendor order such calls take.
type capabilityUse struct {
	Operation string             // "" for an override
	Type      core.OperationType // "" for an override
	Vendors   []string           // the merged vendor order; nil when none applies
	Label     string             // where Vendors was set, as reasons name it, such as "operation support.reply"
}

// capabilityUsers lists the uses of a family in a snapshot. An operation's settings merge as the resolver merges
// them (core.MergeSettings from the project defaults to the group, the operation and the variant, so the most
// specific level that sets model wins and a level that changes the model drops the vendor order it inherited); one
// whose model is then the family is a use, with its operation type and its vendor order. An embedding operation
// never resolves through a family. Then each override that sets a vendor order and either names the family as its
// model or sets no model and can apply to one of those operations; overrideNames are the snapshot's overrides'
// names, in order, for the labels ("an override" when a name is missing).
func capabilityUsers(snap *core.Snapshot, family string, overrideNames []string) []capabilityUse {
	type level struct {
		s     core.Settings
		label string
	}
	var uses []capabilityUse
	for _, name := range slices.Sorted(maps.Keys(snap.Operations)) {
		op := snap.Operations[name]
		if op.Type == core.TypeEmbedding {
			continue
		}
		levels := []level{
			{snap.Settings.Defaults, "the project defaults"},
			{snap.Groups[op.Group].Settings, "group " + op.Group},
			{op.Settings, "operation " + name},
		}
		chains := [][]level{levels}
		if len(op.Variants) > 0 {
			chains = nil
			for _, v := range op.Variants {
				chains = append(chains, append(slices.Clone(levels), level{v.Settings, "variant " + name + "/" + v.Name}))
			}
		}
		for _, chain := range chains {
			var merged core.Settings
			label := ""
			for _, l := range chain {
				merged = core.MergeSettings(merged, l.s)
				switch {
				case len(l.s.Vendors) > 0:
					label = l.label
				case len(merged.Vendors) == 0:
					label = ""
				}
			}
			if merged.Model == family {
				uses = append(uses, capabilityUse{Operation: name, Type: op.Type, Vendors: merged.Vendors, Label: label})
			}
		}
	}
	ops := len(uses)
	for i, o := range snap.Overrides {
		if len(o.Settings.Vendors) == 0 || o.Settings.Model != "" && o.Settings.Model != family {
			continue
		}
		applies := o.Settings.Model == family
		for _, u := range uses[:ops] {
			applies = applies || (o.Operation == "" || o.Operation == u.Operation) &&
				(o.Group == "" || o.Group == snap.Operations[u.Operation].Group)
		}
		if !applies {
			continue
		}
		label := "an override"
		if i < len(overrideNames) {
			label = "override " + overrideNames[i]
		}
		uses = append(uses, capabilityUse{Vendors: o.Settings.Vendors, Label: label})
	}
	return uses
}

// capabilityOverrideNames reads the names of the project's overrides, in the snapshot's order (by name), when one
// of them sets a vendor order. The store's list counts only when each override decodes, as the snapshot's do, to the
// snapshot's override at its place; otherwise, as when an override changed since the snapshot, nil, and the reasons
// say "an override" rather than a name that may be another's.
func capabilityOverrideNames(ctx context.Context, s *Service, p *famPlan) []string {
	if !slices.ContainsFunc(p.Snap.Overrides, func(o core.OverrideSpec) bool { return len(o.Settings.Vendors) > 0 }) {
		return nil
	}
	objs, err := s.store.ListObjects(ctx, p.Project, core.KindOverride)
	if err != nil {
		s.log.Debug("override names not read", "project", p.Project, "family", p.Name, "err", err)
		return nil
	}
	var names []string
	for _, o := range objs {
		spec, err := core.DecodeSpec(core.KindOverride, o.Spec)
		if err != nil {
			continue // the snapshot leaves it out too
		}
		i := len(names)
		if i >= len(p.Snap.Overrides) || !reflect.DeepEqual(*spec.(*core.OverrideSpec), p.Snap.Overrides[i]) {
			s.log.Debug("override names not read: the overrides changed since the snapshot", "project", p.Project, "family", p.Name)
			return nil
		}
		names = append(names, o.Name)
	}
	if len(names) != len(p.Snap.Overrides) {
		return nil
	}
	return names
}

// capabilityOffer is a vendor's offer for an identity, as the build and gate 50 both choose it: the offer of the
// vendor's catalog provider at the id its listing matched, else that provider's first offer for the identity.
func capabilityOffer(snap *core.Snapshot, offers []core.Offer, vendor string, l core.Listing) (core.Offer, bool) {
	vc := snap.Vendors[vendor].Catalog
	if vc == nil || vc.Provider == "" {
		return core.Offer{}, false
	}
	id := cmp.Or(l.BaseID, l.VendorModel)
	first := -1
	for i, o := range offers {
		if o.Provider != vc.Provider {
			continue
		}
		if o.ProviderModel == id {
			return o, true
		}
		if first < 0 {
			first = i
		}
	}
	if first >= 0 {
		return offers[first], true
	}
	return core.Offer{}, false
}

// capabilityOffers is the offer of each vendor of the current model's route that serves the identity, in route order.
func capabilityOffers(ctx context.Context, s *Service, p *famPlan, m core.CatalogModel) ([]core.Offer, error) {
	by, _ := served(p, m.ID)
	if len(by) == 0 {
		return nil, nil
	}
	all, err := s.store.OffersFor(ctx, "", m.ID)
	if err != nil {
		return nil, err
	}
	listed := firstListings(p.Listed[m.ID])
	var out []core.Offer
	for _, v := range by {
		if o, ok := capabilityOffer(p.Snap, all, v.Vendor, listed[v.Vendor]); ok {
			out = append(out, o)
		}
	}
	return out, nil
}

// capabilityLacks reports whether the catalog says the identity lacks a capability: an offer of a serving vendor
// that states its capabilities says false. With no such offer the capability is unknown, and not lacking.
func capabilityLacks(offers []core.Offer, has func(core.Capabilities) bool) bool {
	for _, o := range offers {
		// An offer with no capabilities says nothing, as in buildCapabilities.
		if !reflect.ValueOf(o.Capabilities).IsZero() && !has(o.Capabilities) {
			return true
		}
	}
	return false
}

// capabilityHas reports whether the catalog says the identity has a capability: an offer of a serving vendor says true.
func capabilityHas(offers []core.Offer, has func(core.Capabilities) bool) bool {
	return slices.ContainsFunc(offers, func(o core.Offer) bool { return has(o.Capabilities) })
}

// capabilityContext is the context window the build gives the candidate from the catalog: the smallest of the
// serving vendors' offers, else the identity's; 0: unknown. A call above an offer's window fails at that vendor,
// whatever the identity says.
func capabilityContext(m core.CatalogModel, offers []core.Offer) int {
	return smallest(offers, func(o core.Offer) int { return cmp.Or(o.ContextWindow, o.Capabilities.ContextWindow) }, m.ContextWindow)
}

// capabilityInputP99 is the 99th percentile of the family's input over 30 days, read once per plan: every newer
// member, and each family status, reads the ledger at most once.
func capabilityInputP99(ctx context.Context, s *Service, p *famPlan) (int64, error) {
	if p.capabilityP99 == nil {
		tokens, err := s.store.InputTokenP99(ctx, p.Project, p.Name, s.clock.Now().Add(-capabilityLookback))
		p.capabilityP99 = &capabilityPercentile{tokens, err}
	}
	return p.capabilityP99.tokens, p.capabilityP99.err
}

// capabilityGate holds a candidate that would break a call through the family. The checks run in order, and the
// first loss is the answer: the operation types in use, then tools, JSON schema and streaming, then the context
// window against the ledger, then every vendor order that applies to the family. A store error other than a method
// not built yet answers later: the planner leaves the family until the next run.
func capabilityGate(ctx context.Context, s *Service, p *famPlan, m core.CatalogModel) verdict {
	hold := func(format string, args ...any) verdict {
		return verdict{Kind: "hold", Reason: fmt.Sprintf(format, args...)}
	}
	uses := capabilityUsers(p.Snap, p.Name, capabilityOverrideNames(ctx, s, p))

	// 1. Each operation type in use: unknown modalities pass.
	checked := map[string]bool{}
	for _, u := range uses {
		if u.Operation == "" || checked[u.Operation] {
			continue
		}
		checked[u.Operation] = true
		need, ok := capabilityNeeds[u.Type]
		if !ok {
			continue
		}
		mods := m.OutputModalities
		if need.side == "input" {
			mods = m.InputModalities
		}
		if len(mods) > 0 && !slices.Contains(mods, need.modality) {
			return hold("%s lacks %s %s, which %s needs", m.ID, need.modality, need.side, u.Operation)
		}
	}

	offers, err := capabilityOffers(ctx, s, p, m)
	if err != nil {
		s.log.Warn("capability gate: offers not read; next run", "project", p.Project, "family", p.Name, "model", m.ID, "err", err)
		return verdict{Kind: "later", Reason: err.Error()}
	}

	// 2. Tools, JSON schema and streaming the current model has: what it declares, and what the catalog says its
	// identity has on its route's vendors. A model added by hand declares none, so its declaration alone would let
	// the planner move to a member that lacks one the calls use.
	fromOffers, err := capabilityOffers(ctx, s, p, p.Anchor)
	if err != nil {
		s.log.Warn("capability gate: offers not read; next run", "project", p.Project, "family", p.Name, "model", p.Anchor.ID, "err", err)
		return verdict{Kind: "later", Reason: err.Error()}
	}
	for _, c := range capabilityFlags {
		if (c.has(p.FromSpec.Capabilities) || capabilityHas(fromOffers, c.has)) && capabilityLacks(offers, c.has) {
			return hold("%s lacks %s, which %s has", m.ID, c.name, p.From)
		}
	}

	// 3. The context window against the 99th percentile of the family's input over 30 days; 0 means no limit.
	if window := capabilityContext(m, offers); window > 0 {
		p99, err := capabilityInputP99(ctx, s, p)
		switch {
		case errors.Is(err, store.ErrNotBuilt):
			s.log.Debug("capability gate: no input percentile yet", "project", p.Project, "family", p.Name, "err", err)
		case err != nil:
			s.log.Warn("capability gate: input percentile not read; next run", "project", p.Project, "family", p.Name, "err", err)
			return verdict{Kind: "later", Reason: err.Error()}
		case p99 > 0 && int64(window) < p99:
			return hold("%s's context window (%d tokens) is below the 99th percentile of %s's input over 30 days (%d tokens)",
				m.ID, window, p.Name, p99)
		}
	}

	// 4. Every vendor named by a vendor order that applies to the family serves the identity.
	listed := firstListings(p.Listed[m.ID])
	for _, u := range uses {
		for _, v := range u.Vendors {
			if _, ok := listed[v]; !ok {
				return hold("%s vendor order names %s, which does not serve %s", capabilityPossessive(u.Label), v, m.ID)
			}
		}
	}
	return passVerdict
}

// capabilityPossessive is a label's possessive: "operation support.reply's", "the project defaults'".
func capabilityPossessive(label string) string {
	if label == "the project defaults" {
		return label + "'"
	}
	return label + "'s"
}
