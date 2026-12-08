// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package registry holds each project's registry snapshot in memory.
package registry

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Memory holds one snapshot per project. It loads a project the first time it
// is asked for it, and Run reloads every project whose last change id moved,
// so a change any process makes is served within a few poll intervals.
//
// It also holds every live API key, indexed by the key's SHA-256, so the key
// check refuses a key it does not hold with no query once every project is
// loaded, and still serves a key it holds while the database does not answer.
type Memory struct {
	st    core.Store
	every time.Duration
	log   *slog.Logger

	mu    sync.RWMutex
	snaps map[string]*core.Snapshot
	keys  map[string]core.APIKey // the keys of every held snapshot, by SHA-256; rebuilt on each load
	gone  map[string]struct{}    // the SHA-256 of each key Forget dropped, which keys never holds again
	ready bool                   // a poll has loaded every project, so keys holds every live key
	first map[string]*firstLoad  // the first load of each project not held yet, while it runs
	loads int64                  // numbers each load as it starts
	stale map[string]int64       // each held project whose load failed, with the number of the latest such load

	// goneTenantKeys holds the id of each tenant key ForgetTenantKeys dropped, which no held snapshot holds again,
	// with the live key that replaced it, Sealed included, or nil when nothing did. No replacement it holds is a key
	// it holds as gone: see forgetTenantKey.
	goneTenantKeys map[string]*core.TenantKey
}

// firstLoad is one first load of a project, which every caller that asks at the same time waits for.
type firstLoad struct {
	done chan struct{} // closed when snap and err are set
	snap *core.Snapshot
	err  error
}

// New returns a registry on st that Run polls every interval.
func New(st core.Store, every time.Duration, log *slog.Logger) *Memory {
	return &Memory{st: st, every: every, log: log, snaps: map[string]*core.Snapshot{}, keys: map[string]core.APIKey{},
		gone: map[string]struct{}{}, goneTenantKeys: map[string]*core.TenantKey{}, first: map[string]*firstLoad{}, stale: map[string]int64{}}
}

// Snapshot returns the held snapshot, loading the project first if it is not held yet (with a 5-second timeout).
// Callers that ask for a project not held at the same moment share one load.
// An unknown project is core.ErrNotFound. The returned snapshot is shared: never modify it.
func (m *Memory) Snapshot(project string) (*core.Snapshot, error) {
	if snap := m.held(project); snap != nil {
		return snap, nil
	}
	m.mu.Lock()
	if snap := m.snaps[project]; snap != nil {
		m.mu.Unlock()
		return snap, nil
	}
	f, running := m.first[project]
	if !running {
		f = &firstLoad{done: make(chan struct{})}
		m.first[project] = f
	}
	m.mu.Unlock()
	if running {
		<-f.done
		return f.snap, f.err
	}

	defer func() {
		m.mu.Lock()
		delete(m.first, project)
		m.mu.Unlock()
		close(f.done)
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	f.snap, f.err = m.load(ctx, project)
	return f.snap, f.err
}

// Key returns the live key with this SHA-256 (lowercase hex) from memory. known
// says whether the answer is final: it is false until a poll has loaded every
// project, and the caller must then ask the store, because the key may belong
// to a project not loaded yet. A key written by another process is found, and
// a revoked one forgotten, within the poll interval; the process that made the
// write calls Refresh and sees it at once. Memory can therefore still hold a key
// another process revoked: the key check (api.authenticate) asks the store about
// every key found here, calls Forget when the store says it is not live, and
// trusts this answer alone when the store does not answer.
func (m *Memory) Key(sha256Hex string) (key core.APIKey, found, known bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	key, found = m.keys[sha256Hex]
	return key, found, found || m.ready
}

// Forget drops the key with this SHA-256 from memory for good: Key never finds
// it again, not even after a load that read the key before it was revoked. The
// key check calls it when the database says a key memory holds is not live, so
// a process that has seen a revoke keeps refusing the key while the database is
// down, before its poll has reloaded the project. A revoked key never comes
// back, so the set it keeps only grows by keys revoked while this process held
// them.
func (m *Memory) Forget(sha256Hex string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.gone[sha256Hex] = struct{}{}
	delete(m.keys, sha256Hex)
}

// ForgetTenantKeys drops the tenant keys gone names from the project's held snapshot for good, and returns the
// snapshot held afterwards. gone maps each key id to the live key that replaced it (a replace's new key, Sealed
// included), or nil when nothing replaced it. No snapshot this process holds has a gone key again, not even one a
// load that read the database before the revoke brings in. The call path calls it when the database says a key a
// call would run on is no longer live (api's tenant key check), and so do a revoke and a replace this process
// answers: from then on this process never sends on that key, not even while the database is down.
//
// Each slot (a tenant and a vendor) that names a gone key names the key that replaced it instead, or goes when
// nothing replaced it, as a reload after the revoke leaves it. A load that read the database before a replace and
// lands after this process learned of it gets the same: the registry puts the new key it was told of in the old
// one's place (see load), so such a load never drops a live new key, and a tenant that has a key never looks
// keyless. A slot that names another key keeps it: the snapshot has a key there as new as the replacement, or newer.
//
// When the snapshot holds none of these keys, it answers that snapshot itself. Otherwise the held snapshot is never
// written: the one put in its place is a copy with its own TenantKeys and TenantKeyIDs, and the same LastChangeID,
// so the next poll still reloads the project. Tenant key ids are never reused, so the set of gone ids only grows by
// keys revoked while this process held them.
//
// snap is the caller's snapshot of the project: the one ForgetTenantKeys answers from when the registry holds none.
func (m *Memory) ForgetTenantKeys(snap *core.Snapshot, gone map[string]*core.TenantKey) *core.Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, held := m.snaps[snap.Project]
	if !held {
		cur = snap
	}
	// A held snapshot holds no key found gone before this call (load and ForgetTenantKeys drop them before they hold
	// it), so only the keys gone names can be in it. When none is, the calls that waited on one lookup, which all
	// report the same keys, copy nothing.
	holds := !held
	for id, next := range gone {
		m.forgetTenantKey(id, next)
		_, in := cur.TenantKeys[id]
		holds = holds || in
	}
	if !holds {
		return cur
	}
	cp := m.withoutGoneTenantKeys(cur)
	if held {
		m.snaps[snap.Project] = cp
	}
	return cp
}

