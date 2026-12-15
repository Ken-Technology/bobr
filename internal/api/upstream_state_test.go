// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/modelcat"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// Each model has one upstream state, the first that holds of retiring, newer version, price changed and up to date,
// and says how its price is kept.
func TestUpstreamModelStates(t *testing.T) {
	ctx := context.Background()
	m := startMove(t, "off", nil)
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "catalog", "demo-v6.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.dir, "demo.yaml"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	if rr, err := m.Parts.Catalog.Run(ctx, "demo", "", modelcat.RunOptions{}); err != nil || rr.Run.Status != "ok" {
		t.Fatalf("demo-v6 run: %+v %v", rr.Run, err)
	}
	for name, spec := range map[string]string{
		"large-1": `{"types": ["chat"], "price": {"input": 3, "output": 12, "source": "catalog"},
			"route": [{"vendors": [{"vendor": "fake-a", "vendor_model": "large-1"}]}]}`,
		"embed-1": `{"types": ["chat"],
			"route": [{"vendors": [{"vendor": "fake-a", "vendor_model": "embed-1", "price": {"input": 0.1, "source": "listing"}}]}]}`,
		"small-1-1017": `{"types": ["chat"], "price": {"input": 1, "output": 4},
			"route": [{"vendors": [{"vendor": "fake-b", "vendor_model": "small-1-1017", "price": {"input": 1, "output": 4, "source": "carried"}}]},
				{"vendors": [{"vendor": "fake-a", "vendor_model": "small-1-1017"}]}]}`,
		"large-1-1017": `{"types": ["chat"], "route": [{"vendors": [{"vendor": "fake-a", "vendor_model": "large-1-1017"}]}]}`,
	} {
		m.MustCLI(t, "set", "model", name, "--spec", spec, "--reason", "t")
	}
	now := time.Now().UTC()
	add := func(it core.InboxItem) core.InboxItem {
		t.Helper()
		it.Title = "an upstream change"
		got, _, err := m.Store.AddInboxItem(ctx, "demo", it)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	price := add(core.InboxItem{ID: "price_change:large-1:fake-a:a1", Kind: core.InboxPriceChange, Vendor: "fake-a", Model: "large-1",
		CreatedAt: now.Add(-time.Hour)})
	add(core.InboxItem{ID: "price_change:small-1:fake-a:b2", Kind: core.InboxPriceChange, State: core.InboxDismissed, Vendor: "fake-a",
		Model: "small-1", CreatedAt: now.Add(-2 * time.Hour)})
	newer := add(core.InboxItem{ID: "new_version:fake-b/small-1-1214:small-1-1017", Kind: core.InboxNewVersion, Vendor: "fake-b",
		Model: "small-1-1017", VendorModel: "small-1-1214", Guess: true, CreatedAt: now.Add(-3 * time.Hour)})
	add(core.InboxItem{ID: "price_change:small-1-1017:fake-b:c3", Kind: core.InboxPriceChange, Vendor: "fake-b", Model: "small-1-1017",
		CreatedAt: now.Add(-time.Hour)})
	add(core.InboxItem{ID: "new_version:fake-a/swift-3:swift-2", Kind: core.InboxNewVersion, Vendor: "fake-a", Model: "swift-2",
		VendorModel: "swift-3", CreatedAt: now})
	ret, err := m.Parts.Catalog.Retiring(ctx, "demo", 3650)
	if err != nil || len(ret.Models) != 1 || ret.Models[0].Model != "swift-2" {
		t.Fatalf("retiring %+v %v, want swift-2 only", ret, err)
	}

	reader, _ := rolesNewKey(t, m.Server, "reader", core.RoleRead)
	resp, body := m.Do(t, "GET", "/admin/v1/upstream/models", "", rolesAs(reader)...)
	var ans api.ModelUpstreamStateList
	if err := json.Unmarshal(body, &ans); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("upstream models: %d %s", resp.StatusCode, body)
	}
	got := map[string]api.ModelUpstreamState{}
	var names []string
	for _, s := range ans.Models {
		got[s.Model] = s
		names = append(names, s.Model)
	}
	if want := []string{"embed-1", "large-1", "large-1-1017", "small-1", "small-1-1017", "swift-2"}; !slices.Equal(names, want) {
		t.Fatalf("models %v, want %v", names, want)
	}
	for _, want := range []api.ModelUpstreamState{
		{Model: "embed-1", State: "up_to_date", Price: "follows", PriceVendor: "fake-a"},
		{Model: "large-1", State: "price_changed", ItemID: price.ID, Price: "follows", PriceVendor: "fake-a"},
		{Model: "large-1-1017", State: "up_to_date", Price: "none"},
		{Model: "small-1", State: "up_to_date", Price: "set_by_hand"},
		{Model: "small-1-1017", State: "newer_version", ItemID: newer.ID, Newer: "small-1-1214", Price: "not_confirmed", PriceVendor: "fake-b"},
	} {
		if got[want.Model] != want {
			t.Errorf("%s = %+v, want %+v", want.Model, got[want.Model], want)
		}
	}
	if s := got["swift-2"]; s.State != "retiring" || s.RetiresAt != ret.Models[0].RetiresAt || s.ItemID != "" || s.Newer != "" {
		t.Errorf("swift-2 = %+v, want retiring on %s, over its open new_version item", s, ret.Models[0].RetiresAt)
	}
}

