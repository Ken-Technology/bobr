// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptcache

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
)

// sourceWarnEvery is the least time between two warnings about a failed reload.
const sourceWarnEvery = time.Minute

// sourceLoadTimeout bounds one reload of the job.
const sourceLoadTimeout = 5 * time.Second

// sourceKey names an operation variant of a project.
type sourceKey struct{ project, operation, variant string }

// sourceStore is the one store method the plan source reads.
type sourceStore interface {
	ActiveCachePlans(ctx context.Context) ([]core.CachePlanRecord, error)
}

// PlanCache holds every active plan in memory: the plan source of the chain. A call reads it without
// touching the database; its job reloads it every minute.
type PlanCache struct {
	store sourceStore
	log   *slog.Logger

	loadMu   sync.Mutex // held for a whole Load, so the reload that starts last finishes last
	mu       sync.RWMutex
	plans    map[sourceKey]core.CachePlanRecord
	loadedAt time.Time
	warnedAt time.Time // the last warning about a failed reload, under mu
}

var _ PlanSource = (*PlanCache)(nil)

// NewPlanCache builds an empty cache; its job loads it.
func NewPlanCache(st interface {
	ActiveCachePlans(ctx context.Context) ([]core.CachePlanRecord, error)
}, log *slog.Logger) *PlanCache {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &PlanCache{store: st, log: log, plans: map[sourceKey]core.CachePlanRecord{}}
}

// Plan is the active plan of an operation variant. Variants match exactly.
func (c *PlanCache) Plan(project, operation, variant string) (core.CachePlanRecord, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	rec, ok := c.plans[sourceKey{project, operation, variant}]
	return rec, ok
}

// Load replaces the plans with the store's active plans. On an error it keeps the plans it had, warns at
// most once a minute and returns the error. Loads run one at a time: an older read never replaces a newer one.
func (c *PlanCache) Load(ctx context.Context) error {
	c.loadMu.Lock()
	defer c.loadMu.Unlock()
	recs, err := c.store.ActiveCachePlans(ctx)
	if err != nil {
		c.mu.Lock()
		warn := time.Since(c.warnedAt) >= sourceWarnEvery
		if warn {
			c.warnedAt = time.Now()
		}
		c.mu.Unlock()
		if warn {
			c.log.Warn("cache plans", "error", err)
		}
		return err
	}
	plans := make(map[sourceKey]core.CachePlanRecord, len(recs))
	for _, r := range recs {
		plans[sourceKey{r.Project, r.Operation, r.Variant}] = r
	}
	c.mu.Lock()
	c.plans, c.loadedAt = plans, time.Now()
	c.mu.Unlock()
	return nil
}

// Job is the PerProcess job "cache.plan_source": every minute, Load with a 5-second context. Every process
// keeps its own copy of the plans, so every process runs it.
func (c *PlanCache) Job() api.Job {
	return api.Job{
		Name:       "cache.plan_source",
		Every:      time.Minute,
		PerProcess: true,
		Run: func(ctx context.Context, _ *api.API) error {
			ctx, cancel := context.WithTimeout(ctx, sourceLoadTimeout)
			defer cancel()
			return c.Load(ctx)
		},
	}
}
