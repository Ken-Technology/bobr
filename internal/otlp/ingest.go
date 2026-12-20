// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/ledger"
)

// Registry is what the engine reads the registry through.
type Registry interface {
	Snapshot(project string) (*core.Snapshot, error)
}

type Options struct {
	PublicURL     string        // BOBR_PUBLIC_URL; its host is a gateway host for the loop guard
	InsertTimeout time.Duration // the most InsertCalls may take before the answer is 503; default 10s
	Pricer        core.Pricer   // the server's pricer, which prices each row; nil means pricing.Pricer{}
}

const (
	maxSpansPerRequest       = 10000
	defaultMaxSpansPerMinute = 60000
	defaultInsertTimeout     = 10 * time.Second
)

// Ingester is the OTLP ingest part: it decodes an export, skips what is not a new model call, writes one
// untrusted row per model-call span and counts what it did. It never writes the registry, and its rows go
// straight to the store, not through the ledger writer, so no budget or observer sees them. Every span it
// takes in is also kept in the trace store (spans_keep.go), unless observability.traces.disabled.
type Ingester struct {
	st         core.Store
	reg        Registry
	capturer   core.Capturer
	clock      core.Clock
	log        *slog.Logger
	o          Options
	publicHost string
	media      core.SecretBox // seals trace media (task 44); nil keeps no media

	limit minuteLimit

	mu     sync.Mutex
	counts map[string]map[string]int64 // process counters, by project and outcome
}

var (
	_ core.SpanIngester  = (*Ingester)(nil)
	_ core.MetricsSource = (*Ingester)(nil)
)

func New(st core.Store, reg Registry, capturer core.Capturer, clock core.Clock, log *slog.Logger, o Options) *Ingester {
	o.InsertTimeout = cmp.Or(o.InsertTimeout, defaultInsertTimeout)
	return &Ingester{st: st, reg: reg, capturer: capturer, clock: clock, log: log, o: o,
		publicHost: publicHost(o.PublicURL), counts: map[string]map[string]int64{}}
}

