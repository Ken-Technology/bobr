// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package inbox

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The catalog_review kind: each open item of the catalog's review queue the project sees (its own and the
// server's) is one inbox item. Dismissing it hides it from the inbox only; the review queue keeps it open.
func init() { addCollector(core.InboxCatalogReview, reviewCollector) }

func reviewCollector(d Deps) Collector {
	return func(ctx context.Context, project string, _ time.Time) ([]core.InboxItem, error) {
		rows, err := d.Store.ListReview(ctx, core.ReviewQuery{Project: project, Status: "open"})
		if err != nil {
			return nil, err
		}
		items := make([]core.InboxItem, 0, len(rows))
		for _, r := range rows {
			items = append(items, reviewItem(r))
		}
		return items, nil
	}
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
		it.Title = fmt.Sprintf("The catalog source %s needs a check: %s.", d.Source, strings.TrimSuffix(d.Text, "."))
		it.Subject = core.InboxRef{Kind: "source", Name: d.Source}
	default:
		it.Title = fmt.Sprintf("The catalog review queue has a %s item about %s.", r.Kind, r.Subject)
		it.Subject = core.InboxRef{Kind: "source", Name: "catalog"}
	}
	return it
}
