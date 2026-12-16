// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/modelcat"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// upstreamAdded is the answer of POST /admin/v1/upstream/vendors/{name}/models.
type upstreamAdded struct {
	Created []struct {
		Name           string `json:"name"`
		VendorModel    string `json:"vendor_model"`
		PriceConfirmed bool   `json:"price_confirmed"`
	} `json:"created"`
	ChangeSet *core.ChangeSet `json:"change_set"`
	Changes   []core.Change   `json:"changes"`
}

const upstreamPath = "/admin/v1/upstream/vendors/fake-a/models"

func TestUpstreamVendorModels(t *testing.T) {
	srv, v := vendorSlice(t)
	setList(v, "small-1", "small-1-1214", "swift-1", "swift-2", "swift-3")
	if res := srv.syncCLI(t, "vendors"); len(res.Runs) != 1 || res.Runs[0].Status != "ok" {
		t.Fatalf("vendors run %+v", res.Runs)
	}
	list := func() map[string]modelcat.VendorListedModel {
		t.Helper()
		resp, body := srv.Do(t, "GET", upstreamPath, "")
		var got modelcat.VendorListedModelList
		if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &got) != nil || got.Vendor != "fake-a" || got.ListedAt == nil {
			t.Fatalf("list: %d %s", resp.StatusCode, body)
		}
		out := map[string]modelcat.VendorListedModel{}
		for _, m := range got.Models {
			out[m.ID] = m
		}
		return out
	}
	got := list()
	if m := got["small-1"]; len(got) != 5 || m.Model != "small-1" || m.Status != "in_use" {
		t.Errorf("small-1: %+v of %d rows", m, len(got))
	}
	if m := got["small-1-1214"]; m.Model != "" || m.Status != "new" || m.Price != nil {
		t.Errorf("small-1-1214: %+v", m)
	}
	if m := got["swift-1"]; m.Status != "new" || m.Price == nil || m.Price.Input != 1 || m.Price.Output != 4 || m.ContextWindow != 128000 {
		t.Errorf("swift-1: %+v", m)
	}
	if resp, body := srv.Do(t, "GET", "/admin/v1/upstream/vendors/nope/models", ""); resp.StatusCode != http.StatusNotFound {
		t.Errorf("an unknown vendor: %d %s", resp.StatusCode, body)
	}

	add := func(path, body string, header ...string) (int, upstreamAdded, string) {
		t.Helper()
		resp, raw := srv.Do(t, "POST", path, body, header...)
		var out upstreamAdded
		if resp.StatusCode == http.StatusOK {
			if err := json.Unmarshal(raw, &out); err != nil {
				t.Fatalf("%v: %s", err, raw)
			}
		}
		return resp.StatusCode, out, string(raw)
	}
	exists := func(name string) bool {
		resp, _ := srv.Do(t, "GET", "/admin/v1/objects/model/"+name, "")
		return resp.StatusCode == http.StatusOK
	}
	spec := func(name string) core.ModelSpec {
		t.Helper()
		var obj core.Object
		var s core.ModelSpec
		resp, body := srv.Do(t, "GET", "/admin/v1/objects/model/"+name, "")
		if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &obj) != nil || json.Unmarshal(obj.Spec, &s) != nil {
			t.Fatalf("model %s: %d %s", name, resp.StatusCode, body)
		}
		return s
	}

	// One id fake-a does not list: 404, and nothing is written.
	if code, _, body := add(upstreamPath, `{"models":[{"id":"small-1-1214","from":"small-1"},{"id":"nope"}]}`); code != http.StatusNotFound || exists("small-1-1214") {
		t.Errorf("one bad id: %d %s", code, body)
	}
	// A dry run answers what it would write, and writes nothing.
	code, res, body := add(upstreamPath+"?dry_run=true", `{"models":[{"id":"small-1-1214","from":"small-1"}]}`)
	if code != http.StatusOK || len(res.Created) != 1 || res.Created[0].Name != "small-1-1214" || res.Created[0].PriceConfirmed ||
		len(res.Changes) != 1 || res.Changes[0].ID != 0 || exists("small-1-1214") {
		t.Errorf("dry run: %d %s", code, body)
	}
	if res.ChangeSet != nil {
		t.Errorf("one model is no set: %+v", res.ChangeSet)
	}
	// No note: bobr writes its own sentence, and both models go in one write.
	code, res, body = add(upstreamPath, `{"models":[{"id":"small-1-1214","from":"small-1"},{"id":"swift-1"}]}`)
	if code != http.StatusOK || len(res.Created) != 2 || len(res.Changes) != 2 || res.Changes[0].Reason != "add 2 models from fake-a" ||
		res.Created[0].VendorModel != "small-1-1214" || res.Created[0].PriceConfirmed || res.Created[1].Name != "swift-1" || !res.Created[1].PriceConfirmed {
		t.Fatalf("add two: %d %s", code, body)
	}
	// Two models are one change set: one entry in history, one undo. Its note is the person's, here none.
	if res.ChangeSet == nil || res.ChangeSet.ID == 0 || res.ChangeSet.Title != "Add 2 models from fake-a" || res.ChangeSet.Size != 2 ||
		res.ChangeSet.Note != "" || res.Changes[0].ChangeSet == nil || *res.Changes[0].ChangeSet != res.ChangeSet.ID {
		t.Errorf("add two: change set %+v, changes %+v", res.ChangeSet, res.Changes)
	}
	// A dry run of two answers the set it would write, with id 0, and writes nothing.
	code, res, body = add(upstreamPath+"?dry_run=true", `{"models":[{"id":"swift-2","from":"small-1"},{"id":"swift-3","from":"small-1"}]}`)
	if code != http.StatusOK || res.ChangeSet == nil || res.ChangeSet.ID != 0 || res.ChangeSet.Size != 2 || exists("swift-2") {
		t.Errorf("dry run of two: %d %s", code, body)
	}
	small := spec("small-1-1214") // fake-b lists nothing, so only fake-a is kept; small-1's price is carried
	if len(small.Route) != 1 || len(small.Route[0].Vendors) != 1 || small.Route[0].Vendors[0].Vendor != "fake-a" ||
		small.Route[0].Vendors[0].VendorModel != "small-1-1214" || small.Route[0].Vendors[0].Price != nil ||
		!reflect.DeepEqual(small.Price, core.Price{Input: 1, Output: 2, Source: "carried"}) || small.Family != "" ||
		!slices.Equal(small.Types, []core.OperationType{core.TypeChat}) {
		t.Errorf("small-1-1214: %+v", small)
	}
	if swift := spec("swift-1"); swift.Catalog != "acme/swift-1" || swift.Price.Source != "catalog" || swift.Price.Input != 1 || swift.Price.Output != 4 {
		t.Errorf("swift-1: %+v", swift)
	}
	// Refused: an id a model already sends (as the inbox's Add model refuses it), an id twice, two models of one name,
	// a taken name, no models, more than 50.
	many := make([]string, 51)
	for i := range many {
		many[i] = fmt.Sprintf(`{"id":"m-%d"}`, i)
	}
	for _, c := range []struct {
		body string
		want int
	}{
		{`{"models":[{"id":"swift-1","name":"x-1"}]}`, http.StatusConflict},
		{`{"models":[{"id":"swift-2","from":"small-1"},{"id":"swift-2","from":"small-1","name":"x-1"}]}`, http.StatusBadRequest},
		{`{"models":[{"id":"swift-2","from":"small-1","name":"x-1"},{"id":"swift-3","from":"small-1","name":"x-1"}]}`, http.StatusBadRequest},
		{`{"models":[{"id":"swift-2","from":"small-1","name":"swift-1"}]}`, http.StatusConflict},
		{`{"models":[]}`, http.StatusBadRequest},
		{`{"models":[` + strings.Join(many, ",") + `]}`, http.StatusBadRequest},
	} {
		if code, _, body := add(upstreamPath, c.body); code != c.want {
			t.Errorf("%.60s: %d %s, want %d", c.body, code, body, c.want)
		}
	}
	if exists("x-1") || exists("swift-2") {
		t.Error("a refused add wrote a model")
	}
	// A note is kept; one model's own sentence names it.
	if code, res, body := add(upstreamPath, `{"models":[{"id":"swift-2","from":"small-1","name":"swift-2-b"}]}`, core.HeaderReason, "try swift"); code != http.StatusOK ||
		res.Changes[0].Reason != "try swift" || res.ChangeSet != nil {
		t.Errorf("with a note: %d %s", code, body)
	}
	if code, res, body := add(upstreamPath, `{"models":[{"id":"swift-3","from":"small-1","name":"swift-3-c"}]}`); code != http.StatusOK ||
		res.Changes[0].Reason != "add swift-3-c from fake-a" {
		t.Errorf("one model, no note: %d %s", code, body)
	}

	// The list now shows small-1-1214 in use by the model just added.
	if m := list()["small-1-1214"]; m.Model != "small-1-1214" || m.Status != "in_use" {
		t.Errorf("after the add: %+v", m)
	}
}

