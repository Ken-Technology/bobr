// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/batch/plan"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/secretbox"
)

// laneClock is a clock the test moves.
type laneClock struct{ now time.Time }

func (c *laneClock) Now() time.Time { return c.now }

// fakePredictor answers its lanes, or its error, and keeps every input it was given. With block set it waits
// for the context to end.
type fakePredictor struct {
	mu     sync.Mutex
	calls  []core.CachePredictInput
	answer []core.LanePrediction
	err    error
	block  bool
}

func (p *fakePredictor) Predict(ctx context.Context, in core.CachePredictInput) ([]core.LanePrediction, error) {
	p.mu.Lock()
	p.calls = append(p.calls, in)
	p.mu.Unlock()
	if p.block {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return slices.Clone(p.answer), p.err
}

func (p *fakePredictor) asked() []core.CachePredictInput {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.calls)
}

// sampleStore answers SampleRequests as the store's contract says: the job's rows with text, in seq order, at most
// limit and at most maxBytes together; or err. It counts its reads.
type sampleStore struct {
	core.Store
	project string
	rows    []core.BatchRow
	reads   int
	err     error
}

func (s *sampleStore) SampleRequests(_ context.Context, project, jobID string, limit int, maxBytes int64) ([]core.BatchRow, error) {
	s.reads++
	var out []core.BatchRow
	if s.err != nil || project != s.project {
		return out, s.err
	}
	rows := slices.Clone(s.rows)
	slices.SortFunc(rows, func(a, b core.BatchRow) int { return int(a.Seq - b.Seq) })
	var total int64
	for _, r := range rows {
		if r.JobID != jobID || r.Request == nil {
			continue
		}
		if total += r.Bytes; len(out) == limit || total > maxBytes {
			break
		}
		out = append(out, r)
	}
	return out, nil
}

// laneHarness is a job of n rows in a fake store, a predictor, a clock and a logger, and the tick that reads them.
type laneHarness struct {
	env   *Env
	st    *sampleStore
	pred  *fakePredictor
	clock *laneClock
	logs  *bytes.Buffer
	job   *core.BatchJob
}

const laneJobOp = "support.reply"

func newLaneHarness(t *testing.T, n int, text func(i int) string) *laneHarness {
	t.Helper()
	box, err := secretbox.New(make([]byte, 32), BoxPurpose)
	if err != nil {
		t.Fatal(err)
	}
	h := &laneHarness{env: &Env{Box: box}, pred: &fakePredictor{}, logs: &bytes.Buffer{},
		clock: &laneClock{now: time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)},
		job:   &core.BatchJob{ID: core.NewID(), Project: "p1", Operation: laneJobOp}}
	h.st = &sampleStore{project: "p1"}
	for i := range n {
		h.st.rows = append(h.st.rows, h.sealedRow(t, int64(i), text(i)))
	}
	// Stored out of order: the store, not insertion order, says which rows come first.
	rand.Shuffle(len(h.st.rows), func(i, j int) { h.st.rows[i], h.st.rows[j] = h.st.rows[j], h.st.rows[i] })
	return h
}

// sealedRow is row seq of the job with its chat text sealed as the jobs part seals it.
func (h *laneHarness) sealedRow(t *testing.T, seq int64, text string) core.BatchRow {
	t.Helper()
	id := core.NewID()
	req := &core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: text}}}}}
	sealed, err := h.env.SealText(h.job.ID, id, RowText{Request: req})
	if err != nil {
		t.Fatal(err)
	}
	return core.BatchRow{JobID: h.job.ID, Seq: seq, ID: id, Request: sealed}
}

// tick is a round's tick at the clock's time, with pred as the predictor (none when nil).
func (h *laneHarness) tick(pred core.CachePredictor) *Tick {
	return &Tick{Env: h.env, Now: h.clock.now, Parts: api.Parts{Store: h.st, Clock: h.clock, CachePredictor: pred,
		Log: slog.New(slog.NewTextHandler(h.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))}}
}

func laneText(i int) string { return fmt.Sprintf("row text %03d", i) }

