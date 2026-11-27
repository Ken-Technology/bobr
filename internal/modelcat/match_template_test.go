// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// templateService is a service on a fresh test database whose catalog holds the identities ids.
func templateService(t *testing.T, ids ...string) *Service {
	t.Helper()
	ctx := context.Background()
	st := testdb.Store(t)
	run, err := st.StartRun(ctx, "test", "", now)
	if err != nil {
		t.Fatal(err)
	}
	var b core.SourceBatch
	for _, id := range ids {
		lab, name, _ := strings.Cut(id, "/")
		b.Models = append(b.Models, core.CatalogModel{ID: id, Lab: lab, Name: name, ReleaseDate: "2026-06-01", Status: "ga", Source: "file"})
	}
	if _, err := st.ApplyBatch(ctx, run, b, nil); err != nil {
		t.Fatal(err)
	}
	return New(Options{Store: st, Registry: registry.New(st, time.Minute, slog.New(slog.DiscardHandler)), Client: &http.Client{}})
}

// templates is a binding with no provider and the given templates.
func templates(ts ...core.IDTemplate) core.VendorCatalog {
	return core.VendorCatalog{Templates: ts}
}

// wantMatch checks what s.match gives for the listed id.
func wantMatch(t *testing.T, s *Service, vc core.VendorCatalog, offers map[string]core.Offer, id, identity, matchedBy string) {
	t.Helper()
	got, by, why, err := s.match(context.Background(), "fake-a", vc, core.ListedModel{ID: id}, offers)
	wantWhy := ""
	if identity == "" {
		wantWhy = "no rule matched"
	}
	if err != nil || got != identity || by != matchedBy || why != wantWhy {
		t.Errorf("match(%q) = %q %q %q %v; want %q %q %q", id, got, by, why, err, identity, matchedBy, wantWhy)
	}
}

func TestTemplateMatchesOne(t *testing.T) {
	s := templateService(t, "acme/swift-3", "orbit/swift-3")
	vc := templates(core.IDTemplate{Labs: []string{"acme"}, Template: "acme.{model}-v1"})
	wantMatch(t, s, vc, nil, "acme.swift-3-v1", "acme/swift-3", "template")
	wantMatch(t, s, vc, nil, "acme.swift-4-v1", "", "")

	// One identity that two templates, or one lab named twice, render to is still one identity.
	vc = templates(core.IDTemplate{Labs: []string{"acme", "acme"}, Template: "{model}"}, core.IDTemplate{Labs: []string{"acme"}, Template: "{model}"})
	wantMatch(t, s, vc, nil, "swift-3", "acme/swift-3", "template")
}

func TestTemplateTwoIdentitiesNoMatch(t *testing.T) {
	s := templateService(t, "acme/swift-3", "orbit/swift-3")
	wantMatch(t, s, templates(core.IDTemplate{Labs: []string{"acme", "orbit"}, Template: "{model}"}), nil, "swift-3", "", "")
	// Two templates, one identity each, are as much a guess as one template with two labs.
	wantMatch(t, s, templates(core.IDTemplate{Labs: []string{"acme"}, Template: "{model}"}, core.IDTemplate{Labs: []string{"orbit"}, Template: "{model}"}),
		nil, "swift-3", "", "")
}

func TestTemplateLabNotInLabs(t *testing.T) {
	s := templateService(t, "orbit/swift-5")
	wantMatch(t, s, templates(core.IDTemplate{Labs: []string{"acme"}, Template: "{model}"}), nil, "swift-5", "", "")
}

func TestTemplateIsExact(t *testing.T) {
	s := templateService(t, "acme/swift-3")
	vc := templates(core.IDTemplate{Labs: []string{"acme"}, Template: "acme.{model}-v1"})
	for _, id := range []string{"Acme.swift-3-v1", "acme.swift-3-V1", "acme.swift-3-v1 ", " acme.swift-3-v1", "acme.-v1", "acme.Swift-3-v1",
		"acme.swift-3-v1-v1", "acme.acme/swift-3-v1"} {
		wantMatch(t, s, vc, nil, id, "", "")
	}
	// A template that does not split gives nothing, even if a stored one never holds it.
	wantMatch(t, s, templates(core.IDTemplate{Labs: []string{"acme"}, Template: "swift-3"}), nil, "swift-3", "", "")
}

