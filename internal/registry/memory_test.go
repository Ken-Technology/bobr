// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package registry_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

func putOperation(t *testing.T, st core.Store, name string) {
	t.Helper()
	_, _, err := st.Put(context.Background(), core.PutObject{Project: "demo", Kind: core.KindOperation, Name: name,
		Spec: json.RawMessage(`{"group":"unsorted","type":"chat"}`), Reason: "test", Actor: "admin", ActorKind: "key"})
	if err != nil {
		t.Fatal(err)
	}
}

func TestMemoryLoadsPollsAndRefreshes(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	st := testdb.Store(t)
	admin := core.APIKey{ID: core.NewID(), Project: "demo", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_test"}
	if _, err := st.CreateProject(ctx, "demo", admin, "hash", false); err != nil {
		t.Fatal(err)
	}
	m := registry.New(st, 50*time.Millisecond, slog.New(slog.DiscardHandler))

	snap, err := m.Snapshot("demo")
	if err != nil || len(snap.Operations) != 0 || snap.Project != "demo" {
		t.Fatalf("first snapshot: %+v %v", snap, err)
	}
	if _, err := m.Snapshot("nope"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("unknown project: want ErrNotFound, got %v", err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		m.Run(ctx)
	}()

	putOperation(t, st, "support.reply")
	deadline := time.Now().Add(time.Second)
	for {
		snap, _ = m.Snapshot("demo")
		if _, ok := snap.Operations["support.reply"]; ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the poll did not pick up the operation within 1 second")
		}
		time.Sleep(10 * time.Millisecond)
	}

	cancel()
	<-done // Run returns when its context is done

	putOperation(t, st, "support.summary")
	if err := m.Refresh(context.Background(), "demo"); err != nil {
		t.Fatal(err)
	}
	snap, _ = m.Snapshot("demo")
	if _, ok := snap.Operations["support.summary"]; !ok {
		t.Fatalf("Refresh did not load the new operation: %+v", snap.Operations)
	}
	if want, _ := st.LastChangeID(context.Background(), "demo"); snap.LastChangeID != want {
		t.Fatalf("snapshot at change %d, want %d", snap.LastChangeID, want)
	}
}

// staleStore returns an older snapshot than the one the registry holds.
type staleStore struct {
	core.Store
	snap *core.Snapshot
	err  error
}

func (s *staleStore) LoadSnapshot(ctx context.Context, project string) (*core.Snapshot, error) {
	return s.snap, s.err
}

func TestMemoryKeepsTheNewerSnapshot(t *testing.T) {
	st := &staleStore{snap: &core.Snapshot{Project: "demo", LastChangeID: 7}}
	m := registry.New(st, time.Hour, slog.New(slog.DiscardHandler))
	if snap, err := m.Snapshot("demo"); err != nil || snap.LastChangeID != 7 {
		t.Fatalf("first load: %+v %v", snap, err)
	}
	st.snap = &core.Snapshot{Project: "demo", LastChangeID: 3}
	if err := m.Refresh(context.Background(), "demo"); err != nil {
		t.Fatal(err)
	}
	if snap, _ := m.Snapshot("demo"); snap.LastChangeID != 7 {
		t.Fatalf("an older snapshot replaced the held one: %d", snap.LastChangeID)
	}
	st.err = errors.New("database down")
	if err := m.Refresh(context.Background(), "demo"); err == nil {
		t.Fatal("Refresh hid the load error")
	}
	if snap, err := m.Snapshot("demo"); err != nil || snap.LastChangeID != 7 {
		t.Fatalf("a failed reload dropped the held snapshot: %+v %v", snap, err)
	}
}

// slowStore counts LoadSnapshot calls and holds each until release is closed.
type slowStore struct {
	core.Store
	loads   atomic.Int32
	started chan struct{} // gets one value per load
	release chan struct{}
	err     error
}

func (s *slowStore) LoadSnapshot(ctx context.Context, project string) (*core.Snapshot, error) {
	s.loads.Add(1)
	s.started <- struct{}{}
	<-s.release
	if s.err != nil {
		return nil, s.err
	}
	return &core.Snapshot{Project: project, LastChangeID: 1}, nil
}

func TestMemoryFirstLoadsAreShared(t *testing.T) {
	for _, fail := range []bool{false, true} {
		st := &slowStore{started: make(chan struct{}, 100), release: make(chan struct{})}
		if fail {
			st.err = errors.New("database down")
		}
		m := registry.New(st, time.Hour, slog.New(slog.DiscardHandler))
		type result struct {
			snap *core.Snapshot
			err  error
		}
		results := make(chan result, 50)
		var wg sync.WaitGroup
		for range 50 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				snap, err := m.Snapshot("demo")
				results <- result{snap, err}
			}()
		}
		<-st.started
		time.Sleep(100 * time.Millisecond) // the other 49 callers arrive while the first load runs
		close(st.release)
		wg.Wait()
		close(results)
		if n := st.loads.Load(); n != 1 {
			t.Fatalf("fail=%t: 50 first Snapshot calls ran %d loads, want 1", fail, n)
		}
		var first *core.Snapshot
		for r := range results {
			switch {
			case fail && r.err == nil:
				t.Fatal("a caller did not get the shared load's error")
			case !fail && (r.err != nil || r.snap == nil):
				t.Fatalf("a caller got %+v %v", r.snap, r.err)
			case !fail && first != nil && r.snap != first:
				t.Fatal("callers got different snapshots")
			}
			first = r.snap
		}
		if fail {
			// A failed first load is not kept: the next call loads again.
			st.err = nil
			if snap, err := m.Snapshot("demo"); err != nil || snap == nil || st.loads.Load() != 2 {
				t.Fatalf("after a failed first load: %+v %v, %d loads", snap, err, st.loads.Load())
			}
		}
	}
}