// newLaneCache is a laneCache as cacheLanes is set, after each option.
func newLaneCache(opts ...func(*laneCache)) *laneCache {
	c := &laneCache{ttl: cacheLanes.ttl, sample: cacheLanes.sample, sampleBytes: cacheLanes.sampleBytes,
		timeout: cacheLanes.timeout, roundTime: cacheLanes.roundTime}
	for _, o := range opts {
		o(c)
	}
	return c
}

func withTimeout(d time.Duration) func(*laneCache) { return func(c *laneCache) { c.timeout = d } }

// The targets of the worked example: fake-a on batch at input 0.5 (cache read 0.05) and on sync at input 1.0 (cache
// read 0.1), output free, failure rates 0, both able to finish well inside a 24-hour deadline.
func exampleTargets() []core.PlanTarget {
	key := func(lane string) core.TargetKey {
		return core.TargetKey{Vendor: "fake-a", VendorModel: "small-1", Lane: lane}
	}
	return []core.PlanTarget{
		{Key: key(core.LaneBatch), Weight: 1, Price: core.Price{Input: 0.5, CacheRead: 0.05},
			Capacity: core.Capacity{FreeSlots: 20, MaxActive: 20, MaxRows: 50_000, MaxBytes: 200 << 20, QueuedTokens: -1},
			Stats:    priorStats(core.LaneBatch, core.VendorBatch{ExpectedMinutes: 1, CancelMinutes: 1})},
		{Key: key(core.LaneSync), Weight: 1, Price: core.Price{Input: 1.0, CacheRead: 0.1},
			Capacity: core.Capacity{RowsPerMinute: float64(defaultMaxConcurrency) * 60_000 / syncLatencyP50MS},
			Stats:    priorStats(core.LaneSync, core.VendorBatch{})},
	}
}

// examplePlan plans n rows of 1,000 input tokens on targets with a 24-hour deadline, as the scheduler's step plans.
func examplePlan(n int, now time.Time, targets []core.PlanTarget) core.BatchPlan {
	g := core.PlanGroup{Model: "small-1", Targets: targets}
	for i := range n {
		g.Rows = append(g.Rows, core.PlanRow{Seq: int64(i), ID: fmt.Sprintf("row-%d", i), EstInputTokens: 1000,
			EstOutputTokens: 100, Bytes: 4000})
	}
	return plan.Planner{StartNow: true}.Plan(core.BatchPlanInput{Now: now, Deadline: now.Add(24 * time.Hour),
		Confidence: defaultConfidence, Escalate: core.EscalateNever, Lanes: []string{core.LaneBatch, core.LaneSync},
		Groups: []core.PlanGroup{g}})
}

// rowsOnLane counts the plan's rows per lane.
func rowsOnLane(p core.BatchPlan) map[string]int {
	out := map[string]int{}
	for _, a := range p.Assignments {
		out[a.Target.Lane] += len(a.Rows)
	}
	return out
}

// With no predictor apply answers the very slice it was given, with its prices as they were, reads nothing and logs
// nothing: the Planner, which is pure, plans exactly as without the cache step, and the estimate counts no cache
// reads.
func TestNoPredictorChangesNothing(t *testing.T) {
	h := newLaneHarness(t, 100, laneText)
	c := newLaneCache()
	in := exampleTargets()
	out := c.apply(context.Background(), h.tick(nil), h.job, "default", in)
	if len(out) != len(in) || &out[0] != &in[0] || !reflect.DeepEqual(out, exampleTargets()) {
		t.Fatalf("with no predictor apply answered another slice or other targets:\n%+v\nwant\n%+v", out, exampleTargets())
	}
	if h.st.reads != 0 {
		t.Fatalf("the sample was read %d times with no predictor", h.st.reads)
	}
	if out := c.apply(context.Background(), h.tick(nil), h.job, "default", nil); len(out) != 0 {
		t.Fatalf("no targets came back as %+v", out)
	}
	if h.logs.Len() != 0 {
		t.Fatalf("logged with no predictor: %s", h.logs)
	}
}