// The stats count the last 30 days of the four upstream kinds, by state.
func TestUpstreamStats(t *testing.T) {
	ctx := context.Background()
	srv := servertest.Start(t)
	now := time.Now().UTC()
	day := 24 * time.Hour
	for _, it := range []core.InboxItem{
		{ID: "price_change:small-1:fake-a:a1", Kind: core.InboxPriceChange, CreatedAt: now.Add(-time.Hour)},
		{ID: "price_change:small-1:fake-a:a2", Kind: core.InboxPriceChange, State: core.InboxApplied, CreatedAt: now.Add(-day)},
		{ID: "price_change:small-1:fake-a:a3", Kind: core.InboxPriceChange, State: core.InboxAutoApplied, CreatedAt: now.Add(-2 * day)},
		{ID: "price_change:small-1:fake-a:a4", Kind: core.InboxPriceChange, State: core.InboxDismissed, CreatedAt: now.Add(-29 * day)},
		{ID: "price_change:small-1:fake-a:a5", Kind: core.InboxPriceChange, State: core.InboxUndone, CreatedAt: now.Add(-time.Hour)},
		{ID: "price_change:small-1:fake-a:a6", Kind: core.InboxPriceChange, State: core.InboxApplied, CreatedAt: now.Add(-31 * day)},
		{ID: "new_model:fake-a/embed-1", Kind: core.InboxNewModel, State: core.InboxAutoApplied, CreatedAt: now.Add(-time.Hour)},
		{ID: "retiring:small-1:2027-01-31", Kind: core.InboxRetiring, State: core.InboxDismissed, CreatedAt: now.Add(-time.Hour)},
	} {
		it.Title = "an upstream change"
		if _, _, err := srv.Store.AddInboxItem(ctx, "demo", it); err != nil {
			t.Fatal(err)
		}
	}
	reader, _ := rolesNewKey(t, srv, "reader", core.RoleRead)
	resp, body := srv.Do(t, "GET", "/admin/v1/upstream/stats", "", rolesAs(reader)...)
	var ans api.UpstreamStats
	if err := json.Unmarshal(body, &ans); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("upstream stats: %d %s", resp.StatusCode, body)
	}
	want := api.UpstreamStats{Days: 30, Kinds: []api.UpstreamKindStats{
		{Kind: "price_change", Seen: 5, Applied: 1, AutoApplied: 1, Dismissed: 1},
		{Kind: "new_version"},
		{Kind: "new_model", Seen: 1, AutoApplied: 1},
		{Kind: "limits_change"},
	}}
	if !reflect.DeepEqual(ans, want) {
		t.Errorf("stats %+v, want %+v", ans, want)
	}
}