func TestTemplateSplit(t *testing.T) {
	for _, c := range []struct {
		template, prefix, suffix string
		ok                       bool
	}{
		{"acme.{model}-v1", "acme.", "-v1", true},
		{"{model}", "", "", true},
		{"acme-{model}", "acme-", "", true},
		{"x", "", "", false},
		{"{model}{model}", "", "", false},
		{"", "", "", false},
	} {
		prefix, suffix, ok := splitTemplate(c.template)
		if prefix != c.prefix || suffix != c.suffix || ok != c.ok {
			t.Errorf("splitTemplate(%q) = %q %q %v, want %q %q %v", c.template, prefix, suffix, ok, c.prefix, c.suffix, c.ok)
		}
	}
}

func TestTemplateAfterPersonAndOffer(t *testing.T) {
	s := templateService(t, "acme/swift-1", "acme/swift-2", "acme/swift-3")
	vc := core.VendorCatalog{Provider: "demo-a", Map: map[string]string{"swift-1": "acme/swift-2"},
		Templates: []core.IDTemplate{{Labs: []string{"acme"}, Template: "{model}"}}}
	offers := map[string]core.Offer{"swift-2": {Provider: "demo-a", ProviderModel: "swift-2", ModelID: "acme/swift-3"}}
	wantMatch(t, s, vc, offers, "swift-1", "acme/swift-2", "person") // the template renders acme/swift-1
	wantMatch(t, s, vc, offers, "swift-2", "acme/swift-3", "offer")  // the template renders acme/swift-2
	wantMatch(t, s, vc, offers, "swift-3", "acme/swift-3", "template")
	// The moving-alias refusal comes before every rule.
	s = templateService(t, "acme/swift-latest")
	got, by, why, err := s.match(context.Background(), "fake-a", vc, core.ListedModel{ID: "swift-latest"}, nil)
	if err != nil || got != "" || by != "" || why != "moving alias" {
		t.Errorf("swift-latest: %q %q %q %v, want a moving alias", got, by, why, err)
	}
}

// failingCatalog fails every catalog read with a store error that is not ErrNotFound.
type failingCatalog struct{ core.Store }

func (failingCatalog) GetCatalogModel(context.Context, string) (core.CatalogModel, error) {
	return core.CatalogModel{}, errors.New("the database is down")
}

// TestTemplateStoreError: a store error other than not found fails the match, so a database error never reads
// as an unmatched id. The vendor's canonical id, which the offer rule checks in the catalog, fails it the same way.
func TestTemplateStoreError(t *testing.T) {
	st := failingCatalog{}
	s := New(Options{Store: st, Registry: registry.New(st, time.Minute, slog.New(slog.DiscardHandler)), Client: &http.Client{}})
	vc := templates(core.IDTemplate{Labs: []string{"acme"}, Template: "{model}"})
	if got, err := templateMatch(context.Background(), s, matchInput{Vendor: "fake-a", Catalog: vc, ID: "swift-3"}); err == nil ||
		!strings.Contains(err.Error(), "the database is down") || got != "" {
		t.Errorf("templateMatch = %q %v, want the store error", got, err)
	}
	for _, l := range []core.ListedModel{{ID: "swift-3"}, {ID: "swift-x", Canonical: "acme/swift-x"}} {
		identity, by, why, err := s.match(context.Background(), "fake-a", vc, l, nil)
		if err == nil || !strings.Contains(err.Error(), "the database is down") || identity != "" || by != "" || why != "" {
			t.Errorf("match(%+v) = %q %q %q %v, want the store error and no reason", l, identity, by, why, err)
		}
	}
}
