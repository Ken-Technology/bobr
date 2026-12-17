// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The facts pass's price changes, by the upstream rule of each route entry's vendor (core.UpstreamRule, kind
// price_change): auto writes the new price and stores an auto_applied inbox item with the write's change id, ask
// stores an open item and writes nothing, ignore does nothing. A price a person set (no source, or manual) is never
// written: when its offer's price changed in the run, it asks, whatever the rule. Each time a price comes, it is one
// stored item under a key of its own (priceKey): read again while that item holds it, the price stores and applies
// nothing more; once the item no longer holds it, the price coming back is a new change.

// factsHistoryMax is the most catalog changes the pass reads of one run, the most History answers.
const factsHistoryMax = 5000

// factsPairMax is the most price items of one model at one vendor priceKey reads, and the most limits items of one
// model limitsKey reads: the most ListInboxItems answers.
const factsPairMax = 1000

// factsTracked reports whether a price follows an upstream rule: one the catalog or a listing set, or a carried one
// (copied from another model, not confirmed), which a catalog's price confirms. No source or manual is a person's.
func factsTracked(source string) bool { return factsFollowed(source) || source == "carried" }

// factsAmountField reports whether name is an amount of a price, as factsFields names them.
func factsAmountField(name string) bool {
	for _, ff := range factsFields {
		if ff.name == name {
			return true
		}
	}
	return false
}

// factsPriceMoved reports whether after bills differently from before: an amount or the unit kind differs.
func factsPriceMoved(before, after core.Price) bool {
	return len(factsAmountChanges("", before, after)) > 0 || before.UnitKind != after.UnitKind
}

// factsBillsAt is what an amount of p bills at, as the pricer prices it: a rate of 0 that falls back to another (a
// cache rate or an input modality to input, a long cache write to the cache write rate, reasoning or an output
// modality to output) bills at that one. A title's raised or lowered compares these, so a cache read rate that
// becomes unset, and bills at input, is a raise when input is higher.
func factsBillsAt(p core.Price, field string, v float64) float64 {
	if v != 0 {
		return v
	}
	switch field {
	case "cache_read", "cache_write", "audio_input", "image_input":
		return p.Input
	case "cache_write_long":
		return cmp.Or(p.CacheWrite, p.Input)
	case "reasoning", "audio_output", "image_output":
		return p.Output
	}
	return 0
}

// factsPriceKey is the inbox key of a new price for a model at a vendor, the first time it comes:
// price_change:<model>:<vendor>:<first 12 hex of the sha256 of the price's JSON>. Who set the price and where and when
// it was read (source, source_url, as_of) are left out, so the same amounts read again are the same key. Every key
// stored before a price could come back has this shape.
func factsPriceKey(model, vendor string, p core.Price) string {
	return factsPriceKeyAt(model, vendor, p, 0)
}

// factsPriceKeyAt is the key of the price the n-th time it comes back, in factsPriceKey's shape: for n > 0 the sha256
// is of the price's JSON followed by "#<n>". n 0 is factsPriceKey.
func factsPriceKeyAt(model, vendor string, p core.Price, n int) string {
	p.Source, p.SourceURL, p.AsOf = "", "", ""
	raw, _ := json.Marshal(p) // a Price always marshals
	return factsKey(core.InboxPriceChange+":"+model+":"+vendor, raw, n)
}

// factsKey is "<prefix>:<first 12 hex of the sha256 of raw>", for n > 0 of raw followed by "#<n>": the key of a change
// the n-th time it comes back.
func factsKey(prefix string, raw []byte, n int) string {
	if n > 0 {
		raw = fmt.Appendf(raw, "#%d", n)
	}
	sum := sha256.Sum256(raw)
	return prefix + ":" + hex.EncodeToString(sum[:])[:12]
}

// priceKey is the key of p, a new price for model at vendor, and whether a stored item holds it already (held): then
// nothing more is stored or applied for it, and an open one stays open. It reads the price items of model at vendor,
// once per new price, and finds the latest stored time p came (factsPriceKeyAt 0, 1, ...): none, and the key is
// factsPriceKey; one whose item holds it (factsHolds), and the key is that item's; else the next, a new change.
func (f *factsRun) priceKey(ctx context.Context, model, vendor string, p core.Price) (string, bool, error) {
	items, err := f.s.store.ListInboxItems(ctx, core.InboxQuery{Project: f.project, Kinds: []string{core.InboxPriceChange},
		Model: model, Vendor: vendor, Limit: factsPairMax})
	if err != nil {
		return "", false, err
	}
	if len(items) == factsPairMax {
		f.s.log.Warn("catalog facts read only the latest price items of a model at a vendor: an older price may come back as new",
			"project", f.project, "model", model, "vendor", vendor, "items", factsPairMax)
	}
	key, held := factsLatestKey(items, func(n int) string { return factsPriceKeyAt(model, vendor, p, n) })
	return key, held, nil
}

