// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/store"
)

// capabilityStore is catStore with the ledger's input percentile and the names of the project's overrides.
type capabilityStore struct {
	*catStore
	p99       int64
	p99Err    error
	p99Asked  []string            // "<project> <family> <since>" per call
	overrides []string            // the override names ListObjects answers, in the snapshot's order
	listed    []core.OverrideSpec // the override specs ListObjects answers with those names; the snapshot's when nil
}

func (c *capabilityStore) InputTokenP99(_ context.Context, project, family string, since time.Time) (int64, error) {
	c.p99Asked = append(c.p99Asked, fmt.Sprintf("%s %s %s", project, family, since.Format(time.RFC3339)))
	return c.p99, c.p99Err
}

func (c *capabilityStore) ListObjects(_ context.Context, project string, kind core.Kind) ([]core.Object, error) {
	specs := c.listed
	if specs == nil {
		specs = c.snap.Overrides
	}
	out := []core.Object{}
	for i, name := range c.overrides {
		var raw json.RawMessage
		if i < len(specs) {
			var err error
			if raw, err = json.Marshal(specs[i]); err != nil {
				return nil, err
			}
		}
		out = append(out, core.Object{Project: project, Kind: kind, Name: name, Spec: raw})
	}
	return out, nil
}

// capabilitySwift3 is model swift-3 of acme/swift-3 in family swift, with tools, JSON schema and streaming, on fake-a then fake-b.
func capabilitySwift3() core.ModelSpec {
	spec := swift2()
	spec.Family, spec.Catalog = "swift", "acme/swift-3"
	spec.Capabilities.Tools, spec.Capabilities.JSONSchema, spec.Capabilities.Streaming = true, true, true
	spec.Route[0].Vendors[0].VendorModel, spec.Route[1].Vendors[0].VendorModel = "swift-3", "swift-3"
	return spec
}

// capabilitySwift4 is the candidate: acme/swift-4, released after acme/swift-3, text in and out.
func capabilitySwift4() core.CatalogModel {
	return core.CatalogModel{ID: "acme/swift-4", Lab: "acme", Name: "swift-4", Family: "acme/swift", ReleaseDate: "2026-11-22", Status: "ga",
		InputModalities: []string{"text"}, OutputModalities: []string{"text"}}
}

// capabilityAll is the capabilities of an offer that has everything swift-3 has.
var capabilityAll = core.Capabilities{Tools: true, JSONSchema: true, Streaming: true}

