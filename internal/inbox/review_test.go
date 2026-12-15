// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package inbox

import (
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestReviewItem(t *testing.T) {
	at := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		kind, subject, details string
		title                  string
		subject2               core.InboxRef
	}{
		{"unmatched", "fake-a/small-1-1214", `{"vendor":"fake-a","id":"small-1-1214","reason":"no catalog model has this id"}`,
			"fake-a lists small-1-1214, and no catalog model matches it.", core.InboxRef{Kind: "vendor", Name: "fake-a"}},
		{"conflict", "offer:openrouter/small-1", `{"kept":"acme/small-1","kept_by":"source","refused":"nimbus/small-1","refused_by":"name"}`,
			"Two sources link openrouter/small-1 to different catalog models: bobr kept acme/small-1 and set nimbus/small-1 aside.",
			core.InboxRef{Kind: "model", Name: "acme/small-1"}},
		{"tie", "family:small:acme/small-1-1214", `{"family":"small","current":"small-1","model":"acme/small-1-1214","reason":"x","release_date":"2026-12-14"}`,
			"Family small waits for a person: acme/small-1-1214 came out the same day as another version.", core.InboxRef{Kind: "family", Name: "small"}},
		{"hold", "family:small:acme/small-1-1214", `{"family":"small","current":"small-1","model":"acme/small-1-1214","reason":"acme/small-1-1214 lacks tools, which small-1 has"}`,
			"Family small will not move to acme/small-1-1214 on its own: acme/small-1-1214 lacks tools, which small-1 has.", core.InboxRef{Kind: "family", Name: "small"}},
		{"probe", "family:small:acme/small-1-1214", `{"family":"small","model":"small-1-1214","identity":"acme/small-1-1214","vendor":"fake-a","reason":"three probes in a row failed"}`,
			"Family small will not move to acme/small-1-1214: its test calls on fake-a keep failing.", core.InboxRef{Kind: "family", Name: "small"}},
		{"guard", "openrouter:churn", `{"run_id":7,"source":"openrouter","guard":"churn","text":"the run would create 90 models, more than 50 in one run of a public source"}`,
			"The catalog source openrouter needs a check: the run would create 90 models, more than 50 in one run of a public source.",
			core.InboxRef{Kind: "source", Name: "openrouter"}},
		{"hold", "family:small:x", `{}`,
			"The catalog review queue has a hold item about family:small:x.", core.InboxRef{Kind: "source", Name: "catalog"}},
	} {
		it := reviewItem(core.ReviewItem{ID: 12, Kind: c.kind, Subject: c.subject, Details: []byte(c.details), OpenedAt: at})
		if it.Title != c.title || it.Subject != c.subject2 {
			t.Errorf("%s: %q %+v\nwant %q %+v", c.kind, it.Title, it.Subject, c.title, c.subject2)
		}
		if it.ID != "catalog_review:12" || it.Kind != core.InboxCatalogReview || !it.CreatedAt.Equal(at) ||
			len(it.Actions) != 2 || it.Actions[0] != core.InboxActOpen || it.Actions[1] != core.InboxActDismiss {
			t.Errorf("%s: %+v", c.kind, it)
		}
	}
}
