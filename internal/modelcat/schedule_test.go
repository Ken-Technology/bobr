// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/outbound"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

func TestJitterIsStableAndSmall(t *testing.T) {
	if a, b := jitter("modelsdev", "", 6*time.Hour), jitter("modelsdev", "", 6*time.Hour); a != b {
		t.Fatalf("jitter %v then %v for one pair", a, b)
	}
	if a, b := jitter("vendors", "demo", time.Hour), jitter("vendors", "demo", time.Hour); a != b {
		t.Fatalf("jitter %v then %v for one pair", a, b)
	}
	seen := map[time.Duration]bool{}
	for _, every := range []time.Duration{time.Hour, 6 * time.Hour} {
		for i := range 20 {
			name := "source-" + string(rune('a'+i))
			for _, project := range []string{"", "demo"} {
				j := jitter(name, project, every)
				if j < 0 || j >= every/10 || j%time.Second != 0 {
					t.Errorf("jitter(%s, %q, %v) = %v, want whole seconds below %v", name, project, every, j, every/10)
				}
				if every == time.Hour && project == "" {
					seen[j] = true
				}
			}
		}
	}
	if len(seen) < 2 {
		t.Errorf("20 sources all got jitter %v", seen)
	}
	if j := jitter("demo", "", 5*time.Second); j != 0 {
		t.Errorf("jitter of a 5-second interval = %v, want 0", j)
	}
}

func TestIsDue(t *testing.T) {
	c := candidate{Source: "litellm", Every: 6 * time.Hour}
	if !isDue(now, time.Time{}, c) {
		t.Error("a source that never ran is not due")
	}
	last := now.Add(-time.Hour)
	at := last.Add(c.Every + jitter(c.Source, c.Project, c.Every))
	if !isDue(at, last, c) {
		t.Errorf("not due at last start + every + jitter (%v)", at)
	}
	if isDue(at.Add(-time.Second), last, c) {
		t.Errorf("due a second before last start + every + jitter (%v)", at)
	}
	if isDue(last.Add(30*time.Minute), last, c) {
		t.Error("due 30 minutes after its last start")
	}
}

func TestIsStale(t *testing.T) {
	day := 24 * time.Hour
	for _, c := range []struct {
		name  string
		st    core.SourceState
		every time.Duration
		want  bool
	}{
		{"3 failures", core.SourceState{Failures: 3, LastOKAt: now.Add(-time.Hour)}, time.Hour, true},
		{"2 failures", core.SourceState{Failures: 2, LastOKAt: now.Add(-time.Hour)}, time.Hour, false},
		{"good 24 hours ago", core.SourceState{LastOKAt: now.Add(-day)}, 6 * time.Hour, true},
		{"good 23 hours 59 minutes ago", core.SourceState{Failures: 1, LastOKAt: now.Add(-day + time.Minute)}, 6 * time.Hour, false},
		// A daily source runs again 24 hours and its jitter after its last start: not stale while that run waits.
		{"daily, good 25 hours ago", core.SourceState{LastOKAt: now.Add(-25 * time.Hour)}, day, false},
		{"daily, good 48 hours ago", core.SourceState{LastOKAt: now.Add(-2 * day)}, day, true},
		{"daily, 3 failures", core.SourceState{Failures: 3, LastOKAt: now.Add(-time.Hour)}, day, true},
		{"weekly, good 13 days ago", core.SourceState{LastOKAt: now.Add(-13 * day)}, 7 * day, false},
		{"no good run, 2 failures", core.SourceState{Failures: 2}, time.Hour, false},
		{"no good run, 3 failures", core.SourceState{Failures: 3}, time.Hour, true},
		{"never run", core.SourceState{}, time.Hour, false},
	} {
		if got := isStale(c.st, now, c.every); got != c.want {
			t.Errorf("%s: stale %v, want %v", c.name, got, c.want)
		}
	}
}