// The input price after reads at r and writes at w: (1 - r - w) x input + r x read + w x write, each share clamped to
// 0..1, w cut so that r + w <= 1, a missing cache price read as the input price.
func TestFoldShares(t *testing.T) {
	base := core.Price{Input: 1.0, CacheRead: 0.1, Output: 4, CacheWriteLong: 2}
	withWrite := base
	withWrite.CacheWrite = 1.25
	for _, c := range []struct {
		name string
		p    core.Price
		r, w float64
		want float64
	}{
		{"reads", base, 0.6, 0, 0.46},
		{"reads and writes", withWrite, 0.6, 0.2, 0.51},
		{"no cache-read price reads at the input price", core.Price{Input: 1.0}, 0.6, 0, 1.0},
		{"no cache-write price writes at the input price", base, 0, 0.5, 1.0},
		{"r above 1 is 1", base, 1.4, 0, 0.1},
		{"w cut to 1 - r", withWrite, 0.8, 0.5, 0.8*0.1 + 0.2*1.25},
		{"negative shares are 0", withWrite, -0.3, -1, 1.0},
		{"NaN is 0", base, math.NaN(), math.NaN(), 1.0},
		{"none", base, 0, 0, 1.0},
	} {
		got := foldShares(c.p, c.r, c.w)
		if math.Abs(got.Input-c.want) > 1e-9 {
			t.Errorf("%s: input %v, want %v", c.name, got.Input, c.want)
		}
		rest := got
		rest.Input = c.p.Input
		if !reflect.DeepEqual(rest, c.p) {
			t.Errorf("%s: changed more than the input price: %+v from %+v", c.name, got, c.p)
		}
	}
	if got := foldShares(core.Price{Input: 1, CacheRead: 1.0 / 3}, 0.5, 0); got.Input != 0.666666667 {
		t.Errorf("not rounded to 9 decimals: %v", got.Input)
	}
}

// The worked example: without a predictor the plan puts the rows on batch; with sync reading 0.9 of its input from
// the cache and batch 0.45, batch's input price is 0.2975 and sync's 0.19, and the plan puts them on sync.
func TestCacheLanesChangeThePlan(t *testing.T) {
	h := newLaneHarness(t, 100, laneText)
	if got := rowsOnLane(examplePlan(100, h.clock.now, exampleTargets())); !reflect.DeepEqual(got, map[string]int{core.LaneBatch: 100}) {
		t.Fatalf("without a predictor the plan is %v, want every row on batch", got)
	}
	h.pred.answer = []core.LanePrediction{{Lane: core.LaneBatch, ReadShare: 0.45, Estimate: true}, {Lane: core.LaneSync, ReadShare: 0.9}}
	c := newLaneCache()
	out := c.apply(context.Background(), h.tick(h.pred), h.job, "v2", exampleTargets())

	asked := h.pred.asked()
	if len(asked) != 1 {
		t.Fatalf("the predictor was asked %d times, want 1", len(asked))
	}
	if in := asked[0]; in.Project != "p1" || in.Operation != laneJobOp || in.Variant != "v2" ||
		!slices.Equal(in.Lanes, []string{core.LaneBatch, core.LaneSync}) || len(in.Requests) != 100 {
		t.Fatalf("the predictor was asked %+v", in)
	}
	if out[0].Price.Input != 0.2975 || out[1].Price.Input != 0.19 {
		t.Fatalf("input prices batch %v and sync %v, want 0.2975 and 0.19", out[0].Price.Input, out[1].Price.Input)
	}
	if got := rowsOnLane(examplePlan(100, h.clock.now, out)); !reflect.DeepEqual(got, map[string]int{core.LaneSync: 100}) {
		t.Fatalf("with the predictor the plan is %v, want every row on sync", got)
	}
	// Everything but the input price is the target as it was built.
	for i := range out {
		got, want := out[i], exampleTargets()[i]
		got.Price.Input = want.Price.Input
		if !reflect.DeepEqual(got, want) {
			t.Errorf("target %d changed beyond its input price: %+v", i, out[i])
		}
	}
}

