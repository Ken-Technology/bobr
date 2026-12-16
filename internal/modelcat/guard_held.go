// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// A price the price guards refuse (Price unit, Disagreement) holds that offer's price, not the run: the run writes the
// rest of its batch, the offer keeps its stored price, and one guard item per held offer says so; accepting it writes
// that price (acceptHeldPrice). The whole run is still held when they refuse more than priceHeldShare of the offer
// prices the run writes. A unit mix-up or a broken column moves most prices at once, and writing the rest of such a
// batch would write the same mistake wherever the guards' bounds miss it; an honest run moves a few prices past the
// bounds (a vendor repricing some models), well under a tenth of a source with more than ten priced offers.
const priceHeldShare = 0.1

// heldGuards are the guards whose problems hold one offer's price.
var heldGuards = []string{"price", "disagree"}

// heldPrice is one offer whose price a run holds.
type heldPrice struct {
	Offer    string     // "<provider>/<provider_model>"
	Stored   core.Price // the price the offer keeps; zero for an offer the run creates
	Price    core.Price // the price the run read, as it would write it
	Problems []foundProblem
}

// holdPrices runs the price guards on the batch as read and answers the offers whose price they refuse, by key, and
// how many offers' prices the run writes: offers with a token price whose write does not keep the stored price
// (store.KeepsPrice) and, in an attach-only batch, that exist. A Warn problem (a disagreement on a price the run keeps)
// holds nothing. These guards read the batch and the stored offers, never the diff, so in.Diff is empty here. They
// read the first offer of each key, the one the write keeps (store.ApplyBatch): a later offer of a key they refuse is
// found again when the run's guards read the whole batch, and holds the whole run.
func holdPrices(in guardInput) (map[string]*heldPrice, int) {
	seen := map[string]bool{}
	in.Batch.Offers = slices.DeleteFunc(slices.Clone(in.Batch.Offers), func(o core.Offer) bool {
		key := o.Provider + "/" + o.ProviderModel
		dup := seen[key]
		seen[key] = true
		return dup
	})
	held := map[string]*heldPrice{}
	for _, g := range guards {
		if !slices.Contains(heldGuards, g.name) {
			continue
		}
		for _, p := range g.check(in) {
			key, ok := problemOffer(p.Subject)
			if p.Warn || !ok {
				continue
			}
			if held[key] == nil {
				held[key] = &heldPrice{Offer: key, Stored: in.Stored[key].Price}
			}
			held[key].Problems = append(held[key].Problems, foundProblem{guard: g.name, guardProblem: p})
		}
	}
	written := 0
	for _, o := range in.Batch.Offers {
		key := o.Provider + "/" + o.ProviderModel
		stored, has := in.Stored[key]
		if has && store.KeepsPrice(in.Batch, stored, o) || !has && in.Batch.AttachOnly || !tokenPriced(o.Price) {
			continue
		}
		written++
		if h := held[key]; h != nil {
			h.Price = o.Price
			if in.Batch.AttachOnly {
				h.Price.Source = "listing" // as the write marks it (store.ApplyBatch)
			}
		}
	}
	return held, written
}

// problemOffer is the offer key of a price guard's subject: "offer:<key> price.input", "offer:<key> disagree".
func problemOffer(subject string) (string, bool) {
	rest, ok := strings.CutPrefix(subject, "offer:")
	if !ok {
		return "", false
	}
	key, _, ok := strings.Cut(rest, " ")
	return key, ok
}

// tokenPriced reports whether p has a token price.
func tokenPriced(p core.Price) bool {
	for _, c := range priceClasses {
		if c.Get(p) > 0 {
			return true
		}
	}
	return false
}

// heldShare reports whether held refused prices of written hold the whole run: more than priceHeldShare of them.
func heldShare(held, written int) bool {
	return float64(held) > priceHeldShare*float64(written)
}

// keepHeld is a copy of b with each held offer's price as stored: the stored price, none for an offer the run creates,
// and in an attach-only batch no price at all, so the write keeps the stored one (store.KeepsPrice).
func keepHeld(b core.SourceBatch, held map[string]*heldPrice) core.SourceBatch {
	offers := slices.Clone(b.Offers)
	for i, o := range offers {
		if h := held[o.Provider+"/"+o.ProviderModel]; h != nil {
			offers[i].Price = h.Stored
			if b.AttachOnly {
				offers[i].Price = core.Price{}
			}
		}
	}
	b.Offers = offers
	return b
}

// errHeldMoved stops ApplyBatch when a held offer's stored price moved after the run read the stored offers.
var errHeldMoved = errors.New("a held offer's stored price moved")

