// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package inbox is the inbox: one list of what needs a person's decision, and of what bobr did on its own.
// Stored items (what the catalog detected upstream) come from the store. Derived items are computed on read, one
// collector per kind, from the tables that already hold their cause, and stored only once a person dismisses one
// (a frozen copy, so it stays hidden while its key lasts). Enrichers add what is costly to compute, like the
// impact, to the items of one page.
//
// This package may import internal/core, internal/registry, internal/modelcat, internal/alerts,
// internal/eval/evalgate and internal/pricing. It must never import internal/api (which builds the service),
// internal/eval or internal/budget (both import internal/api).
package inbox

import (
	"context"
	"log/slog"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/modelcat"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// Deps is what the collectors, enrichers and actions read.
type Deps struct {
	Store    core.Store
	Registry *registry.Memory
	Catalog  *modelcat.Service // nil: the kinds that need the catalog answer none
	Prober   core.Prober       // what a release's run probes with; nil: no probe can pass
	Clock    core.Clock        // nil: the wall clock
	Log      *slog.Logger      // nil: slog.Default()
}

// Collector lists one kind's derived items of a project, as of now. An item's Kind may be left empty: the
// service fills in the kind the collector is registered for.
type Collector func(ctx context.Context, project string, now time.Time) ([]core.InboxItem, error)

// Enricher adds to the items of one page, in place. It never removes an item and never fails: what it cannot
// compute it leaves empty.
type Enricher func(ctx context.Context, project string, items []core.InboxItem)

var (
	collectorBuilders = map[string]func(d Deps) Collector{}
	enricherBuilders  = map[string]func(d Deps) Enricher{}
)

// addCollector registers kind's collector. Each kind's file calls it from init.
func addCollector(kind string, build func(d Deps) Collector) { collectorBuilders[kind] = build }

// addEnricher registers an enricher. Each enricher's file calls it from init; they run in name order.
func addEnricher(name string, build func(d Deps) Enricher) { enricherBuilders[name] = build }

// cacheTTL is how long a project's derived items are kept before the collectors run again.
const cacheTTL = 20 * time.Second

type derivedSet struct {
	at          time.Time
	items       []core.InboxItem
	unavailable []string
	unrouted    reviewLeft // what the review queue keeps (reviewUnrouted)
}

// Service lists the inbox and moves its items.
type Service struct {
	d         Deps
	enrichers []Enricher

	mu         sync.Mutex
	collectors map[string]Collector
	cache      map[string]derivedSet // by project; read-only once stored
	forgets    uint64                // Forget and Register calls: a read that overlapped one keeps nothing
	// unrouted counts what the review queue keeps: its unmatched ids no route sends and its held prices no model uses
	// (reviewUnrouted); nil once Register replaced the catalog_review collector.
	unrouted func(ctx context.Context, project string) (reviewLeft, error)
}

type wallClock struct{}

func (wallClock) Now() time.Time { return time.Now() }

// New builds the service: one collector per registered kind, and the enrichers in name order. It reads nothing.
func New(d Deps) *Service {
	if d.Clock == nil {
		d.Clock = wallClock{}
	}
	if d.Log == nil {
		d.Log = slog.Default()
	}
	s := &Service{d: d, collectors: map[string]Collector{}, cache: map[string]derivedSet{}, unrouted: reviewUnrouted(d)}
	for kind, build := range collectorBuilders {
		s.collectors[kind] = build(d)
	}
	names := make([]string, 0, len(enricherBuilders))
	for name := range enricherBuilders {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		s.enrichers = append(s.enrichers, enricherBuilders[name](d))
	}
	return s
}

// Register sets kind's collector in place of the one registered from init, and forgets every project's derived
// items. Tests use it to plant items. A planted catalog_review collector leaves nothing in the review queue: the
// count of unrouted ids is 0 from then on.
func (s *Service) Register(kind string, c Collector) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.collectors[kind] = c
	if kind == core.InboxCatalogReview {
		s.unrouted = nil
	}
	clear(s.cache)
	s.forgets++
}

// Forget drops the project's derived items, so the next read runs the collectors again.
func (s *Service) Forget(project string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.cache, project)
	s.forgets++
}

