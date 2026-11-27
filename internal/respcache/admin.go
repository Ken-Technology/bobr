// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package respcache

import (
	"cmp"
	"context"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
)

// DefaultStatsWindow is how far back stats look when the request gives no since.
const DefaultStatsWindow = 7 * 24 * time.Hour

// sweepEvery is how often the job cache.sweep runs.
const sweepEvery = time.Minute

// cacheStatuses are the six cache statuses every row of the stats shows, 0 when there are none.
var cacheStatuses = []core.CacheStatus{core.CacheOff, core.CacheHit, core.CacheMiss, core.CachePartial, core.CacheBypass, core.CacheRefresh}

// Admin serves the response cache's stats and purge: a core.CacheAdmin.
type Admin struct {
	store core.ResponseCacheStore
	clock core.Clock
	cache *Cache // this process's cache, whose write-behind buffer a purge clears; nil for none
}

var _ core.CacheAdmin = (*Admin)(nil)

// NewAdmin builds the service on the store, the clock and this process's cache (nil for none).
func NewAdmin(st core.ResponseCacheStore, clock core.Clock, cache *Cache) *Admin {
	return &Admin{store: st, clock: clock, cache: cache}
}

// Stats counts each operation's calls in the window from the ledger, and its entries and bytes now from the
// cache. With no until the window ends now, and with no since it starts DefaultStatsWindow before its end.
// Rows are sorted by saved USD, highest first, then by name; a named operation always has its row.
func (a *Admin) Stats(ctx context.Context, in core.CacheStatsInput) (*core.CacheStats, error) {
	until, since := in.Until, in.Since
	if until.IsZero() {
		until = a.clock.Now()
	}
	if since.IsZero() {
		since = until.Add(-DefaultStatsWindow)
	}
	switch {
	case in.Operation != "" && !core.ValidName(in.Operation):
		return nil, core.Errorf(core.ErrInvalid, "operation %q is not an operation name", in.Operation)
	case !until.After(since):
		return nil, core.Errorf(core.ErrInvalid, "until must be after since")
	}
	calls, err := a.store.CacheCallStats(ctx, in.Project, in.Operation, since, until)
	if err != nil {
		return nil, err
	}
	entries, err := a.store.CacheEntryStats(ctx, in.Project, in.Operation)
	if err != nil {
		return nil, err
	}

	byOp := map[string]*core.CacheOperationStats{}
	row := func(op string) *core.CacheOperationStats {
		r := byOp[op]
		if r == nil {
			r = &core.CacheOperationStats{Operation: op, Statuses: map[string]int64{}, BypassReasons: map[string]int64{}}
			for _, s := range cacheStatuses {
				r.Statuses[string(s)] = 0
			}
			byOp[op] = r
		}
		return r
	}
	if in.Operation != "" {
		row(in.Operation)
	}
	for _, c := range calls {
		r := row(c.Operation)
		r.Calls += c.Calls
		r.Statuses[c.Status] += c.Calls
		switch core.CacheStatus(c.Status) {
		case core.CacheBypass:
			r.BypassReasons[c.Reason] += c.Calls
		case core.CacheHit:
			r.SavedUSD += c.SavedUSD
			r.SavedMS += c.SavedMS
		}
	}
	for _, e := range entries {
		r := row(e.Operation)
		r.Entries += e.Entries
		r.Bytes += e.Bytes
	}

	out := &core.CacheStats{Since: since.UTC(), Until: until.UTC(), Operations: make([]core.CacheOperationStats, 0, len(byOp))}
	for _, op := range slices.Sorted(maps.Keys(byOp)) {
		r := byOp[op]
		hits := r.Statuses[string(core.CacheHit)]
		if looked := hits + r.Statuses[string(core.CacheMiss)] + r.Statuses[string(core.CacheRefresh)]; looked > 0 {
			r.HitRate = float64(hits) / float64(looked)
		}
		out.Operations = append(out.Operations, *r)
	}
	slices.SortStableFunc(out.Operations, func(x, y core.CacheOperationStats) int {
		return cmp.Or(cmp.Compare(y.SavedUSD, x.SavedUSD), cmp.Compare(x.Operation, y.Operation))
	})
	return out, nil
}

