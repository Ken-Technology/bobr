// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Ken-Technology/bobr/internal/config"
)

// sourceStatusByName indexes a status's sources by name.
func sourceStatusByName(t *testing.T, st CatalogStatus) map[string]SourceInfo {
	t.Helper()
	out := map[string]SourceInfo{}
	for _, in := range st.Sources {
		out[in.Name] = in
	}
	for _, name := range []string{"seed", "modelsdev", "litellm", "openrouter", "vercel", "vendors", "demo"} {
		if _, ok := out[name]; !ok {
			t.Fatalf("status has no source %s: %+v", name, st.Sources)
		}
	}
	return out
}

func TestStatusOffline(t *testing.T) {
	e := newDBEnv(t, config.Config{CatalogOffline: true})
	ctx := context.Background()
	if err := e.s.Seed(ctx, nil); err != nil {
		t.Fatal(err)
	}
	st, err := e.s.Status(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if !st.Ready || st.Models <= 500 || st.Offers == 0 || st.Models != int64(e.count(t, "catalog_models", "")) ||
		st.Offers != int64(e.count(t, "catalog_offers", "")) {
		t.Fatalf("status: ready %v, %d models, %d offers; want ready with the catalog's counts, over 500 models", st.Ready, st.Models, st.Offers)
	}
	by := sourceStatusByName(t, st)
	if s := by["seed"]; s.State.LastRun == 0 || s.State.LastOKRun != s.State.LastRun || s.Skipped != "" || s.State.LastOKAt.IsZero() {
		t.Errorf("seed %+v: want its last run ok and not skipped", s)
	}
	// Every public source is skipped offline, openrouter and vercel too: offline is said before disabled.
	for _, name := range []string{"modelsdev", "litellm", "openrouter", "vercel"} {
		if s := by[name]; s.Skipped != "offline" {
			t.Errorf("%s skipped %q, want offline", name, s.Skipped)
		}
	}
	if v, d := by["vendors"], by["demo"]; v.Skipped != "" || d.Skipped != "" {
		t.Errorf("vendors skipped %q, demo skipped %q: sources that fetch nothing public run offline", v.Skipped, d.Skipped)
	}

	// The JSON is the contract's CatalogStatus.
	raw, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(raw, &keys); err != nil {
		t.Fatal(err)
	}
	if len(keys) != 4 || keys["ready"] == nil || keys["models"] == nil || keys["offers"] == nil || keys["sources"] == nil {
		t.Errorf("status JSON %s, want ready, models, offers and sources", raw)
	}
}

func TestStatusEmpty(t *testing.T) {
	e := newDBEnv(t, config.Config{})
	st, err := e.s.Status(context.Background(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	if st.Ready || st.Models != 0 || st.Offers != 0 {
		t.Fatalf("status on an empty catalog: ready %v, %d models, %d offers", st.Ready, st.Models, st.Offers)
	}
	for name, s := range sourceStatusByName(t, st) {
		if s.State.LastRun != 0 || s.State.LastOKRun != 0 {
			t.Errorf("%s state %+v, want never run", name, s.State)
		}
	}
	raw, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw[:len(`{"ready":false,"models":0,"offers":0,"sources":[`)]) != `{"ready":false,"models":0,"offers":0,"sources":[` {
		t.Errorf("status JSON %s", raw)
	}
}

func TestStatusOnline(t *testing.T) {
	e := newDBEnv(t, config.Config{})
	st, err := e.s.Status(context.Background(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	by := sourceStatusByName(t, st)
	for name, s := range by {
		if s.Skipped == "offline" {
			t.Errorf("%s is skipped offline while BOBR_CATALOG_OFFLINE is not set", name)
		}
	}
	if by["seed"].Skipped != "" || by["modelsdev"].Skipped != "" || by["openrouter"].Skipped != "disabled" {
		t.Errorf("seed %q, modelsdev %q, openrouter %q; want seed and modelsdev to run and openrouter off",
			by["seed"].Skipped, by["modelsdev"].Skipped, by["openrouter"].Skipped)
	}
}