// capabilityPlan is family swift on swift-3 with members acme/swift-2 to acme/swift-4, demo-a's offer of
// acme/swift-4 with the capabilities given, and fake-a listing swift-4. change edits the store before the plan loads.
func capabilityPlan(t *testing.T, caps core.Capabilities, change func(cs *capabilityStore)) (*Service, *capabilityStore, *famPlan) {
	t.Helper()
	cs := &capabilityStore{catStore: newCatStore()}
	cs.snap.Models["swift-3"] = capabilitySwift3()
	cs.snap.Families["swift"] = core.FamilySpec{CatalogFamily: "acme/swift", Current: "swift-3", Follow: "latest"}
	cs.snap.Operations, cs.snap.Groups = map[string]core.OperationSpec{}, map[string]core.GroupSpec{}
	cs.models = []core.CatalogModel{
		{ID: "acme/swift-2", Lab: "acme", Name: "swift-2", Family: "acme/swift", ReleaseDate: "2026-06-01", Status: "ga"},
		swift3(), capabilitySwift4(),
	}
	cs.offers = []core.Offer{{Provider: "demo-a", ProviderModel: "swift-4", ModelID: "acme/swift-4", Capabilities: caps}}
	cs.listings = []core.Listing{listing("fake-a", "swift-4", "acme/swift-4")}
	if change != nil {
		change(cs)
	}
	log := slog.New(slog.DiscardHandler)
	s := New(Options{Store: cs, Registry: registry.New(cs, time.Minute, log), Client: &http.Client{}, Clock: fakeClock{now}, Log: log})
	p, err := s.loadPlan(context.Background(), "demo", "swift", RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return s, cs, p
}

// capabilityFromOffer has vendor list swift-3, and its catalog provider offer acme/swift-3 with the capabilities given.
func capabilityFromOffer(cs *capabilityStore, vendor string, caps core.Capabilities) {
	provider := cs.snap.Vendors[vendor].Catalog.Provider
	cs.offers = append(cs.offers, core.Offer{Provider: provider, ProviderModel: "swift-3", ModelID: "acme/swift-3", Capabilities: caps})
	cs.listings = append(cs.listings, listing(vendor, "swift-3", "acme/swift-3"))
}

// capabilityVerdict runs gate 50 on the candidate.
func capabilityVerdict(t *testing.T, caps core.Capabilities, change func(cs *capabilityStore)) verdict {
	t.Helper()
	s, _, p := capabilityPlan(t, caps, change)
	return capabilityGate(context.Background(), s, p, capabilitySwift4())
}

func TestCapabilityGateTools(t *testing.T) {
	// Through the selection gates: the candidate passes 10 to 30 and gate 50 holds it.
	onlyGates(t, func(order int) bool { return order <= 50 })
	s, cs, p := capabilityPlan(t, core.Capabilities{JSONSchema: true, Streaming: true}, nil)
	v := s.selectMember(context.Background(), p, capabilitySwift4())
	if want := (verdict{Kind: "hold", Reason: "acme/swift-4 lacks tools, which swift-3 has"}); v != want {
		t.Fatalf("verdict %+v, want %+v", v, want)
	}
	if len(cs.puts) != 0 || len(cs.notices) != 0 || len(cs.reviews) != 0 {
		t.Errorf("the gate wrote: puts %d, notices %d, review items %d", len(cs.puts), len(cs.notices), len(cs.reviews))
	}

	for _, c := range []struct {
		name   string
		caps   core.Capabilities
		change func(cs *capabilityStore)
		want   verdict
	}{
		{"tools unknown", core.Capabilities{}, nil, passVerdict},
		{"no offer from a serving vendor", capabilityAll, func(cs *capabilityStore) { cs.offers[0].Provider = "demo-c" }, passVerdict},
		{"the current model and its identity lack tools", core.Capabilities{JSONSchema: true, Streaming: true}, func(cs *capabilityStore) {
			capabilityFromOffer(cs, "fake-a", core.Capabilities{JSONSchema: true, Streaming: true})
			m := cs.snap.Models["swift-3"]
			m.Capabilities.Tools = false
			cs.snap.Models["swift-3"] = m
		}, passVerdict},
		{"the current model does not declare tools, its identity has them", core.Capabilities{JSONSchema: true, Streaming: true},
			func(cs *capabilityStore) {
				capabilityFromOffer(cs, "fake-a", capabilityAll)
				m := cs.snap.Models["swift-3"]
				m.Capabilities.Tools = false
				cs.snap.Models["swift-3"] = m
			}, verdict{Kind: "hold", Reason: "acme/swift-4 lacks tools, which swift-3 has"}},
		{"a model added by hand declares nothing, its identity has tools", core.Capabilities{JSONSchema: true, Streaming: true},
			func(cs *capabilityStore) {
				capabilityFromOffer(cs, "fake-b", core.Capabilities{Tools: true})
				m := cs.snap.Models["swift-3"]
				m.Capabilities = core.Capabilities{}
				cs.snap.Models["swift-3"] = m
			}, verdict{Kind: "hold", Reason: "acme/swift-4 lacks tools, which swift-3 has"}},
		{"its identity has tools only on a vendor outside the route", core.Capabilities{JSONSchema: true, Streaming: true},
			func(cs *capabilityStore) {
				capabilityFromOffer(cs, "fake-c", capabilityAll)
				m := cs.snap.Models["swift-3"]
				m.Capabilities = core.Capabilities{}
				cs.snap.Models["swift-3"] = m
			}, passVerdict},
		{"everything", capabilityAll, nil, passVerdict},
		{"JSON schema", core.Capabilities{Tools: true, Streaming: true}, nil,
			verdict{Kind: "hold", Reason: "acme/swift-4 lacks JSON schema, which swift-3 has"}},
		{"streaming", core.Capabilities{Tools: true, JSONSchema: true}, nil,
			verdict{Kind: "hold", Reason: "acme/swift-4 lacks streaming, which swift-3 has"}},
		{"one serving vendor's offer says no", capabilityAll, func(cs *capabilityStore) {
			cs.offers = append(cs.offers, core.Offer{Provider: "demo-b", ProviderModel: "swift-4", ModelID: "acme/swift-4",
				Capabilities: core.Capabilities{JSONSchema: true, Streaming: true}})
			cs.listings = append(cs.listings, listing("fake-b", "swift-4", "acme/swift-4"))
		}, verdict{Kind: "hold", Reason: "acme/swift-4 lacks tools, which swift-3 has"}},
		{"a vendor that does not serve it says no", capabilityAll, func(cs *capabilityStore) {
			cs.offers = append(cs.offers, core.Offer{Provider: "demo-b", ProviderModel: "swift-4", ModelID: "acme/swift-4",
				Capabilities: core.Capabilities{JSONSchema: true, Streaming: true}})
		}, passVerdict},
	} {
		if v := capabilityVerdict(t, c.caps, c.change); v != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, v, c.want)
		}
	}
}