// A prediction is kept 5 minutes per job and variant: two ticks a minute apart ask once, a tick 5 minutes and 1
// second after the first asks again. Another variant of the job, and another job, ask on their own.
func TestPredictionIsCachedFiveMinutes(t *testing.T) {
	h := newLaneHarness(t, 10, laneText)
	h.pred.answer = []core.LanePrediction{{Lane: core.LaneBatch, ReadShare: 0.45}, {Lane: core.LaneSync, ReadShare: 0.9}}
	c := newLaneCache()
	start := h.clock.now
	ask := func(job *core.BatchJob, variant string) []core.PlanTarget {
		return c.apply(context.Background(), h.tick(h.pred), job, variant, exampleTargets())
	}
	first := ask(h.job, "default")
	h.clock.now = start.Add(time.Minute)
	if again := ask(h.job, "default"); len(h.pred.asked()) != 1 || !reflect.DeepEqual(again, first) {
		t.Fatalf("a minute later: %d asks, targets %+v; want 1 ask and the same targets", len(h.pred.asked()), again)
	}
	h.clock.now = start.Add(5*time.Minute + time.Second)
	ask(h.job, "default")
	if n := len(h.pred.asked()); n != 2 {
		t.Fatalf("5 minutes and 1 second later: %d asks, want 2", n)
	}
	ask(h.job, "other")
	job := h.job
	other := &core.BatchJob{ID: core.NewID(), Project: job.Project, Operation: laneJobOp}
	h.job = other // sealedRow seals for h.job
	h.st.rows = append(h.st.rows, h.sealedRow(t, 0, "a row of another job"))
	h.job = job
	ask(other, "default")
	if n := len(h.pred.asked()); n != 4 {
		t.Fatalf("another variant and another job: %d asks in all, want 4", n)
	}
	if h.st.reads != 4 {
		t.Fatalf("the sample was read %d times, want once per ask", h.st.reads)
	}
}

// A predictor that errors leaves the targets as they were and is asked once in 5 minutes; the error is logged once,
// at Warn, with the job id and the operation and never the request text. A predictor slower than the timeout is
// an error too.
func TestPredictorErrorChangesNothingAndIsNotRetried(t *testing.T) {
	const marker = "secret-marker-6f1c2a9e"
	h := newLaneHarness(t, 5, func(i int) string { return marker + fmt.Sprint(i) })
	h.pred.err = errors.New("the predictor is down")
	c := newLaneCache()
	start := h.clock.now
	for _, after := range []time.Duration{0, time.Minute, 4*time.Minute + 59*time.Second} {
		h.clock.now = start.Add(after)
		if out := c.apply(context.Background(), h.tick(h.pred), h.job, "default", exampleTargets()); !reflect.DeepEqual(out, exampleTargets()) {
			t.Fatalf("after %v the targets changed: %+v", after, out)
		}
	}
	if n := len(h.pred.asked()); n != 1 {
		t.Fatalf("a failing predictor was asked %d times in 5 minutes, want 1", n)
	}
	logs := h.logs.String()
	if lines := strings.Count(logs, "\n"); lines != 1 || !strings.Contains(logs, "level=WARN") || !strings.Contains(logs, h.job.ID) ||
		!strings.Contains(logs, laneJobOp) || !strings.Contains(logs, "the predictor is down") {
		t.Fatalf("want one Warn line with the job, the operation and the error; logged:\n%s", logs)
	}
	if strings.Contains(logs, marker) {
		t.Fatalf("the log holds request text:\n%s", logs)
	}
	h.clock.now = start.Add(5*time.Minute + time.Second)
	c.apply(context.Background(), h.tick(h.pred), h.job, "default", exampleTargets())
	if n, lines := len(h.pred.asked()), strings.Count(h.logs.String(), "\n"); n != 2 || lines != 2 {
		t.Fatalf("after 5 minutes: %d asks and %d log lines, want 2 and 2", n, lines)
	}

	// A predictor that does not answer in time.
	slow := &fakePredictor{block: true}
	c = newLaneCache(withTimeout(20 * time.Millisecond))
	begin := time.Now()
	if out := c.apply(context.Background(), h.tick(slow), h.job, "default", exampleTargets()); !reflect.DeepEqual(out, exampleTargets()) {
		t.Fatalf("a slow predictor changed the targets: %+v", out)
	}
	if took := time.Since(begin); took > 5*time.Second {
		t.Fatalf("a slow predictor held the plan %v", took)
	}
	if strings.Contains(h.logs.String(), marker) {
		t.Fatalf("the log holds request text:\n%s", h.logs)
	}

	// A predictor that panics, with request text in its panic value.
	c = newLaneCache()
	if out := c.apply(context.Background(), h.tick(panicPredictor(marker)), h.job, "default", exampleTargets()); !reflect.DeepEqual(out, exampleTargets()) {
		t.Fatalf("a panicking predictor changed the targets: %+v", out)
	}
	if logs := h.logs.String(); !strings.Contains(logs, "the cache predictor panicked") || strings.Contains(logs, marker) {
		t.Fatalf("want the panic logged without its value; logged:\n%s", logs)
	}
}

