// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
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
	states := func() map[string]api.ModelUpstreamState {
		t.Helper()
		resp, body := m.Do(t, "GET", "/admin/v1/upstream/models", "", rolesAs(reader)...)
		var ans api.ModelUpstreamStateList
		if err := json.Unmarshal(body, &ans); err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("upstream models: %d %s", resp.StatusCode, body)
		}
		var names []string
		got := map[string]api.ModelUpstreamState{}
		for _, s := range ans.Models {
			got[s.Model] = s
			names = append(names, s.Model)
		}
		if !slices.IsSorted(names) {
			t.Fatalf("models %v, want them by name", names)
		}
		return got
	}
	got := states()
	if names, want := slices.Sorted(maps.Keys(got)), []string{"embed-1", "large-1", "large-1-1017", "small-1", "small-1-1017", "swift-2"}; !slices.Equal(names, want) {
		t.Fatalf("models %v, want %v", names, want)
	}
	for _, want := range []api.ModelUpstreamState{
		{Model: "embed-1", State: "up_to_date", Price: "follows", PriceVendor: "fake-a"},
		{Model: "large-1", State: "price_changed", ItemID: price.ID, Price: "follows", PriceVendor: "fake-a"},
		{Model: "large-1-1017", State: "up_to_date", Price: "none"},
		{Model: "small-1", State: "up_to_date", Price: "set_by_hand"},
		{Model: "small-1-1017", State: "newer_version", ItemID: newer.ID, Newer: "small-1-1214", Vendor: "fake-b", Price: "not_confirmed", PriceVendor: "fake-b"},
	} {
		if got[want.Model] != want {
			t.Errorf("%s = %+v, want %+v", want.Model, got[want.Model], want)
		}
	}
	if s := got["swift-2"]; s.State != "retiring" || s.RetiresAt != ret.Models[0].RetiresAt || s.ItemID != "" || s.Newer != "" {
		t.Errorf("swift-2 = %+v, want retiring on %s, over its open new_version item", s, ret.Models[0].RetiresAt)
	}

	// A newer version that was added keeps its model behind while something names it: no item waits, and the model
	// added for it is what to switch to. A person's dismissal, or a model nothing names, reads up to date.
	m.MustCLI(t, "set", "model", "small-1-1214", "--spec",
		`{"types": ["chat"], "route": [{"vendors": [{"vendor": "fake-a", "vendor_model": "small-1-1214"}]}]}`, "--reason", "t")
	m.MustCLI(t, "set", "model", "large-1-1214", "--spec",
		`{"types": ["chat"], "route": [{"vendors": [{"vendor": "fake-a", "vendor_model": "large-1-1214"}]}]}`, "--reason", "t")
	m.MustCLI(t, "set", "operation", "support.big", "--spec",
		`{"group": "support", "type": "chat", "settings": {"model": "large-1-1017"}}`, "--reason", "t")
	add(core.InboxItem{ID: "new_version:fake-a/small-1-1214:small-1", Kind: core.InboxNewVersion, State: core.InboxAutoApplied,
		Vendor: "fake-a", Model: "small-1", VendorModel: "small-1-1214", CreatedAt: now})
	add(core.InboxItem{ID: "new_version:fake-a/large-1-1214:large-1-1017", Kind: core.InboxNewVersion, State: core.InboxDismissed,
		ResolvedBy: "admin", Vendor: "fake-a", Model: "large-1-1017", VendorModel: "large-1-1214", CreatedAt: now})
	add(core.InboxItem{ID: "new_version:fake-a/small-1-1214:embed-1", Kind: core.InboxNewVersion, State: core.InboxApplied,
		ResolvedBy: "admin", Vendor: "fake-a", Model: "embed-1", VendorModel: "small-1-1214", CreatedAt: now})
	got = states()
	if s, want := got["small-1"], (api.ModelUpstreamState{Model: "small-1", State: "newer_version", Newer: "small-1-1214",
		Vendor: "fake-a", NewModel: "small-1-1214", Price: "set_by_hand"}); s != want {
		t.Errorf("small-1 = %+v, want %+v", s, want)
	}
	for _, name := range []string{"large-1-1017", "embed-1"} {
		if s := got[name]; s.State != "up_to_date" || s.Vendor != "" || s.NewModel != "" {
			t.Errorf("%s = %+v, want up_to_date", name, s)
		}
	}
	// Once nothing names small-1, it is up to date.
	m.MustCLI(t, "delete", "operation", "support.reply", "--reason", "t")
	if s := states()["small-1"]; s.State != "up_to_date" {
		t.Errorf("small-1 with nothing naming it = %+v, want up_to_date", s)
	}
}