// A move to the identity a hold named ends the hold: the family's open hold and probe items about it close, by
// catalog. Another family's item about that identity stays open.
func TestCapabilityHoldClosedByMove(t *testing.T) {
	onlyGates(t, func(order int) bool { return order <= gateFrom })
	onlySteps(t)
	ctx := context.Background()
	s, cs, p := capabilityPlan(t, core.Capabilities{JSONSchema: true, Streaming: true}, func(cs *capabilityStore) {
		cs.reviews = []core.ReviewItem{
			{ID: 1, Project: "demo", Kind: "probe", Subject: "family:swift:acme/swift-4", Status: "open"},
			{ID: 2, Project: "demo", Kind: "hold", Subject: "family:quill:acme/swift-4", Status: "open"},
		}
	})
	s.Estimator = unknownEstimator{}
	if err := s.planFamily(ctx, p, &RunResult{}); err != nil {
		t.Fatal(err)
	}
	if len(cs.reviews) != 3 || cs.reviews[2].Kind != "hold" || cs.reviews[2].Subject != "family:swift:acme/swift-4" ||
		cs.snap.Families["swift"].Current != "swift-3" {
		t.Fatalf("review items %+v, family %+v; want a hold on acme/swift-4 and no move", cs.reviews, cs.snap.Families["swift"])
	}

	// The catalog now says acme/swift-4 has tools, and the planner moves to it.
	cs.offers[0].Capabilities = capabilityAll
	p, err := s.loadPlan(ctx, "demo", "swift", RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.planFamily(ctx, p, &RunResult{}); err != nil {
		t.Fatal(err)
	}
	if cs.snap.Families["swift"].Current != "swift-4" {
		t.Fatalf("family %+v, want it moved to swift-4", cs.snap.Families["swift"])
	}
	for i, want := range []string{"closed", "open", "closed"} {
		it := cs.reviews[i]
		if it.Status != want {
			t.Errorf("item %d (%s %s) is %s, want %s", it.ID, it.Kind, it.Subject, it.Status, want)
		}
		if want == "closed" && (it.ResolvedBy != "catalog" || it.Reason != "family swift moved to acme/swift-4" || !it.ResolvedAt.Equal(now)) {
			t.Errorf("item %d closed by %q, reason %q, at %s", it.ID, it.ResolvedBy, it.Reason, it.ResolvedAt)
		}
	}
}

func TestCapabilityGateType(t *testing.T) {
	ops := func(ops map[string]core.OperationSpec, in, out []string) func(cs *capabilityStore) {
		return func(cs *capabilityStore) {
			cs.snap.Operations = ops
			cs.models[2].InputModalities, cs.models[2].OutputModalities = in, out
		}
	}
	draw := map[string]core.OperationSpec{"studio.draw": {Group: "studio", Type: core.TypeImage, Settings: core.Settings{Model: "swift"}}}
	listen := map[string]core.OperationSpec{"listen.notes": {Group: "listen", Type: core.TypeTranscription, Settings: core.Settings{Model: "swift"}}}
	pinned := map[string]core.OperationSpec{"studio.draw": {Group: "studio", Type: core.TypeImage, Settings: core.Settings{Model: "swift-3"}}}
	for _, c := range []struct {
		name   string
		change func(cs *capabilityStore)
		want   verdict
	}{
		{"image output", ops(draw, []string{"text"}, []string{"text"}),
			verdict{Kind: "hold", Reason: "acme/swift-4 lacks image output, which studio.draw needs"}},
		{"modalities unknown", ops(draw, nil, nil), passVerdict},
		{"image output there", ops(draw, []string{"text"}, []string{"text", "image"}), passVerdict},
		{"audio input", ops(listen, []string{"text"}, []string{"text"}),
			verdict{Kind: "hold", Reason: "acme/swift-4 lacks audio input, which listen.notes needs"}},
		{"an operation that pins a model", ops(pinned, []string{"text"}, []string{"text"}), passVerdict},
		{"no operation on the family", ops(nil, []string{"image"}, []string{"image"}), passVerdict},
	} {
		s, _, p := capabilityPlan(t, capabilityAll, c.change)
		m := capabilitySwift4()
		m.InputModalities, m.OutputModalities = p.Members[2].InputModalities, p.Members[2].OutputModalities
		if v := capabilityGate(context.Background(), s, p, m); v != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, v, c.want)
		}
	}
}