// Adding an id from a vendor's list closes, as bobr, the open inbox item that offered it; an item about another id
// stays open.
func TestAddVendorModelsClosesItsItems(t *testing.T) {
	srv, v := vendorSlice(t)
	setList(v, "small-1", "small-1-1214", "swift-1")
	if res := srv.syncCLI(t, "vendors"); len(res.Runs) != 1 || res.Runs[0].Status != "ok" {
		t.Fatalf("vendors run %+v", res.Runs)
	}
	ctx := context.Background()
	for _, it := range []core.InboxItem{
		{ID: "new_version:fake-a/small-1-1214:small-1", Kind: core.InboxNewVersion, Vendor: "fake-a", Model: "small-1", VendorModel: "small-1-1214"},
		{ID: "new_model:fake-a/swift-1", Kind: core.InboxNewModel, Vendor: "fake-a", VendorModel: "swift-1"},
	} {
		it.Title = "an upstream change"
		if _, _, err := srv.Store.AddInboxItem(ctx, srv.Project, it); err != nil {
			t.Fatal(err)
		}
	}
	if resp, body := srv.Do(t, "POST", upstreamPath, `{"models":[{"id":"small-1-1214","from":"small-1"}]}`); resp.StatusCode != http.StatusOK {
		t.Fatalf("add: %d %s", resp.StatusCode, body)
	}
	items, err := srv.Store.ListInboxItems(ctx, core.InboxQuery{Project: srv.Project, Kinds: []string{core.InboxNewVersion, core.InboxNewModel}})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, it := range items {
		got[it.ID] = it.State + "/" + it.ResolvedBy
	}
	if got["new_version:fake-a/small-1-1214:small-1"] != "dismissed/" || got["new_model:fake-a/swift-1"] != "open/" {
		t.Fatalf("items %v: want the version item dismissed by bobr and swift-1 open", got)
	}
}