// TestUpstreamNewerVersionNotByNameOrder: a model that sends the newer id itself, on a later tier, still shows the newer
// version a model of its own sends. tiny-1 sorts before tiny-1-1214, so reading the first model by name found tiny-1
// itself and called it up to date.
func TestUpstreamNewerVersionNotByNameOrder(t *testing.T) {
	ctx := context.Background()
	m := startMove(t, "off", nil)
	m.MustCLI(t, "set", "model", "tiny-1", "--spec", `{"types": ["chat"], "route": [
		{"vendors": [{"vendor": "fake-b", "vendor_model": "tiny-1"}]},
		{"vendors": [{"vendor": "fake-a", "vendor_model": "tiny-1-1214"}]}]}`, "--reason", "t")
	m.MustCLI(t, "set", "model", "tiny-1-1214", "--spec",
		`{"types": ["chat"], "route": [{"vendors": [{"vendor": "fake-a", "vendor_model": "tiny-1-1214"}]}]}`, "--reason", "t")
	m.MustCLI(t, "set", "operation", "support.tiny", "--spec",
		`{"group": "support", "type": "chat", "settings": {"model": "tiny-1"}}`, "--reason", "t")
	if _, _, err := m.Store.AddInboxItem(ctx, "demo", core.InboxItem{ID: "new_version:fake-a/tiny-1-1214:tiny-1", Kind: core.InboxNewVersion,
		State: core.InboxAutoApplied, Title: "an upstream change", Vendor: "fake-a", Model: "tiny-1", VendorModel: "tiny-1-1214",
		CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	resp, body := m.Do(t, "GET", "/admin/v1/upstream/models", "")
	var ans api.ModelUpstreamStateList
	if err := json.Unmarshal(body, &ans); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("upstream models: %d %s", resp.StatusCode, body)
	}
	found := false
	for _, s := range ans.Models {
		if s.Model != "tiny-1" {
			continue
		}
		found = true
		if s.State != "newer_version" || s.Newer != "tiny-1-1214" || s.NewModel != "tiny-1-1214" {
			t.Errorf("tiny-1 = %+v, want newer_version, switching to tiny-1-1214", s)
		}
	}
	if !found {
		t.Fatalf("no tiny-1 in %s", body)
	}
}

// A model shows as retiring only as the inbox lists it: within 90 days, and while something names it.
func TestUpstreamModelStatesRetiringAsTheInbox(t *testing.T) {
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
	get := func() api.ModelUpstreamState {
		t.Helper()
		resp, body := m.Do(t, "GET", "/admin/v1/upstream/models", "")
		var ans api.ModelUpstreamStateList
		if err := json.Unmarshal(body, &ans); err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("upstream models: %d %s", resp.StatusCode, body)
		}
		for _, s := range ans.Models {
			if s.Model == "swift-2" {
				return s
			}
		}
		t.Fatal("no swift-2")
		return api.ModelUpstreamState{}
	}
	if s := get(); s.State != "retiring" {
		t.Fatalf("swift-2 in use = %+v, want retiring", s)
	}
	m.MustCLI(t, "delete", "operation", "support.pinned", "--reason", "t")
	m.MustCLI(t, "delete", "family", "swift", "--reason", "t")
	if s := get(); s.State != "up_to_date" {
		t.Errorf("swift-2 with nothing naming it = %+v, want up_to_date, as the inbox lists no retirement for it", s)
	}
}

