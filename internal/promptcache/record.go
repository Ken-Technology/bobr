// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptcache

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
)

const (
	defaultQueueSize  = 10000
	defaultBatchSize  = 500
	defaultFlushEvery = time.Second
	writeTimeout      = 5 * time.Second  // one PutFingerprints call
	deleteTimeout     = 10 * time.Second // one project's DeleteFingerprintsBefore
	warnEvery         = time.Minute
)

// RecorderConfig is what NewRecorder needs.
type RecorderConfig struct {
	Store interface {
		ListProjects(ctx context.Context) ([]string, error)
		PutFingerprints(ctx context.Context, fps []core.Fingerprint) error
		DeleteFingerprintsBefore(ctx context.Context, project string, before time.Time) (int64, error)
	}
	Registry interface {
		Snapshot(project string) (*core.Snapshot, error)
	}
	Fingerprint Fingerprinter // recomputes a fingerprint when a plan changed the request
	Clock       core.Clock
	Log         *slog.Logger
	QueueSize   int           // 0 means 10000
	BatchSize   int           // 0 means 500
	FlushEvery  time.Duration // 0 means 1 s
}

// FingerprintRecorder is the record step: it queues fingerprints and one goroutine writes them.
// A fingerprint that does not fit the queue, or whose batch fails to write, is dropped and counted;
// the writer logs one warning a minute with the counts, never one line per call.
type FingerprintRecorder struct {
	cfg    RecorderConfig
	queue  chan core.Fingerprint
	stop   chan struct{} // closed by Close: drain and return
	done   chan struct{} // closed when the writer returned
	ctx    context.Context
	cancel context.CancelFunc // ends a write in flight when Close's ctx ends

	closed      atomic.Bool
	closeOnce   sync.Once
	dropped     atomic.Int64
	writeErrors atomic.Int64
	lastWarn    time.Time // the writer's own
}

var _ Recorder = (*FingerprintRecorder)(nil)

// NewRecorder builds the record step and starts its writer.
func NewRecorder(cfg RecorderConfig) *FingerprintRecorder {
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.DiscardHandler)
	}
	if cfg.Clock == nil {
		cfg.Clock = fpSystemClock{}
	}
	if cfg.QueueSize <= 0 {
		cfg.QueueSize = defaultQueueSize
	}
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = defaultBatchSize
	}
	if cfg.FlushEvery <= 0 {
		cfg.FlushEvery = defaultFlushEvery
	}
	ctx, cancel := context.WithCancel(context.Background())
	r := &FingerprintRecorder{cfg: cfg, queue: make(chan core.Fingerprint, cfg.QueueSize),
		stop: make(chan struct{}), done: make(chan struct{}), ctx: ctx, cancel: cancel}
	go r.run()
	return r
}

// Record queues the fingerprint of a call that reached a vendor, and never blocks: when the queue is full
// it drops it and counts it. Nothing is recorded for an operation whose cache policy says predict: false.
//
// When a plan was applied (planID not 0), the apply step may have added cache hints and a prompt-cache key,
// so the fingerprint is computed again from the request as sent: the marks come out the same (hints are not
// in the bytes), the breakpoints and the affinity are now what was sent, and the first StartedAt and Parts
// are kept (the component hashes leave out hints and the key, so they cannot have changed).
// A key the session pin (sessionpin.CacheKeys, from X-Bobr-Session) adds inside the adapter is set after this
// step sees the request, so it is not in Affinity.
func (r *FingerprintRecorder) Record(in core.PlanInput, fp *core.Fingerprint, req *core.Request, planID int64, last core.Attempt) {
	if fp == nil || req == nil || in.Resolved == nil || !in.Resolved.Settings.Cache.PredictOn() || last.Target.Vendor == "" {
		return
	}
	if planID != 0 && r.cfg.Fingerprint != nil {
		var again *core.Fingerprint
		if k, ok := r.cfg.Fingerprint.(*KeyedFingerprinter); ok {
			again, _ = k.shape(in, req) // Parts is kept from fp: computing it again would decode the request again
		} else {
			again = r.cfg.Fingerprint.Fingerprint(context.Background(), in, req)
		}
		if again == nil {
			return
		}
		again.StartedAt, again.Parts = fp.StartedAt, fp.Parts
		fp = again
	}
	if r.closed.Load() {
		r.dropped.Add(1)
		return
	}
	select {
	case r.queue <- *fp:
	default:
		r.dropped.Add(1)
	}
}

// Close stops taking fingerprints and writes what is queued until ctx ends; what is left then is dropped.
func (r *FingerprintRecorder) Close(ctx context.Context) {
	r.closeOnce.Do(func() {
		r.closed.Store(true)
		close(r.stop)
	})
	select {
	case <-r.done:
	case <-ctx.Done():
		r.cancel()
		<-r.done
	}
	r.cancel()
}

