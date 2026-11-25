// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/modelcat"
	"github.com/Ken-Technology/bobr/internal/outbound"
	"github.com/Ken-Technology/bobr/internal/server"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// TestCatalogSeedJobIsWired: the server runs catalog.seed every minute, in one process at a time. A process's
// first round, at start, loads nothing, even with a project and an empty catalog.
func TestCatalogSeedJobIsWired(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	srv, err := server.Build(config.Config{MasterKey: make([]byte, 32), CatalogOffline: true}, st, slog.New(slog.DiscardHandler), "test")
	if err != nil {
		t.Fatal(err)
	}
	var jobs []api.Job
	for _, j := range srv.Parts.Jobs {
		if j.Name == "catalog.seed" {
			jobs = append(jobs, j)
		}
	}
	if len(jobs) != 1 {
		t.Fatalf("Parts.Jobs has %d catalog.seed jobs, want 1", len(jobs))
	}
	j := jobs[0]
	if j.Every != time.Minute || j.PerProcess || j.Run == nil || j.Drain != nil {
		t.Fatalf("catalog.seed: every %v, per process %v, run set %v, drain set %v; want every minute, under the job lock, "+
			"a Run and no Drain", j.Every, j.PerProcess, j.Run != nil, j.Drain != nil)
	}
	admin := core.APIKey{ID: core.NewID(), Project: "demo", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_demo"}
	if _, err := st.CreateProject(ctx, "demo", admin, fmt.Sprintf("%064x", 1), false); err != nil {
		t.Fatal(err)
	}
	if err := j.Run(ctx, srv.API); err != nil {
		t.Fatalf("first round: %v", err)
	}
	if runs, err := st.ListRuns(ctx, "seed", "", 0, 50); err != nil || len(runs) != 0 {
		t.Fatalf("the first round ran the seed: %+v %v", runs, err)
	}
}

// seedServer is a test server whose catalog is offline, with the catalog.seed job taken out of the background so
// the test runs its rounds, and the API the job runs with.
func seedServer(t *testing.T) (*servertest.Server, api.Job, *api.API) {
	t.Helper()
	var job api.Job
	srv := servertest.Start(t, func(p *api.Parts) {
		p.Catalog = modelcat.New(modelcat.Options{Store: p.Store, Registry: p.Registry, Box: p.Box, Client: outbound.NewClient(false),
			Log: p.Log, Config: config.Config{CatalogOffline: true}})
		p.Jobs = slices.DeleteFunc(p.Jobs, func(j api.Job) bool {
			if j.Name == "catalog.seed" {
				job = j
				return true
			}
			return false
		})
	})
	if job.Run == nil {
		t.Fatal("no catalog.seed job")
	}
	a := api.New(srv.Parts)
	ctx := context.Background()
	if err := job.Run(ctx, a); err != nil {
		t.Fatalf("the round at start: %v", err)
	}
	if err := job.Run(ctx, a); err != nil {
		t.Fatalf("the next round: %v", err)
	}
	return srv, job, a
}

// seedStatus is the catalog status the CLI prints with --json.
type seedStatus struct {
	Ready   bool  `json:"ready"`
	Models  int64 `json:"models"`
	Offers  int64 `json:"offers"`
	Sources []struct {
		Name    string           `json:"name"`
		State   core.SourceState `json:"state"`
		Skipped string           `json:"skipped"`
	} `json:"sources"`
}

// TestOfflineStartIsReady is the acceptance step: a fresh install with BOBR_CATALOG_OFFLINE=1 has a full catalog
// from the seed, and a call through the gateway still works.
func TestOfflineStartIsReady(t *testing.T) {
	srv, job, a := seedServer(t)
	var st seedStatus
	out := srv.MustCLI(t, "catalog", "status", "--json")
	if err := json.Unmarshal([]byte(out), &st); err != nil {
		t.Fatalf("bobr catalog status --json: %v\n%s", err, out)
	}
	if !st.Ready || st.Models <= 500 || st.Offers == 0 {
		t.Fatalf("status: ready %v, %d models, %d offers; want ready with over 500 models", st.Ready, st.Models, st.Offers)
	}
	skipped := map[string]string{}
	for _, s := range st.Sources {
		skipped[s.Name] = s.Skipped
		if s.Name == "seed" && (s.State.LastRun == 0 || s.State.LastOKRun != s.State.LastRun) {
			t.Errorf("seed state %+v, want its last run ok", s.State)
		}
	}
	if skipped["seed"] != "" || skipped["modelsdev"] != "offline" || skipped["litellm"] != "offline" {
		t.Errorf("skipped: %v; want seed to run and modelsdev and litellm offline", skipped)
	}

	// Another round leaves a filled catalog as it is.
	if err := job.Run(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	if runs, err := srv.Store.ListRuns(context.Background(), "seed", "", 0, 50); err != nil || len(runs) != 1 {
		t.Fatalf("seed runs after a third round: %d %v, want 1", len(runs), err)
	}

	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"model":"small-1","messages":[{"role":"user","content":"Say hi"}]}`,
		core.HeaderOperation, "support.reply")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("a call through the gateway: %d %s", resp.StatusCode, body)
	}
}

func TestCatalogStatusText(t *testing.T) {
	srv, _, _ := seedServer(t)
	out := srv.MustCLI(t, "catalog", "status")
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) < 3 || strings.Join(strings.Fields(lines[0]), " ") != "SOURCE STATE LAST OK" {
		t.Fatalf("bobr catalog status:\n%s", out)
	}
	if f := strings.Fields(lines[1]); len(f) < 3 || f[0] != "seed" || f[1] != "ok" || !strings.HasSuffix(lines[1], " UTC") {
		t.Errorf("the seed line %q, want seed ok and its time", lines[1])
	}
	if f := strings.Fields(lines[2]); len(f) < 3 || f[0] != "modelsdev" || f[1] != "skipped:" || f[2] != "offline" {
		t.Errorf("the modelsdev line %q, want skipped: offline", lines[2])
	}
	if last := lines[len(lines)-1]; !strings.HasPrefix(last, "Catalog: ") || !strings.HasSuffix(last, "Ready: yes (offline)") {
		t.Errorf("the last line %q, want Catalog: <n> models, <n> offers. Ready: yes (offline)", last)
	}
}
