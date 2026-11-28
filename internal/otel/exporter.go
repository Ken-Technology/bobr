// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otel

import (
	"cmp"
	"context"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/Ken-Technology/bobr/internal/core"
	tracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/trace/v1"
)

// The live queue: one lane per exporter of a project in this process, each with its own bounded queue and
// worker, so a slow backend never holds up another. The limits are spec 3.4's.

const (
	queueSize  = 10000   // calls waiting per exporter and process
	batchSpans = 512     // spans per POST at most
	batchBytes = 4 << 20 // marshalled protobuf bytes of spans per POST at most; a span over it goes alone
)

// The waits. Tests shorten them before New: a queue reads them once, when it is made.
var (
	batchWait     = time.Second // a batch goes out this long after its first call at most
	postTimeout   = 10 * time.Second
	retryDelays   = []time.Duration{time.Second, 4 * time.Second, 16 * time.Second} // after a 429, 502, 503, 504 or no answer
	maxRetryAfter = 60 * time.Second                                                // the longest Retry-After honored
)

// laneWaits are the package's waits as a queue read them.
type laneWaits struct {
	batch, post, maxRetryAfter time.Duration
	retries                    []time.Duration
}

type laneKey struct{ Project, Exporter string }

// lane is one exporter of one project in this process: its queue, its worker and its counts.
type lane struct {
	key laneKey
	// queueSize calls. A pointer each, so the buffer is 80 KB rather than 2 MB; the lanes of one call share
	// one copy of it, which no one changes.
	ch chan *core.CallEnd

	mu sync.Mutex
	// Today's counts, for export_health (they start again at 0 when the UTC day changes), and the running
	// totals, for /metrics. All count spans.
	day                                  string // YYYY-MM-DD of today's counts
	sent, dropped, failed                int64
	totalSent, totalDropped, totalFailed int64
	lastSuccessAt, lastErrorAt           time.Time
	lastError                            string
	// busy counts the calls queued or taken from ch whose batch is not yet sent or given up: Flush waits for 0.
	// CallEnded counts a call before it queues it, so Flush never misses one on its way to the worker.
	busy int
}

type queue struct {
	e *Exporter
	w laneWaits
	// newTimer starts the timer of a batch's wait or of a try's delay: fire fires once d has passed, and stop ends
	// the timer. Tests replace it with timers they fire themselves.
	newTimer func(d time.Duration) (fire <-chan time.Time, stop func() bool)

	mu     sync.Mutex
	lanes  map[laneKey]*lane
	closed bool // set by Drain: CallEnded queues nothing from then on

	replays map[laneKey]bool // under mu; replay.go: the replays sending now, one per project and exporter

	ctx       context.Context // the workers' and the replays'; Drain ends it
	cancel    context.CancelFunc
	drain     chan struct{} // closed by Drain: workers send what they hold without waiting for batchWait
	drainOnce sync.Once
	wg        sync.WaitGroup
}

// newQueue makes the queue. It starts no goroutine: a lane's worker starts with the lane's first call.
func newQueue(e *Exporter) *queue {
	ctx, cancel := context.WithCancel(context.Background())
	return &queue{
		e:        e,
		w:        laneWaits{batch: batchWait, post: postTimeout, maxRetryAfter: maxRetryAfter, retries: slices.Clone(retryDelays)},
		newTimer: realTimer,
		lanes:    map[laneKey]*lane{},
		ctx:      ctx, cancel: cancel,
		drain: make(chan struct{}),
	}
}

// realTimer is a queue's timer outside tests: a time.Timer.
func realTimer(d time.Duration) (<-chan time.Time, func() bool) {
	t := time.NewTimer(d)
	return t.C, t.Stop
}

// CallEnded queues the call for each enabled exporter of its project and returns at once. It skips a call
// with no rows, one whose first row's source is not gateway, playground or eval, and one whose project has no
// enabled exporter (a snapshot read from memory). An exporter whose queue is full drops the call and counts
// its spans. After Drain it queues nothing.
func (e *Exporter) CallEnded(end core.CallEnd) {
	if len(end.Rows) == 0 || end.Project == "" {
		return
	}
	switch end.Rows[0].Source {
	case core.SourceGateway, core.SourcePlayground, core.SourceEval:
	default:
		return
	}
	names := e.enabledExporters(end.Project)
	if len(names) == 0 {
		return
	}
	end.Rows = slices.Clone(end.Rows)
	shared := &end
	spans := int64(len(end.Rows) + 1) // the call span and one per attempt
	// q.mu is held over the sends, which never wait: a call is queued before Drain closes the queue or not at
	// all, so none lands in a lane whose worker has stopped.
	q := e.q
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return
	}
	for _, name := range names {
		l := q.lane(laneKey{end.Project, name})
		l.mu.Lock()
		l.busy++
		l.mu.Unlock()
		select {
		case l.ch <- shared:
		default:
			l.drop(e.d.Clock.Now(), spans)
		}
	}
}