func TestCapabilityGateContext(t *testing.T) {
	window := func(identity, offer int, p99 int64, err error) func(cs *capabilityStore) {
		return func(cs *capabilityStore) {
			cs.models[2].ContextWindow, cs.offers[0].ContextWindow = identity, offer
			cs.p99, cs.p99Err = p99, err
		}
	}
	held := verdict{Kind: "hold",
		Reason: "acme/swift-4's context window (8000 tokens) is below the 99th percentile of swift's input over 30 days (12000 tokens)"}
	for _, c := range []struct {
		name   string
		change func(cs *capabilityStore)
		want   verdict
	}{
		{"below the percentile", window(8000, 0, 12000, nil), held},
		{"above it", window(16000, 0, 12000, nil), passVerdict},
		{"no rows", window(8000, 0, 0, nil), passVerdict},
		{"a serving offer's window below the identity's", window(16000, 8000, 12000, nil), held},
		{"a serving offer's window over the identity's, as the build takes it", window(8000, 16000, 12000, nil), passVerdict},
		{"only a serving offer's window", window(0, 8000, 12000, nil), held},
		{"window unknown", window(0, 0, 12000, nil), passVerdict},
		{"percentile not built", window(8000, 0, 12000, fmt.Errorf("input p99: %w", store.ErrNotBuilt)), passVerdict},
	} {
		s, cs, p := capabilityPlan(t, capabilityAll, c.change)
		m := p.Members[2]
		if v := capabilityGate(context.Background(), s, p, m); v != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, v, c.want)
		}
		if m.ContextWindow == 0 && cs.offers[0].ContextWindow == 0 {
			if len(cs.p99Asked) != 0 {
				t.Errorf("%s: read the ledger with no window to compare: %v", c.name, cs.p99Asked)
			}
			continue
		}
		if want := "demo swift " + now.Add(-30*24*time.Hour).Format(time.RFC3339); len(cs.p99Asked) != 1 || cs.p99Asked[0] != want {
			t.Errorf("%s: asked %v, want [%s]", c.name, cs.p99Asked, want)
		}
	}

	// Another store error: the next run decides, and nothing is held.
	s, _, p := capabilityPlan(t, capabilityAll, window(8000, 0, 0, errors.New("the database is gone")))
	if v := capabilityGate(context.Background(), s, p, p.Members[2]); v.Kind != "later" {
		t.Errorf("store error: %+v, want later", v)
	}

	// The ledger is read once per plan, however many members ask.
	s, cs, p := capabilityPlan(t, capabilityAll, window(8000, 0, 12000, nil))
	for range 3 {
		if v := capabilityGate(context.Background(), s, p, p.Members[2]); v != held {
			t.Errorf("asked again: %+v, want %+v", v, held)
		}
	}
	if len(cs.p99Asked) != 1 {
		t.Errorf("the ledger was read %d times for one plan, want once", len(cs.p99Asked))
	}
}

