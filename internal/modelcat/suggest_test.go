// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
)

func TestLooseKey(t *testing.T) {
	for in, want := range map[string]string{
		"Swift-2":            "swift-2",
		"swift-2-0611":       "swift-2",
		"swift-2-20260611":   "swift-2",
		"swift-2-2026-06-11": "swift-2",
		"swift-2.5":          "swift-2-5",
		"swift-2-v3":         "swift-2",
		"swift-2-001":        "swift-2",
		"swift-2":            "swift-2",
		"swift-2-0611-0612":  "swift-2-0611",
		"SWIFT-2.5-0611":     "swift-2-5",
	} {
		if got := looseKey(in); got != want {
			t.Errorf("looseKey(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRankOrder(t *testing.T) {
	got := rank([]suggestion{
		{ID: "acme/swift-new", Released: "2026-09-01"},
		{ID: "acme/swift-old", Released: "2025-01-01", Offered: true},
		{ID: "acme/swift-b", Released: "2026-03-01"},
		{ID: "acme/swift-a", Released: "2026-03-01"},
		{ID: "acme/swift-undated"},
	})
	if want := []string{"acme/swift-old", "acme/swift-new", "acme/swift-a"}; !slices.Equal(got, want) {
		t.Fatalf("rank = %v, want %v", got, want)
	}
	if got := rank(nil); got == nil || len(got) != 0 {
		t.Fatalf("rank(nil) = %#v, want an empty list", got)
	}
	got = rank([]suggestion{{ID: "acme/x-undated"}, {ID: "acme/x-dated", Released: "2020-01-01"}})
	if want := []string{"acme/x-dated", "acme/x-undated"}; !slices.Equal(got, want) {
		t.Fatalf("an undated identity: %v, want %v", got, want)
	}
}

// TestSuggestFromTheCatalog runs the suggester on demo-v1 (acme/swift-1 and acme/swift-2, offered by demo-a and
// demo-b) for a vendor bound to demo-a.
func TestSuggestFromTheCatalog(t *testing.T) {
	e := newDBEnv(t, config.Config{})
	ctx := context.Background()
	if _, err := e.s.Run(ctx, "demo", "", RunOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.st.Put(ctx, core.PutObject{Project: "demo", Kind: core.KindVendor, Name: "fake-a",
		Spec:   json.RawMessage(`{"adapter":"openai","base_url":"http://127.0.0.1:9/v1","catalog":{"provider":"demo-a"}}`),
		Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
		t.Fatal(err)
	}
	if err := e.s.registry.Refresh(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string][]string{
		"Swift-2":      {"acme/swift-2"},
		"swift-2-0611": {"acme/swift-2"},
		"SWIFT-1.0":    {},
		"swift-3":      {},
	} {
		got, err := e.s.Suggest(ctx, "demo", "fake-a", id)
		if err != nil || !slices.Equal(got, want) || got == nil {
			t.Errorf("Suggest(%s) = %#v %v, want %v", id, got, err, want)
		}
	}

	items := []core.ReviewItem{
		{ID: 4, Project: "demo", Kind: "unmatched", Status: "open", Details: json.RawMessage(`{"vendor":"fake-a","id":"Swift-2","reason":"no rule matched"}`)},
		{ID: 3, Project: "demo", Kind: "unmatched", Status: "open", Details: json.RawMessage(`{"vendor":"fake-a","id":"swift-latest","reason":"moving alias"}`)},
		{ID: 2, Project: "demo", Kind: "unmatched", Status: "rejected", Details: json.RawMessage(`{"vendor":"fake-a","id":"swift-2-0611","reason":"no rule matched"}`)},
		{ID: 1, Project: "demo", Kind: "unmatched", Status: "open", Details: json.RawMessage(`{"vendor":"fake-a","id":"swift-9","reason":"no rule matched"}`)},
	}
	got, err := e.s.WithSuggestions(ctx, "demo", items)
	if err != nil {
		t.Fatal(err)
	}
	suggestions := func(it core.ReviewItem) any {
		var d map[string]any
		if err := json.Unmarshal(it.Details, &d); err != nil {
			t.Fatal(err)
		}
		return d["suggestions"]
	}
	if s, ok := suggestions(got[0]).([]any); !ok || len(s) != 1 || s[0] != "acme/swift-2" {
		t.Errorf("Swift-2: suggestions %v", suggestions(got[0]))
	}
	if s := suggestions(got[1]); s != nil {
		t.Errorf("a moving alias has suggestions %v", s)
	}
	if s := suggestions(got[2]); s != nil {
		t.Errorf("a rejected item has suggestions %v", s)
	}
	if s, ok := suggestions(got[3]).([]any); !ok || len(s) != 0 {
		t.Errorf("swift-9: suggestions %#v, want an empty list", suggestions(got[3]))
	}
	if suggestions(items[0]) != nil {
		t.Errorf("WithSuggestions changed the items it was given")
	}
}

// An identity the vendor's provider offers comes first; with no binding none is offered.
func TestSuggestOfferedFirst(t *testing.T) {
	e := newDBEnv(t, config.Config{})
	ctx := context.Background()
	run, err := e.st.StartRun(ctx, "test", "", now)
	if err != nil {
		t.Fatal(err)
	}
	b := core.SourceBatch{
		Models: []core.CatalogModel{
			{ID: "acme/swift-2", Lab: "acme", Name: "swift-2", ReleaseDate: "2026-01-01", Status: "ga", Source: "file"},
			{ID: "other/swift-2", Lab: "other", Name: "swift-2", ReleaseDate: "2026-06-01", Status: "ga", Source: "file"},
		},
		Offers: []core.Offer{{Provider: "demo-a", ProviderModel: "swift-2", ModelID: "acme/swift-2", LinkedBy: "file"}},
	}
	if _, err := e.st.ApplyBatch(ctx, run, b, nil); err != nil {
		t.Fatal(err)
	}
	for _, v := range []struct{ name, spec string }{
		{"bound", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1","catalog":{"provider":"demo-a"}}`},
		{"unbound", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`},
	} {
		if _, _, err := e.st.Put(ctx, core.PutObject{Project: "demo", Kind: core.KindVendor, Name: v.name, Spec: json.RawMessage(v.spec),
			Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.s.registry.Refresh(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	if got, err := e.s.Suggest(ctx, "demo", "bound", "swift-2-0611"); err != nil || !slices.Equal(got, []string{"acme/swift-2", "other/swift-2"}) {
		t.Errorf("bound to demo-a: %v %v, want the offered acme/swift-2 first", got, err)
	}
	if got, err := e.s.Suggest(ctx, "demo", "unbound", "swift-2-0611"); err != nil || !slices.Equal(got, []string{"other/swift-2", "acme/swift-2"}) {
		t.Errorf("no binding: %v %v, want the newer other/swift-2 first", got, err)
	}
}