// run is the writer: it writes a batch when it holds BatchSize fingerprints or FlushEvery passed.
func (r *FingerprintRecorder) run() {
	defer close(r.done)
	batch := make([]core.Fingerprint, 0, r.cfg.BatchSize)
	tick := time.NewTicker(r.cfg.FlushEvery)
	defer tick.Stop()
	for {
		select {
		case fp := <-r.queue:
			if batch = append(batch, fp); len(batch) >= r.cfg.BatchSize {
				batch = r.flush(batch)
			}
		case <-tick.C:
			batch = r.flush(batch)
		case <-r.stop:
			r.drain(batch)
			return
		}
	}
}

// flush writes the batch, logs the warning when one is due, and returns the batch emptied.
func (r *FingerprintRecorder) flush(batch []core.Fingerprint) []core.Fingerprint {
	r.write(batch)
	r.warn(false)
	return batch[:0]
}

// write stores one batch. A batch that fails is dropped, not retried: prediction has those calls fewer.
func (r *FingerprintRecorder) write(batch []core.Fingerprint) {
	if len(batch) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(r.ctx, writeTimeout)
	defer cancel()
	if err := r.cfg.Store.PutFingerprints(ctx, batch); err != nil {
		r.writeErrors.Add(int64(len(batch)))
	}
}

// drain writes what is queued, batch by batch, until the queue is empty or Close's ctx ended; what is left
// then is counted as dropped. It ends with the warning of what was lost, whenever the last one was.
func (r *FingerprintRecorder) drain(batch []core.Fingerprint) {
	for {
	fill:
		for len(batch) < r.cfg.BatchSize {
			select {
			case fp := <-r.queue:
				batch = append(batch, fp)
			default:
				break fill
			}
		}
		if len(batch) == 0 {
			break
		}
		if r.ctx.Err() != nil {
			r.dropped.Add(int64(len(batch)))
		} else {
			r.write(batch)
		}
		batch = batch[:0]
	}
	r.warn(true)
}

// warn logs the counts of fingerprints dropped and not written, then zeroes them: at most once a minute,
// except at Close. It names no call, tenant or text.
func (r *FingerprintRecorder) warn(closing bool) {
	now := r.cfg.Clock.Now()
	if !closing && !r.lastWarn.IsZero() && now.Sub(r.lastWarn) < warnEvery {
		return
	}
	if r.dropped.Load() == 0 && r.writeErrors.Load() == 0 {
		return
	}
	d, e := r.dropped.Swap(0), r.writeErrors.Swap(0)
	r.lastWarn = now
	r.cfg.Log.Warn("prompt cache fingerprints", "dropped", d, "write_errors", e)
}

// Job is "cache.prefixes": every 24 hours, in one process at a time, it deletes each project's
// fingerprints older than its cache_fingerprint_days.
func (r *FingerprintRecorder) Job() api.Job {
	return api.Job{Name: "cache.prefixes", Every: 24 * time.Hour,
		Run: func(ctx context.Context, _ *api.API) error { return r.deleteOld(ctx) }}
}

// deleteOld is one round of the job. One project's error does not stop the others; the round returns them joined.
func (r *FingerprintRecorder) deleteOld(ctx context.Context) error {
	projects, err := r.cfg.Store.ListProjects(ctx)
	if err != nil {
		return fmt.Errorf("cache.prefixes: list projects: %w", err)
	}
	now := r.cfg.Clock.Now()
	var errs []error
	for _, project := range projects {
		if err := ctx.Err(); err != nil {
			errs = append(errs, err)
			break
		}
		days := core.DefaultCacheFingerprintDays
		if r.cfg.Registry != nil {
			if snap, err := r.cfg.Registry.Snapshot(project); err == nil && snap != nil {
				days = snap.Settings.CacheLimits().FingerprintDays
			}
		}
		pctx, cancel := context.WithTimeout(ctx, deleteTimeout)
		n, err := r.cfg.Store.DeleteFingerprintsBefore(pctx, project, now.Add(-time.Duration(days)*24*time.Hour))
		cancel()
		if n > 0 { // a round cut short still reports the rows it deleted
			r.cfg.Log.Info("prompt cache fingerprints deleted", "project", project, "rows", n)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("cache.prefixes: project %s: %w", project, err))
		}
	}
	return errors.Join(errs...)
}

// fpSystemClock is the wall clock, for a config with no Clock.
type fpSystemClock struct{}

func (fpSystemClock) Now() time.Time { return time.Now() }
