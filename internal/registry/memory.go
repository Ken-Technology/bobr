// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package registry holds each project's registry snapshot in memory.
package registry

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Memory holds one snapshot per project. It loads a project the first time it
// is asked for it, and Run reloads every project whose last change id moved,
// so a change any process makes is served within a few poll intervals.
type Memory struct {
	st    core.Store
	every time.Duration
	log   *slog.Logger

	mu    sync.RWMutex
	snaps map[string]*core.Snapshot
	first map[string]*firstLoad // the first load of each project not held yet, while it runs
}

// firstLoad is one first load of a project, which every caller that asks at the same time waits for.
type firstLoad struct {
	done chan struct{} // closed when snap and err are set
	snap *core.Snapshot
	err  error
}

var _ core.Registry = (*Memory)(nil)

// New returns a registry on st that Run polls every interval.
func New(st core.Store, every time.Duration, log *slog.Logger) *Memory {
	return &Memory{st: st, every: every, log: log, snaps: map[string]*core.Snapshot{}, first: map[string]*firstLoad{}}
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

// Refresh reloads one project now.
func (m *Memory) Refresh(ctx context.Context, project string) error {
	_, err := m.load(ctx, project)
	return err
}

// Run polls every interval until ctx is done.
func (m *Memory) Run(ctx context.Context) {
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
	for _, p := range projects {
		last, err := m.st.LastChangeID(pctx, p)
		if err != nil {
			if ctx.Err() == nil {
				m.log.Warn("registry: last change id", "project", p, "err", err)
			}
			continue
		}
		if snap := m.held(p); snap != nil && snap.LastChangeID == last {
			continue
		}
		if _, err := m.load(pctx, p); err != nil && ctx.Err() == nil {
			m.log.Warn("registry: reload failed; serving the snapshot held", "project", p, "err", err)
		}
	}
}

func (m *Memory) held(project string) *core.Snapshot {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.snaps[project]
}

// load reads the project's snapshot and holds it, unless the one held is newer.
// It returns the snapshot held afterwards.
func (m *Memory) load(ctx context.Context, project string) (*core.Snapshot, error) {
	snap, err := m.st.LoadSnapshot(ctx, project)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if cur := m.snaps[project]; cur != nil && cur.LastChangeID > snap.LastChangeID {
		return cur, nil
	}
	m.snaps[project] = snap
	return snap, nil
}