// factsLatestKey is the key of a change, of items, the stored items whose keys it may share and that can end what
// one holds, and whether a stored item holds it already (held). keyAt is the change's key the n-th time it comes
// back. It finds the latest stored time the change came (keyAt 0, 1, ...): none, and the key is keyAt(0); one whose
// item holds it (factsHolds), and the key is that item's; else the next, a new change.
func factsLatestKey(items []core.InboxItem, keyAt func(n int) string) (string, bool) {
	byKey := make(map[string]core.InboxItem, len(items))
	for _, it := range items {
		byKey[it.ID] = it
	}
	n := 0
	for {
		if _, ok := byKey[keyAt(n)]; !ok {
			break
		}
		n++
	}
	if n > 0 {
		if last := byKey[keyAt(n-1)]; factsHolds(last, items) {
			return last.ID, true
		}
	}
	return keyAt(n), false
}

// factsHolds reports whether a stored price item still holds its price, of items, the price items of its model and
// vendor. An open item waits for a person. One bobr dismissed (settle) ended when a newer price replaced it or the
// entry came to bill it. Any other (applied, auto_applied, dismissed by a person, undone) holds until a price of the
// same model and vendor is applied (applied or auto_applied) after the item last moved. A limits item holds the same
// way, of the model's limits items that change one of its fields (limitsKey).
func factsHolds(it core.InboxItem, items []core.InboxItem) bool {
	switch {
	case it.State == core.InboxOpen:
		return true
	case it.State == core.InboxDismissed && it.ResolvedBy == "":
		return false
	}
	for _, o := range items {
		if o.ID != it.ID && (o.State == core.InboxApplied || o.State == core.InboxAutoApplied) && o.UpdatedAt.After(it.UpdatedAt) {
			return false
		}
	}
	return true
}

// factsPriceTitle is an item's sentence: "fake-a lowered the price of small-1: input $2.00 -> $1.00, output $8.00 ->
// $4.00 per 1M tokens.", each amount as the app writes a price (factsTitleAmount). It says raised when every amount
// bills higher, lowered when every one bills lower (factsBillsAt), else changed. For a carried price: "A catalog now
// lists the price of small-1 at fake-a: ...". A person's price ends " You set this price by hand."
func factsPriceTitle(model, vendor string, before, after core.Price, hand bool) string {
	changes := factsAmountChanges("", before, after)
	if before.UnitKind != after.UnitKind {
		changes = append(changes, priceTextChange{Field: priceTextUnitKind, BeforeKind: before.UnitKind, AfterKind: after.UnitKind})
	}
	var tokens, units []string
	up, down := 0, 0
	for _, c := range changes {
		b, a := factsBillsAt(before, c.Field, c.Before), factsBillsAt(after, c.Field, c.After)
		switch {
		case c.Field == priceTextUnitKind:
		case a > b:
			up++
		case a < b:
			down++
		}
		if priceTextPerUnit(c) {
			units = append(units, factsTitleAmount(c))
		} else {
			tokens = append(tokens, factsTitleAmount(c))
		}
	}
	var parts []string
	if len(tokens) > 0 {
		parts = append(parts, strings.Join(tokens, ", ")+" per 1M tokens")
	}
	if len(units) > 0 {
		parts = append(parts, strings.Join(units, ", "))
	}
	what := strings.Join(parts, "; ")
	verb := "changed"
	switch {
	case up == len(changes):
		verb = "raised"
	case down == len(changes):
		verb = "lowered"
	}
	title := fmt.Sprintf("%s %s the price of %s: %s.", vendor, verb, model, what)
	if before.Source == "carried" {
		title = fmt.Sprintf("A catalog now lists the price of %s at %s: %s.", model, vendor, what)
	}
	if hand {
		title += " You set this price by hand."
	}
	return title
}