// The stats count the last 30 days of the four upstream kinds, each item once by where it stands; a dismissal with no
// resolver is bobr's own close.
func TestUpstreamStats(t *testing.T) {
	ctx := context.Background()
	srv := servertest.Start(t)
	now := time.Now().UTC()
	day := 24 * time.Hour
	for _, it := range []core.InboxItem{
		{ID: "price_change:small-1:fake-a:a1", Kind: core.InboxPriceChange, CreatedAt: now.Add(-time.Hour)},
		{ID: "price_change:small-1:fake-a:a2", Kind: core.InboxPriceChange, State: core.InboxApplied, CreatedAt: now.Add(-day)},
		{ID: "price_change:small-1:fake-a:a3", Kind: core.InboxPriceChange, State: core.InboxAutoApplied, CreatedAt: now.Add(-2 * day)},
		{ID: "price_change:small-1:fake-a:a4", Kind: core.InboxPriceChange, State: core.InboxDismissed, ResolvedBy: "ana@example.com",
			CreatedAt: now.Add(-29 * day)},
		{ID: "price_change:small-1:fake-a:a5", Kind: core.InboxPriceChange, State: core.InboxUndone, CreatedAt: now.Add(-time.Hour)},
		{ID: "price_change:small-1:fake-a:a6", Kind: core.InboxPriceChange, State: core.InboxApplied, CreatedAt: now.Add(-31 * day)},
		{ID: "price_change:small-1:fake-a:a7", Kind: core.InboxPriceChange, State: core.InboxDismissed, CreatedAt: now.Add(-3 * day)}, // bobr closed it
		{ID: "new_model:fake-a/embed-1", Kind: core.InboxNewModel, State: core.InboxAutoApplied, CreatedAt: now.Add(-time.Hour)},
		{ID: "new_model:fake-a/swift-1", Kind: core.InboxNewModel, CreatedAt: now.Add(-time.Hour)},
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
		{Kind: "price_change", Seen: 6, Waiting: 1, Applied: 1, AutoApplied: 1, Dismissed: 1, ClosedByBobr: 1, Undone: 1},
		{Kind: "new_version"},
		{Kind: "new_model", Seen: 2, Waiting: 1, AutoApplied: 1},
		{Kind: "limits_change"},
	}}
	if !reflect.DeepEqual(ans, want) {
		t.Errorf("stats %+v, want %+v", ans, want)
	}
}

