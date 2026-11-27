// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otel

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/analytics"
	"github.com/Ken-Technology/bobr/internal/core"
	tracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/trace/v1"
)

// Replay rebuilds calls from stored rows and sends their spans to one exporter again: after a trace backend
// was down, or to fill a new one. It sends on its own, not through the live queue: the live queue drops when
// it is full, and a replay is meant to fill gaps, not make new ones.

const (
	replayMaxWindow = 31 * 24 * time.Hour
	replayPerSecond = 1000
	replayBatch     = 512 // spans per POST, as the live path batches
	replayPage      = 500 // rows per ListCalls page, its largest
)

// groupKey is one call as the live path reported it: the rows of one call id and one lane.
type groupKey struct{ callID, lane string }

// replayEnd rebuilds the CallEnd the live path saw for one group: rows of one call id and one lane in
// attempt order, or one batch row. Resolved is nil, so the spans leave out bobr.overhead_ms.
func replayEnd(project string, rows []core.CallRow) core.CallEnd {
	rows = slices.Clone(rows)
	slices.SortStableFunc(rows, func(a, b core.CallRow) int { return cmp.Compare(a.Attempt, b.Attempt) })
	first, last := rows[0], rows[len(rows)-1]
	trace := first.TraceID
	if trace == "" {
		trace = strings.ReplaceAll(first.CallID, "-", "")
	}
	end := core.CallEnd{
		CallID: first.CallID, Project: project,
		Trace:     core.TraceContext{TraceID: trace, ParentID: first.ParentSpanID, Sampled: true},
		StartedAt: first.StartedAt, EndedAt: first.StartedAt,
		Rows: rows,
	}
	for _, r := range rows {
		if e := r.StartedAt.Add(time.Duration(r.LatencyMS) * time.Millisecond); e.After(end.EndedAt) {
			end.EndedAt = e
		}
	}
	if last.Stream && last.TTFTMS > 0 {
		end.FirstChunkAt = last.StartedAt.Add(time.Duration(last.TTFTMS) * time.Millisecond)
	}
	return end
}

// replayable reports whether bobr itself wrote the row: ingested and imported rows are never exported.
func replayable(source string) bool {
	switch source {
	case core.SourceGateway, core.SourcePlayground, core.SourceEval:
		return true
	}
	return false
}

// replay is Replay. A dry run counts the window and returns the counts. A run that sends is checked, then
// started in the background (replayStart), and returns at once with the window and no counts.
func (e *Exporter) replay(ctx context.Context, project string, in core.ReplayInput) (core.ReplayResult, error) {
	if in.DryRun {
		return e.replayPaced(ctx, project, in, newReplayPacer())
	}
	p, err := e.replayCheck(project, in)
	if err != nil {
		return p.res, err
	}
	return e.replayStart(project, p)
}

// replayPaced checks a replay and runs it to the end with its pacer given, so a test can count the waits of a run.
func (e *Exporter) replayPaced(ctx context.Context, project string, in core.ReplayInput, pace *pacer) (core.ReplayResult, error) {
	p, err := e.replayCheck(project, in)
	if err != nil {
		return p.res, err
	}
	return e.replayRun(ctx, project, p, pace)
}

// replayPlan is a checked replay: its result so far, the exporter it sends to and the filter's terms.
type replayPlan struct {
	in    core.ReplayInput
	res   core.ReplayResult
	t     target
	snap  *core.Snapshot
	where []core.Filter
}

