// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/outbound"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/secretbox"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// movingClock is a clock a test moves.
type movingClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *movingClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *movingClock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// dbEnv is a service on a fresh test database with project demo, a catalog folder holding demo.yaml (demo-v1),
// and the file source demo.
type dbEnv struct {
	s     *Service
	st    *store.PG
	url   string
	dir   string
	clock *movingClock
}

// newDBEnv builds a dbEnv. cfg's CatalogDir is set to the env's folder.
func newDBEnv(t *testing.T, cfg config.Config) *dbEnv {
	t.Helper()
	ctx := context.Background()
	url := testdb.New(t)
	st, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	createProject(t, st, "demo")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "demo.yaml"), demoFile(t, "demo-v1.yaml"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg.CatalogDir = dir
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	box, err := secretbox.New(key, secretbox.PurposeSecrets)
	if err != nil {
		t.Fatal(err)
	}
	clock := &movingClock{t: now}
	log := slog.New(slog.DiscardHandler)
	s := New(Options{Store: st, Registry: registry.New(st, time.Minute, log), Box: box, Client: outbound.NewClient(false),
		Clock: clock, Log: log, Config: cfg})
	e := &dbEnv{s: s, st: st, url: url, dir: dir, clock: clock}
	e.put(t, "demo", "demo", `{"kind":"file","location":"demo.yaml"}`)
	return e
}

