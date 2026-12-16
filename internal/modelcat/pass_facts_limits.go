// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The facts pass's limit and feature changes, for models with one of the catalog's prices. A model's context window
// and max output follow the upstream rule for limits changes (core.UpstreamRule, kind limits_change) of the vendor
// whose offer gives the first changed value, the project's when the catalog model gives it: auto writes them in the
// model write and stores an auto_applied inbox item with the write's change id, ask stores an open item with Apply
// limits and writes nothing, ignore does nothing. A feature (tool use, structured output) is never written: when a
// run changes one on an offer of the route and the model no longer matches its offers, an item asks, whatever the
// rule but ignore. Thinking levels are left alone. An item's key is the fingerprint of its changes, before and after
// (limitsKey): read again while a stored item holds them, the same changes store and apply nothing more; once that
// item no longer holds them, as for a price (factsHolds), the same changes coming back are a new change.

// factsLimit is one limit the pass follows.
type factsLimit struct {
	field    string                        // in an item's changes, as the capabilities JSON names it
	label    string                        // in a title
	reason   string                        // in the write's reason
	offer    func(core.Offer) int          // the offer's value; 0 when it gives none
	identity func(core.CatalogModel) int   // the catalog model's value
	at       func(*core.Capabilities) *int // the model's
}

// factsLimitsOf is the limits the pass follows, in the order a reason and a title give them.
var factsLimitsOf = []factsLimit{
	{field: "context_window", label: "context window", reason: "context window",
		offer:    func(o core.Offer) int { return cmp.Or(o.ContextWindow, o.Capabilities.ContextWindow) },
		identity: func(m core.CatalogModel) int { return m.ContextWindow },
		at:       func(c *core.Capabilities) *int { return &c.ContextWindow }},
	{field: "max_output_tokens", label: "max output", reason: "max output tokens",
		offer:    func(o core.Offer) int { return cmp.Or(o.MaxOutput, o.Capabilities.MaxOutputTokens) },
		identity: func(m core.CatalogModel) int { return m.MaxOutput },
		at:       func(c *core.Capabilities) *int { return &c.MaxOutputTokens }},
}

// factsLimitChange is one limit the catalog moved: the model's value and the catalog's.
type factsLimitChange struct {
	lim           factsLimit
	before, after int
}

// factsFeature is one feature the pass watches: its field in an item's changes, its words in a title, its value.
type factsFeature struct {
	field, label string
	get          func(core.Capabilities) bool
}

var factsFeaturesOf = []factsFeature{
	{"tools", "tool use", func(c core.Capabilities) bool { return c.Tools }},
	{"json_schema", "structured output", func(c core.Capabilities) bool { return c.JSONSchema }},
}

// factsLimitsKeyAt is the key of a model's limit or feature changes the n-th time they come back:
// limits_change:<model>:<first 12 hex of the sha256 of the changes' JSON>, for n > 0 of the JSON followed by "#<n>".
func factsLimitsKeyAt(model string, changes []core.InboxChange, n int) string {
	raw, _ := json.Marshal(changes) // an InboxChange always marshals
	return factsKey(core.InboxLimitsChange+":"+model, raw, n)
}