// derived answers the project's derived items and the kinds whose collector failed (collect).
func (s *Service) derived(ctx context.Context, project string) ([]core.InboxItem, []string) {
	set := s.collect(ctx, project)
	return set.items, set.unavailable
}

// collect answers the project's derived items, the kinds whose collector failed and the count of unrouted review
// ids, from the cache when it is younger than cacheTTL, so the count and the items are read together. A derived
// item's UpdatedAt is its CreatedAt. The answer is shared with other readers: change a copy of an item, never the
// slice. A count that cannot be read is 0 (its reads are the catalog_review collector's, which then fails too).
func (s *Service) collect(ctx context.Context, project string) derivedSet {
	now := s.d.Clock.Now()
	s.mu.Lock()
	if c, ok := s.cache[project]; ok && now.Sub(c.at) < cacheTTL {
		s.mu.Unlock()
		return c
	}
	kinds := make([]string, 0, len(s.collectors))
	for kind := range s.collectors {
		kinds = append(kinds, kind)
	}
	sort.Strings(kinds)
	run := make([]Collector, len(kinds))
	for i, kind := range kinds {
		run[i] = s.collectors[kind]
	}
	count := s.unrouted
	forgets := s.forgets
	s.mu.Unlock()

	items, unavailable := []core.InboxItem{}, []string{}
	for i, kind := range kinds {
		got, err := run[i](ctx, project, now)
		if err != nil {
			s.d.Log.Warn("inbox: a kind's items could not be read", "project", project, "kind", kind, "err", err)
			unavailable = append(unavailable, kind)
			continue
		}
		for _, it := range got {
			if it.Kind == "" {
				it.Kind = kind
			}
			it.UpdatedAt = it.CreatedAt
			items = append(items, it)
		}
	}
	set := derivedSet{at: now, items: items, unavailable: unavailable}
	if count != nil {
		left, err := count(ctx, project)
		if err != nil {
			s.d.Log.Warn("inbox: the review queue's unrouted ids and prices could not be counted", "project", project, "err", err)
		}
		set.unrouted = left
	}
	// A cancelled read keeps nothing: its collectors may have stopped part way. Nor does a read that a Forget or a
	// Register overlapped: it may hold what an action just changed, and Forget promises the next read runs again.
	s.mu.Lock()
	if ctx.Err() == nil && s.forgets == forgets {
		for p, c := range s.cache { // drop the projects nobody read lately, so the cache holds only live ones
			if now.Sub(c.at) >= cacheTTL {
				delete(s.cache, p)
			}
		}
		s.cache[project] = set
	}
	s.mu.Unlock()
	return set
}

// present fills what every answered item carries: its group, open for an empty state, empty lists for nil ones,
// and the actions its state leaves. An applied or auto_applied item keeps review_switch when it listed it, and
// offers undo exactly when it has change ids to undo; a dismissed or undone item offers none.
func present(it core.InboxItem) core.InboxItem {
	it.Group = core.InboxGroupOf(it.Kind)
	if it.State == "" {
		it.State = core.InboxOpen
	}
	if it.Touches == nil {
		it.Touches = []core.InboxRef{}
	}
	switch it.State {
	case core.InboxApplied, core.InboxAutoApplied:
		acts := []string{}
		if slices.Contains(it.Actions, core.InboxActReviewSwitch) {
			acts = append(acts, core.InboxActReviewSwitch)
		}
		if len(it.ChangeIDs) > 0 {
			acts = append(acts, core.InboxActUndo)
		}
		it.Actions = acts
	case core.InboxDismissed, core.InboxUndone:
		it.Actions = []string{}
	}
	if it.Actions == nil {
		it.Actions = []string{}
	}
	return it
}

// Get answers one item of the project, in any state: the stored row when its key has one, else the derived item.
func (s *Service) Get(ctx context.Context, project, id string) (core.InboxItem, error) {
	rows, err := s.d.Store.ListInboxItems(ctx, core.InboxQuery{Project: project, Keys: []string{id}})
	if err != nil {
		return core.InboxItem{}, err
	}
	if len(rows) == 1 {
		return present(rows[0]), nil
	}
	items, _ := s.derived(ctx, project)
	for _, it := range items {
		if it.ID == id {
			return present(it), nil
		}
	}
	return core.InboxItem{}, core.Errorf(core.ErrNotFound, "no inbox item %q", id)
}