// heldMoved is a held offer whose price the write would change, else "": another writer moved its stored price after
// the run read it, and keeping the price the run read would write that one back. The day a price was read (as_of)
// alone is no move.
func heldMoved(d core.CatalogDiff, held map[string]*heldPrice) string {
	for _, c := range d.Changes {
		key, ok := strings.CutPrefix(c.Subject, "offer:")
		if ok && held[key] != nil && strings.HasPrefix(c.Field, "price.") && c.Field != "price.as_of" {
			return key
		}
	}
	return ""
}

// heldList is held by offer key.
func heldList(held map[string]*heldPrice) []*heldPrice {
	out := make([]*heldPrice, 0, len(held))
	for _, k := range slices.Sorted(maps.Keys(held)) {
		out = append(out, held[k])
	}
	return out
}

// heldText is every refusal of one held offer, joined.
func heldText(h *heldPrice) string {
	texts := make([]string, len(h.Problems))
	for i, p := range h.Problems {
		texts[i] = p.Text
	}
	return strings.Join(texts, "; ")
}

// heldSubject is the subject of a held price's guard item: "<source>:offer:<key> price".
func heldSubject(name, key string) string { return name + ":offer:" + key + " price" }

// openHeldItems opens one guard item per held price, subject heldSubject, scope price, with the stored price and the
// one the run read. An open item of the offer with the same prices stays as it is; one with other prices is closed
// and opened anew. It answers whether it opened one.
func (s *Service) openHeldItems(ctx context.Context, runID int64, name string, held map[string]*heldPrice) (bool, error) {
	fresh := false
	for _, h := range heldList(held) {
		details, err := json.Marshal(map[string]any{"run_id": runID, "source": name, "guard": h.Problems[0].guard, "text": heldText(h),
			"scope": "price", "offer": h.Offer, "stored": h.Stored, "price": h.Price})
		if err != nil {
			return false, err
		}
		item := core.ReviewItem{Kind: "guard", Subject: heldSubject(name, h.Offer), Details: details, OpenedAt: s.clock.Now()}
		got, created, err := s.store.AddReview(ctx, item)
		if err != nil {
			return false, err
		}
		if !created && !samePrices(got.Details, h) {
			reason := fmt.Sprintf("run %d of source %s read another price", runID, name)
			// An item a person resolved meanwhile is no longer open: a new one opens all the same.
			if _, err := s.store.ResolveReview(ctx, "", got.ID, "closed", "catalog", reason, s.clock.Now()); err != nil && !errors.Is(err, core.ErrConflict) {
				return false, err
			}
			if _, created, err = s.store.AddReview(ctx, item); err != nil {
				return false, err
			}
		}
		fresh = fresh || created
	}
	return fresh, nil
}

// samePrices reports whether a held item's details hold h's stored price and the price h read, the day a source
// stamps on a price (as_of) aside: a source that reads the same price each day, such as models.dev, moves it.
func samePrices(details json.RawMessage, h *heldPrice) bool {
	var d struct {
		Stored core.Price `json:"stored"`
		Price  core.Price `json:"price"`
	}
	return json.Unmarshal(details, &d) == nil && samePrice(d.Stored, h.Stored) && samePrice(d.Price, h.Price)
}

// samePrice reports whether two prices are the same, as_of aside.
func samePrice(a, b core.Price) bool {
	a.AsOf, b.AsOf = "", ""
	x, errX := json.Marshal(a)
	y, errY := json.Marshal(b)
	return errX == nil && errY == nil && bytes.Equal(x, y)
}

// closeGuardItems closes, as bobr's, every open guard item of source name that run runID did not find: a problem of
// an earlier guarded run the source no longer has, a held price that came back, a disagreement that ended. Only an ok
// run with its guards on calls it.
func (s *Service) closeGuardItems(ctx context.Context, runID int64, name string, warnings []foundProblem, held map[string]*heldPrice) error {
	found := map[string]bool{}
	for _, w := range warnings {
		found[name+":"+w.Subject] = true
	}
	for key := range held {
		found[heldSubject(name, key)] = true
	}
	open, err := s.store.ListReview(ctx, core.ReviewQuery{Status: "open", Kind: "guard", All: true})
	if err != nil {
		return err
	}
	reason := fmt.Sprintf("run %d of source %s no longer finds it", runID, name)
	for _, it := range open {
		if it.Project != "" || guardSource(it) != name || found[it.Subject] {
			continue
		}
		// An item a person resolved meanwhile is no longer open: nothing to close.
		if _, err := s.store.ResolveReview(ctx, "", it.ID, "closed", "catalog", reason, s.clock.Now()); err != nil && !errors.Is(err, core.ErrConflict) {
			return err
		}
	}
	return nil
}