// formatTokens writes a token count with a comma every three digits: 200000 is "200,000". n is above 0.
func formatTokens(n int) string {
	s := strconv.Itoa(n)
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// factsLimitsTitle is a limits item's sentence: "fake-a raised the context window of small-1 from 128,000 to 200,000
// tokens and lowered its max output from 8,192 to 4,096 tokens." A limit the model had none of is "set ... to"; with
// no vendor (the catalog model gave the value) it starts "The catalog".
func factsLimitsTitle(vendor, model string, changed []factsLimitChange) string {
	said := make([]string, 0, len(changed))
	for i, c := range changed {
		of := "the " + c.lim.label + " of " + model
		if i > 0 {
			of = "its " + c.lim.label
		}
		switch {
		case c.before == 0:
			said = append(said, fmt.Sprintf("set %s to %s tokens", of, formatTokens(c.after)))
		case c.after > c.before:
			said = append(said, fmt.Sprintf("raised %s from %s to %s tokens", of, formatTokens(c.before), formatTokens(c.after)))
		default:
			said = append(said, fmt.Sprintf("lowered %s from %s to %s tokens", of, formatTokens(c.before), formatTokens(c.after)))
		}
	}
	return cmp.Or(vendor, "The catalog") + " " + strings.Join(said, " and ") + "."
}

// factsFeaturesTitle is a feature item's sentence: "fake-a no longer lists tool use and now lists structured output
// for small-1."
func factsFeaturesTitle(vendor, model string, gone, added []string) string {
	var said []string
	if len(gone) > 0 {
		said = append(said, "no longer lists "+strings.Join(gone, " and "))
	}
	if len(added) > 0 {
		said = append(said, "now lists "+strings.Join(added, " and "))
	}
	return vendor + " " + strings.Join(said, " and ") + " for " + model + "."
}

// limitsKey is the key of changes, a model's limit or feature changes, and whether a stored item holds them already
// (held), as priceKey decides for a price: of the model's limits items that change one of the same fields, the
// latest stored time these changes came (factsLatestKey). One waiting holds them; one applied, dismissed or undone
// holds them until a change of one of those fields is applied after it.
func (f *factsRun) limitsKey(ctx context.Context, model string, changes []core.InboxChange) (string, bool, error) {
	items, err := f.s.store.ListInboxItems(ctx, core.InboxQuery{Project: f.project, Kinds: []string{core.InboxLimitsChange},
		Model: model, Limit: factsPairMax})
	if err != nil {
		return "", false, err
	}
	if len(items) == factsPairMax {
		f.s.log.Warn("catalog facts read only the latest limits items of a model: an older change may come back as new",
			"project", f.project, "model", model, "items", factsPairMax)
	}
	shares := func(it core.InboxItem) bool {
		return slices.ContainsFunc(it.Changes, func(c core.InboxChange) bool {
			return slices.ContainsFunc(changes, func(o core.InboxChange) bool { return o.Field == c.Field })
		})
	}
	related := slices.DeleteFunc(items, func(it core.InboxItem) bool { return !shares(it) })
	key, held := factsLatestKey(related, func(n int) string { return factsLimitsKeyAt(model, changes, n) })
	return key, held, nil
}

// limitsItem is an open limits_change item of model under key, with Apply limits and Dismiss.
func (f *factsRun) limitsItem(key, model, vendor string, changes []core.InboxChange, title string) core.InboxItem {
	return core.InboxItem{ID: key, Kind: core.InboxLimitsChange, Title: title,
		Subject: core.InboxRef{Kind: "model", Name: model}, Vendor: vendor, Model: model, Changes: changes,
		Actions: []string{core.InboxActApplyLimits, core.InboxActDismiss}, CreatedAt: f.s.clock.Now()}
}

// limits compares the model's context window and max output with the catalog's, as a built model takes them: the
// smallest above 0 of the route's offers (found, whose route entry vendors are foundAt), else the catalog model's.
// The rule is that of the vendor whose offer gives the first changed value. Under auto, unless a stored item holds
// the changes, it sets the limits on next, adds them to the write's reason and answers the auto_applied item to
// store once the write is done; else it answers nil.
func (f *factsRun) limits(ctx context.Context, model string, old core.ModelSpec, next *core.ModelSpec, w *factsWrite,
	found []core.Offer, foundAt []string, identity core.CatalogModel) (*core.InboxItem, error) {
	var changed []factsLimitChange
	vendor := ""
	for _, lim := range factsLimitsOf {
		before := *lim.at(&old.Capabilities)
		after := smallest(found, lim.offer, lim.identity(identity))
		if after <= 0 || after == before {
			continue
		}
		if len(changed) == 0 {
			if i := slices.IndexFunc(found, func(o core.Offer) bool { return lim.offer(o) == after }); i >= 0 {
				vendor = foundAt[i]
			}
		}
		changed = append(changed, factsLimitChange{lim, before, after})
	}
	if len(changed) == 0 {
		return nil, nil
	}
	rule := core.UpstreamRule(f.snap, core.InboxLimitsChange, vendor)
	if rule == core.UpstreamIgnore {
		return nil, nil
	}
	changes := make([]core.InboxChange, len(changed))
	for i, c := range changed {
		before := "" // a limit the model had none of reads as none, not 0
		if c.before > 0 {
			before = strconv.Itoa(c.before)
		}
		changes[i] = core.InboxChange{Field: c.lim.field, Before: before, After: strconv.Itoa(c.after)}
	}
	key, held, err := f.limitsKey(ctx, model, changes)
	if err != nil || held {
		return nil, err
	}
	it := f.limitsItem(key, model, vendor, changes, factsLimitsTitle(vendor, model, changed))
	if rule != core.UpstreamAuto {
		_, _, err := f.s.store.AddInboxItem(ctx, f.project, it)
		return nil, err
	}
	for _, c := range changed {
		*c.lim.at(&next.Capabilities) = c.after
		w.parts = append(w.parts, fmt.Sprintf("%s %d -> %d", c.lim.reason, c.before, c.after))
	}
	it.State, it.Actions = core.InboxAutoApplied, []string{core.InboxActUndo}
	return &it, nil
}

// features opens an item when this run changed a watched feature on one of the route's offers and the route's
// offers together, as a built model takes them (buildCapabilities: true only when every offer that lists
// capabilities says so), now differ from the model in that feature. A feature the run did not change is not named,
// even when the model differs from its offers in it (a person's choice). The vendor is the first in route order
// whose offer changed. It writes nothing, whatever the rule; ignore opens nothing.
func (f *factsRun) features(ctx context.Context, model string, old core.ModelSpec, identity core.CatalogModel,
	found []core.Offer, foundAt []string) error {
	vendor := ""
	var moved []string // the fields of the features the run changed on the route's offers
	for i, o := range found {
		fields, err := f.offerFeaturesMoved(ctx, o)
		if err != nil {
			return err
		}
		if len(fields) > 0 && len(moved) == 0 {
			vendor = foundAt[i]
		}
		for _, field := range fields {
			if !slices.Contains(moved, field) {
				moved = append(moved, field)
			}
		}
	}
	if len(moved) == 0 || core.UpstreamRule(f.snap, core.InboxLimitsChange, vendor) == core.UpstreamIgnore {
		return nil
	}
	now := buildCapabilities(old, identity, found)
	var changes []core.InboxChange
	var gone, added []string
	for _, ft := range factsFeaturesOf {
		before, after := ft.get(old.Capabilities), ft.get(now)
		if before == after || !slices.Contains(moved, ft.field) {
			continue
		}
		changes = append(changes, core.InboxChange{Field: ft.field, Before: strconv.FormatBool(before), After: strconv.FormatBool(after)})
		if after {
			added = append(added, ft.label)
		} else {
			gone = append(gone, ft.label)
		}
	}
	if len(changes) == 0 {
		return nil
	}
	key, held, err := f.limitsKey(ctx, model, changes)
	if err != nil || held {
		return err
	}
	_, _, err = f.s.store.AddInboxItem(ctx, f.project, f.limitsItem(key, model, vendor, changes, factsFeaturesTitle(vendor, model, gone, added)))
	return err
}

// offerFeaturesMoved is the watched features (their fields) this run changed on the offer, from the run's catalog
// history (field capabilities), read once per pass. A side with no capabilities is unknown, not a change. A pass with
// no run id (one called by hand) sees no change.
func (f *factsRun) offerFeaturesMoved(ctx context.Context, o core.Offer) ([]string, error) {
	if f.featured == nil {
		featured := map[string][]string{}
		if f.rr.Run.ID != 0 {
			changes, err := f.s.store.History(ctx, core.HistoryQuery{RunID: f.rr.Run.ID, Limit: factsHistoryMax})
			if err != nil {
				return nil, err
			}
			if len(changes) == factsHistoryMax {
				f.s.log.Warn("catalog facts read only the first changes of a run: a feature change may not be asked about",
					"project", f.project, "run", f.rr.Run.ID, "changes", factsHistoryMax)
			}
			for _, c := range changes {
				var before, after core.Capabilities
				if c.Field != "capabilities" || json.Unmarshal(c.Before, &before) != nil || json.Unmarshal(c.After, &after) != nil ||
					reflect.ValueOf(before).IsZero() || reflect.ValueOf(after).IsZero() {
					continue
				}
				for _, ft := range factsFeaturesOf {
					if ft.get(before) != ft.get(after) && !slices.Contains(featured[c.Subject], ft.field) {
						featured[c.Subject] = append(featured[c.Subject], ft.field)
					}
				}
			}
		}
		f.featured = featured
	}
	return f.featured["offer:"+o.Provider+"/"+o.ProviderModel], nil
}
