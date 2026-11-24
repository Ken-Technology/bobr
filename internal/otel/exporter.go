// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otel

import (
	"context"
	"slices"
	"sync/atomic"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	tracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/trace/v1"
)

// The live queue: one per process, no retries. Task 05 replaces this file.

// queueSize is how many calls wait to be exported per process; a call that finds it full is dropped and counted.
const queueSize = 10000

// batchSpans is the most spans one POST carries.
const batchSpans = 512

type queue struct {
	e       *Exporter
	ch      chan core.CallEnd
	dropped atomic.Int64 // calls dropped because the queue was full
}

func newQueue(e *Exporter) *queue {
	return &queue{e: e, ch: make(chan core.CallEnd, queueSize)}
}

// CallEnded queues the call for export and returns at once. It skips a call with no rows, one whose first row's
// source is not gateway, playground or eval, and one whose project has no enabled exporter (a snapshot read
// from memory). A full queue drops the call and counts it.
func (e *Exporter) CallEnded(end core.CallEnd) {
	if len(end.Rows) == 0 || end.Project == "" {
		return
	}
	switch end.Rows[0].Source {
	case core.SourceGateway, core.SourcePlayground, core.SourceEval:
	default:
		return
	}
	if !e.hasExporter(end.Project) {
		return
	}
	end.Rows = slices.Clone(end.Rows)
	select {
	case e.q.ch <- end:
	default:
		e.q.dropped.Add(1)
	}
}

// hasExporter reports whether the project has an enabled exporter.
func (e *Exporter) hasExporter(project string) bool {
	snap, err := e.d.Snapshots.Snapshot(project)
	if err != nil || snap.Settings.Observability == nil {
		return false
	}
	for _, spec := range snap.Settings.Observability.Exporters {
		if !spec.Disabled {
			return true
		}
	}
	return false
}

// Flush exports every call queued when it starts: for each, prepare per enabled exporter of its project, then
// POST each exporter's spans in batches of at most batchSpans, each with 10 seconds. A failed batch is logged at
// Warn with the project, the exporter and the error (never the endpoint) and dropped. It returns ctx.Err() only.
func (e *Exporter) Flush(ctx context.Context) error {
	type key struct{ project, exporter string }
	type pending struct {
		t     target
		spans []*tracepb.Span
	}
	type project struct {
		targets []target
		snap    *core.Snapshot
	}
	var order []key
	groups := map[key]*pending{}
	projects := map[string]project{}
take:
	for n := len(e.q.ch); n > 0; n-- {
		var end core.CallEnd
		select {
		case end = <-e.q.ch:
		default:
			break take // another Flush took the rest
		}
		p, seen := projects[end.Project]
		if !seen {
			ts, snap, err := e.targets(end.Project, false)
			if err != nil {
				e.d.Log.Warn("otel: cannot read the project's exporters; its calls are dropped", "project", end.Project, "error", err)
			}
			for _, t := range ts {
				if t.HeadersErr != nil {
					e.d.Log.Warn("otel: the exporter's headers secret is not usable; its spans are dropped",
						"project", end.Project, "exporter", t.Name, "error", t.HeadersErr)
				}
			}
			p = project{targets: ts, snap: snap}
			projects[end.Project] = p
		}
		for _, t := range p.targets {
			if t.HeadersErr != nil {
				continue
			}
			spans := e.prepare(ctx, end.Project, t.Spec, end, p.snap)
			if len(spans) == 0 {
				continue
			}
			k := key{end.Project, t.Name}
			g := groups[k]
			if g == nil {
				g = &pending{t: t}
				groups[k] = g
				order = append(order, k)
			}
			g.spans = append(g.spans, spans...)
		}
	}
	for _, k := range order {
		g := groups[k]
		for spans := range slices.Chunk(g.spans, batchSpans) {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			bctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			_, _, err := e.export(bctx, g.t.Spec, g.t.Headers, e.batchFor(k.project, g.t.Spec, spans))
			cancel()
			if err != nil {
				e.d.Log.Warn("otel: export failed; the batch is dropped", "project", k.project, "exporter", k.exporter,
					"spans", len(spans), "error", err)
			}
		}
	}
	return ctx.Err()
}

// Drain exports what is still queued at stop: Flush within ctx.
func (e *Exporter) Drain(ctx context.Context) {
	_ = e.Flush(ctx)
}