func TestCandidates(t *testing.T) {
	infos := func(litellmSkipped, vendorsSkipped string) []SourceInfo {
		return []SourceInfo{
			{Name: "seed", Kind: "seed", BuiltIn: true, EverySeconds: 3600},
			{Name: "modelsdev", Kind: "modelsdev", BuiltIn: true, EverySeconds: 21600, Skipped: "disabled"},
			{Name: "litellm", Kind: "litellm", BuiltIn: true, EverySeconds: 21600, Skipped: litellmSkipped},
			{Name: "openrouter", Kind: "openrouter", BuiltIn: true, EverySeconds: 21600, Skipped: "disabled"},
			{Name: "vendors", Kind: "vendors", BuiltIn: true, EverySeconds: 7200, Skipped: vendorsSkipped},
			{Name: "demo", Kind: "file", EverySeconds: 600},
			{Name: "odd", Kind: "modelsdev", EverySeconds: 21600},
		}
	}
	projects := []string{"demo", "other"}
	want := []candidate{
		{Source: "demo", Every: 10 * time.Minute},
		{Source: "litellm", Every: 6 * time.Hour},
		{Source: "vendors", Project: "demo", Every: 2 * time.Hour},
		{Source: "vendors", Project: "other", Every: 2 * time.Hour},
	}
	if got := candidates(infos("", ""), projects); !reflect.DeepEqual(got, want) {
		t.Errorf("candidates\n%+v\nwant\n%+v", got, want)
	}
	if got := candidates(infos("offline", ""), projects); !reflect.DeepEqual(got, []candidate{want[0], want[2], want[3]}) {
		t.Errorf("with litellm offline: %+v", got)
	}
	if got := candidates(infos("", "disabled"), projects); !reflect.DeepEqual(got, want[:2]) {
		t.Errorf("with vendors disabled: %+v", got)
	}
	if got := candidates(infos("", ""), nil); !reflect.DeepEqual(got, want[:2]) {
		t.Errorf("with no project: %+v", got)
	}
}

// fetchEnv is a dbEnv with the catalog offline unless online is true.
func fetchEnv(t *testing.T, online bool) *dbEnv {
	t.Helper()
	return newDBEnv(t, config.Config{CatalogOffline: !online})
}

// round runs one FetchDue and fails the test on an error.
func (e *dbEnv) round(t *testing.T) {
	t.Helper()
	if err := e.s.FetchDue(context.Background(), nil); err != nil {
		t.Fatalf("FetchDue: %v", err)
	}
}

