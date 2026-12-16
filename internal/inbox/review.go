// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package inbox

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The catalog_review kind: each open item of the catalog's review queue the project sees (its own and the
// server's) is one inbox item, except an unmatched id (reviewSplit has the rule). Dismissing it hides it from the
// inbox only; the review queue keeps it open. A held catalog source is one item in place of its guard items (held.go).
func init() { addCollector(core.InboxCatalogReview, heldFold(reviewCollector)) }

func reviewCollector(d Deps) Collector {
	return func(ctx context.Context, project string, _ time.Time) ([]core.InboxItem, error) {
		items, _, err := reviewSplit(ctx, d, project)
		return items, err
	}
}

// reviewUnrouted counts the unmatched ids reviewCollector leaves in the review queue because no route of the
// project sends them: the inbox answers it as review_unrouted.
func reviewUnrouted(d Deps) func(ctx context.Context, project string) (int, error) {
	return func(ctx context.Context, project string) (int, error) {
		_, n, err := reviewSplit(ctx, d, project)
		return n, err
	}
}

// reviewSplit answers the inbox items of the project's open review items, and how many unmatched ids it left out
// because no route of the project sends them. An unmatched id is an item only when a route entry of a model of the
// project sends it at its vendor: an id nothing routes to prices and describes no call, so there is nothing to
// decide, and a vendor that lists hundreds of models (a gateway) would bury the rest. An unmatched id a new_model or
// new_version item names is left out and not counted: that item is the one with the action. Every other kind is an
// item. It reads every open item of the review queue (not only the newest 500 the queue's page lists, so the count
// is whole and a routed id is listed however many newer ids a gateway opened), the project's models once, and the
// upstream items of each vendor with an unmatched id.
func reviewSplit(ctx context.Context, d Deps, project string) ([]core.InboxItem, int, error) {
	rows, err := d.Store.ListReview(ctx, core.ReviewQuery{Project: project, Status: "open", All: true})
	if err != nil {
		return nil, 0, err
	}
	all := make([]core.InboxItem, 0, len(rows))
	vendors := map[string]bool{} // vendors with an unmatched id
	for _, r := range rows {
		it := reviewItem(r)
		if it.VendorModel != "" { // only an unmatched item has one
			vendors[it.Vendor] = true
		}
		all = append(all, it)
	}
	if len(vendors) == 0 {
		return all, 0, nil
	}
	named, err := upstreamNamed(ctx, d.Store, project, slices.Sorted(maps.Keys(vendors)))
	if err != nil {
		return nil, 0, err
	}
	routed := map[[2]string][]string{} // no registry: no route sends anything
	if d.Registry != nil {
		snap, err := d.Registry.Snapshot(project)
		if err != nil {
			return nil, 0, err
		}
		routed = routedModels(snap)
	}
	items, unrouted := all[:0], 0
	for _, it := range all {
		switch {
		case it.VendorModel == "":
		case named[it.Vendor+"/"+it.VendorModel]:
			continue // the new_model or new_version item of this id is the one with the action
		case len(routed[[2]string{it.Vendor, it.VendorModel}]) == 0:
			unrouted++
			continue // it waits in the review queue
		}
		items = append(items, it)
	}
	return items, unrouted, nil
}

// upstreamNamed answers the vendor/id pairs that a stored new_model or new_version item of project names, in any
// state, for each of vendors: one read per vendor.
func upstreamNamed(ctx context.Context, st core.Store, project string, vendors []string) (map[string]bool, error) {
	named := map[string]bool{}
	for _, v := range vendors {
		items, err := st.ListInboxItems(ctx, core.InboxQuery{Project: project, Kinds: []string{core.InboxNewModel, core.InboxNewVersion}, Vendor: v})
		if err != nil {
			return nil, err
		}
		for _, it := range items {
			named[it.Vendor+"/"+it.VendorModel] = true
		}
	}
	return named, nil
}

// reviewDetails are the fields of a review item's details its sentence reads; each kind sets some of them.
type reviewDetails struct {
	Vendor   string `json:"vendor"`   // unmatched, probe
	ID       string `json:"id"`       // unmatched: the vendor's model id
	Kept     string `json:"kept"`     // conflict: the catalog model kept
	Refused  string `json:"refused"`  // conflict: the catalog model set aside
	Family   string `json:"family"`   // tie, hold, probe
	Model    string `json:"model"`    // tie, hold: the catalog id the family would move to
	Identity string `json:"identity"` // probe: the catalog id the family would move to
	Source   string `json:"source"`   // guard
	Text     string `json:"text"`     // guard: a lowercase clause
	Reason   string `json:"reason"`   // hold: a lowercase clause
}