// With several open items of a kind for a model, the most recently updated one names its state; items that are not
// open, and items of another project, name none. With no catalog service the route still answers, and no model is
// retiring. Reading either route moves and writes no inbox item.
func TestUpstreamModelsNewestItemNoCatalog(t *testing.T) {
	ctx := context.Background()
	srv := servertest.Start(t, func(p *api.Parts) { p.Catalog = nil })
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	for name, spec := range map[string]string{
		"large-1": `{"types": ["chat"], "price": {"input": 3, "output": 12, "source": "listing"},
			"route": [{"vendors": [{"vendor": "fake-b", "vendor_model": "large-1"}]}]}`,
		"embed-1": `{"types": ["chat"], "route": [{"vendors": [{"vendor": "fake-a", "vendor_model": "embed-1"}]}]}`,
	} {
		srv.MustCLI(t, "set", "model", name, "--spec", spec, "--reason", "t")
	}
	now := time.Now().UTC()
	add := func(project string, it core.InboxItem) {
		t.Helper()
		it.Title = "an upstream change"
		if _, _, err := srv.Store.AddInboxItem(ctx, project, it); err != nil {
			t.Fatal(err)
		}
	}
	add("demo", core.InboxItem{ID: "new_version:fake-a/small-2:small-1", Kind: core.InboxNewVersion, Model: "small-1",
		VendorModel: "small-2", CreatedAt: now.Add(-2 * time.Hour)})
	add("demo", core.InboxItem{ID: "new_version:fake-a/small-3:small-1", Kind: core.InboxNewVersion, Model: "small-1",
		VendorModel: "small-3", CreatedAt: now.Add(-time.Hour)})
	add("demo", core.InboxItem{ID: "new_version:fake-a/small-4:small-1", Kind: core.InboxNewVersion, State: core.InboxDismissed,
		Model: "small-1", VendorModel: "small-4", CreatedAt: now})
	add("demo", core.InboxItem{ID: "price_change:large-1:fake-b:a1", Kind: core.InboxPriceChange, Model: "large-1",
		CreatedAt: now.Add(-3 * time.Hour)})
	add("demo", core.InboxItem{ID: "price_change:large-1:fake-b:a2", Kind: core.InboxPriceChange, Model: "large-1",
		CreatedAt: now.Add(-30 * time.Minute)})
	add("demo", core.InboxItem{ID: "price_change:large-1:fake-b:a3", Kind: core.InboxPriceChange, State: core.InboxApplied,
		Model: "large-1", CreatedAt: now})
	add("other", core.InboxItem{ID: "new_version:fake-a/embed-2:embed-1", Kind: core.InboxNewVersion, Model: "embed-1",
		VendorModel: "embed-2", CreatedAt: now})
	add("other", core.InboxItem{ID: "price_change:embed-1:fake-a:b1", Kind: core.InboxPriceChange, State: core.InboxApplied,
		Model: "embed-1", CreatedAt: now})
	before, err := srv.Store.ListInboxItems(ctx, core.InboxQuery{Project: "demo"})
	if err != nil {
		t.Fatal(err)
	}

	reader, _ := rolesNewKey(t, srv, "reader", core.RoleRead)
	resp, body := srv.Do(t, "GET", "/admin/v1/upstream/models", "", rolesAs(reader)...)
	var rows struct{ Models []map[string]any }
	if err := json.Unmarshal(body, &rows); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("upstream models with no catalog service: %d %s", resp.StatusCode, body)
	}
	fields := []string{"item_id", "model", "new_model", "newer", "price", "price_vendor", "retires_at", "state", "vendor"}
	for _, row := range rows.Models {
		if keys := slices.Sorted(maps.Keys(row)); !slices.Equal(keys, fields) {
			t.Errorf("row %v has the keys %v, want every field %v", row, keys, fields)
		}
	}
	var ans api.ModelUpstreamStateList
	if err := json.Unmarshal(body, &ans); err != nil {
		t.Fatal(err)
	}
	want := api.ModelUpstreamStateList{Models: []api.ModelUpstreamState{
		{Model: "embed-1", State: "up_to_date", Price: "none"},
		{Model: "large-1", State: "price_changed", ItemID: "price_change:large-1:fake-b:a2", Price: "follows", PriceVendor: "fake-b"},
		{Model: "small-1", State: "newer_version", ItemID: "new_version:fake-a/small-3:small-1", Newer: "small-3", Price: "set_by_hand"},
	}}
	if !reflect.DeepEqual(ans, want) {
		t.Errorf("models %+v, want %+v", ans, want)
	}

	resp, body = srv.Do(t, "GET", "/admin/v1/upstream/stats", "", rolesAs(reader)...)
	var stats api.UpstreamStats
	if err := json.Unmarshal(body, &stats); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("upstream stats: %d %s", resp.StatusCode, body)
	}
	if wantStats := (api.UpstreamStats{Days: 30, Kinds: []api.UpstreamKindStats{
		{Kind: "price_change", Seen: 3, Waiting: 2, Applied: 1},
		{Kind: "new_version", Seen: 3, Waiting: 2, ClosedByBobr: 1},
		{Kind: "new_model"},
		{Kind: "limits_change"},
	}}); !reflect.DeepEqual(stats, wantStats) {
		t.Errorf("stats %+v, want %+v: only project demo's rows", stats, wantStats)
	}

	after, err := srv.Store.ListInboxItems(ctx, core.InboxQuery{Project: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(after, before) {
		t.Errorf("reading the upstream routes changed the inbox:\n%+v\nwas\n%+v", after, before)
	}
}

// Every vendor of the project, by name, with its newest item of the four upstream kinds in any state; a vendor with
// none has its name alone. Another kind, a vendor the project lacks and another project's items are left out.
func TestUpstreamVendors(t *testing.T) {
	ctx := context.Background()
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil) // vendors fake-a and fake-b
	now := time.Now().UTC().Truncate(time.Second)
	for _, add := range []struct {
		project string
		it      core.InboxItem
	}{
		{"demo", core.InboxItem{ID: "price_change:small-1:fake-a:a1", Kind: core.InboxPriceChange, State: core.InboxApplied,
			Title: "fake-a lowered the price of small-1.", Vendor: "fake-a", CreatedAt: now.Add(-48 * time.Hour)}},
		{"demo", core.InboxItem{ID: "new_version:fake-a/small-1-1214:small-1", Kind: core.InboxNewVersion,
			Title: "fake-a lists small-1-1214, a newer version of small-1.", Vendor: "fake-a", CreatedAt: now.Add(-time.Hour)}},
		{"demo", core.InboxItem{ID: "retiring:small-1:2027-01-31", Kind: core.InboxRetiring, State: core.InboxDismissed,
			Title: "small-1 retires on Jan 31.", Vendor: "fake-a", CreatedAt: now}},
		{"demo", core.InboxItem{ID: "new_model:fake-c/large-1", Kind: core.InboxNewModel,
			Title: "fake-c lists large-1.", Vendor: "fake-c", CreatedAt: now}},
		{"other", core.InboxItem{ID: "new_model:fake-b/large-1", Kind: core.InboxNewModel,
			Title: "fake-b lists large-1.", Vendor: "fake-b", CreatedAt: now}},
	} {
		if _, _, err := srv.Store.AddInboxItem(ctx, add.project, add.it); err != nil {
			t.Fatal(err)
		}
	}
	before, err := srv.Store.ListInboxItems(ctx, core.InboxQuery{Project: "demo"})
	if err != nil {
		t.Fatal(err)
	}

	reader, _ := rolesNewKey(t, srv, "reader", core.RoleRead)
	resp, body := srv.Do(t, "GET", "/admin/v1/upstream/vendors", "", rolesAs(reader)...)
	var ans api.UpstreamVendorList
	if err := json.Unmarshal(body, &ans); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("upstream vendors: %d %s", resp.StatusCode, body)
	}
	if len(ans.Vendors) != 2 || !ans.Vendors[0].LastChangeAt.Equal(now.Add(-time.Hour)) {
		t.Fatalf("vendors %+v, want fake-a seen an hour ago and fake-b", ans.Vendors)
	}
	ans.Vendors[0].LastChangeAt = time.Time{}
	want := api.UpstreamVendorList{Vendors: []core.UpstreamVendorSeen{
		{Vendor: "fake-a", LastChangeKind: core.InboxNewVersion, LastChangeState: core.InboxOpen,
			LastChangeTitle: "fake-a lists small-1-1214, a newer version of small-1."},
		{Vendor: "fake-b"},
	}}
	if !reflect.DeepEqual(ans, want) {
		t.Errorf("vendors %+v, want %+v", ans, want)
	}
	var raw struct{ Vendors []map[string]any }
	if err := json.Unmarshal(body, &raw); err != nil || len(raw.Vendors) != 2 || len(raw.Vendors[1]) != 1 {
		t.Errorf("a vendor with no change has its name alone: %s", body)
	}

	// Reading writes nothing.
	after, err := srv.Store.ListInboxItems(ctx, core.InboxQuery{Project: "demo"})
	if err != nil || !reflect.DeepEqual(after, before) {
		t.Errorf("the read changed the inbox: %+v, was %+v (%v)", after, before, err)
	}
}