// forgetTenantKey records that the tenant key id is gone, replaced by next, or by nothing when next is nil. It keeps
// no replacement that is itself gone: a next already gone stands for its own replacement, and each key that id
// replaced takes next as its replacement, so a load that read the database before both replaces gets the newest
// key. It keeps a copy of next, never the caller's. Its caller holds m.mu.
func (m *Memory) forgetTenantKey(id string, next *core.TenantKey) {
	if next != nil {
		if r, gone := m.goneTenantKeys[next.ID]; gone {
			next = r
		} else {
			k := *next
			next = &k
		}
	}
	if r, gone := m.goneTenantKeys[id]; gone && (r == nil) == (next == nil) && (r == nil || r.ID == next.ID) {
		return // known already: every call that waited on one lookup reports the same key
	}
	for g, r := range m.goneTenantKeys {
		if r != nil && r.ID == id {
			m.goneTenantKeys[g] = next
		}
	}
	m.goneTenantKeys[id] = next
}

// withoutGoneTenantKeys answers snap without the keys goneTenantKeys holds: each slot that names one names its
// replacement instead, with the replacement's key, or goes when nothing replaced it. When snap holds no gone key, it
// answers snap itself; otherwise a copy with its own TenantKeys and TenantKeyIDs. It never writes into snap. Its
// caller holds m.mu.
func (m *Memory) withoutGoneTenantKeys(snap *core.Snapshot) *core.Snapshot {
	if !m.holdsGoneTenantKey(snap) {
		return snap
	}
	cp := *snap
	cp.TenantKeys = make(map[string]core.TenantKey, len(snap.TenantKeys))
	for id, k := range snap.TenantKeys {
		if _, gone := m.goneTenantKeys[id]; !gone {
			cp.TenantKeys[id] = k
		}
	}
	cp.TenantKeyIDs = make(map[string]string, len(snap.TenantKeyIDs))
	for slot, id := range snap.TenantKeyIDs {
		next, gone := m.goneTenantKeys[id]
		switch {
		case !gone:
			cp.TenantKeyIDs[slot] = id
		case next != nil:
			cp.TenantKeyIDs[slot], cp.TenantKeys[next.ID] = next.ID, *next
		}
	}
	return &cp
}

// holdsGoneTenantKey reports whether snap holds a key goneTenantKeys holds, or a slot that names one. Its caller
// holds m.mu.
func (m *Memory) holdsGoneTenantKey(snap *core.Snapshot) bool {
	if len(m.goneTenantKeys) == 0 {
		return false
	}
	for id := range snap.TenantKeys {
		if _, gone := m.goneTenantKeys[id]; gone {
			return true
		}
	}
	for _, id := range snap.TenantKeyIDs {
		if _, gone := m.goneTenantKeys[id]; gone {
			return true
		}
	}
	return false
}