// Ingest implements core.SpanIngester.
func (in *Ingester) Ingest(ctx context.Context, req core.IngestInput) core.IngestOutput {
	now := in.clock.Now()
	snap, err := in.reg.Snapshot(req.Project)
	if err != nil || snap == nil {
		snap = &core.Snapshot{} // as the ledger routes do: group unsorted, and no price
	}
	var settings core.IngestSettings
	if o := snap.Settings.Observability; o != nil {
		settings = o.Ingest
	}

	// Every limit is checked on scan's counts, before the body is decoded: decoding is what takes memory.
	sh, err := scan(req.Body, req.JSON)
	if err != nil {
		return core.IngestOutput{Status: http.StatusBadRequest, Message: err.Error()}
	}
	counts := map[string]int64{}
	refuse := func(out core.IngestOutput) core.IngestOutput {
		counts[OutcomeRejectedLimit] = int64(sh.spans)
		in.record(ctx, req.Project, now, counts)
		return out
	}
	perMinute := cmp.Or(settings.MaxSpansPerMinute, defaultMaxSpansPerMinute)
	switch {
	case sh.spans > maxSpansPerRequest:
		return refuse(core.IngestOutput{Status: http.StatusBadRequest,
			Message: fmt.Sprintf("a request holds at most 10,000 spans; this one holds %d; send smaller batches", sh.spans)})
	case sh.objects > maxObjects:
		return refuse(core.IngestOutput{Status: http.StatusBadRequest, Message: tooManyObjects(sh.objects).Error()})
	case sh.spans > perMinute: // 429 would never end: no minute takes this batch
		return refuse(core.IngestOutput{Status: http.StatusBadRequest,
			Message: fmt.Sprintf("this project takes at most %d spans a minute; this request holds %d; send smaller batches", perMinute, sh.spans)})
	}
	if ok, wait := in.limit.take(req.Project, sh.spans, perMinute, now); !ok {
		return refuse(core.IngestOutput{Status: http.StatusTooManyRequests, RetryAfter: wait,
			Message: fmt.Sprintf("this project sent more than %d spans this minute; retry after the minute", perMinute)})
	}
	export, err := unmarshal(sh.body, req.JSON)
	req.Body, sh.body = nil, nil // decoded: what is left of the body is garbage
	if err != nil {
		in.limit.give(req.Project, sh.spans, now)
		return core.IngestOutput{Status: http.StatusBadRequest, Message: err.Error()}
	}

	// Pass 1: task 08's check, loop guard and classification; a model call's row up to its sensitivity.
	raws, resources, owns := walk(export)
	if n := spanCount(export); len(raws) != n {
		panic(fmt.Sprintf("otlp: walk read %d spans, spans() reads %d", len(raws), n))
	}
	list := make([]*spanIn, 0, len(raws))
	firstAt, firstRejection := -1, ""
	reject := func(i int, why string) { // the message of the lowest span index
		counts[OutcomeRejectedInvalid]++
		if firstAt < 0 || i < firstAt {
			firstAt, firstRejection = i, fmt.Sprintf("span %d: %s", i, why)
		}
	}
	for i, sp := range eachSpan(export) {
		if why := check(sp.raw); why != "" {
			reject(i, why)
			continue
		}
		s := &spanIn{i: i, span: sp, raw: raws[i], resource: resources[i], own: owns[i]}
		list = append(list, s)
		if in.fromGateway(sp, settings.GatewayHosts) {
			counts[OutcomeSkippedGateway]++
			s.gateway = true
			_, s.ownCall = sp.Attrs[attrBobrCallID]
		} else {
			switch verdict, family := classify(sp); verdict {
			case NotModel, NotMine:
				counts[OutcomeSkippedNotModel]++
			case OuterSpan:
				counts[OutcomeSkippedOuterSpan]++
			default:
				s.m = mapSpan(sp, family)
				row := buildRow(req.Project, s.m)
				in.resolve(snap, s.m, &row)
				s.row = &row
			}
		}
		sp.Attrs = nil // s.attrs() builds them again when a step needs them
	}

	if err := in.spanSensitivity(ctx, req.Project, snap, list); err != nil {
		in.limit.give(req.Project, sh.spans, now)
		in.log.Warn("otel ingest: sensitivity not decided", "project", req.Project, "err", err)
		return core.IngestOutput{Status: http.StatusServiceUnavailable, Message: "the database did not take the spans in time; retry"}
	}

	// Pass 2: each model call's row, in order; then capture, decided per trace on the rows as the ledger takes them;
	// then each row's text.
	for _, s := range list {
		row := s.row
		if row == nil {
			continue
		}
		if s.sensitive || snap.Operations[row.Operation].Sensitive {
			row.Sensitive = true
		}
		if err := ledger.Normalize(row, snap.Operations, snap.Models, in.o.Pricer, req.Project, req.Caller, false, core.SourceOTel, now); err != nil {
			reject(s.i, err.Error())
			s.row = nil // the span is still kept, with no call id
		}
	}
	if err := in.traceCapture(ctx, req.Project, snap, list); err != nil {
		in.limit.give(req.Project, sh.spans, now)
		in.log.Warn("otel ingest: capture not decided", "project", req.Project, "err", err)
		return core.IngestOutput{Status: http.StatusServiceUnavailable, Message: "the database did not take the spans in time; retry"}
	}
	if err := in.applyCaptureOff(ctx, req.Project, snap, list); err != nil { // traces disabled: PutSpans does it otherwise
		in.limit.give(req.Project, sh.spans, now)
		in.log.Warn("otel ingest: capture off not applied to stored spans", "project", req.Project, "err", err)
		return core.IngestOutput{Status: http.StatusServiceUnavailable, Message: "the database did not take the spans in time; retry"}
	}
	var rows []core.CallRow
	for _, s := range list {
		row := s.row
		if row == nil {
			continue
		}
		s.span.Attrs = s.attrs()
		if in.captureText(ctx, snap, s.m, row, s.captureOff) {
			counts[OutcomeTextDroppedSensitive]++
		}
		s.span.Attrs = nil
		rows = append(rows, *row)
	}

	if len(rows) > 0 {
		insertCtx, cancel := context.WithTimeout(ctx, in.o.InsertTimeout)
		n, err := in.st.InsertCalls(insertCtx, rows)
		cancel()
		if err != nil {
			in.limit.give(req.Project, sh.spans, now) // the app sends the batch again
			in.log.Warn("otlp ingest: the rows were not stored", "project", req.Project, "err", err)
			return core.IngestOutput{Status: http.StatusServiceUnavailable, Message: "the database did not take the spans in time; retry"}
		}
		counts[OutcomeAccepted] += n
		counts[OutcomeDuplicate] += int64(len(rows)) - n
	}
	if ts := core.EffectiveTraces(snap.Settings.Observability); !ts.Disabled {
		if err := in.keepSpans(ctx, req, snap, ts, now, list, counts); err != nil {
			in.limit.give(req.Project, sh.spans, now) // the app sends the batch again; its rows count as duplicates
			in.log.Warn("otel ingest: spans not stored", "project", req.Project, "err", err)
			in.record(ctx, req.Project, now, counts) // the rows are written: their counts stand
			return core.IngestOutput{Status: http.StatusServiceUnavailable, Message: "the database did not take the spans in time; retry"}
		}
	}
	rejected := counts[OutcomeRejectedInvalid]
	in.record(ctx, req.Project, now, counts)
	return core.IngestOutput{Status: http.StatusOK, RejectedSpans: rejected, Message: firstRejection}
}

// minuteLimit counts spans per project in the current UTC minute (a fixed window), in this process.
type minuteLimit struct {
	mu     sync.Mutex
	minute int64          // Unix minutes of the window
	counts map[string]int // spans taken per project in it
}

// take adds n spans for project when the window's count stays at or under max, and returns true.
// Else it adds nothing and returns false with the time to the next minute (at least 1s).
func (l *minuteLimit) take(project string, n, max int, now time.Time) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	minute := now.Unix() / 60
	if minute != l.minute || l.counts == nil {
		l.minute, l.counts = minute, map[string]int{}
	}
	if l.counts[project]+n > max {
		wait := time.Unix((minute+1)*60, 0).Sub(now)
		if wait < time.Second {
			wait = time.Second
		}
		return false, wait
	}
	l.counts[project] += n
	return true, 0
}

// give returns n spans take added for project at now, while now's window lasts: a request refused after its
// take, because its body did not decode or the database did not take its rows, does not use up the minute.
func (l *minuteLimit) give(project string, n int, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Unix()/60 == l.minute && l.counts != nil {
		l.counts[project] = max(0, l.counts[project]-n)
	}
}
