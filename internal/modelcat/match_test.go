// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// catalogFake knows a set of identities and nothing else.
type catalogFake struct {
	core.Store
	models map[string]bool
}

func (f *catalogFake) GetCatalogModel(_ context.Context, id string) (core.CatalogModel, error) {
	if !f.models[id] {
		return core.CatalogModel{}, core.Errorf(core.ErrNotFound, "catalog model %s does not exist", id)
	}
	return core.CatalogModel{ID: id}, nil
}

func TestMatchRules(t *testing.T) {
	st := &catalogFake{models: map[string]bool{"acme/swift-1": true, "acme/swift-2": true}}
	s := New(Options{Store: st, Registry: registry.New(st, time.Minute, slog.New(slog.DiscardHandler)), Client: &http.Client{}})
	offers := map[string]core.Offer{
		"swift-1": {Provider: "demo-a", ProviderModel: "swift-1", ModelID: "acme/swift-1"},
		"swift-2": {Provider: "demo-a", ProviderModel: "swift-2", ModelID: "acme/swift-2"},
		"swift-x": {Provider: "demo-a", ProviderModel: "swift-x"}, // not linked
	}
	vc := core.VendorCatalog{Provider: "demo-a", Map: map[string]string{
		"swift-1":      "acme/swift-2", // a person's map wins over the offer
		"swift-latest": "acme/swift-2",
		"swift-9":      "acme/swift-9", // not in the catalog
	}}
	for _, c := range []struct {
		listed                   core.ListedModel
		identity, matchedBy, why string
	}{
		{core.ListedModel{ID: "swift-1"}, "acme/swift-2", "person", ""},
		{core.ListedModel{ID: "swift-2"}, "acme/swift-2", "offer", ""},
		{core.ListedModel{ID: "dep-1", BaseID: "swift-2"}, "acme/swift-2", "offer", ""},
		{core.ListedModel{ID: "Swift-2"}, "", "", "no rule matched"},
		{core.ListedModel{ID: "swift-2-0611"}, "", "", "no rule matched"},
		{core.ListedModel{ID: " swift-2"}, "", "", "no rule matched"},
		{core.ListedModel{ID: "swift-x"}, "", "", "no rule matched"},
		{core.ListedModel{ID: "swift-latest"}, "", "", "moving alias"},
		{core.ListedModel{ID: "Swift-LATEST"}, "", "", "moving alias"},
		{core.ListedModel{ID: "swift-9"}, "", "", "map names acme/swift-9, which is not in the catalog"},
		// The vendor's own canonical id links an id no stored offer links, to an identity the catalog has. It ranks
		// below a stored link and after a person's map.
		{core.ListedModel{ID: "swift-c", Canonical: "acme/swift-2"}, "acme/swift-2", "offer", ""},
		{core.ListedModel{ID: "swift-x", Canonical: "acme/swift-1"}, "acme/swift-1", "offer", ""},
		{core.ListedModel{ID: "swift-2", Canonical: "acme/swift-1"}, "acme/swift-2", "offer", ""},
		{core.ListedModel{ID: "swift-1", Canonical: "acme/swift-1"}, "acme/swift-2", "person", ""},
		{core.ListedModel{ID: "swift-c9", Canonical: "acme/swift-9"}, "", "", "no rule matched"},
		{core.ListedModel{ID: "swift-latest", Canonical: "acme/swift-2"}, "", "", "moving alias"},
	} {
		identity, by, why, err := s.match(context.Background(), "fake-a", vc, c.listed, offers)
		if err != nil || identity != c.identity || by != c.matchedBy || why != c.why {
			t.Errorf("match(%+v) = %q %q %q %v; want %q %q %q", c.listed, identity, by, why, err, c.identity, c.matchedBy, c.why)
		}
	}
}

func TestRegisterMatchRuleOrder(t *testing.T) {
	saved := matchRules
	t.Cleanup(func() { matchRules = saved })
	matchRules = nil
	registerMatchRule(20, "b", func(context.Context, *Service, matchInput) (string, error) { return "", nil })
	registerMatchRule(10, "a", func(context.Context, *Service, matchInput) (string, error) { return "", nil })
	if matchRules[0].name != "a" || matchRules[1].name != "b" {
		t.Fatalf("rules %v %v, want by order", matchRules[0].name, matchRules[1].name)
	}
	defer func() {
		if recover() == nil {
			t.Error("a second rule named a did not panic")
		}
	}()
	registerMatchRule(30, "a", func(context.Context, *Service, matchInput) (string, error) { return "", nil })
}