// HoldsTenantKey reports whether the project's held snapshot holds the live tenant key id. A call already running
// asks it before each attempt on a tenant key: a key this process has learned is revoked since the call resolved
// (its own revoke, a tenant key check, or a poll) is no longer held, and the attempt is not sent on it.
func (m *Memory) HoldsTenantKey(project, id string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	snap := m.snaps[project]
	if snap == nil {
		return false
	}
	_, ok := snap.TenantKeys[id]
	return ok
}

// Refresh reloads one project now. When the load fails, the project is stale until a load succeeds.
func (m *Memory) Refresh(ctx context.Context, project string) error {
	_, err := m.load(ctx, project)
	return err
}

// Stale reports whether the held snapshot of the project may miss a change: a load of it failed (Refresh after
// a write, or a poll that saw its change id move), and no load that started after that one has succeeded. The
// exporter sends no text for a stale project, since the change it may miss can make an operation sensitive.
func (m *Memory) Stale(project string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, stale := m.stale[project]
	return stale
}

// Run polls at once, then every interval, until ctx is done.
func (m *Memory) Run(ctx context.Context) {
	m.poll(ctx)
	t := time.NewTicker(m.every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			m.poll(ctx)
		}
	}
}

// poll reloads each project whose last change id differs from its held snapshot.
// The whole poll has 10 seconds, so a database that does not answer cannot stall it.
// ctx being done means bobr is stopping, and nothing is logged then.
func (m *Memory) poll(ctx context.Context) {
	pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	projects, err := m.st.ListProjects(pctx)
	if err != nil {
		if ctx.Err() == nil {
			m.log.Warn("registry: list projects", "err", err)
		}
		return
	}
	all := true
	for _, p := range projects {
		last, err := m.st.LastChangeID(pctx, p)
		if err != nil {
			if ctx.Err() == nil {
				m.log.Warn("registry: last change id", "project", p, "err", err)
			}
			all = all && m.held(p) != nil
			continue
		}
		if snap := m.held(p); snap != nil && snap.LastChangeID == last && !m.Stale(p) {
			continue
		}
		if _, err := m.load(pctx, p); err != nil {
			if ctx.Err() == nil {
				m.log.Warn("registry: reload failed; serving the snapshot held", "project", p, "err", err)
			}
			all = all && m.held(p) != nil
		}
	}
	if all {
		m.mu.Lock()
		m.ready = true
		m.mu.Unlock()
	}
}

func (m *Memory) held(project string) *core.Snapshot {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.snaps[project]
}

// load reads the project's snapshot and holds it, unless the one held is newer.
// It returns the snapshot held afterwards. It logs one warning each time the
// objects the snapshot skips (they do not decode) differ from the held one's,
// and one info line when none is skipped any more.
//
// A load that fails marks a held project stale. Only a load that started after
// the latest failed one clears the mark: one that started before it may have
// read the database before the write the failed load was to pick up.
func (m *Memory) load(ctx context.Context, project string) (*core.Snapshot, error) {
	m.mu.Lock()
	m.loads++
	n := m.loads
	m.mu.Unlock()
	snap, err := m.st.LoadSnapshot(ctx, project)
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		if m.snaps[project] != nil {
			m.stale[project] = max(m.stale[project], n)
		}
		return nil, err
	}
	if failed, ok := m.stale[project]; ok && failed < n {
		delete(m.stale, project)
	}
	cur := m.snaps[project]
	if cur != nil && cur.LastChangeID > snap.LastChangeID {
		return cur, nil
	}
	// A load that read a tenant key before a revoke or a replace ForgetTenantKeys saw: the key goes, and a replaced
	// key's slot gets the new key, so the load drops neither the revoke nor the live new key.
	snap = m.withoutGoneTenantKeys(snap)
	var held []string
	if cur != nil {
		held = cur.Skipped
	}
	switch {
	case slices.Equal(held, snap.Skipped):
	case len(snap.Skipped) > 0:
		m.log.Warn("registry: objects skipped because they do not decode", "project", project, "skipped", snap.Skipped)
	default:
		m.log.Info("registry: every object decodes again", "project", project)
	}
	m.snaps[project] = snap
	// A new map each time: readers hold the lock only for one lookup.
	keys := make(map[string]core.APIKey, len(m.keys)+len(snap.Keys))
	for hash, k := range m.keys {
		if k.Project != project {
			keys[hash] = k
		}
	}
	for hash, k := range snap.Keys {
		if _, gone := m.gone[hash]; !gone { // a load that read the key before the revoke Forget saw
			keys[hash] = k
		}
	}
	m.keys = keys
	return snap, nil
}