// enabledExporters returns the names of the project's enabled exporters, sorted. It opens no secret: the call path
// reads only the snapshot.
func (e *Exporter) enabledExporters(project string) []string {
	snap, err := e.d.Snapshots.Snapshot(project)
	if err != nil || snap == nil || snap.Settings.Observability == nil {
		return nil
	}
	var out []string
	for _, name := range slices.Sorted(maps.Keys(snap.Settings.Observability.Exporters)) {
		if !snap.Settings.Observability.Exporters[name].Disabled {
			out = append(out, name)
		}
	}
	return out
}

// lane returns the lane of k, making it and starting its worker the first time. The caller holds q.mu.
func (q *queue) lane(k laneKey) *lane {
	l := q.lanes[k]
	if l == nil {
		l = &lane{key: k, ch: make(chan *core.CallEnd, queueSize)}
		q.lanes[k] = l
		q.wg.Add(1)
		go q.work(l)
	}
	return l
}

// sortedLanes returns every lane, sorted by project, then exporter.
func (q *queue) sortedLanes() []*lane {
	q.mu.Lock()
	out := slices.Collect(maps.Values(q.lanes))
	q.mu.Unlock()
	slices.SortFunc(out, func(a, b *lane) int {
		return cmp.Or(strings.Compare(a.key.Project, b.key.Project), strings.Compare(a.key.Exporter, b.key.Exporter))
	})
	return out
}

func (q *queue) draining() bool {
	select {
	case <-q.drain:
		return true
	default:
		return false
	}
}

// laneBatch is what a worker holds for one POST: the spans of the calls it took and the exporter as the last of
// them read it.
type laneBatch struct {
	t     target
	ok    bool // t is set: some call found the exporter enabled
	spans []*tracepb.Span
	calls int // calls taken, kept or not
}

// laneCall is one call taken from a lane: its spans for the exporter, and the exporter as it read it.
type laneCall struct {
	t     target
	ok    bool // the exporter is still there and enabled
	spans []*tracepb.Span
}

// work is a lane's worker: it takes calls into a batch until the batch holds batchSpans spans or batchWait
// has passed since its first call, then sends it. A call whose spans would pass batchSpans starts the next
// batch. It returns when q.ctx ends.
func (q *queue) work(l *lane) {
	defer q.wg.Done()
	var carry *laneCall // a call taken that starts the next batch
	for {
		var b laneBatch
		if carry != nil {
			b.add(carry)
			carry = nil
		} else {
			if q.ctx.Err() != nil {
				return
			}
			select {
			case <-q.ctx.Done():
				return
			case end := <-l.ch:
				b.add(q.prepare(l, end))
			}
		}
		fire, stop := q.newTimer(q.w.batch)
	fill:
		for len(b.spans) < batchSpans {
			var end *core.CallEnd
			if q.draining() {
				select {
				case end = <-l.ch:
				default:
					break fill
				}
			} else {
				select {
				case end = <-l.ch:
				case <-fire:
					break fill
				case <-q.drain:
					continue // take what is queued without waiting
				case <-q.ctx.Done():
					break fill
				}
			}
			p := q.prepare(l, end)
			if len(b.spans) > 0 && len(b.spans)+len(p.spans) > batchSpans {
				carry = p // still counted in busy: it is not in b.calls
				break fill
			}
			b.add(p)
		}
		stop()
		q.send(l, &b)
		l.mu.Lock()
		l.busy -= b.calls
		l.mu.Unlock()
	}
}

func (b *laneBatch) add(p *laneCall) {
	b.calls++
	if !p.ok {
		return
	}
	b.t, b.ok = p.t, true
	b.spans = append(b.spans, p.spans...)
}

// prepare reads the lane's exporter again and builds the call's spans for it. An exporter that is gone or
// disabled now, or a project whose snapshot cannot be read, keeps nothing; so does a call prepare does not keep.
func (q *queue) prepare(l *lane, end *core.CallEnd) *laneCall {
	ts, snap, err := q.e.targets(l.key.Project, false)
	if err != nil {
		return &laneCall{}
	}
	i := slices.IndexFunc(ts, func(t target) bool { return t.Name == l.key.Exporter })
	if i < 0 {
		return &laneCall{}
	}
	t := ts[i]
	return &laneCall{t: t, ok: true, spans: q.e.prepare(q.ctx, l.key.Project, t.Spec, *end, snap)}
}

// send POSTs the batch's spans, at most batchSpans spans and batchBytes bytes per POST. An exporter whose
// headers secret is not usable fails the batch with that error.
func (q *queue) send(l *lane, b *laneBatch) {
	if !b.ok || len(b.spans) == 0 {
		return
	}
	if b.t.HeadersErr != nil {
		q.giveUp(l, len(b.spans), 0, b.t.HeadersErr)
		return
	}
	start, size := 0, 0
	for i, s := range b.spans {
		n := proto.Size(s)
		if i > start && (i-start == batchSpans || size+n > batchBytes) {
			q.post(l, b.t, b.spans[start:i])
			start, size = i, 0
		}
		size += n
	}
	q.post(l, b.t, b.spans[start:])
}