// panicPredictor panics with its text.
type panicPredictor string

func (p panicPredictor) Predict(context.Context, core.CachePredictInput) ([]core.LanePrediction, error) {
	panic(string(p))
}

// apply answers a new slice: the one passed in keeps its prices, unit rules included. That the registry's snapshot
// keeps its prices through targets.go is TestCacheLanesLeaveTheSnapshot.
func TestInputSliceUntouched(t *testing.T) {
	h := newLaneHarness(t, 10, laneText)
	h.pred.answer = []core.LanePrediction{{Lane: core.LaneBatch, ReadShare: 0.45}, {Lane: core.LaneSync, ReadShare: 0.9, WriteShare: 0.05}}
	in := exampleTargets()
	in[1].Price = core.Price{Input: 1.0, CacheRead: 0.1, CacheWrite: 1.25, UnitRules: []core.UnitRule{{}}}
	before := slices.Clone(in)
	c := newLaneCache()
	out := c.apply(context.Background(), h.tick(h.pred), h.job, "default", in)
	if !reflect.DeepEqual(in, before) {
		t.Fatalf("the slice passed in changed:\n%+v\nwant\n%+v", in, before)
	}
	if &out[0] == &in[0] || out[1].Price.Input == in[1].Price.Input {
		t.Fatal("apply answered the slice it was given, or changed no price")
	}
}

// A 250-row job sends the predictor its first 100 rows by sequence number; rows of 100 KiB, its first 81, the most
// that fit in 8 MiB.
func TestSampleIsAtMost100(t *testing.T) {
	for _, c := range []struct {
		name  string
		bytes int64
		want  int
	}{{"small rows", 1 << 10, 100}, {"rows of 100 KiB", 100 << 10, 81}} {
		h := newLaneHarness(t, 250, laneText)
		for i := range h.st.rows {
			h.st.rows[i].Bytes = c.bytes
		}
		h.pred.answer = []core.LanePrediction{{Lane: core.LaneSync, ReadShare: 0.5}}
		newLaneCache().apply(context.Background(), h.tick(h.pred), h.job, "default", exampleTargets())
		asked := h.pred.asked()
		if len(asked) != 1 || len(asked[0].Requests) != c.want {
			t.Fatalf("%s: asked %d times; want once with %d requests", c.name, len(asked), c.want)
		}
		for i, r := range asked[0].Requests {
			if got := r.Messages[0].Content[0].Text; got != laneText(i) {
				t.Fatalf("%s: request %d is %q, want %q", c.name, i, got, laneText(i))
			}
		}
	}
	if cacheLanes.sample != 100 || cacheLanes.sampleBytes != 8<<20 {
		t.Fatalf("the scheduler's sample is %d rows and %d bytes, want 100 and 8 MiB", cacheLanes.sample, cacheLanes.sampleBytes)
	}
}

