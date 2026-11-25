// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestFamilyStatusWaits(t *testing.T) {
	onlyGates(t, basicGates)
	_, st, _ := swiftPlan(t, listing("fake-a", "swift-1", "acme/swift-1"), listing("fake-a", "swift-2", "acme/swift-2"))
	preview := core.CatalogModel{ID: "acme/swift-4", Name: "swift-4", Family: "acme/swift", ReleaseDate: "2026-12-01", Status: "preview"}
	st.models = append(st.models, preview)
	st.moves = []core.Move{
		{Project: "demo", Family: "swift", ToCatalog: "acme/swift-2"},
		{Project: "demo", Family: "swift", ToCatalog: "acme/swift-1"},
		{Project: "demo", Family: "swift", ToCatalog: "acme/swift-1"},
		{Project: "demo", Family: "other", ToCatalog: "acme/swift-0"},
	}
	st.snap.Families["swift"] = core.FamilySpec{CatalogFamily: "acme/swift", Current: "swift-2"}
	s := newCatService(t, st)
	got, err := s.FamilyStatus(context.Background(), "demo", "swift")
	if err != nil {
		t.Fatal(err)
	}
	want := core.FamilyStatus{Name: "swift", CatalogFamily: "acme/swift", Follow: "off", Current: "swift-2", NewestServed: "acme/swift-2",
		Waiting: &core.FamilyWait{Model: "acme/swift-3", Reason: "no vendor in swift-2's route serves it"}, Skipped: []string{"acme/swift-1"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("status\n got %+v (waiting %+v)\nwant %+v", got, got.Waiting, want)
	}
	if len(st.notices) != 0 || len(st.reviews) != 0 {
		t.Errorf("status wrote notices %+v, review items %+v", st.notices, st.reviews)
	}

	// Once a route vendor serves acme/swift-3, nothing waits.
	st.listings = append(st.listings, listing("fake-b", "swift-3", "acme/swift-3"))
	got, err = s.FamilyStatus(context.Background(), "demo", "swift")
	if err != nil || got.Waiting != nil || got.NewestServed != "acme/swift-3" {
		t.Errorf("served: %+v %v", got, err)
	}
}

func TestFamilyStatusNoAnchor(t *testing.T) {
	st := newCatStore()
	spec := swift2()
	spec.Catalog = ""
	st.snap.Models["swift-2"] = spec
	st.moves = []core.Move{{Project: "demo", Family: "swift", ToCatalog: "acme/swift-2"}}
	s := newCatService(t, st)
	got, err := s.FamilyStatus(context.Background(), "demo", "swift")
	if err != nil {
		t.Fatal(err)
	}
	want := core.FamilyStatus{Name: "swift", CatalogFamily: "acme/swift", Follow: "latest", Current: "swift-2", Skipped: []string{"acme/swift-2"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("status %+v, want %+v", got, want)
	}

	if _, err := s.FamilyStatus(context.Background(), "demo", "quill"); !errors.Is(err, core.ErrNotFound) || err.Error() != "family quill does not exist" {
		t.Errorf("unknown family: %v", err)
	}
	moves, err := s.FamilyMoves(context.Background(), "demo", "swift")
	if err != nil || len(moves) != 1 {
		t.Errorf("moves %+v %v", moves, err)
	}
}