// runs counts the runs of source for project ("" for a server source), and returns the newest one's status.
func (e *dbEnv) runs(t *testing.T, source, project string) (int, string) {
	t.Helper()
	runs, err := e.st.ListRuns(context.Background(), source, project, 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	n, status := 0, ""
	for _, r := range runs {
		if r.Project == project {
			if n == 0 {
				status = r.Status
			}
			n++
		}
	}
	return n, status
}

// wantRuns checks the count of runs of each source: server sources by name, vendors:<project> for vendors.
func (e *dbEnv) wantRuns(t *testing.T, when string, want map[string]int) {
	t.Helper()
	for key, n := range want {
		source, project := key, ""
		if p, ok := strings.CutPrefix(key, "vendors:"); ok {
			source, project = "vendors", p
		}
		if got, _ := e.runs(t, source, project); got != n {
			t.Errorf("%s: %d runs of %s, want %d", when, got, key, n)
		}
	}
}

// staleNotices are project's catalog.stale notices, newest first.
func (e *dbEnv) staleNotices(t *testing.T, project string) []core.Notice {
	t.Helper()
	notices, err := e.st.ListNotices(context.Background(), core.NoticeQuery{Project: project, Type: "catalog.stale", Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	return notices
}

func TestFetchDueRunsOnCadence(t *testing.T) {
	e := fetchEnv(t, false)
	e.round(t)
	e.wantRuns(t, "T0", map[string]int{"demo": 1, "vendors:demo": 1, "modelsdev": 0, "litellm": 0, "seed": 0})
	if _, status := e.runs(t, "demo", ""); status != "ok" {
		t.Errorf("demo's first run is %s, want ok", status)
	}

	e.clock.Add(30 * time.Minute)
	e.round(t)
	e.wantRuns(t, "T0 + 30m", map[string]int{"demo": 1, "vendors:demo": 1})

	e.clock.Add(36 * time.Minute) // T0 + 1h06m: past vendors' hour and its jitter, below 6 minutes
	e.round(t)
	e.wantRuns(t, "T0 + 1h06m", map[string]int{"demo": 1, "vendors:demo": 2})

	e.clock.Add(5*time.Hour + 30*time.Minute) // T0 + 6h36m: past demo's 6 hours and its jitter, below 36 minutes
	e.round(t)
	e.wantRuns(t, "T0 + 6h36m", map[string]int{"demo": 2, "vendors:demo": 3, "modelsdev": 0, "litellm": 0})
	if _, status := e.runs(t, "demo", ""); status != "not_modified" {
		t.Errorf("demo's second run is %s, want not_modified", status)
	}
}

func TestFetchDueEverySeconds(t *testing.T) {
	e := fetchEnv(t, false)
	e.put(t, "demo", "demo", `{"kind":"file","location":"demo.yaml","every_seconds":600}`)
	e.round(t)
	e.clock.Add(9 * time.Minute)
	e.round(t)
	e.wantRuns(t, "T0 + 9m", map[string]int{"demo": 1})
	e.clock.Add(2 * time.Minute)
	e.round(t)
	e.wantRuns(t, "T0 + 11m", map[string]int{"demo": 2, "vendors:demo": 1})
}

func TestFetchDueSkipsDisabledAndOffline(t *testing.T) {
	e := fetchEnv(t, false)
	e.put(t, "demo", "demo", `{"kind":"file","location":"demo.yaml","enabled":false}`)
	// Online sources would run if they were not offline: litellm is on by default, openrouter is turned on.
	e.put(t, "demo", "openrouter", `{"kind":"openrouter","enabled":true}`)
	for range 3 {
		e.round(t)
		e.clock.Add(7 * time.Hour)
	}
	e.wantRuns(t, "after three rounds", map[string]int{"demo": 0, "modelsdev": 0, "litellm": 0, "openrouter": 0, "vercel": 0,
		"vendors:demo": 3})
}

func TestFetchDueSkipsALockedSource(t *testing.T) {
	e := fetchEnv(t, false)
	ctx := context.Background()
	unlock, ok, err := e.st.TryLock(ctx, "catalog.source:demo")
	if err != nil || !ok {
		t.Fatalf("TryLock: %v %v", ok, err)
	}
	e.round(t)
	e.wantRuns(t, "while locked", map[string]int{"demo": 0, "vendors:demo": 1})
	unlock()
	e.round(t)
	e.wantRuns(t, "after the unlock", map[string]int{"demo": 1, "vendors:demo": 1})
}

func TestFetchDueGoesOnAfterAFailure(t *testing.T) {
	e := fetchEnv(t, false)
	e.put(t, "demo", "broken", `{"kind":"file","location":"missing.yaml"}`)
	e.round(t)
	e.wantRuns(t, "the round", map[string]int{"broken": 1, "demo": 1, "vendors:demo": 1})
	if _, status := e.runs(t, "broken", ""); status != "failed" {
		t.Errorf("broken's run is %s, want failed", status)
	}
	if _, status := e.runs(t, "demo", ""); status != "ok" {
		t.Errorf("demo's run is %s, want ok", status)
	}
}

func TestFetchDueStaleOncePerEpisode(t *testing.T) {
	e := fetchEnv(t, false)
	e.put(t, "demo", "broken", `{"kind":"file","location":"missing.yaml"}`)
	for range 3 {
		e.round(t)
		e.clock.Add(7 * time.Hour)
	}
	e.wantRuns(t, "three rounds", map[string]int{"broken": 3})
	notices := e.staleNotices(t, "demo")
	if len(notices) != 1 {
		t.Fatalf("%d catalog.stale notices after three failures, want 1: %+v", len(notices), notices)
	}
	want := "Catalog source broken is stale: 3 failed runs in a row, no good run yet.\n" +
		"Last error: catalog source broken: missing.yaml does not exist in BOBR_CATALOG_DIR\n" +
		"bobr keeps the last good data. See: bobr catalog runs --source broken"
	if n := notices[0]; n.Subject != "source:broken" || n.Text != want {
		t.Fatalf("notice %s:\n%s\nwant source:broken:\n%s", n.Subject, n.Text, want)
	}

	e.round(t) // a fourth failure
	e.clock.Add(7 * time.Hour)
	if n := len(e.staleNotices(t, "demo")); n != 1 {
		t.Fatalf("%d catalog.stale notices after a fourth failure, want still 1", n)
	}

	// A good run ends the episode; three more failures start the next one.
	// One model: an empty batch is guarded, not ok.
	if err := os.WriteFile(filepath.Join(e.dir, "missing.yaml"), []byte("version: 1\nmodels:\n  - id: acme/broken-1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.round(t)
	e.clock.Add(7 * time.Hour)
	if _, status := e.runs(t, "broken", ""); status != "ok" {
		t.Fatalf("broken's run with its file is %s, want ok", status)
	}
	if err := os.Remove(filepath.Join(e.dir, "missing.yaml")); err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		if n := len(e.staleNotices(t, "demo")); n != 1 {
			t.Fatalf("%d catalog.stale notices after %d failures of the second episode, want 1", n, i)
		}
		e.round(t)
		e.clock.Add(7 * time.Hour)
	}
	notices = e.staleNotices(t, "demo")
	if len(notices) != 2 || notices[0].Subject != "source:broken" {
		t.Fatalf("%d catalog.stale notices after the second episode, want 2: %+v", len(notices), notices)
	}
	for _, n := range notices {
		if n.Subject != "source:broken" {
			t.Errorf("a catalog.stale notice about %s", n.Subject)
		}
	}
}

func TestFetchDueStaleAfter24Hours(t *testing.T) {
	e := fetchEnv(t, false)
	e.round(t)
	if _, status := e.runs(t, "demo", ""); status != "ok" {
		t.Fatalf("demo's first run is %s, want ok", status)
	}
	if err := os.WriteFile(filepath.Join(e.dir, "demo.yaml"), []byte("version: 1\nmodels:\n  - id: bad\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.clock.Add(25 * time.Hour)
	e.round(t)
	if n, status := e.runs(t, "demo", ""); n != 2 || status != "failed" {
		t.Fatalf("demo has %d runs, the newest %s; want 2, the newest failed", n, status)
	}
	notices := e.staleNotices(t, "demo")
	if len(notices) != 1 || notices[0].Subject != "source:demo" {
		t.Fatalf("catalog.stale notices %+v, want one about source:demo", notices)
	}
	want := "Catalog source demo is stale: no good run for 25 hours, last good run 2026-11-20 09:30 UTC.\nLast error: "
	if text := notices[0].Text; len(text) < len(want) || text[:len(want)] != want {
		t.Fatalf("text:\n%s\nwant it to start:\n%s", text, want)
	}
	// vendors had a good run in this round: it is not stale.
	for _, n := range notices {
		if n.Subject == "source:vendors" {
			t.Errorf("a catalog.stale notice about vendors: %s", n.Text)
		}
	}
}

// A project's vendors that go stale send their catalog.stale to that project, never to the catalog admin project.
func TestFetchDueStaleVendorsGoToTheirProject(t *testing.T) {
	e := fetchEnv(t, false)
	createProject(t, e.st, "other")
	if _, _, err := e.st.Put(context.Background(), core.PutObject{Project: "other", Kind: core.KindVendor, Name: "v1",
		Spec:   json.RawMessage(`{"adapter":"openai","base_url":"http://127.0.0.1:9/v1","catalog":{"provider":"demo-a","list":"nolister"}}`),
		Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		e.round(t)
		e.clock.Add(7 * time.Hour)
	}
	if n, status := e.runs(t, "vendors", "other"); n != 3 || status != "failed" {
		t.Fatalf("other's vendors: %d runs, the newest %s; want 3, failed", n, status)
	}
	other := e.staleNotices(t, "other")
	if len(other) != 1 || other[0].Subject != "source:vendors" ||
		!strings.HasPrefix(other[0].Text, "Catalog source vendors in project other is stale: 3 failed runs in a row") {
		t.Fatalf("other's catalog.stale notices %+v, want one about its vendors", other)
	}
	if demo := e.staleNotices(t, "demo"); len(demo) != 0 {
		t.Errorf("the catalog admin project demo got %+v, want none", demo)
	}
}

// A dry run is not a start, and a run still running is.
func TestFetchDueLastStart(t *testing.T) {
	e := fetchEnv(t, false)
	ctx := context.Background()
	e.put(t, "demo", "demo", `{"kind":"file","location":"demo.yaml","every_seconds":600}`)
	e.round(t)
	e.wantRuns(t, "T0", map[string]int{"demo": 1})

	e.clock.Add(11 * time.Minute)
	dry, err := e.st.StartRun(ctx, "demo", "", e.clock.Now().Add(-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	dry.Status, dry.FinishedAt = "dry_run", e.clock.Now()
	if err := e.st.FinishRun(ctx, dry); err != nil {
		t.Fatal(err)
	}
	e.round(t)
	if n, status := e.runs(t, "demo", ""); n != 3 || status == "dry_run" {
		t.Fatalf("after a dry run a minute ago: %d runs, the newest %s; want a third run: a dry run is not a start", n, status)
	}

	e.clock.Add(11 * time.Minute)
	if _, err := e.st.StartRun(ctx, "demo", "", e.clock.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	e.round(t)
	if n, status := e.runs(t, "demo", ""); n != 4 || status != "running" {
		t.Fatalf("after a run started a minute ago and still running: %d runs, the newest %s; want 4, running: it counts as a start", n, status)
	}
}

func TestFetchDueStopsOnCancel(t *testing.T) {
	e := fetchEnv(t, false)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := e.s.FetchDue(ctx, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("FetchDue with a cancelled context: %v, want context.Canceled", err)
	}
	if n := e.count(t, "catalog_runs", ""); n != 0 {
		t.Fatalf("%d runs started", n)
	}
}

// A server with no project yet has no catalog admin project: a round does nothing and is not an error.
func TestFetchDueNoProject(t *testing.T) {
	st := testdb.Store(t)
	log := slog.New(slog.DiscardHandler)
	s := New(Options{Store: st, Registry: registry.New(st, time.Minute, log), Client: outbound.NewClient(false),
		Clock: &movingClock{t: now}, Log: log, Config: config.Config{CatalogOffline: true}})
	if err := s.FetchDue(context.Background(), nil); err != nil {
		t.Fatalf("FetchDue with no project: %v, want nil", err)
	}
	if runs, err := st.ListRuns(context.Background(), "", "", 0, 10); err != nil || len(runs) != 0 {
		t.Fatalf("runs %+v %v, want none", runs, err)
	}
}

// onlinePayloads are one-offer payloads of the public sources TestFetchDuePublicSourceOnline can run: an empty
// batch is guarded, not ok.
var onlinePayloads = map[string]string{
	"modelsdev": `{"acme": {"id": "acme", "models": {"swift-1": {"id": "swift-1", "cost": {"input": 1, "output": 4}, "canonical_model_id": "acme/swift-1"}}}}`,
	"litellm":   `{"openai/swift-1": {"litellm_provider": "openai", "input_cost_per_token": 3e-06}}`,
}

// TestFetchDuePublicSourceOnline runs the first public source whose reader is built against a local server.
func TestFetchDuePublicSourceOnline(t *testing.T) {
	e := fetchEnv(t, true)
	ctx := context.Background()
	infos, err := e.s.Sources(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	public := ""
	for _, in := range infos {
		if _, ok := onlinePayloads[in.Name]; ok && in.Skipped != "not built yet" {
			public = in.Name
			break
		}
	}
	if public == "" {
		t.Skip("neither the modelsdev nor the litellm reader is built yet")
	}
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(onlinePayloads[public]))
	}))
	t.Cleanup(srv.Close)
	for _, name := range []string{"modelsdev", "litellm", "openrouter", "vercel"} {
		if name == public {
			e.put(t, "demo", name, `{"kind":"`+name+`","location":"`+srv.URL+`/catalog.json"}`)
		} else {
			e.put(t, "demo", name, `{"kind":"`+name+`","enabled":false}`)
		}
	}
	e.put(t, "demo", "demo", `{"kind":"file","location":"demo.yaml","enabled":false}`)
	e.round(t)
	t.Logf("running %s", public)
	n, status := e.runs(t, public, "")
	if n != 1 || status != "ok" {
		t.Fatalf("%d runs of %s, the newest %s; want one ok", n, public, status)
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("the local server got %d requests, want 1", got)
	}
	for _, name := range []string{"modelsdev", "litellm", "openrouter", "vercel", "demo"} {
		if got, _ := e.runs(t, name, ""); name != public && got != 0 {
			t.Errorf("%d runs of %s, which is off", got, name)
		}
	}
}