// A gate 50 that cannot read the store answers later, and the planner leaves the family until the next run: an
// older member never wins in place of the newest, and a manual move does not take a database error for a hold.
func TestCapabilityGateLater(t *testing.T) {
	s, _, p := capabilityPlan(t, capabilityAll, func(cs *capabilityStore) { cs.offersErr = errors.New("the database is gone") })
	if v := capabilityGate(context.Background(), s, p, p.Members[2]); v.Kind != "later" {
		t.Errorf("offers not read: %+v, want later", v)
	}

	// acme/swift-5, the newest, has a window and the ledger cannot be read; acme/swift-4, older, would pass. In place
	// of the gates from 60, one records the candidate the planner chose and stops there.
	onlyGates(t, func(order int) bool { return order < gateFrom })
	var chosen []string
	gates = append(gates, gate{gateFrom, "chosen", func(_ context.Context, _ *Service, _ *famPlan, m core.CatalogModel) verdict {
		chosen = append(chosen, m.ID)
		return verdict{Kind: "later"}
	}})
	s, cs, p := capabilityPlan(t, capabilityAll, func(cs *capabilityStore) {
		cs.models = append(cs.models, core.CatalogModel{ID: "acme/swift-5", Lab: "acme", Name: "swift-5", Family: "acme/swift",
			ReleaseDate: "2026-11-24", Status: "ga", ContextWindow: 8000})
		cs.listings = append(cs.listings, listing("fake-a", "swift-5", "acme/swift-5"))
		cs.p99Err = errors.New("the database is gone")
	})
	if err := s.planFamily(context.Background(), p, &RunResult{}); err != nil {
		t.Fatal(err)
	}
	if len(chosen) != 0 || len(cs.notices) != 0 || len(cs.reviews) != 0 {
		t.Errorf("the planner went on to an older member: chose %v, notices %d, review items %d", chosen, len(cs.notices), len(cs.reviews))
	}

	p.Manual = true
	if v := s.selectMember(context.Background(), p, p.Members[3]); v.Kind != "later" || len(p.WouldHold) != 0 {
		t.Errorf("manual: %+v, would hold %q; want later and nothing to hold", v, p.WouldHold)
	}
}