// Who resolved a vendor's last change goes with it: a person's address, or nothing when bobr closed it itself.
func TestUpstreamVendorsSayWhoResolved(t *testing.T) {
	ctx := context.Background()
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil) // vendors fake-a and fake-b
	now := time.Now().UTC().Truncate(time.Second)
	for _, it := range []core.InboxItem{
		{ID: "new_model:fake-a/swift-1", Kind: core.InboxNewModel, State: core.InboxDismissed, ResolvedBy: "ana@example.com",
			Title: "fake-a lists swift-1.", Vendor: "fake-a", CreatedAt: now},
		{ID: "new_version:fake-b/small-1-1214:small-1", Kind: core.InboxNewVersion, State: core.InboxDismissed,
			Title: "fake-b lists small-1-1214, a newer version of small-1.", Vendor: "fake-b", CreatedAt: now},
	} {
		if _, _, err := srv.Store.AddInboxItem(ctx, "demo", it); err != nil {
			t.Fatal(err)
		}
	}
	resp, body := srv.Do(t, "GET", "/admin/v1/upstream/vendors", "")
	var ans api.UpstreamVendorList
	if err := json.Unmarshal(body, &ans); err != nil || resp.StatusCode != http.StatusOK || len(ans.Vendors) != 2 {
		t.Fatalf("upstream vendors: %d %s", resp.StatusCode, body)
	}
	if a, b := ans.Vendors[0], ans.Vendors[1]; a.LastChangeResolvedBy != "ana@example.com" ||
		b.LastChangeState != core.InboxDismissed || b.LastChangeResolvedBy != "" {
		t.Errorf("vendors %+v, want fake-a's dismissed by ana@example.com and fake-b's closed by bobr", ans.Vendors)
	}
}

// A project with no vendors answers an empty list, not null, and the route beside it, a vendor's listed models under
// /admin/v1/upstream/vendors/{name}/models, still answers its own shape.
func TestUpstreamVendorsEmptyAndNeighbour(t *testing.T) {
	srv := servertest.Start(t)
	resp, body := srv.Do(t, "GET", "/admin/v1/upstream/vendors", "")
	var empty map[string]json.RawMessage
	if err := json.Unmarshal(body, &empty); err != nil || resp.StatusCode != http.StatusOK || string(empty["vendors"]) != "[]" {
		t.Errorf("no vendors: %d %s", resp.StatusCode, body)
	}

	srv.RegisterSlice(t, fakevendor.Start(t), nil) // vendors fake-a and fake-b
	resp, body = srv.Do(t, "GET", "/admin/v1/upstream/vendors/fake-a/models", "")
	var listed modelcat.VendorListedModelList
	if err := json.Unmarshal(body, &listed); err != nil || resp.StatusCode != http.StatusOK || listed.Vendor != "fake-a" {
		t.Errorf("fake-a's listed models: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/upstream/vendors", "")
	var ans api.UpstreamVendorList
	if err := json.Unmarshal(body, &ans); err != nil || resp.StatusCode != http.StatusOK ||
		!reflect.DeepEqual(ans, api.UpstreamVendorList{Vendors: []core.UpstreamVendorSeen{{Vendor: "fake-a"}, {Vendor: "fake-b"}}}) {
		t.Errorf("two vendors, nothing seen: %d %s", resp.StatusCode, body)
	}
}