// heldNotice sends one catalog.guarded notice to the catalog admin project for an ok run that held prices: every
// price it held. It never fails the run.
func (s *Service) heldNotice(ctx context.Context, rr *RunResult, name string, held map[string]*heldPrice) {
	admin, err := s.AdminProject(ctx)
	if err != nil {
		s.log.Warn("catalog.guarded notice not sent: no catalog admin project", "run", rr.Run.ID, "err", err)
		return
	}
	texts := make([]string, 0, len(held))
	for _, h := range heldList(held) {
		texts = append(texts, heldText(h))
	}
	data, err := json.Marshal(map[string]any{"run_id": rr.Run.ID, "source": name, "held": texts})
	if err != nil {
		s.log.Warn("catalog.guarded notice not sent", "run", rr.Run.ID, "err", err)
		return
	}
	s.notify(ctx, rr, core.Notice{Project: admin, Type: "catalog.guarded", Subject: "source:" + name, Data: data})
}

// heldScope reports whether a guard item is a held price's.
func heldScope(item core.ReviewItem) bool {
	var d struct {
		Scope string `json:"scope"`
	}
	return json.Unmarshal(item.Details, &d) == nil && d.Scope == "price"
}

// acceptHeldPrice writes the price a run held to its offer, as one catalog change recorded under that run, then
// accepts the item; a dry run writes nothing. It takes the source's run lock, so no run of the source reads the
// stored prices or changes the item while it writes, and reads the item again under it; a stored price that moved
// since the run held it (as_of aside) is ErrConflict, and the item stays open. Models that follow the catalog's price
// take it after the next good catalog run.
func (s *Service) acceptHeldPrice(ctx context.Context, act ReviewAction, item core.ReviewItem) (core.ReviewItem, error) {
	source := guardSource(item)
	if source == "" {
		return core.ReviewItem{}, core.Errorf(core.ErrConflict, "review item %d names no held price; reject it instead", item.ID)
	}
	spec, _, err := s.sourceSpec(ctx, source)
	if err != nil {
		return core.ReviewItem{}, err
	}
	unlock, free, err := s.store.TryLock(ctx, "catalog.source:"+cmp.Or(sourceKinds[spec.Kind].Lock, stateName(source, spec, "")))
	if err != nil {
		return core.ReviewItem{}, err
	}
	if !free {
		return core.ReviewItem{}, core.Errorf(core.ErrConflict, "source %s is running; try again when its run ends", source)
	}
	defer unlock()
	// A run of the source may have closed or replaced the item since the caller read it.
	if item, err = s.Item(ctx, item.Project, item.ID); err != nil {
		return core.ReviewItem{}, err
	}
	if item.Status != "open" {
		return core.ReviewItem{}, core.Errorf(core.ErrConflict, "review item %d is already %s", item.ID, item.Status)
	}
	var d struct {
		RunID  int64      `json:"run_id"`
		Source string     `json:"source"`
		Offer  string     `json:"offer"`
		Stored core.Price `json:"stored"`
		Price  core.Price `json:"price"`
	}
	provider, model, ok := "", "", false
	if json.Unmarshal(item.Details, &d) == nil {
		provider, model, ok = strings.Cut(d.Offer, "/")
	}
	if !ok || d.RunID == 0 {
		return core.ReviewItem{}, core.Errorf(core.ErrConflict, "review item %d names no held price; reject it instead", item.ID)
	}
	if act.DryRun {
		// A dry run says what the accept would answer: a stored price that moved refuses it here too.
		if err := s.heldStillStored(ctx, d.RunID, provider, model, d.Stored); err != nil {
			return core.ReviewItem{}, err
		}
		return s.Resolve(ctx, act, item, "accepted")
	}
	changes, err := s.store.SetOfferPrice(ctx, d.RunID, provider, model, d.Stored, d.Price)
	if err != nil {
		return core.ReviewItem{}, err
	}
	// The price is written: its history and the item are written too, even when the caller has gone.
	ctx = context.WithoutCancel(ctx)
	if err := s.recordHistory(ctx, core.CatalogRun{ID: d.RunID}, core.CatalogDiff{Changes: changes}); err != nil {
		s.log.Warn("catalog history not recorded", "run", d.RunID, "source", d.Source, "err", err)
	}
	return s.Resolve(ctx, act, item, "accepted")
}

// heldStillStored answers what SetOfferPrice would of an offer whose stored price is no longer stored, without
// writing: ErrNotFound for a missing offer, ErrConflict for a price that moved (as_of aside).
func (s *Service) heldStillStored(ctx context.Context, runID int64, provider, model string, stored core.Price) error {
	offers, err := s.store.OffersFor(ctx, provider, "")
	if err != nil {
		return err
	}
	i := slices.IndexFunc(offers, func(o core.Offer) bool { return o.ProviderModel == model })
	if i < 0 {
		return core.Errorf(core.ErrNotFound, "offer %s/%s does not exist", provider, model)
	}
	if !samePrice(offers[i].Price, stored) {
		return core.Errorf(core.ErrConflict, "the price of offer %s/%s changed since run %d held it; reject this item", provider, model, runID)
	}
	return nil
}