// A preview's sample is its first rows as the store would answer them once stored, at most 100 rows and 8 MiB
// together, without the embedding rows; it asks no store.
func TestPreviewSample(t *testing.T) {
	var in []core.BatchRowIn
	var rows []core.BatchRow
	for i := range 150 {
		r := core.BatchRowIn{CustomID: fmt.Sprint(i), Request: &core.Request{MaxTokens: i}} // MaxTokens marks the row
		if i == 1 {
			r = core.BatchRowIn{CustomID: "1", Embed: &core.EmbedRequest{}}
		}
		in = append(in, r)
		rows = append(rows, core.BatchRow{Seq: int64(i), ID: r.CustomID, CustomID: r.CustomID, Bytes: 1 << 10})
	}
	marks := func(c *laneCache) []int {
		var out []int
		for _, r := range c.preview {
			out = append(out, r.MaxTokens)
		}
		return out
	}
	got := marks(newLaneCache().forPreview(in, rows))
	if len(got) != 99 || got[0] != 0 || got[1] != 2 || got[98] != 99 {
		t.Fatalf("the sample of 150 rows is %v; want rows 0 and 2 to 99", got)
	}
	rows[3].Bytes = 8 << 20 // rows 0 to 2 fit, row 3 takes the sample past 8 MiB
	if got := marks(newLaneCache().forPreview(in, rows)); !slices.Equal(got, []int{0, 2}) {
		t.Fatalf("with a big row 3 the sample is %v; want rows 0 and 2", got)
	}
	// A repeated custom_id is not a row (previewRows keeps the first): the sample reads each row's own request.
	repeat := slices.Insert(slices.Clone(in), 1, core.BatchRowIn{CustomID: "0", Request: &core.Request{MaxTokens: 1000}})
	if got := marks(newLaneCache().forPreview(repeat, rows)); !slices.Equal(got, []int{0, 2}) {
		t.Fatalf("with custom_id 0 repeated the sample is %v; want rows 0 and 2", got)
	}
	h := newLaneHarness(t, 0, laneText)
	h.pred.answer = []core.LanePrediction{{Lane: core.LaneSync, ReadShare: 0.9}}
	preview := &core.BatchJob{Project: "p1", Operation: laneJobOp} // not stored: no id
	out := newLaneCache().forPreview(in, rows).apply(context.Background(), h.tick(h.pred), preview, "default", exampleTargets())
	if asked := h.pred.asked(); len(asked) != 1 || len(asked[0].Requests) != 2 || h.st.reads != 0 || out[1].Price.Input != 0.19 {
		t.Fatalf("a preview asked %d times, read the store %d times, sync input %v; want one ask with its 2 requests, no read and 0.19",
			len(asked), h.st.reads, out[1].Price.Input)
	}
	if out := newLaneCache().apply(context.Background(), h.tick(h.pred), preview, "default", exampleTargets()); len(h.pred.asked()) != 1 ||
		!reflect.DeepEqual(out, exampleTargets()) {
		t.Fatal("a job with no id and no preview requests asked the predictor or changed its targets")
	}
}

// A row that does not open, and an embedding row, are left out of the sample; with no request left the predictor is
// not asked, nothing changes and nothing is logged.
func TestSampleSkipsRowsThatDoNotOpen(t *testing.T) {
	h := newLaneHarness(t, 0, laneText)
	good := h.sealedRow(t, 2, "the one request")
	broken := h.sealedRow(t, 0, "sealed for another row")
	broken.ID = core.NewID() // its text was sealed under another row id: it does not open
	sealedEmbed, err := h.env.SealText(h.job.ID, "embed-row", RowText{Embed: &core.EmbedRequest{}})
	if err != nil {
		t.Fatal(err)
	}
	embed := core.BatchRow{JobID: h.job.ID, Seq: 1, ID: "embed-row", Request: sealedEmbed}
	h.st.rows = []core.BatchRow{broken, embed}
	h.pred.answer = []core.LanePrediction{{Lane: core.LaneSync, ReadShare: 0.5}}
	c := newLaneCache()
	if out := c.apply(context.Background(), h.tick(h.pred), h.job, "default", exampleTargets()); !reflect.DeepEqual(out, exampleTargets()) ||
		len(h.pred.asked()) != 0 || h.logs.Len() != 0 {
		t.Fatalf("no request: targets %+v, %d asks, logs %q; want no change, no ask, no log", out, len(h.pred.asked()), h.logs)
	}

	h.st.rows = append(h.st.rows, good)
	c = newLaneCache()
	c.apply(context.Background(), h.tick(h.pred), h.job, "default", exampleTargets())
	asked := h.pred.asked()
	if len(asked) != 1 || len(asked[0].Requests) != 1 || asked[0].Requests[0].Messages[0].Content[0].Text != "the one request" {
		t.Fatalf("asked %+v; want once with the one request that opens", asked)
	}
}