// factsTitleAmount is one change in an item's title, each amount as the app writes a price (PriceUSD): "input
// $3.00 -> $2.40", "cache read $0.50 -> unset", "per unit $0.01 -> $0.005", "unit kind image -> second".
func factsTitleAmount(c priceTextChange) string {
	if c.Field == priceTextUnitKind {
		return priceTextAmount(c, true)
	}
	value := func(v float64) string {
		if v == 0 && priceTextUnset[c.Field] {
			return "unset"
		}
		return PriceUSD(v)
	}
	name := c.Field
	if l, ok := priceTextLabels[c.Field]; ok {
		name = l
	}
	return name + " " + value(c.Before) + " -> " + value(c.After)
}

// factsAmounts is "input $3.00 -> $2.40, output $12.00 -> $10.00": a where's changes in the order given, each as
// the app writes a price, for the change's note.
func factsAmounts(changes []priceTextChange) string {
	parts := make([]string, len(changes))
	for i, c := range changes {
		parts[i] = factsTitleAmount(c)
	}
	return strings.Join(parts, ", ")
}

// PriceUSD is a price per 1M tokens or per unit as the web app's priceUsd writes it: two decimals from a cent up,
// more (to four) only when the price has them, and a thousands separator: "$2.40", "$0.075", "$3,000.00"; under a
// cent three significant digits, "$0.0042"; 0 is "$0.00".
func PriceUSD(x float64) string {
	a := math.Abs(x)
	var s string
	if a == 0 || a >= 0.01 {
		s = strings.TrimRight(strconv.FormatFloat(a, 'f', 4, 64), "0")
		if dot := strings.IndexByte(s, '.'); len(s)-dot < 3 {
			s += strings.Repeat("0", 3-(len(s)-dot))
		}
	} else {
		s = strings.TrimRight(strconv.FormatFloat(a, 'f', 2-int(math.Floor(math.Log10(a))), 64), "0")
	}
	whole, frac, _ := strings.Cut(s, ".")
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + "," + whole[i:]
	}
	s = whole + "." + frac
	if x < 0 {
		return "-$" + s
	}
	return "$" + s
}

// priceItem is the inbox item of after, the new price for model at rv's vendor under key, whose entry bills at
// before: open with Apply price and Dismiss (and Follow price for a person's price), or auto_applied with Undo.
func (f *factsRun) priceItem(key, model string, rv core.RouteVendor, before, after core.Price, hand bool, state string) core.InboxItem {
	it := core.InboxItem{ID: key, Kind: core.InboxPriceChange, State: state,
		Title: factsPriceTitle(model, rv.Vendor, before, after, hand), Subject: core.InboxRef{Kind: "model", Name: model},
		Vendor: rv.Vendor, Model: model, VendorModel: rv.VendorModel, PriceBefore: &before, PriceAfter: &after,
		SetByHand: hand, CreatedAt: f.s.clock.Now()}
	switch {
	case state == core.InboxAutoApplied:
		it.Actions = []string{core.InboxActUndo}
	case hand:
		it.Actions = []string{core.InboxActApplyPrice, core.InboxActDismiss, core.InboxActFollowPrice}
	default:
		it.Actions = []string{core.InboxActApplyPrice, core.InboxActDismiss}
	}
	return it
}

// factsDecision is what becomes of one route entry's new price.
type factsDecision struct {
	write   bool            // the model write takes the new price
	applied *core.InboxItem // the auto_applied item, stored once the write is done
	settle  bool            // the vendor's open price items of the model other than keys are dismissed
	keys    []string        // the key of the entry's new price, when it bills differently: kept open
}

// decide applies the rule of rv's vendor to n, rv's new price; offer is rv's offer when hasOffer. The entry's bill
// is its own price, else the model's. A new price the entry bills at already (a change of its source alone) is
// written whatever the rule but ignore, and a person's price never; its open items are then stale. A new price a
// stored item holds (priceKey) stores and writes nothing more: one waiting stays open, and one a person dismissed or
// undid, or the one applied last, is not applied or opened again until another price of the model at that vendor is
// applied. A price that comes back after that, or after bobr dismissed its item, is a new change.
func (f *factsRun) decide(ctx context.Context, model string, old core.ModelSpec, rv core.RouteVendor, offer core.Offer,
	hasOffer bool, n factsPrice) (factsDecision, error) {
	bill := old.Price
	if rv.Price != nil {
		bill = *rv.Price
	}
	hand := !factsTracked(bill.Source)
	rule := core.UpstreamRule(f.snap, core.InboxPriceChange, rv.Vendor)
	if !hand && rule == core.UpstreamIgnore {
		return factsDecision{}, nil
	}
	if !factsPriceMoved(bill, n.price) {
		return factsDecision{write: !hand, settle: true}, nil
	}
	key, held, err := f.priceKey(ctx, model, rv.Vendor, n.price)
	if err != nil {
		return factsDecision{}, err
	}
	kept := factsDecision{settle: true, keys: []string{key}}
	switch {
	case held:
		return kept, nil
	case hand:
		// Only the offer's own price asks, and only when this run changed it: a person's price that differs from a
		// catalog price nobody changed is the person's choice, asked about once when the catalog moved.
		if n.price.Source != "catalog" {
			return kept, nil
		}
		moved, err := f.offerPriceMoved(ctx, offer, hasOffer)
		if err != nil || !moved {
			return kept, err
		}
		_, _, err = f.s.store.AddInboxItem(ctx, f.project, f.priceItem(key, model, rv, bill, n.price, true, ""))
		return kept, err
	case rule == core.UpstreamAuto:
		it := f.priceItem(key, model, rv, bill, n.price, false, core.InboxAutoApplied)
		kept.write, kept.applied = true, &it
		return kept, nil
	default: // ask
		_, _, err := f.s.store.AddInboxItem(ctx, f.project, f.priceItem(key, model, rv, bill, n.price, false, ""))
		return kept, err
	}
}