// Purge deletes the entries the filter selects, or with DryRun counts them. The filter must hold exactly one
// of an operation name, a tenant and all; anything else is ErrInvalid and reaches no store. A purge also drops
// the answers it selects from this process's write-behind buffer, so none is served or written after it.
func (a *Admin) Purge(ctx context.Context, in core.CachePurgeInput) (*core.CachePurgeResult, error) {
	f := in.Filter
	set := 0
	for _, on := range []bool{f.Operation != "", f.Tenant != "", f.All} {
		if on {
			set++
		}
	}
	switch {
	case set != 1:
		return nil, core.Errorf(core.ErrInvalid, "a purge takes exactly one of operation, tenant or all")
	case f.Operation != "" && !core.ValidName(f.Operation):
		return nil, core.Errorf(core.ErrInvalid, "operation %q is not an operation name", f.Operation)
	}
	var deleted int64
	var ch *core.Change
	del := func() (err error) {
		deleted, ch, err = a.store.PurgeCacheEntries(ctx, in.Project, f, in.DryRun, in.Audit)
		return err
	}
	var err error
	if a.cache != nil && !in.DryRun {
		err = a.cache.purge(in.Project, f, del)
	} else {
		err = del()
	}
	if err != nil {
		return nil, err
	}
	res := &core.CachePurgeResult{Deleted: deleted}
	if ch != nil && !in.DryRun {
		res.ChangeID = ch.ID
	}
	return res, nil
}

// Sweep deletes expired entries, then evicts the least recently used down to 90% of each project
// over its cap. One project's failure is logged and skipped; a failed expiry delete ends it with the error.
// The cap is the project's cache_max_bytes, the default when its snapshot cannot be read. A nil log discards.
func Sweep(ctx context.Context, st core.ResponseCacheStore,
	reg interface {
		Snapshot(project string) (*core.Snapshot, error)
	}, now time.Time, log *slog.Logger) (expired, evicted int64, err error) {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	defer func() {
		if expired > 0 || evicted > 0 {
			log.Info("response cache swept", "expired", expired, "evicted", evicted)
		}
	}()
	if expired, err = st.DeleteExpiredCacheEntries(ctx, now); err != nil {
		return expired, 0, err
	}
	held, err := st.CacheBytesByProject(ctx)
	if err != nil {
		return expired, 0, err
	}
	for _, project := range slices.Sorted(maps.Keys(held)) {
		if err := ctx.Err(); err != nil {
			return expired, evicted, err
		}
		limit := core.DefaultCacheMaxBytes
		if reg != nil {
			if snap, err := reg.Snapshot(project); err == nil && snap != nil {
				limit = snap.Settings.CacheLimits().MaxBytes
			}
		}
		if held[project] <= limit {
			continue
		}
		n, err := st.EvictCacheEntries(ctx, project, ninetyPercent(limit))
		if err != nil {
			log.Warn("response cache: eviction failed", "project", project, "error", err)
			continue
		}
		evicted += n
	}
	return expired, evicted, nil
}

// ninetyPercent is 90% of n, rounded down, without the overflow n*9 would risk.
func ninetyPercent(n int64) int64 { return n/10*9 + n%10*9/10 }

// SweepJob is the job "cache.sweep": every minute, in one process at a time, it runs Sweep over a.Parts().
func SweepJob() api.Job {
	return api.Job{Name: "cache.sweep", Every: sweepEvery, Run: func(ctx context.Context, a *api.API) error {
		p := a.Parts()
		_, _, err := Sweep(ctx, p.Store, p.Registry, p.Clock.Now(), p.Log)
		return err
	}}
}