// An id a model already sends at the vendor is refused with 409, dry run or not, as the inbox's Add model refuses it:
// a second model would send the same id. Nothing of the request is written.
func TestAddVendorModelsRefusesAnIDInUse(t *testing.T) {
	srv, v := vendorSlice(t)
	setList(v, "small-1", "swift-1")
	if res := srv.syncCLI(t, "vendors"); len(res.Runs) != 1 || res.Runs[0].Status != "ok" {
		t.Fatalf("vendors run %+v", res.Runs)
	}
	for _, path := range []string{upstreamPath, upstreamPath + "?dry_run=true"} {
		resp, body := srv.Do(t, "POST", path, `{"models":[{"id":"swift-1"},{"id":"small-1","name":"small-1-again"}]}`)
		if resp.StatusCode != http.StatusConflict ||
			!strings.Contains(string(body), "model small-1 already sends small-1 at fake-a: a second model would send the same id") {
			t.Errorf("%s: %d %s, want 409 naming small-1", path, resp.StatusCode, body)
		}
	}
	for _, name := range []string{"swift-1", "small-1-again"} {
		if resp, _ := srv.Do(t, "GET", "/admin/v1/objects/model/"+name, ""); resp.StatusCode != http.StatusNotFound {
			t.Errorf("a refused add wrote %s: %d", name, resp.StatusCode)
		}
	}
}

// The refusal is per vendor, as RoutedAt is: an id a model sends only at another vendor is still added here.
func TestAddVendorModelsIDSentElsewhere(t *testing.T) {
	srv, v := vendorSlice(t)
	setList(v, "small-1", "swift-1")
	if res := srv.syncCLI(t, "vendors"); len(res.Runs) != 1 || res.Runs[0].Status != "ok" {
		t.Fatalf("vendors run %+v", res.Runs)
	}
	resp, body := srv.Do(t, "PUT", "/admin/v1/objects/model/swift-b", `{"spec":{"types":["chat"],"price":{"input":1,"output":2},`+
		`"route":[{"vendors":[{"vendor":"fake-b","vendor_model":"swift-1"}]}]}}`, core.HeaderReason, "swift-1 at fake-b")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("put swift-b: %d %s", resp.StatusCode, body)
	}
	if resp, body := srv.Do(t, "POST", upstreamPath, `{"models":[{"id":"swift-1"}]}`); resp.StatusCode != http.StatusOK {
		t.Errorf("swift-1 at fake-a, sent only at fake-b: %d %s, want 200", resp.StatusCode, body)
	}
	if resp, _ := srv.Do(t, "GET", "/admin/v1/objects/model/swift-1", ""); resp.StatusCode != http.StatusOK {
		t.Errorf("swift-1 was not written: %d", resp.StatusCode)
	}
}