// A sample read that fails leaves the targets as they were, asks no predictor, and logs one Warn line that names
// the cache prediction and the store's error, not the predictor.
func TestSampleReadErrorChangesNothing(t *testing.T) {
	h := newLaneHarness(t, 5, laneText)
	h.st.err = errors.New("the store is away")
	h.pred.answer = []core.LanePrediction{{Lane: core.LaneSync, ReadShare: 0.9}}
	if out := newLaneCache().apply(context.Background(), h.tick(h.pred), h.job, "default", exampleTargets()); !reflect.DeepEqual(out, exampleTargets()) {
		t.Fatalf("a failed sample read changed the targets: %+v", out)
	}
	logs := h.logs.String()
	if len(h.pred.asked()) != 0 || strings.Count(logs, "\n") != 1 || !strings.Contains(logs, "the cache prediction failed") ||
		strings.Contains(logs, "predictor failed") || !strings.Contains(logs, "the store is away") {
		t.Fatalf("%d asks; want none and one Warn line naming the cache prediction and the store's error; logged:\n%s", len(h.pred.asked()), logs)
	}
}

// A prediction cut short because the caller's context ended (the server stops) is neither logged nor kept: the next
// call asks the predictor again.
func TestCancelledPredictionIsNotKept(t *testing.T) {
	h := newLaneHarness(t, 5, laneText)
	slow := &fakePredictor{block: true}
	c := newLaneCache()
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(20*time.Millisecond, cancel)
	if out := c.apply(ctx, h.tick(slow), h.job, "default", exampleTargets()); !reflect.DeepEqual(out, exampleTargets()) {
		t.Fatalf("a cancelled prediction changed the targets: %+v", out)
	}
	if len(c.entries) != 0 || h.logs.Len() != 0 {
		t.Fatalf("a cancelled prediction kept %d entries and logged %q; want none and nothing", len(c.entries), h.logs)
	}
	h.pred.answer = []core.LanePrediction{{Lane: core.LaneSync, ReadShare: 0.9}}
	out := c.apply(context.Background(), h.tick(h.pred), h.job, "default", exampleTargets())
	if len(h.pred.asked()) != 1 || out[1].Price.Input != 0.19 {
		t.Fatalf("after a cancelled prediction: %d asks, sync input %v; want one ask and 0.19", len(h.pred.asked()), out[1].Price.Input)
	}
}

// A scheduler round's predictions share c.roundTime: once spent, the round's other jobs keep their prices, nothing
// is kept for them, and the next round asks for them. A call outside a round (a start check, a preview) has no such
// limit.
func TestRoundPredictionTimeIsCapped(t *testing.T) {
	h := newLaneHarness(t, 5, laneText)
	other := &core.BatchJob{ID: core.NewID(), Project: "p1", Operation: laneJobOp}
	job := h.job
	h.job = other // sealedRow seals for h.job
	h.st.rows = append(h.st.rows, h.sealedRow(t, 0, "a row of another job"))
	h.job = job
	slow := &fakePredictor{block: true} // each ask ends at the 20 ms timeout, past the round's 10 ms
	c := newLaneCache(withTimeout(20*time.Millisecond), func(c *laneCache) { c.roundTime = 10 * time.Millisecond })

	round := withRoundPredictions(context.Background())
	c.apply(round, h.tick(slow), h.job, "default", exampleTargets())
	if out := c.apply(round, h.tick(slow), other, "default", exampleTargets()); !reflect.DeepEqual(out, exampleTargets()) {
		t.Fatalf("the second job of a spent round changed its targets: %+v", out)
	}
	if n := len(slow.asked()); n != 1 {
		t.Fatalf("one round asked %d times, want 1: its prediction time was spent", n)
	}
	if _, ok := c.entries[laneCacheKey{other.ID, "default"}]; ok {
		t.Fatal("a job the round did not ask for was kept")
	}
	c.apply(withRoundPredictions(context.Background()), h.tick(slow), other, "default", exampleTargets())
	if n := len(slow.asked()); n != 2 {
		t.Fatalf("the next round asked %d times in all, want 2", n)
	}
	c.apply(context.Background(), h.tick(slow), other, "v2", exampleTargets())
	c.apply(context.Background(), h.tick(slow), other, "v3", exampleTargets())
	if n := len(slow.asked()); n != 4 {
		t.Fatalf("outside a round: %d asks in all, want 4", n)
	}
	if cacheLanes.roundTime != 10*time.Second {
		t.Fatalf("the scheduler's round time is %v, want 10s", cacheLanes.roundTime)
	}
}