// replayCheck checks the window, the exporter and the filter. The filter is the call list's grammar.
func (e *Exporter) replayCheck(project string, in core.ReplayInput) (replayPlan, error) {
	until := in.Until
	if until.IsZero() {
		until = e.d.Clock.Now()
	}
	p := replayPlan{in: in, res: core.ReplayResult{Exporter: in.Exporter, Since: in.Since, Until: until, DryRun: in.DryRun}}
	switch {
	case in.Since.IsZero():
		return p, core.Errorf(core.ErrInvalid, "since is required")
	case !in.Since.Before(until):
		return p, core.Errorf(core.ErrInvalid, "since must be before until")
	case until.Sub(in.Since) > replayMaxWindow:
		return p, core.Errorf(core.ErrInvalid, "a replay covers at most 31 days; this window is %.1f days", until.Sub(in.Since).Hours()/24)
	case in.Exporter == "":
		return p, core.Errorf(core.ErrInvalid, "exporter is required")
	}
	ts, snap, err := e.targets(project, true)
	if err != nil {
		return p, err
	}
	i := slices.IndexFunc(ts, func(t target) bool { return t.Name == in.Exporter })
	if i < 0 {
		return p, core.Errorf(core.ErrNotFound, "exporter %q does not exist", in.Exporter)
	}
	p.t, p.snap = ts[i], snap
	switch {
	case p.t.Spec.Disabled:
		return p, core.Errorf(core.ErrInvalid, "exporter %q is disabled; enable it with bobr otel exporter set first", p.t.Name)
	case p.t.HeadersErr != nil:
		return p, core.Errorf(core.ErrInvalid, "exporter %q: %v", p.t.Name, p.t.HeadersErr)
	}
	if p.where, err = analytics.ParseWhere(in.Where); err != nil {
		return p, err
	}
	return p, nil
}

// replayStart runs a checked replay that sends in the background and returns at once. The run goes on under
// the exporter's own lifetime, not the request's: Drain cancels it and waits for it. One replay sends to an
// exporter of a project at a time; another is refused while it runs.
func (e *Exporter) replayStart(project string, p replayPlan) (core.ReplayResult, error) {
	q, k := e.q, laneKey{Project: project, Exporter: p.t.Name}
	q.mu.Lock()
	switch {
	case q.closed:
		q.mu.Unlock()
		return p.res, core.Errorf(core.ErrConflict, "bobr is stopping; replay again once it is back")
	case q.replays[k]:
		q.mu.Unlock()
		return p.res, core.Errorf(core.ErrConflict, "a replay to exporter %q is already running; wait for it to finish", k.Exporter)
	}
	if q.replays == nil {
		q.replays = map[laneKey]bool{}
	}
	q.replays[k] = true
	q.wg.Add(1) // before Drain's Wait: Drain sets closed under q.mu first
	q.mu.Unlock()
	go func() {
		defer q.wg.Done()
		defer func() {
			q.mu.Lock()
			delete(q.replays, k)
			q.mu.Unlock()
		}()
		res, err := e.replayRun(q.ctx, project, p, newReplayPacer())
		if err != nil {
			e.d.Log.Warn("otel replay stopped", "project", project, "exporter", k.Exporter, "err", err)
			return
		}
		e.d.Log.Info("otel replay finished", "project", project, "exporter", k.Exporter, "calls", res.Calls, "spans", res.Spans)
	}()
	return p.res, nil
}