// The key check reads keys from memory. Until a poll has loaded every project the registry cannot say a key
// does not exist, so known is false and the caller asks the store; after that its answer is final.
func TestMemoryKeyIndex(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	st := testdb.Store(t)
	for _, p := range []string{"demo", "other"} {
		admin := core.APIKey{ID: core.NewID(), Project: p, Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_" + p}
		if _, err := st.CreateProject(ctx, p, admin, "hash-"+p, false); err != nil {
			t.Fatal(err)
		}
	}
	m := registry.New(st, time.Hour, slog.New(slog.DiscardHandler))
	if _, found, known := m.Key("hash-demo"); found || known {
		t.Fatalf("before any load: found %v, known %v", found, known)
	}
	if _, err := m.Snapshot("demo"); err != nil {
		t.Fatal(err)
	}
	if k, found, known := m.Key("hash-demo"); !found || !known || k.Project != "demo" || k.Role != core.RoleAdmin {
		t.Fatalf("a loaded project's key: %+v found %v known %v", k, found, known)
	}
	// "other" is not loaded yet: its key is not found, and that answer is not final.
	if _, found, known := m.Key("hash-other"); found || known {
		t.Fatalf("a key of a project not loaded: found %v, known %v", found, known)
	}

	done := make(chan struct{})
	go func() { defer close(done); m.Run(ctx) }() // polls at once, then not again for an hour
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, _, known := m.Key("no-such-hash"); known {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the first poll did not make the key index final within 5 seconds")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, found, _ := m.Key("hash-other"); !found {
		t.Fatal("the poll did not load the other project's key")
	}

	// A key made and revoked on this process is seen at once, through Refresh.
	audit := core.Audit{Reason: "test", Actor: "admin", ActorKind: "key"}
	k := core.APIKey{ID: core.NewID(), Project: "demo", Name: "ci", Role: core.RoleCall, Prefix: "bobr_ciprefx"}
	if _, err := st.CreateKey(ctx, k, "ci-hash", audit); err != nil {
		t.Fatal(err)
	}
	if _, found, known := m.Key("ci-hash"); found || !known {
		t.Fatalf("before Refresh: found %v, known %v", found, known)
	}
	if err := m.Refresh(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	if got, found, _ := m.Key("ci-hash"); !found || got.ID != k.ID {
		t.Fatalf("after Refresh: %+v found %v", got, found)
	}
	if _, _, err := st.RevokeKey(ctx, "demo", k.ID, audit); err != nil {
		t.Fatal(err)
	}
	if err := m.Refresh(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	if _, found, known := m.Key("ci-hash"); found || !known {
		t.Fatalf("a revoked key: found %v, known %v", found, known)
	}
	if _, found, _ := m.Key("hash-other"); !found {
		t.Fatal("reloading one project dropped another project's key")
	}
	cancel()
	<-done
}

// warnings is a slog handler that keeps the message of every warning.
type warnings struct {
	mu   sync.Mutex
	msgs []string
}

func (w *warnings) Enabled(context.Context, slog.Level) bool { return true }
func (w *warnings) WithAttrs([]slog.Attr) slog.Handler       { return w }
func (w *warnings) WithGroup(string) slog.Handler            { return w }
func (w *warnings) Handle(_ context.Context, r slog.Record) error {
	if r.Level == slog.LevelWarn {
		w.mu.Lock()
		w.msgs = append(w.msgs, r.Message)
		w.mu.Unlock()
	}
	return nil
}

func (w *warnings) count(msg string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := 0
	for _, m := range w.msgs {
		if m == msg {
			n++
		}
	}
	return n
}

// A stored object that does not decode is left out of the snapshot, and the registry warns once each time the
// list of such objects changes, not on every load.
func TestMemoryWarnsOnceAboutSkippedObjects(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	admin := core.APIKey{ID: core.NewID(), Project: "demo", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_test"}
	if _, err := st.CreateProject(ctx, "demo", admin, "hash", false); err != nil {
		t.Fatal(err)
	}
	putOperation(t, st, "support.reply")
	putOperation(t, st, "support.summary")
	const msg = "registry: objects skipped because they do not decode"
	w := &warnings{}
	m := registry.New(st, time.Hour, slog.New(w))
	if _, err := m.Snapshot("demo"); err != nil || w.count(msg) != 0 {
		t.Fatalf("a clean load: %v, %d warnings", err, w.count(msg))
	}

	corrupt := func(name string) {
		t.Helper()
		if _, err := st.Pool().Exec(ctx, `UPDATE registry_objects SET spec = spec || '{"region":"eu"}'
			WHERE project = 'demo' AND kind = 'operation' AND name = $1`, name); err != nil {
			t.Fatal(err)
		}
	}
	corrupt("support.reply")
	for range 2 {
		if err := m.Refresh(ctx, "demo"); err != nil {
			t.Fatalf("a refresh with an object that does not decode: %v", err)
		}
	}
	snap, err := m.Snapshot("demo")
	if err != nil || len(snap.Skipped) != 1 || snap.Operations["support.summary"].Type != core.TypeChat {
		t.Fatalf("snapshot: %+v %v", snap, err)
	}
	if n := w.count(msg); n != 1 {
		t.Fatalf("%d warnings after two loads with the same object skipped, want 1", n)
	}
	corrupt("support.summary")
	if err := m.Refresh(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	if n := w.count(msg); n != 2 {
		t.Fatalf("%d warnings after a second object was skipped, want 2", n)
	}
	if snap, err := m.Snapshot("demo"); err != nil || !slices.Equal(snap.SkippedNames[core.KindOperation], []string{"support.reply", "support.summary"}) {
		t.Fatalf("skipped names: %+v %v", snap.SkippedNames, err)
	}

	// Once every object decodes again, nothing more is warned.
	if _, err := st.Pool().Exec(ctx, `UPDATE registry_objects SET spec = spec - 'region' WHERE project = 'demo'`); err != nil {
		t.Fatal(err)
	}
	if err := m.Refresh(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	if snap, err := m.Snapshot("demo"); err != nil || len(snap.Skipped) != 0 || len(snap.SkippedNames) != 0 {
		t.Fatalf("snapshot after the fix: %+v %v", snap, err)
	}
	if n := w.count(msg); n != 2 {
		t.Fatalf("%d warnings after every object decodes again, want still 2", n)
	}
}

// flakyStore holds one project, demo, at change 1. A load fails while err is set. A load that starts while hold
// is set sends on started, then waits for hold to close; it reads err when it starts.
type flakyStore struct {
	core.Store
	mu      sync.Mutex
	err     error
	hold    chan struct{}
	started chan struct{}
}

func (s *flakyStore) set(err error, hold chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.err, s.hold = err, hold
}

func (s *flakyStore) ListProjects(context.Context) ([]string, error) { return []string{"demo"}, nil }

func (s *flakyStore) LastChangeID(context.Context, string) (int64, error) { return 1, nil }

func (s *flakyStore) LoadSnapshot(ctx context.Context, project string) (*core.Snapshot, error) {
	s.mu.Lock()
	err, hold := s.err, s.hold
	s.mu.Unlock()
	if hold != nil {
		s.started <- struct{}{}
		<-hold
	}
	if err != nil {
		return nil, err
	}
	return &core.Snapshot{Project: project, LastChangeID: 1}, nil
}

// TestMemoryStale: a failed load makes a held project stale; only a load that started after it clears the mark,
// and the poll keeps loading a stale project even when its change id has not moved.
func TestMemoryStale(t *testing.T) {
	st := &flakyStore{started: make(chan struct{}, 1)}
	m := registry.New(st, 20*time.Millisecond, slog.New(slog.DiscardHandler))
	down := errors.New("database down")

	st.set(down, nil)
	if _, err := m.Snapshot("demo"); err == nil || m.Stale("demo") {
		t.Fatalf("a failed first load: err %v, stale %v; want an error and nothing stale (nothing is held)", err, m.Stale("demo"))
	}
	st.set(nil, nil)
	if _, err := m.Snapshot("demo"); err != nil || m.Stale("demo") {
		t.Fatalf("first load: err %v, stale %v", err, m.Stale("demo"))
	}

	st.set(down, nil)
	if err := m.Refresh(context.Background(), "demo"); err == nil || !m.Stale("demo") {
		t.Fatalf("a failed reload: err %v, stale %v; want stale", err, m.Stale("demo"))
	}
	st.set(nil, nil)
	if err := m.Refresh(context.Background(), "demo"); err != nil || m.Stale("demo") {
		t.Fatalf("a reload after it: err %v, stale %v; want not stale", err, m.Stale("demo"))
	}

	// A load that started before the failed one may have read the database before the write: it clears nothing.
	hold := make(chan struct{})
	st.set(nil, hold)
	early := make(chan error)
	go func() { early <- m.Refresh(context.Background(), "demo") }()
	<-st.started
	st.set(down, nil)
	if err := m.Refresh(context.Background(), "demo"); err == nil || !m.Stale("demo") {
		t.Fatalf("a failed reload: err %v, stale %v; want stale", err, m.Stale("demo"))
	}
	st.set(nil, nil)
	close(hold)
	if err := <-early; err != nil || !m.Stale("demo") {
		t.Fatalf("a load that started before the failed one: err %v, stale %v; want still stale", err, m.Stale("demo"))
	}

	// The held snapshot is at the store's change id, so only the stale mark makes the poll load it again.
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		m.Run(ctx)
	}()
	defer func() {
		cancel()
		<-done
	}()
	for deadline := time.Now().Add(2 * time.Second); m.Stale("demo"); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the poll did not clear the stale mark within 2 seconds")
		}
	}
}

// heldLoad is a store whose LoadSnapshot returns snap, and, while hold is set, signals started and waits for release
// first: a load that read the database before a revoke and finishes after it.
type heldLoad struct {
	core.Store
	snap    *core.Snapshot
	hold    atomic.Bool
	started chan struct{}
	release chan struct{}
}

func (s *heldLoad) LoadSnapshot(ctx context.Context, project string) (*core.Snapshot, error) {
	if s.hold.Load() {
		s.started <- struct{}{}
		<-s.release
	}
	return s.snap, nil
}

// Forget drops a key from memory for good: a load that read the key before its revoke cannot bring it back.
func TestMemoryForget(t *testing.T) {
	k := core.APIKey{ID: "k1", Project: "demo", Name: "agent", Role: core.RoleRead}
	other := core.APIKey{ID: "k2", Project: "demo", Name: "other", Role: core.RoleRead}
	st := &heldLoad{snap: &core.Snapshot{Project: "demo", LastChangeID: 1,
		Keys: map[string]core.APIKey{"hash-agent": k, "hash-other": other}},
		started: make(chan struct{}), release: make(chan struct{})}
	m := registry.New(st, time.Hour, slog.New(slog.DiscardHandler))
	if _, err := m.Snapshot("demo"); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := m.Key("hash-agent"); !found {
		t.Fatal("the loaded key is not held")
	}

	st.hold.Store(true)
	done := make(chan error)
	go func() { done <- m.Refresh(context.Background(), "demo") }()
	<-st.started // the load has read the key as live
	m.Forget("hash-agent")
	if _, found, _ := m.Key("hash-agent"); found {
		t.Fatal("Forget left the key in memory")
	}
	close(st.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, found, _ := m.Key("hash-agent"); found {
		t.Fatal("a load that read the key before Forget brought it back")
	}
	if _, found, _ := m.Key("hash-other"); !found {
		t.Fatal("Forget dropped another key")
	}
	m.Forget("hash-agent") // again: nothing changes
	m.Forget("no-such-hash")
	if _, found, _ := m.Key("hash-other"); !found {
		t.Fatal("Forget of a key not held dropped another key")
	}
}

// ForgetTenantKeys drops a tenant key from memory for good and puts the key that replaced it in its place: the held
// snapshot no longer has the key, and no snapshot a caller already holds, or the store answered, is written. A load
// that read the database before the revoke cannot bring the key back, and one that read it before a replace lands
// with the new key in the old one's slot, never with the tenant keyless (which would move an exclusive tenant's
// calls to the operator's key) and never with a slot that names no key. A replacement of a replacement reaches such
// a load too, a replacement revoked since is never put back, and a report that changes nothing copies nothing.
func TestMemoryForgetTenantKeys(t *testing.T) {
	key := func(id, tenant string) core.TenantKey {
		return core.TenantKey{ID: id, Project: "demo", Tenant: tenant, Vendor: "fake-a", Sealed: []byte("sealed-" + id)}
	}
	acme1, acme2, acme3 := key("tk_acme1", "acme"), key("tk_acme2", "acme"), key("tk_acme3", "acme")
	beta1, beta2, gamma1 := key("tk_beta1", "beta"), key("tk_beta2", "beta"), key("tk_gamma1", "gamma")
	loaded := &core.Snapshot{Project: "demo", LastChangeID: 1,
		TenantKeys:   map[string]core.TenantKey{acme1.ID: acme1, beta1.ID: beta1, gamma1.ID: gamma1},
		TenantKeyIDs: map[string]string{"acme\x00fake-a": acme1.ID, "beta\x00fake-a": beta1.ID, "gamma\x00fake-a": gamma1.ID}}
	st := &heldLoad{snap: loaded, started: make(chan struct{}), release: make(chan struct{})}
	m := registry.New(st, time.Hour, slog.New(slog.DiscardHandler))
	before, err := m.Snapshot("demo")
	if err != nil {
		t.Fatal(err)
	}
	held := func() *core.Snapshot {
		t.Helper()
		snap, err := m.Snapshot("demo")
		if err != nil {
			t.Fatal(err)
		}
		return snap
	}
	want := func(snap *core.Snapshot, when string, keys ...core.TenantKey) {
		t.Helper()
		ids := map[string]string{}
		for _, k := range keys {
			ids[k.Tenant+"\x00"+k.Vendor] = k.ID
			if got, ok := snap.TenantKeys[k.ID]; !ok || string(got.Sealed) != "sealed-"+k.ID {
				t.Fatalf("%s: key %s is not held with its sealed value: %v", when, k.ID, slices.Sorted(maps.Keys(snap.TenantKeys)))
			}
		}
		if len(snap.TenantKeys) != len(keys) || !maps.Equal(snap.TenantKeyIDs, ids) {
			t.Fatalf("%s: keys %v, ids %q; want %q", when, slices.Sorted(maps.Keys(snap.TenantKeys)), snap.TenantKeyIDs, ids)
		}
	}

	st.hold.Store(true)
	done := make(chan error)
	go func() { done <- m.Refresh(context.Background(), "demo") }()
	<-st.started // the load has read every key as live, before the revoke and the replace
	st.hold.Store(false)

	// acme's key was replaced by acme2 and gamma's revoked; the replacement of a key the snapshot does not hold
	// (tk_beta0), for beta, whose key is live, is not taken.
	stray := key("tk_beta9", "beta")
	got := m.ForgetTenantKeys(before, map[string]*core.TenantKey{acme1.ID: &acme2, gamma1.ID: nil, "tk_beta0": &stray})
	want(got, "the answer", acme2, beta1)
	want(held(), "the held snapshot", acme2, beta1)
	if got.LastChangeID != 1 {
		t.Fatalf("the copy's change id %d; want the held one's, 1", got.LastChangeID)
	}
	if !m.HoldsTenantKey("demo", acme2.ID) || m.HoldsTenantKey("demo", acme1.ID) || m.HoldsTenantKey("demo", gamma1.ID) ||
		m.HoldsTenantKey("nope", beta1.ID) {
		t.Fatal("HoldsTenantKey does not answer from the held snapshot")
	}
	if len(before.TenantKeys) != 3 || len(loaded.TenantKeys) != 3 || before.TenantKeyIDs["acme\x00fake-a"] != acme1.ID {
		t.Fatal("ForgetTenantKeys wrote into a snapshot it was handed")
	}

	// The same report again, as every call that waited on one lookup makes it, and a key the snapshot does not
	// hold, answer the held snapshot itself: nothing is copied.
	now := held()
	if m.ForgetTenantKeys(before, map[string]*core.TenantKey{acme1.ID: &acme2}) != now ||
		m.ForgetTenantKeys(now, map[string]*core.TenantKey{"tk_nobody": nil}) != now || held() != now {
		t.Fatal("a report that changes nothing copied the held snapshot")
	}

	// The load that read the database before the replace lands now: acme's slot has the new key, not the old one,
	// and gamma's revoke holds.
	close(st.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	want(held(), "after a load that read the database before the replace", acme2, beta1)
	if len(loaded.TenantKeys) != 3 {
		t.Fatal("the load wrote into the store's snapshot")
	}

	// acme2 is replaced by acme3 in turn: a load that read the database before both replaces gets acme3.
	want(m.ForgetTenantKeys(held(), map[string]*core.TenantKey{acme2.ID: &acme3}), "after the second replace", acme3, beta1)
	if err := m.Refresh(context.Background(), "demo"); err != nil {
		t.Fatal(err)
	}
	want(held(), "after a load that read the database before both replaces", acme3, beta1)

	// acme3 is revoked with nothing in its place: no load brings back any of acme's keys.
	want(m.ForgetTenantKeys(held(), map[string]*core.TenantKey{acme3.ID: nil}), "after acme3's revoke", beta1)
	if err := m.Refresh(context.Background(), "demo"); err != nil {
		t.Fatal(err)
	}
	want(held(), "after a load that read the database before every revoke", beta1)

	// beta's key is replaced by beta2, which is then revoked on another process: a load that read the database after
	// that has no key for beta, and the registry does not put beta2 back.
	want(m.ForgetTenantKeys(held(), map[string]*core.TenantKey{beta1.ID: &beta2}), "after beta's replace", beta2)
	st.snap = &core.Snapshot{Project: "demo", LastChangeID: 2, TenantKeys: map[string]core.TenantKey{}, TenantKeyIDs: map[string]string{}}
	if err := m.Refresh(context.Background(), "demo"); err != nil {
		t.Fatal(err)
	}
	want(held(), "after a load that read beta2 revoked")

	// A caller's snapshot of a project the registry does not hold is copied, and nothing is held.
	other := &core.Snapshot{Project: "other",
		TenantKeys:   map[string]core.TenantKey{"tk_x": {ID: "tk_x", Project: "other", Tenant: "t", Vendor: "v"}},
		TenantKeyIDs: map[string]string{"t\x00v": "tk_x"}}
	if got := m.ForgetTenantKeys(other, map[string]*core.TenantKey{"tk_x": nil}); len(got.TenantKeys) != 0 || len(got.TenantKeyIDs) != 0 || len(other.TenantKeys) != 1 {
		t.Fatalf("a project not held: %+v; the caller's %+v", got, other)
	}
	if m.HoldsTenantKey("other", "tk_x") {
		t.Fatal("a project not held holds a tenant key")
	}
}