// TestUpstreamVendorModelsCaller pins the audited write around the optional note: a change key still names who the
// change is for, the caller is the actor, a sent note is checked, dry_run is read, every entry needs an id, the
// model copied from does not move, and the other audited routes still require a note.
func TestUpstreamVendorModelsCaller(t *testing.T) {
	srv, v := vendorSlice(t)
	setList(v, "small-1", "small-1-1214", "swift-1")
	if res := srv.syncCLI(t, "vendors"); len(res.Runs) != 1 || res.Runs[0].Status != "ok" {
		t.Fatalf("vendors run %+v", res.Runs)
	}
	change := "Bearer " + rolesKeys(t, srv.Server)[core.RoleChange]
	_, before := srv.Do(t, "GET", "/admin/v1/objects/model/small-1", "")
	one := `{"models":[{"id":"small-1-1214","from":"small-1"}]}`

	for _, c := range []struct {
		name, path, body string
		header           []string
		want             string
	}{
		{"a change key that names no one", upstreamPath, one, []string{"Authorization", change}, core.HeaderOnBehalf},
		{"a note too long", upstreamPath, one, []string{core.HeaderReason, strings.Repeat("a", 1001)}, "at most 1000 bytes"},
		{"a bad dry_run", upstreamPath + "?dry_run=maybe", one, nil, "dry_run must be true or false"},
		{"an entry with no id", upstreamPath, `{"models":[{"name":"x-1"}]}`, nil, "id"},
	} {
		resp, body := srv.Do(t, "POST", c.path, c.body, c.header...)
		if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), c.want) {
			t.Errorf("%s: %d %s, want 400 naming %q", c.name, resp.StatusCode, body, c.want)
		}
	}
	if resp, _ := srv.Do(t, "GET", "/admin/v1/objects/model/small-1-1214", ""); resp.StatusCode != http.StatusNotFound {
		t.Errorf("a refused add wrote small-1-1214: %d", resp.StatusCode)
	}

	resp, raw := srv.Do(t, "POST", upstreamPath, one, "Authorization", change, core.HeaderOnBehalf, "ops review")
	var res upstreamAdded
	if resp.StatusCode != http.StatusOK || json.Unmarshal(raw, &res) != nil || len(res.Changes) != 1 {
		t.Fatalf("a change key: %d %s", resp.StatusCode, raw)
	}
	if c := res.Changes[0]; c.Actor != "k-change" || c.ActorKind != "key" || c.OnBehalfOf != "ops review" ||
		c.Reason != "add small-1-1214 from fake-a" || c.ID == 0 || c.Kind != core.KindModel || c.Name != "small-1-1214" {
		t.Errorf("the change: %+v", c)
	}
	if _, after := srv.Do(t, "GET", "/admin/v1/objects/model/small-1", ""); string(after) != string(before) {
		t.Errorf("small-1 moved:\n%s\n%s", before, after)
	}

	// The note is optional on every other audited route too: an import dry run with none is not refused.
	resp, raw = srv.Do(t, "POST", "/admin/v1/catalog/models/acme/swift-1/import?dry_run=true", `{"name":"swift-x","tiers":[["fake-a"]]}`)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("import with no note: %d %s", resp.StatusCode, raw)
	}
}

// TestUpstreamVendorModelsReloadWarning: when this process cannot reload the registry after the add, the add still
// answers its success, with the registry_reload warning, as every write that reloads it does.
func TestUpstreamVendorModelsReloadWarning(t *testing.T) {
	var fail atomic.Bool
	var builder *registry.Memory // the catalog's registry; the API's is the one whose reloads fail
	srv := startCatalog(t, config.Config{}, func(p *api.Parts) {
		builder = p.Registry
		p.Registry = registry.New(failingReloads{Store: p.Store, fail: &fail}, 2*time.Second, slog.New(slog.DiscardHandler))
	})
	srv.demoSource(t)
	v := fakevendor.Start(t)
	srv.RegisterSlice(t, v, nil)
	srv.MustCLI(t, "set", "vendor", "fake-a", "--patch", `{"catalog": {"provider": "demo-a"}}`, "--reason", "demo")
	setList(v, "swift-1")
	if res := srv.syncCLI(t, "vendors"); len(res.Runs) != 1 || res.Runs[0].Status != "ok" {
		t.Fatalf("vendors run %+v", res.Runs)
	}
	if err := builder.Refresh(context.Background(), "demo"); err != nil {
		t.Fatal(err)
	}

	fail.Store(true)
	resp, raw := srv.Do(t, "POST", upstreamPath, `{"models":[{"id":"swift-1"}]}`)
	var ans struct {
		Created  []json.RawMessage  `json:"created"`
		Warnings []core.CheckResult `json:"warnings"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal(raw, &ans) != nil || len(ans.Created) != 1 || len(ans.Warnings) != 1 ||
		ans.Warnings[0].Name != "registry_reload" {
		t.Errorf("add with the reload failing: %d %s; want a success with the registry_reload warning", resp.StatusCode, raw)
	}
	fail.Store(false)
}
