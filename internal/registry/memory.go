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
		gone: map[string]struct{}{}, first: map[string]*firstLoad{}, stale: map[string]int64{}}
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
