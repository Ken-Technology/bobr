// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/modelcat/seed"
	"github.com/Ken-Technology/bobr/internal/outbound"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// seedGzip gzips data, as `make seed` writes a seed file.
func seedGzip(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := zw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// seedRuns lists the runs of source seed.
func seedRuns(t *testing.T, e *dbEnv) []core.CatalogRun {
	t.Helper()
	runs, err := e.st.ListRuns(context.Background(), "seed", "", 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	return runs
}

// TestSeedParses checks the embedded files: `make seed` runs it, so a release never embeds a seed bobr cannot load.
func TestSeedParses(t *testing.T) {
	// seedBatch gunzips both files within the cap and parses them with the models.dev and LiteLLM parsers.
	b, err := seedBatch(seed.ModelsDev, seed.LiteLLM)
	if err != nil {
		t.Fatal(err)
	}
	if err := validateBatch(&b); err != nil {
		t.Fatalf("the runner refuses the seed: %v", err)
	}
	if b.AttachOnly || len(b.Models) <= 500 || len(b.Offers) == 0 || len(b.SHA256) != 64 || b.URL != seedURL {
		t.Fatalf("seed batch: attach only %v, %d models, %d offers, sha %q, url %q; want over 500 models and some offers",
			b.AttachOnly, len(b.Models), len(b.Offers), b.SHA256, b.URL)
	}
	for _, m := range b.Models {
		if m.Source != "seed" {
			t.Fatalf("model %s has source %q, want seed", m.ID, m.Source)
		}
	}
	// Each price says the day make seed read it.
	day := strings.TrimSpace(seed.Date)
	if _, err := time.Parse(time.DateOnly, day); err != nil || seed.Date != day+"\n" {
		t.Fatalf("seed date %q: want YYYY-MM-DD and a line break, as make seed writes it", seed.Date)
	}
	for _, o := range b.Offers {
		if p := o.Price; !p.IsZero() && (p.AsOf != day || p.SourceURL != "https://models.dev/api.json") {
			t.Fatalf("offer %s/%s price %+v: want as_of %s, read at https://models.dev/api.json", o.Provider, o.ProviderModel, p, day)
		}
	}
	ll, err := seedGunzip("litellm.json.gz", seed.LiteLLM)
	if err != nil {
		t.Fatal(err)
	}
	if llb, err := (liteLLMSource{}).Parse(ll); err != nil || len(llb.Offers) == 0 {
		t.Fatalf("the LiteLLM part: %d offers, %v; want some", len(llb.Offers), err)
	}

	// A file over the cap is refused, as a fetched one is. A gzip file may hold several members, read as one.
	member := seedGzip(t, make([]byte, 1<<20))
	big := bytes.Repeat(member, seedMaxBytes>>20)
	big = append(big, seedGzip(t, []byte{0})...)
	if _, err := seedGunzip("big.json.gz", big); !errors.Is(err, core.ErrInvalid) || err.Error() != "seed file big.json.gz is over 32 MB" {
		t.Errorf("a file over 32 MB: %v", err)
	}
	if _, err := seedGunzip("plain.json.gz", []byte(`{}`)); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("a file that is not gzip: %v", err)
	}
}

func TestSeedLoadsEmptyCatalog(t *testing.T) {
	e := newDBEnv(t, config.Config{CatalogOffline: true})
	ctx := context.Background()
	if err := e.s.Seed(ctx, nil); err != nil {
		t.Fatal(err)
	}
	runs := seedRuns(t, e)
	if len(runs) != 1 || runs[0].Status != "ok" || runs[0].Project != "" || runs[0].Counts["models_created"] <= 500 || len(runs[0].PayloadSHA256) != 64 {
		t.Fatalf("seed runs %+v, want one ok server run that created over 500 models", runs)
	}
	if n := e.count(t, "catalog_models", ""); n <= 500 {
		t.Fatalf("%d models after the seed, want over 500", n)
	}
	if n := e.count(t, "catalog_models", "source <> 'seed'"); n != 0 {
		t.Errorf("%d models not created by source seed", n)
	}
	if n := e.count(t, "catalog_offers", "linked_by = 'modelsdev'"); n == 0 {
		t.Errorf("no offer linked to its identity")
	}

	e.clock.Add(time.Hour)
	if err := e.s.Seed(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if runs := seedRuns(t, e); len(runs) != 1 {
		t.Fatalf("a second Seed made %d runs in all, want the one", len(runs))
	}
}

func TestSeedSkipsFilledCatalog(t *testing.T) {
	e := newDBEnv(t, config.Config{})
	ctx := context.Background()
	if rr, err := e.s.Run(ctx, "demo", "", RunOptions{}); err != nil || rr.Run.Status != "ok" {
		t.Fatalf("demo run %+v %v", rr.Run, err)
	}
	if err := e.s.Seed(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if runs := seedRuns(t, e); len(runs) != 0 {
		t.Fatalf("Seed on a filled catalog made runs %+v, want none", runs)
	}
	if n, demo := e.count(t, "catalog_models", ""), e.count(t, "catalog_models", "source = 'file'"); n != 2 || demo != 2 {
		t.Errorf("%d models, %d of them the demo file's; want the 2 demo models only", n, demo)
	}

	// Run by name, as bobr catalog sync --source seed does, the seed is not modified: it never writes over a
	// filled catalog.
	e.clock.Add(time.Hour)
	rr, err := e.s.Run(ctx, "seed", "", RunOptions{})
	if err != nil || rr.Run.Status != "not_modified" {
		t.Fatalf("seed run on a filled catalog: %+v %v, want not_modified", rr.Run, err)
	}
	if n := e.count(t, "catalog_models", ""); n != 2 {
		t.Errorf("%d models after a seed run on a filled catalog, want 2", n)
	}
}

// The seed runs under modelsdev's lock: while a models.dev run holds it, the seed waits, so it never writes a
// snapshot over what that run writes.
func TestSeedWaitsForModelsDev(t *testing.T) {
	e := newDBEnv(t, config.Config{CatalogOffline: true})
	ctx := context.Background()
	other, err := store.Open(ctx, e.url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(other.Close)
	unlock, ok, err := other.TryLock(ctx, "catalog.source:modelsdev")
	if err != nil || !ok {
		t.Fatalf("TryLock: %v %v", ok, err)
	}
	if err := e.s.Seed(ctx, nil); err != nil {
		t.Fatalf("Seed while modelsdev runs: %v, want nil", err)
	}
	if _, err := e.s.Run(ctx, "seed", "", RunOptions{SkipGuards: true}); !errors.Is(err, ErrRunning) {
		t.Fatalf("seed run while modelsdev runs: %v, want ErrRunning", err)
	}
	if runs, n := seedRuns(t, e), e.count(t, "catalog_models", ""); len(runs) != 0 || n != 0 {
		t.Fatalf("seed runs %+v and %d models while modelsdev runs, want none", runs, n)
	}
	unlock()
	if err := e.s.Seed(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if runs := seedRuns(t, e); len(runs) != 1 || runs[0].Status != "ok" {
		t.Fatalf("seed runs %+v after the unlock, want one ok", runs)
	}
}

// A seed run that fails is an error, and Seed tries again 2 minutes after its start, then after twice as long
// for each failure in a row, at most an hour; the next good run loads the seed.
func TestSeedFailedRun(t *testing.T) {
	e := newDBEnv(t, config.Config{CatalogOffline: true})
	ctx := context.Background()
	saved := seed.ModelsDev
	t.Cleanup(func() { seed.ModelsDev = saved })
	seed.ModelsDev = []byte("not gzip")

	seedOnce := func(wantRuns int, wantErr bool) {
		t.Helper()
		err := e.s.Seed(ctx, nil)
		runs := seedRuns(t, e)
		if len(runs) != wantRuns || (err != nil) != wantErr {
			t.Fatalf("Seed: %v, %d runs %+v; want %d runs, an error %v", err, len(runs), runs, wantRuns, wantErr)
		}
		if wantErr && (runs[0].Status != "failed" || err.Error() != fmt.Sprintf("catalog seed run %d failed: %s", runs[0].ID, runs[0].Error) ||
			!strings.Contains(runs[0].Error, "seed file modelsdev.json.gz is not gzip")) {
			t.Fatalf("Seed: %v, last run %+v; want the failed run named", err, runs[0])
		}
	}
	seedOnce(1, true)
	if st, err := e.st.GetSourceState(ctx, "seed"); err != nil || st.Failures != 1 || st.LastOKRun != 0 {
		t.Fatalf("state %+v %v, want one failure", st, err)
	}
	e.clock.Add(time.Minute)
	seedOnce(1, false) // a minute after: it waits
	e.clock.Add(time.Minute)
	seedOnce(2, true) // 2 minutes after
	e.clock.Add(3 * time.Minute)
	seedOnce(2, false)
	e.clock.Add(time.Minute)
	seedOnce(3, true) // 4 minutes after the second
	if n := e.count(t, "catalog_models", ""); n != 0 {
		t.Fatalf("%d models after failed seed runs", n)
	}

	seed.ModelsDev = saved
	e.clock.Add(7 * time.Minute)
	seedOnce(3, false)
	e.clock.Add(time.Minute)
	seedOnce(4, false) // 8 minutes after the third: it loads
	if runs := seedRuns(t, e); runs[0].Status != "ok" || e.count(t, "catalog_models", "") <= 500 {
		t.Fatalf("seed runs %+v, want the last one ok with the seed loaded", runs)
	}
	if st, _ := e.st.GetSourceState(ctx, "seed"); st.Failures != 0 {
		t.Errorf("state %+v, want no failures after a good run", st)
	}

	for failures, want := range map[int]time.Duration{1: 2 * time.Minute, 2: 4 * time.Minute, 5: 32 * time.Minute, 6: time.Hour, 40: time.Hour} {
		if got := seedRetry(failures); got != want {
			t.Errorf("seedRetry(%d) = %v, want %v", failures, got, want)
		}
	}
}

func TestSeedWaits(t *testing.T) {
	ctx := context.Background()
	// No project yet: there is no catalog admin project, so the seed waits.
	st := testdb.Store(t)
	log := slog.New(slog.DiscardHandler)
	s := New(Options{Store: st, Registry: registry.New(st, time.Minute, log), Client: outbound.NewClient(false),
		Clock: &movingClock{t: now}, Log: log})
	if err := s.Seed(ctx, nil); err != nil {
		t.Fatalf("Seed with no project: %v, want nil", err)
	}
	if runs, err := st.ListRuns(ctx, "seed", "", 0, 50); err != nil || len(runs) != 0 {
		t.Fatalf("runs with no project: %+v %v", runs, err)
	}

	// The seed source turned off.
	e := newDBEnv(t, config.Config{})
	e.put(t, "demo", "seed", `{"kind":"seed","enabled":false}`)
	if err := e.s.Seed(ctx, nil); err != nil {
		t.Fatalf("Seed turned off: %v, want nil", err)
	}
	if runs := seedRuns(t, e); len(runs) != 0 {
		t.Fatalf("Seed turned off made runs %+v", runs)
	}
}

// The LiteLLM part of the seed only fills offers models.dev gives: it creates and links nothing, and its prices are
// never written.
func TestSeedLiteLLMCreatesNothing(t *testing.T) {
	md := `{
	  "acme": {"id": "acme", "models": {
	    "swift-2": {"name": "Swift 2", "release_date": "2026-06-01", "limit": {"context": 200000, "output": 32000},
	      "cost": {"input": 2, "output": 8}, "canonical_model_id": "acme/swift-2"}
	  }},
	  "openai": {"id": "openai", "models": {
	    "swift-2": {"name": "Swift 2", "cost": {"input": 2, "output": 8}, "canonical_model_id": "acme/swift-2"}
	  }}
	}`
	ll := `{
	  "swift-2": {"litellm_provider": "openai", "deprecation_date": "2027-01-31", "max_input_tokens": 180000,
	    "max_output_tokens": 16000, "input_cost_per_token": 0.000005, "output_cost_per_token": 0.00002},
	  "openai/swift-9": {"litellm_provider": "openai", "deprecation_date": "2027-02-28", "input_cost_per_token": 0.000001},
	  "acme/swift-2": {"litellm_provider": "acme", "deprecation_date": "2027-03-31"}
	}`
	b, err := seedBatch(seedGzip(t, []byte(md)), seedGzip(t, []byte(ll)))
	if err != nil {
		t.Fatal(err)
	}
	if b.AttachOnly {
		t.Error("the seed batch is attach-only; it creates the models.dev identities")
	}
	if len(b.Models) != 1 || b.Models[0].ID != "acme/swift-2" {
		t.Fatalf("models %+v, want acme/swift-2 only", b.Models)
	}
	var got []string
	for _, o := range b.Offers {
		got = append(got, o.Provider+"/"+o.ProviderModel)
	}
	if strings.Join(got, " ") != "acme/swift-2 openai/swift-2" {
		t.Fatalf("offers %v, want acme/swift-2 and openai/swift-2: the LiteLLM entry openai/swift-9 adds none", got)
	}
	o := b.Offers[1]
	if o.RetiresAt != "2027-01-31" || o.ContextWindow != 180000 || o.MaxOutput != 16000 {
		t.Errorf("openai/swift-2 %+v: want its empty retires_at and limits filled from LiteLLM", o)
	}
	if o.Price.Input != 2 || o.Price.Output != 8 || o.ModelID != "acme/swift-2" || o.LinkedBy != "modelsdev" {
		t.Errorf("openai/swift-2 %+v: want the models.dev price and link kept", o)
	}
	if a := b.Offers[0]; a.RetiresAt != "" || a.ContextWindow != 200000 || a.MaxOutput != 32000 {
		t.Errorf("acme/swift-2 %+v: no LiteLLM provider maps to acme, so nothing is filled", a)
	}
}