func createProject(t *testing.T, st *store.PG, name string) {
	t.Helper()
	admin := core.APIKey{ID: core.NewID(), Project: name, Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_" + name}
	if _, err := st.CreateProject(context.Background(), name, admin, "hash-"+name, false); err != nil {
		t.Fatal(err)
	}
}

// put writes a catalog_source object in project.
func (e *dbEnv) put(t *testing.T, project, name, spec string) {
	t.Helper()
	if _, _, err := e.st.Put(context.Background(), core.PutObject{Project: project, Kind: core.KindCatalogSource, Name: name,
		Spec: json.RawMessage(spec), Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
		t.Fatal(err)
	}
}

// count counts the rows of a table, with an optional WHERE clause.
func (e *dbEnv) count(t *testing.T, table, where string) int {
	t.Helper()
	q := "SELECT count(*) FROM " + table
	if where != "" {
		q += " WHERE " + where
	}
	var n int
	if err := e.st.Pool().QueryRow(context.Background(), q).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// withSteps replaces the registered guards and after-run steps for one test.
func withSteps(t *testing.T) {
	t.Helper()
	savedGuards, savedAfter := guards, afterRuns
	guards, afterRuns = nil, nil
	t.Cleanup(func() { guards, afterRuns = savedGuards, savedAfter })
}

func TestRunnerFileRun(t *testing.T) {
	e := newDBEnv(t, config.Config{})
	rr, err := e.s.Run(context.Background(), "demo", "", RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	r := rr.Run
	if r.Status != "ok" || r.Project != "" || r.Source != "demo" || r.Counts["models_created"] != 2 || r.Counts["offers_created"] != 4 ||
		r.Counts["models"] != 2 || r.Counts["offers"] != 4 || len(r.PayloadSHA256) != 64 || r.FinishedAt.IsZero() {
		t.Fatalf("run %+v", r)
	}
	st, err := e.st.GetSourceState(context.Background(), "demo")
	if err != nil || st.LastRun != r.ID || st.LastOKRun != r.ID || st.ETag != r.PayloadSHA256 || st.Failures != 0 || !st.LastOKAt.Equal(now) {
		t.Fatalf("state %+v %v", st, err)
	}
	e.clock.Add(time.Minute)
	rr, err = e.s.Run(context.Background(), "demo", "", RunOptions{})
	if err != nil || rr.Run.Status != "not_modified" {
		t.Fatalf("the same file again: %+v %v, want not_modified", rr.Run, err)
	}

	if err := os.WriteFile(filepath.Join(e.dir, "demo.yaml"), []byte("version: 1\nmodels:\n  - id: bad\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rr, err = e.s.Run(context.Background(), "demo", "", RunOptions{})
	if err != nil || rr.Run.Status != "failed" || !strings.Contains(rr.Run.Error, "models[0].id") {
		t.Fatalf("a bad file: %+v %v, want failed naming the field", rr.Run, err)
	}
	st, _ = e.st.GetSourceState(context.Background(), "demo")
	if st.Failures != 1 || st.LastOKRun == rr.Run.ID || !strings.Contains(st.LastError, "models[0].id") {
		t.Errorf("state after a failure %+v", st)
	}
	if n := e.count(t, "catalog_models", ""); n != 2 {
		t.Errorf("%d models after a failed run, want the 2 kept", n)
	}

	// A built-in source whose kind no file registers is not built yet.
	kind := sourceKinds["modelsdev"]
	delete(sourceKinds, "modelsdev")
	t.Cleanup(func() { sourceKinds["modelsdev"] = kind })
	for _, c := range []struct{ name, want string }{
		{"nope", "catalog source nope does not exist"},
		{"modelsdev", "catalog source modelsdev is not built yet"},
		{"openrouter", "catalog source openrouter is disabled"},
	} {
		if _, err := e.s.Run(context.Background(), c.name, "", RunOptions{}); err == nil || err.Error() != c.want {
			t.Errorf("Run(%s): %v, want %q", c.name, err, c.want)
		}
	}
}

// A parser quotes a bad value cut by bytes, so a non-breaking space in a number gives an error text that is
// not valid UTF-8. The run still ends failed and the failure is counted.
func TestRunnerFailedRunInvalidUTF8(t *testing.T) {
	e := newDBEnv(t, config.Config{})
	ctx := context.Background()
	bad := "version: 1\nmodels:\n  - id: acme/swift-9\n    context_window: 1\u00a0280\u00a0000\n"
	if err := os.WriteFile(filepath.Join(e.dir, "demo.yaml"), []byte(bad), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := parseCatalogFile([]byte(bad), now); err == nil || utf8.ValidString(err.Error()) {
		t.Fatalf("the parser's error %q: want one that is not valid UTF-8, so this test covers the cleanup", err)
	}
	rr, err := e.s.Run(ctx, "demo", "", RunOptions{})
	if err != nil || rr.Run.Status != "failed" || !utf8.ValidString(rr.Run.Error) || !strings.Contains(rr.Run.Error, "context_window") {
		t.Fatalf("run %+v %v, want failed with a valid text naming context_window", rr.Run, err)
	}
	st, err := e.st.GetSourceState(ctx, "demo")
	if err != nil || st.Failures != 1 || st.LastRun != rr.Run.ID || !utf8.ValidString(st.LastError) || st.LastError == "" {
		t.Fatalf("state %+v %v, want one failure recorded", st, err)
	}
	if n := e.count(t, "catalog_runs", "status = 'running'"); n != 0 {
		t.Errorf("%d runs left running", n)
	}
	got, err := e.st.GetRun(ctx, rr.Run.ID)
	if err != nil || got.Status != "failed" || got.FinishedAt.IsZero() {
		t.Errorf("stored run %+v %v, want failed and finished", got, err)
	}

	long := strings.Repeat("a", 3999) + "\u00e9 and more"
	var rr2 RunResult
	var st2 core.SourceState
	e.s.fail(&rr2, &st2, errors.New(long))
	if !utf8.ValidString(rr2.Run.Error) || rr2.Run.Error != strings.Repeat("a", 3999) || st2.LastError != rr2.Run.Error {
		t.Errorf("a text cut in a character: %q", rr2.Run.Error[3990:])
	}
}

func TestRunnerLockHeld(t *testing.T) {
	e := newDBEnv(t, config.Config{})
	other, err := store.Open(context.Background(), e.url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(other.Close)
	unlock, ok, err := other.TryLock(context.Background(), "catalog.source:demo")
	if err != nil || !ok {
		t.Fatalf("TryLock: %v %v", ok, err)
	}
	if _, err := e.s.Run(context.Background(), "demo", "", RunOptions{}); !errors.Is(err, ErrRunning) {
		t.Fatalf("Run with the lock held elsewhere: %v, want ErrRunning", err)
	}
	if n := e.count(t, "catalog_runs", ""); n != 0 {
		t.Fatalf("%d run rows, want none", n)
	}
	unlock()
	if rr, err := e.s.Run(context.Background(), "demo", "", RunOptions{}); err != nil || rr.Run.Status != "ok" {
		t.Fatalf("after the unlock: %+v %v", rr.Run, err)
	}
}

func TestRunnerGuardWritesNothing(t *testing.T) {
	withSteps(t)
	var seen guardInput
	registerGuard(10, "test", func(in guardInput) []guardProblem {
		seen = in
		return []guardProblem{{Subject: "source:demo", Text: "the test guard trips on every batch."}}
	})
	e := newDBEnv(t, config.Config{})
	rr, err := e.s.Run(context.Background(), "demo", "", RunOptions{})
	if err != nil || rr.Run.Status != "guarded" || rr.Run.Counts["models_created"] != 2 {
		t.Fatalf("guarded run: %+v %v", rr.Run, err)
	}
	if seen.Source != "demo" || seen.Kind != "file" || seen.Public || len(seen.Diff.Changes) != 6 || seen.LastOK.ID != 0 {
		t.Errorf("the guard saw %+v", seen)
	}
	if n := e.count(t, "catalog_models", ""); n != 0 {
		t.Fatalf("a guarded run wrote %d models", n)
	}
	if n := e.count(t, "review_items", "kind = 'guard' AND status = 'open' AND subject = 'demo:source:demo' AND project = ''"); n != 1 {
		t.Fatalf("%d open guard items, want 1", n)
	}
	st, _ := e.st.GetSourceState(context.Background(), "demo")
	if st.LastOKRun != 0 || st.LastRun != rr.Run.ID {
		t.Errorf("state after a guarded run: %+v", st)
	}

	e.clock.Add(time.Minute)
	rr, err = e.s.Run(context.Background(), "demo", "", RunOptions{SkipGuards: true})
	if err != nil || rr.Run.Status != "ok" {
		t.Fatalf("SkipGuards: %+v %v", rr.Run, err)
	}
	if n := e.count(t, "catalog_models", ""); n != 2 {
		t.Fatalf("SkipGuards wrote %d models, want 2", n)
	}
}

func TestRunnerDryRun(t *testing.T) {
	withSteps(t)
	steps := 0
	registerAfterRun(10, "count", func(context.Context, *Service, string, *RunResult, RunOptions) error { steps++; return nil })
	e := newDBEnv(t, config.Config{})
	rr, err := e.s.Run(context.Background(), "demo", "", RunOptions{DryRun: true})
	if err != nil || rr.Run.Status != "dry_run" || rr.Run.Counts["models_created"] != 2 || rr.Run.Counts["offers_created"] != 4 {
		t.Fatalf("dry run: %+v %v", rr.Run, err)
	}
	if n := e.count(t, "catalog_models", "") + e.count(t, "catalog_offers", ""); n != 0 || steps != 0 {
		t.Fatalf("a dry run wrote %d rows and ran %d after-run steps", n, steps)
	}
	if st, _ := e.st.GetSourceState(context.Background(), "demo"); st.LastOKRun != 0 || st.ETag != "" {
		t.Errorf("state after a dry run: %+v", st)
	}
}

func TestRunnerAfterRunPerProject(t *testing.T) {
	withSteps(t)
	var seen []string
	registerAfterRun(20, "second", func(_ context.Context, _ *Service, project string, rr *RunResult, _ RunOptions) error {
		seen = append(seen, "second:"+project)
		return nil
	})
	registerAfterRun(10, "first", func(_ context.Context, _ *Service, project string, rr *RunResult, _ RunOptions) error {
		seen = append(seen, "first:"+project)
		return errors.New("a failing step does not stop the others")
	})
	e := newDBEnv(t, config.Config{})
	createProject(t, e.st, "other")
	if _, err := e.s.Run(context.Background(), "demo", "", RunOptions{}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"first:demo", "second:demo", "first:other", "second:other"}; !slices.Equal(seen, want) {
		t.Fatalf("after a file run: %v, want %v", seen, want)
	}
	seen = nil
	rr, err := e.s.Run(context.Background(), "vendors", "other", RunOptions{})
	if err != nil || rr.Run.Status != "ok" || rr.Run.Project != "other" {
		t.Fatalf("vendors run: %+v %v", rr.Run, err)
	}
	if want := []string{"first:other", "second:other"}; !slices.Equal(seen, want) {
		t.Fatalf("after a vendors run: %v, want %v", seen, want)
	}
}

func TestRunnerVendorWithoutLister(t *testing.T) {
	e := newDBEnv(t, config.Config{})
	ctx := context.Background()
	if _, _, err := e.st.Put(ctx, core.PutObject{Project: "demo", Kind: core.KindVendor, Name: "v1",
		Spec:   json.RawMessage(`{"adapter":"openai","base_url":"http://127.0.0.1:9/v1","catalog":{"provider":"demo-a","list":"off"}}`),
		Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
		t.Fatal(err)
	}
	// A write refuses a list that names no lister, so this one was stored before writes did.
	if _, err := e.st.Pool().Exec(ctx, `UPDATE registry_objects SET spec = jsonb_set(spec, '{catalog,list}', '"nolister"')
		WHERE project = 'demo' AND kind = 'vendor' AND name = 'v1'`); err != nil {
		t.Fatal(err)
	}
	rr, err := e.s.Run(ctx, "vendors", "demo", RunOptions{})
	if err != nil || rr.Run.Status != "failed" || rr.Run.Counts["failed_vendors"] != 1 ||
		rr.Run.Error != "v1: catalog.list names nolister, which is not a lister; the listers are anthropic, openai, or off" {
		t.Fatalf("a vendor whose lister does not exist: %+v %v", rr.Run, err)
	}
	if _, err := e.s.Run(ctx, "vendors", "", RunOptions{}); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("vendors with no project: %v, want ErrInvalid", err)
	}
}