// post sends one POST, with postTimeout, and tries again after each of retryDelays when the exporter answered
// 429, 502, 503 or 504 or did not answer: after the delay, or the Retry-After when longer, up to maxRetryAfter.
// Then, or at once on any other answer, it gives up: the spans count as failed. A 413 sends each half of the
// spans as its own POST, down to one span, so only a span too large alone fails. Once Drain began, a failed try
// is not tried again, so a dead backend does not hold the stop for the delays.
func (q *queue) post(l *lane, t target, spans []*tracepb.Span) {
	rs := q.e.batchFor(l.key.Project, t.Spec, spans)
	for try := 0; ; try++ {
		ctx, cancel := context.WithTimeout(q.ctx, q.w.post)
		status, retryAfter, err := q.e.export(ctx, t.Spec, t.Headers, rs)
		cancel()
		if err == nil {
			now := q.e.d.Clock.Now()
			l.mu.Lock()
			l.roll(now)
			l.sent += int64(len(spans))
			l.totalSent += int64(len(spans))
			l.lastSuccessAt = now
			l.mu.Unlock()
			return
		}
		if status == http.StatusRequestEntityTooLarge && len(spans) > 1 {
			half := len(spans) / 2
			q.post(l, t, spans[:half])
			q.post(l, t, spans[half:])
			return
		}
		if try >= len(q.w.retries) || !retryStatus(status) || q.draining() {
			q.giveUp(l, len(spans), status, err)
			return
		}
		wait := q.w.retries[try]
		if ra := min(retryAfter, q.w.maxRetryAfter); ra > wait {
			wait = ra
		}
		if !q.wait(wait) {
			q.giveUp(l, len(spans), status, err)
			return
		}
	}
}

// retryStatus reports whether an answer means "try again": 429, 502, 503, 504, or none at all (status 0: the
// backend is down, refused or timed out).
func retryStatus(status int) bool {
	switch status {
	case 0, 429, 502, 503, 504:
		return true
	}
	return false
}

// giveUp counts the spans as failed and logs one warning. err never holds the endpoint or a header.
func (q *queue) giveUp(l *lane, spans, status int, err error) {
	now := q.e.d.Clock.Now()
	l.mu.Lock()
	l.roll(now)
	l.failed += int64(spans)
	l.totalFailed += int64(spans)
	l.lastErrorAt, l.lastError = now, err.Error()
	l.mu.Unlock()
	q.e.d.Log.Warn("otel: export failed; the batch is dropped", "project", l.key.Project, "exporter", l.key.Exporter,
		"status", status, "spans", spans, "error", err)
}

// wait waits d before the next try: false, at once, when Drain begins or q.ctx ends first.
func (q *queue) wait(d time.Duration) bool {
	fire, stop := q.newTimer(d)
	defer stop()
	select {
	case <-fire:
		return true
	case <-q.drain:
		return false
	case <-q.ctx.Done():
		return false
	}
}

// roll starts today's counts again at 0 when the UTC day of now is not the lane's. The caller holds l.mu.
func (l *lane) roll(now time.Time) {
	if day := now.UTC().Format(time.DateOnly); day != l.day {
		l.day, l.sent, l.dropped, l.failed = day, 0, 0, 0
	}
}

// drop counts a call that will not be sent as dropped: its spans, and one call fewer in busy.
func (l *lane) drop(now time.Time, spans int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.busy--
	l.roll(now)
	l.dropped += spans
	l.totalDropped += spans
}

// dropQueued takes every call left in the lane's queue and counts it as dropped.
func (l *lane) dropQueued(now time.Time) {
	for {
		select {
		case end := <-l.ch:
			l.drop(now, int64(len(end.Rows)+1))
		default:
			return
		}
	}
}

// Flush waits until every lane has sent or given up on every call queued, or ctx ends. It returns ctx.Err() or nil.
func (e *Exporter) Flush(ctx context.Context) error {
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		idle := true
		for _, l := range e.q.sortedLanes() {
			l.mu.Lock()
			busy := l.busy
			l.mu.Unlock()
			if busy > 0 {
				idle = false
				break
			}
		}
		if idle {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}

// Drain is the stop: CallEnded queues nothing more, the workers send what they hold without waiting for
// batchWait and give each batch one try, Flush waits for them within ctx, then the workers stop. When ctx ends
// first, a call still queued counts as dropped and a batch still being sent as failed. Drain may be called
// more than once, and at once from two goroutines.
func (e *Exporter) Drain(ctx context.Context) {
	q := e.q
	q.mu.Lock()
	q.closed = true
	q.mu.Unlock()
	q.drainOnce.Do(func() { close(q.drain) })
	_ = e.Flush(ctx)
	q.cancel()
	// A worker may take some of these calls at the same time: each goes to one of the two, and a worker
	// gives up at once on a batch once q.ctx ended.
	now := e.d.Clock.Now()
	for _, l := range q.sortedLanes() {
		l.dropQueued(now)
	}
	done := make(chan struct{})
	go func() {
		q.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}