// replayRun rebuilds every call of a checked replay's window that has a row matching its filter, and sends the
// call's spans to the exporter, or counts them on a dry run. It returns when the window is done or ctx ends.
//
// It pages through the window newest first and handles each (call id, lane) group at the first of its rows
// the listing reaches. A batch row is a call of its own. Any other row reads its whole group, which is built
// when the group's first attempt started in the window, and is remembered in seen until the listing has gone
// past that first attempt, so no row of the group builds it twice.
func (e *Exporter) replayRun(ctx context.Context, project string, p replayPlan, pace *pacer) (core.ReplayResult, error) {
	in, res, t, snap, until := p.in, p.res, p.t, p.snap, p.res.Until
	var pending []*tracepb.Span
	var failed int64
	send := func(batch []*tracepb.Span) {
		if len(batch) == 0 {
			return
		}
		bctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		status, _, err := e.export(bctx, t.Spec, t.Headers, e.batchFor(project, t.Spec, batch))
		cancel()
		if err != nil {
			e.d.Log.Warn("otel replay batch failed", "project", project, "exporter", t.Name, "status", status,
				"spans", len(batch), "err", err)
			failed += int64(len(batch))
		}
	}
	// one builds one call's spans and sends them, or counts them on a dry run.
	one := func(rows []core.CallRow) error {
		spans := e.prepare(ctx, project, t.Spec, replayEnd(project, rows), snap)
		if len(spans) == 0 {
			return nil // the exporter does not keep the call
		}
		if !in.DryRun {
			if err := pace.take(ctx); err != nil {
				return err
			}
		}
		res.Calls++
		res.Spans += int64(len(spans))
		if in.DryRun {
			return nil
		}
		// Every batch but the last holds exactly replayBatch spans, as the live path cuts them.
		pending = append(pending, spans...)
		for len(pending) >= replayBatch {
			send(pending[:replayBatch])
			pending = pending[replayBatch:]
		}
		return nil
	}

	seen := map[groupKey]time.Time{} // each group read so far -> its first attempt's start
	cursor := ""
	for {
		page, next, err := e.d.Store.ListCalls(ctx, project, core.CallFilter{Since: in.Since, Until: until, Where: p.where,
			Limit: replayPage, Cursor: cursor})
		if err != nil {
			if ctx.Err() != nil {
				return res, ctx.Err()
			}
			return res, err
		}
		for _, row := range page {
			if err := ctx.Err(); err != nil {
				return res, err
			}
			if !replayable(row.Source) {
				continue
			}
			if row.Lane == core.LaneBatch {
				if err := one([]core.CallRow{row}); err != nil {
					return res, err
				}
				continue
			}
			// The listing has gone past these groups' first rows: none of their rows can come again.
			for k, first := range seen {
				if first.After(row.StartedAt) {
					delete(seen, k)
				}
			}
			k := groupKey{row.CallID, cmp.Or(row.Lane, core.LaneSync)}
			if _, ok := seen[k]; ok {
				continue
			}
			rows, err := e.replayGroup(ctx, project, k)
			if err != nil {
				return res, err
			}
			// The group read takes every source: a row an app posted under a gateway call's id must not join
			// the export, nor set its trace id, parent or first start.
			rows = slices.DeleteFunc(rows, func(r core.CallRow) bool { return !replayable(r.Source) })
			if len(rows) == 0 {
				rows = []core.CallRow{row}
			}
			first := rows[0].StartedAt
			for _, r := range rows {
				if r.StartedAt.Before(first) {
					first = r.StartedAt
				}
			}
			seen[k] = first
			if first.Before(in.Since) || !first.Before(until) {
				continue
			}
			if err := one(rows); err != nil {
				return res, err
			}
		}
		if next == "" {
			break
		}
		cursor = next
	}
	send(pending)
	if failed > 0 {
		e.d.Log.Warn("otel replay: some batches failed", "project", project, "exporter", t.Name, "spans", failed)
	}
	return res, nil
}

// replayGroup reads every row of one call id and one lane, whenever it started.
func (e *Exporter) replayGroup(ctx context.Context, project string, k groupKey) ([]core.CallRow, error) {
	var out []core.CallRow
	cursor := ""
	for {
		page, next, err := e.d.Store.ListCalls(ctx, project, core.CallFilter{CallID: k.callID, Lane: k.lane, Limit: replayPage, Cursor: cursor})
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, err
		}
		out = append(out, page...)
		if next == "" {
			return out, nil
		}
		cursor = next
	}
}

// pacer lets at most perSecond takes through in each second: after every perSecond takes it waits
// until a second has passed since the first of them.
type pacer struct {
	perSecond int
	now       func() time.Time
	sleep     func(ctx context.Context, d time.Duration) error // returns ctx.Err() when ctx ends first
	start     time.Time
	n         int
}

func (p *pacer) take(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if p.n == 0 {
		p.start = p.now()
	}
	p.n++
	if p.n < p.perSecond {
		return nil
	}
	p.n = 0
	if d := p.start.Add(time.Second).Sub(p.now()); d > 0 {
		return p.sleep(ctx, d)
	}
	return nil
}

// newReplayPacer is the pacer of a replay: replayPerSecond calls a second.
func newReplayPacer() *pacer {
	return &pacer{perSecond: replayPerSecond, now: time.Now, sleep: replaySleep}
}

// replaySleep waits d, or until ctx ends.
func replaySleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