// offerPriceMoved reports whether this run changed an amount or the unit kind of the offer's price, from the run's
// catalog history, read once per pass. A pass with no run id (one called by hand) sees no change.
func (f *factsRun) offerPriceMoved(ctx context.Context, offer core.Offer, hasOffer bool) (bool, error) {
	if !hasOffer {
		return false, nil
	}
	if f.moved == nil {
		moved := map[string]bool{}
		if f.rr.Run.ID != 0 {
			changes, err := f.s.store.History(ctx, core.HistoryQuery{RunID: f.rr.Run.ID, Limit: factsHistoryMax})
			if err != nil {
				return false, err
			}
			if len(changes) == factsHistoryMax {
				f.s.log.Warn("catalog facts read only the first changes of a run: a price set by hand may not be asked about",
					"project", f.project, "run", f.rr.Run.ID, "changes", factsHistoryMax)
			}
			for _, c := range changes {
				if field, ok := strings.CutPrefix(c.Field, "price."); ok && (field == priceTextUnitKind || factsAmountField(field)) {
					moved[c.Subject] = true
				}
			}
		}
		f.moved = moved
	}
	return f.moved["offer:"+offer.Provider+"/"+offer.ProviderModel], nil
}

// settle dismisses, for each vendor in keep, the project's open price items of model at that vendor whose key is
// not in keep[vendor]: an older price a newer one replaced, or a price the entry bills at already. bobr dismisses
// them (resolved_by ""). The open items are read once per pass. A failure is logged: the next run settles again.
// It holds the project's inbox lock while it moves them, and moves none when an inbox write holds it.
func (f *factsRun) settle(ctx context.Context, model string, keep map[string][]string) {
	if len(keep) == 0 {
		return
	}
	// An inbox write may be acting on these items: leave them to the next run rather than move one under it.
	unlock, ok, err := f.s.store.TryLock(ctx, core.InboxLock(f.project))
	if err != nil {
		f.s.log.Warn("stale price items not dismissed: the inbox lock could not be taken", "project", f.project, "err", err)
		return
	}
	if !ok {
		f.s.log.Info("stale price items left for the next run: the inbox is busy", "project", f.project, "model", model)
		return
	}
	defer unlock()
	if f.open == nil {
		items, err := f.s.store.ListInboxItems(ctx, core.InboxQuery{Project: f.project, States: []string{core.InboxOpen},
			Kinds: []string{core.InboxPriceChange}, Limit: 1000})
		if err != nil {
			f.s.log.Warn("open price items not read", "project", f.project, "err", err)
			return
		}
		f.open = map[[2]string][]string{}
		for _, it := range items {
			at := [2]string{it.Model, it.Vendor}
			f.open[at] = append(f.open[at], it.ID)
		}
	}
	for _, vendor := range slices.Sorted(maps.Keys(keep)) {
		at := [2]string{model, vendor}
		var left []string
		for _, key := range f.open[at] {
			if slices.Contains(keep[vendor], key) {
				left = append(left, key)
				continue
			}
			if _, err := f.s.store.MoveInboxItems(ctx, core.InboxMove{Project: f.project, Keys: []string{key},
				From: []string{core.InboxOpen}, To: core.InboxDismissed, At: f.s.clock.Now()}); err != nil {
				f.s.log.Warn("stale price item not dismissed", "project", f.project, "item", key, "err", err)
			}
		}
		f.open[at] = left
	}
}