// reviewItem is the inbox item of one review-queue item: key catalog_review:<id>, one plain sentence, what it is
// about, actions open and dismiss. Details that lack what its kind's sentence needs get the fallback sentence.
func reviewItem(r core.ReviewItem) core.InboxItem {
	var d reviewDetails
	_ = json.Unmarshal(r.Details, &d) // details bobr did not write leave the fields empty: the fallback covers them
	it := core.InboxItem{ID: fmt.Sprintf("%s:%d", core.InboxCatalogReview, r.ID), Kind: core.InboxCatalogReview,
		Actions: []string{core.InboxActOpen, core.InboxActDismiss}, CreatedAt: r.OpenedAt}
	family := core.InboxRef{Kind: "family", Name: d.Family}
	switch {
	case r.Kind == "unmatched" && d.Vendor != "" && d.ID != "":
		it.Title = fmt.Sprintf("%s lists %s, and no catalog model matches it.", d.Vendor, d.ID)
		it.Subject, it.Vendor, it.VendorModel = core.InboxRef{Kind: "vendor", Name: d.Vendor}, d.Vendor, d.ID
	case r.Kind == "conflict" && d.Kept != "" && d.Refused != "":
		it.Title = fmt.Sprintf("Two sources link %s to different catalog models: bobr kept %s and set %s aside.",
			strings.TrimPrefix(r.Subject, "offer:"), d.Kept, d.Refused)
		it.Subject = core.InboxRef{Kind: "model", Name: d.Kept}
	case r.Kind == "tie" && d.Family != "" && d.Model != "":
		it.Title = fmt.Sprintf("Family %s waits for a person: %s came out the same day as another version.", d.Family, d.Model)
		it.Subject = family
	case r.Kind == "hold" && d.Family != "" && d.Model != "" && d.Reason != "":
		it.Title = fmt.Sprintf("Family %s will not move to %s on its own: %s.", d.Family, d.Model, strings.TrimSuffix(d.Reason, "."))
		it.Subject = family
	case r.Kind == "probe" && d.Family != "" && d.Vendor != "" && cmp.Or(d.Identity, d.Model) != "":
		it.Title = fmt.Sprintf("Family %s will not move to %s: its test calls on %s keep failing.", d.Family, cmp.Or(d.Identity, d.Model), d.Vendor)
		it.Subject = family
	case r.Kind == "guard" && d.Source != "" && d.Text != "":
		it.Title = fmt.Sprintf("The catalog source %s needs a check: %s.", d.Source, strings.TrimSuffix(guardText(d.Text), "."))
		it.Subject = core.InboxRef{Kind: "source", Name: d.Source}
	default:
		it.Title = fmt.Sprintf("The catalog review queue has a %s item about %s.", r.Kind, r.Subject)
		it.Subject = core.InboxRef{Kind: "source", Name: "catalog"}
	}
	return it
}

// reviewPrice is a price guard's text as internal/modelcat/guard_price.go writes it: "offer <key> price.<class> would
// change from <old> to <new>: <why>", or "would be <new>" when there was no price.
var reviewPrice = regexp.MustCompile(`(?s)^offer (\S+) price\.([a-z_]+) would (?:change from (\S+) to (\S+)|be (\S+))(:.*)?$`)

// guardText says a guard's text for a person: a price guard's class in words and its prices in dollars, "offer
// fake-a/swift-3 input price would change from $3.00 to $3000.00: more than 3x". Any other text, and a price that is
// not a number, stays as it is.
func guardText(text string) string {
	m := reviewPrice.FindStringSubmatch(text)
	if m == nil {
		return text
	}
	usd := func(s string) string {
		v, err := strconv.ParseFloat(s, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return s
		}
		return opsUSD(v)
	}
	what := "offer " + m[1] + " " + strings.ReplaceAll(m[2], "_", " ") + " price"
	if m[5] != "" {
		return what + " would be " + usd(m[5]) + m[6]
	}
	return what + " would change from " + usd(m[3]) + " to " + usd(m[4]) + m[6]
}

// DescribeReview gives each review item the sentence its inbox item shows (reviewItem's title), so the review queue
// and the inbox say an item in the same words. When snap is set, it also says of each unmatched item whether a route
// entry of snap sends its id at its vendor, by the rule the inbox lists them by (routedModels). Nothing is stored:
// the review list fills both fields as it answers.
func DescribeReview(items []core.ReviewItem, snap *core.Snapshot) {
	var routed map[[2]string][]string
	if snap != nil {
		routed = routedModels(snap)
	}
	for i := range items {
		it := reviewItem(items[i])
		items[i].Sentence = it.Title
		if it.VendorModel != "" && routed != nil { // only an unmatched item has a VendorModel
			items[i].Routed = new(len(routed[[2]string{it.Vendor, it.VendorModel}]) > 0)
		}
	}
}