// A prediction that lacks a lane a later group's targets use is asked again for both lanes; a lane the predictor
// answers nothing for is left as it was.
func TestMissingLaneIsAskedAgain(t *testing.T) {
	h := newLaneHarness(t, 10, laneText)
	h.pred.answer = []core.LanePrediction{{Lane: core.LaneSync, ReadShare: 0.9}}
	c := newLaneCache()
	syncOnly := exampleTargets()[1:]
	if out := c.apply(context.Background(), h.tick(h.pred), h.job, "default", syncOnly); out[0].Price.Input != 0.19 {
		t.Fatalf("sync input %v, want 0.19", out[0].Price.Input)
	}
	out := c.apply(context.Background(), h.tick(h.pred), h.job, "default", exampleTargets())
	asked := h.pred.asked()
	if len(asked) != 2 || !slices.Equal(asked[1].Lanes, []string{core.LaneSync, core.LaneBatch}) {
		t.Fatalf("asked %+v; want a second ask for sync and batch", asked)
	}
	if !reflect.DeepEqual(out[0].Price, exampleTargets()[0].Price) || out[1].Price.Input != 0.19 {
		t.Fatalf("batch %+v and sync %+v; want batch unchanged with no prediction and sync at 0.19", out[0].Price, out[1].Price)
	}
	c.apply(context.Background(), h.tick(h.pred), h.job, "default", exampleTargets())
	if n := len(h.pred.asked()); n != 2 {
		t.Fatalf("%d asks, want 2: a lane asked for and not answered is not asked again", n)
	}
}

// At most 1,000 predictions are kept: storing one more drops the oldest, and an expired one goes first.
func TestLaneCacheBounded(t *testing.T) {
	h := newLaneHarness(t, 1, laneText)
	h.pred.answer = []core.LanePrediction{{Lane: core.LaneSync, ReadShare: 0.5}}
	c := newLaneCache()
	start := h.clock.now
	for i := range laneCacheMax + 5 {
		h.clock.now = start.Add(time.Duration(i) * time.Millisecond)
		c.apply(context.Background(), h.tick(h.pred), h.job, fmt.Sprintf("v%d", i), exampleTargets()[1:])
	}
	if n := len(c.entries); n != laneCacheMax {
		t.Fatalf("%d entries kept, want %d", n, laneCacheMax)
	}
	if _, ok := c.entries[laneCacheKey{h.job.ID, "v0"}]; ok {
		t.Fatal("the oldest entry was kept")
	}
	if _, ok := c.entries[laneCacheKey{h.job.ID, fmt.Sprintf("v%d", laneCacheMax+4)}]; !ok {
		t.Fatal("the newest entry was dropped")
	}
	h.clock.now = start.Add(10 * time.Minute)
	c.apply(context.Background(), h.tick(h.pred), h.job, "fresh", exampleTargets()[1:])
	if n := len(c.entries); n != 1 {
		t.Fatalf("%d entries after every other one expired, want 1", n)
	}
}