func TestCapabilityGateVendorOrder(t *testing.T) {
	reply := func(settings core.Settings, variants ...core.Variant) map[string]core.OperationSpec {
		return map[string]core.OperationSpec{
			"support.reply":  {Group: "support", Type: core.TypeChat, Settings: settings, Variants: variants},
			"support.pinned": {Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: "swift-3", Vendors: []string{"fake-b"}}},
		}
	}
	held := func(label string) verdict {
		return verdict{Kind: "hold", Reason: label + " vendor order names fake-b, which does not serve acme/swift-4"}
	}
	for _, c := range []struct {
		name   string
		change func(cs *capabilityStore)
		want   verdict
	}{
		{"operation", func(cs *capabilityStore) {
			cs.snap.Operations = reply(core.Settings{Model: "swift", Vendors: []string{"fake-b"}})
		}, held("operation support.reply's")},
		{"operation, once fake-b serves it", func(cs *capabilityStore) {
			cs.snap.Operations = reply(core.Settings{Model: "swift", Vendors: []string{"fake-b"}})
			cs.listings = append(cs.listings, listing("fake-b", "swift-4", "acme/swift-4"))
		}, passVerdict},
		{"operation, fake-b's listing gone", func(cs *capabilityStore) {
			cs.snap.Operations = reply(core.Settings{Model: "swift", Vendors: []string{"fake-b"}})
			gone := listing("fake-b", "swift-4", "acme/swift-4")
			gone.GoneSince = now
			cs.listings = append(cs.listings, gone)
		}, held("operation support.reply's")},
		{"only a pinned operation", func(cs *capabilityStore) {
			cs.snap.Operations = reply(core.Settings{Model: "small-1"})
		}, passVerdict},
		{"variant", func(cs *capabilityStore) {
			cs.snap.Operations = reply(core.Settings{Model: "swift"}, core.Variant{Name: "a", Weight: 50},
				core.Variant{Name: "b", Weight: 50, Settings: core.Settings{Vendors: []string{"fake-b"}}})
		}, held("variant support.reply/b's")},
		{"group", func(cs *capabilityStore) {
			cs.snap.Groups["support"] = core.GroupSpec{Settings: core.Settings{Model: "swift", Vendors: []string{"fake-b"}}}
			cs.snap.Operations = reply(core.Settings{})
		}, held("group support's")},
		{"project defaults", func(cs *capabilityStore) {
			cs.snap.Settings.Defaults = core.Settings{Model: "swift", Vendors: []string{"fake-b"}}
			cs.snap.Operations = reply(core.Settings{})
		}, held("the project defaults'")},
		{"an order a level with another model drops", func(cs *capabilityStore) {
			cs.snap.Groups["support"] = core.GroupSpec{Settings: core.Settings{Model: "swift-3", Vendors: []string{"fake-b"}}}
			cs.snap.Operations = reply(core.Settings{Model: "swift"})
		}, passVerdict},
		{"override", func(cs *capabilityStore) {
			cs.snap.Operations = reply(core.Settings{Model: "swift"})
			cs.snap.Overrides = []core.OverrideSpec{
				{Tenant: "t0", Operation: "support.pinned", Settings: core.Settings{Vendors: []string{"fake-c"}}},
				{Tenant: "t1", Operation: "support.reply", Settings: core.Settings{Vendors: []string{"fake-b"}}},
			}
			cs.overrides = []string{"a-tenant", "big-tenant"}
		}, held("override big-tenant's")},
		{"an override changed since the snapshot", func(cs *capabilityStore) {
			cs.snap.Operations = reply(core.Settings{Model: "swift"})
			cs.snap.Overrides = []core.OverrideSpec{
				{Tenant: "t0", Operation: "support.pinned", Settings: core.Settings{Vendors: []string{"fake-c"}}},
				{Tenant: "t1", Operation: "support.reply", Settings: core.Settings{Vendors: []string{"fake-b"}}},
			}
			// a-tenant was deleted and new-tenant written since: by place, the names would not match the snapshot.
			cs.overrides = []string{"big-tenant", "new-tenant"}
			cs.listed = []core.OverrideSpec{cs.snap.Overrides[1], {Tenant: "t2", Settings: core.Settings{Vendors: []string{"fake-a"}}}}
		}, held("an override's")},
		{"an override on another model", func(cs *capabilityStore) {
			cs.snap.Operations = reply(core.Settings{Model: "swift"})
			cs.snap.Overrides = []core.OverrideSpec{{Tenant: "t1", Settings: core.Settings{Model: "swift-3", Vendors: []string{"fake-b"}}}}
			cs.overrides = []string{"big-tenant"}
		}, passVerdict},
		{"an override that names the family", func(cs *capabilityStore) {
			cs.snap.Overrides = []core.OverrideSpec{{Tenant: "t1", Settings: core.Settings{Model: "swift", Vendors: []string{"fake-b"}}}}
			cs.overrides = []string{"big-tenant"}
		}, held("override big-tenant's")},
		{"an embedding operation", func(cs *capabilityStore) {
			cs.snap.Operations = map[string]core.OperationSpec{
				"search.embed": {Group: "support", Type: core.TypeEmbedding, Settings: core.Settings{Model: "swift", Vendors: []string{"fake-b"}}}}
		}, passVerdict},
	} {
		if v := capabilityVerdict(t, capabilityAll, c.change); v != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, v, c.want)
		}
	}
}
