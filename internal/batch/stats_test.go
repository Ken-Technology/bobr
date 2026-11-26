// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// statsFake is a core.Store with only the stats reads, the vendor batches in flight and a snapshot: what the
// store answers and how often each read ran.
type statsFake struct {
	core.Store
	mu          sync.Mutex
	chunks      []core.BatchChunkStat
	lanes       []core.LaneStat
	output      int
	inFlight    map[string]int
	snap        *core.Snapshot
	err         error
	chunkLoads  int
	laneLoads   int
	outputLoads int
	confidences []float64
}

func (f *statsFake) BatchChunkStats(_ context.Context, _ string, _ time.Time, confidence float64) ([]core.BatchChunkStat, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.chunkLoads++
	f.confidences = append(f.confidences, confidence)
	return f.chunks, f.err
}

func (f *statsFake) LaneStats(context.Context, string, time.Time, time.Time) ([]core.LaneStat, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.laneLoads++
	return f.lanes, f.err
}

func (f *statsFake) OutputTokensMedian(context.Context, string, string, time.Time) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.outputLoads++
	return f.output, f.err
}

func (f *statsFake) ActiveChunks(context.Context, string) (map[string]int, error) {
	return f.inFlight, nil
}

func (f *statsFake) LoadSnapshot(context.Context, string) (*core.Snapshot, error) { return f.snap, nil }

func (f *statsFake) loads() (chunks, lanes, outputs int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.chunkLoads, f.laneLoads, f.outputLoads
}

// statsClock is a clock the test moves.
type statsClock struct{ now time.Time }

func (c *statsClock) Now() time.Time { return c.now }

// statsDeps are Deps over f with a clock at a fixed time and a log written to buf.
func statsDeps(f *statsFake, buf *bytes.Buffer) (Deps, *statsClock) {
	clk := &statsClock{now: time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)}
	return Deps{Store: f, Registry: registry.New(f, time.Minute, slog.New(slog.DiscardHandler)), Clock: clk,
		Log: slog.New(slog.NewTextHandler(buf, nil))}, clk
}

// statsOf is the Stats step the registered step funcs put in place, over d.
func statsOf(t *testing.T, d Deps) *statsStep {
	t.Helper()
	s, ok := buildSteps(d).Stats.(*statsStep)
	if !ok {
		t.Fatalf("the Stats step is %T, want *statsStep", buildSteps(d).Stats)
	}
	return s
}

var (
	statsBatchA = core.TargetKey{Vendor: "fake-a", VendorModel: "s1", Lane: core.LaneBatch}
	statsSyncA  = core.TargetKey{Vendor: "fake-a", VendorModel: "s1", Lane: core.LaneSync}
	statsFlexA  = core.TargetKey{Vendor: "fake-a", VendorModel: "s1", Lane: core.LaneFlex}
	statsBlock  = core.VendorBatch{ExpectedMinutes: 1, CancelMinutes: 1}
)

// Below 10 samples a target's stats are exactly the default step's priors; from 10 they are the store's numbers,
// and a part with no measure (no uncancelled batch, no failure count) keeps its prior.
func TestStatsPriorsUntilTenSamples(t *testing.T) {
	ctx := context.Background()
	prior := priorStats(core.LaneBatch, statsBlock)
	measured := core.BatchChunkStat{Vendor: "fake-a", VendorModel: "s1", TurnaroundSamples: 8, TurnaroundS: 40,
		TurnaroundP50S: 20, TurnaroundP95S: 45, CancelSamples: 1, CancelS: 30, Attempts: 100, Failed: 30}
	lane := func(l string, samples int, flexAttempts int64) core.LaneStat {
		return core.LaneStat{Vendor: "fake-a", VendorModel: "s1", Lane: l, Samples: samples, LatencyP50MS: 800,
			LatencyP95MS: 2400, FlexAttempts: flexAttempts, FlexBusy: flexAttempts / 4}
	}
	step := func(samples int, chunk core.BatchChunkStat, lanes ...core.LaneStat) *statsStep {
		chunk.Samples = samples
		d, _ := statsDeps(&statsFake{chunks: []core.BatchChunkStat{chunk}, lanes: lanes}, new(bytes.Buffer))
		return statsOf(t, d)
	}

	nine := step(9, measured, lane(core.LaneSync, 9, 0), lane(core.LaneFlex, 9, 9))
	for _, k := range []core.TargetKey{statsBatchA, statsSyncA, statsFlexA} {
		p := priorStats(k.Lane, core.VendorBatch{})
		if k.Lane == core.LaneBatch {
			p = prior
		}
		got := nine.Stats(ctx, "p1", k, "small-1", 0.95, p)
		if want := (priorOnly{}).Stats(ctx, "p1", k, "small-1", 0.95, p); !reflect.DeepEqual(got, want) || got.Source != sourcePrior {
			t.Errorf("%s with 9 samples = %+v, want the default step's %+v", k, got, want)
		}
	}

	ten := step(10, measured, lane(core.LaneSync, 10, 0), lane(core.LaneFlex, 10, 12))
	want := core.TargetStats{Source: sourceMeasured, Samples: 10, TurnaroundS: 40, TurnaroundP50S: 20, TurnaroundP95S: 45,
		CancelS: 30, RowFailRate: 0.3}
	if got := ten.Stats(ctx, "p1", statsBatchA, "small-1", 0.95, prior); got != want {
		t.Errorf("batch with 10 samples = %+v, want %+v", got, want)
	}
	want = core.TargetStats{Source: sourceMeasured, Samples: 10, LatencyP50MS: 800, LatencyP95MS: 2400}
	if got := ten.Stats(ctx, "p1", statsSyncA, "small-1", 0.95, priorStats(core.LaneSync, core.VendorBatch{})); got != want {
		t.Errorf("sync with 10 samples = %+v, want %+v", got, want)
	}
	want.FlexBusyRate = 0.25
	if got := ten.Stats(ctx, "p1", statsFlexA, "small-1", 0.95, priorStats(core.LaneFlex, core.VendorBatch{})); got != want {
		t.Errorf("flex with 10 samples and 12 attempts = %+v, want %+v", got, want)
	}
	other := core.TargetKey{Vendor: "fake-a", VendorModel: "s2", Lane: core.LaneBatch}
	if got := ten.Stats(ctx, "p1", other, "small-1", 0.95, prior); got != prior {
		t.Errorf("another vendor model = %+v, want its prior", got)
	}

	// Measured, but every batch was cancelled and no row was attempted: the turnaround stays the prior.
	allCanceled := core.BatchChunkStat{Vendor: "fake-a", VendorModel: "s1", CancelSamples: 10, CancelS: 90}
	want = prior
	want.Source, want.Samples, want.CancelS = sourceMeasured, 10, 90
	if got := step(10, allCanceled).Stats(ctx, "p1", statsBatchA, "small-1", 0.95, prior); got != want {
		t.Errorf("10 cancelled batches = %+v, want %+v", got, want)
	}
}

// A target with no samples gets its priors: the vendor's expected minutes (its window when 0, 24 hours when that
// is 0 too) and cancel minutes (10 when 0), sync latency 5 s and 20 s, flex 10 s and 40 s.
func TestStatsPriorValues(t *testing.T) {
	ctx := context.Background()
	d, _ := statsDeps(&statsFake{}, new(bytes.Buffer))
	s := statsOf(t, d)
	for _, tc := range []struct {
		name string
		k    core.TargetKey
		vb   core.VendorBatch
		want core.TargetStats
	}{
		{"expected_minutes 1", statsBatchA, statsBlock,
			core.TargetStats{Source: sourcePrior, TurnaroundS: 60, TurnaroundP50S: 60, TurnaroundP95S: 60, CancelS: 60}},
		{"no minutes and no window", statsBatchA, core.VendorBatch{},
			core.TargetStats{Source: sourcePrior, TurnaroundS: 86400, TurnaroundP50S: 86400, TurnaroundP95S: 86400, CancelS: 600}},
		{"a 2-hour window", statsBatchA, core.VendorBatch{WindowHours: 2},
			core.TargetStats{Source: sourcePrior, TurnaroundS: 7200, TurnaroundP50S: 7200, TurnaroundP95S: 7200, CancelS: 600}},
		{"sync", statsSyncA, core.VendorBatch{}, core.TargetStats{Source: sourcePrior, LatencyP50MS: 5000, LatencyP95MS: 20000}},
		{"flex", statsFlexA, core.VendorBatch{}, core.TargetStats{Source: sourcePrior, LatencyP50MS: 10000, LatencyP95MS: 40000}},
	} {
		if got := s.Stats(ctx, "p1", tc.k, "small-1", 0.95, priorStats(tc.k.Lane, tc.vb)); got != tc.want {
			t.Errorf("%s: %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

// One load serves a project's every target for 5 minutes at one confidence; another confidence loads apart, and
// output tokens are cached per operation the same way.
func TestStatsCache(t *testing.T) {
	ctx := context.Background()
	f := &statsFake{output: 180}
	d, clk := statsDeps(f, new(bytes.Buffer))
	s := statsOf(t, d)
	prior := priorStats(core.LaneBatch, statsBlock)
	s.Stats(ctx, "p1", statsBatchA, "small-1", 0.95, prior)
	clk.now = clk.now.Add(4*time.Minute + 59*time.Second)
	s.Stats(ctx, "p1", statsSyncA, "small-1", 0.95, prior)
	if c, l, _ := f.loads(); c != 1 || l != 1 {
		t.Fatalf("two calls within 5 minutes: %d chunk and %d lane loads, want 1 each", c, l)
	}
	s.Stats(ctx, "p1", statsBatchA, "small-1", 0.9, prior)
	if c, _, _ := f.loads(); c != 2 || !reflect.DeepEqual(f.confidences, []float64{0.95, 0.9}) {
		t.Fatalf("another confidence: %d loads at %v, want 2 at 0.95 and 0.9", c, f.confidences)
	}
	s.Stats(ctx, "p2", statsBatchA, "small-1", 0.95, prior)
	if c, _, _ := f.loads(); c != 3 {
		t.Fatalf("another project: %d loads, want 3", c)
	}
	clk.now = clk.now.Add(time.Second) // 5 minutes after the first load
	s.Stats(ctx, "p1", statsBatchA, "small-1", 0.95, prior)
	if c, l, _ := f.loads(); c != 4 || l != 4 {
		t.Fatalf("after 5 minutes: %d chunk and %d lane loads, want 4 each", c, l)
	}

	if n := s.OutputTokens(ctx, "p1", "support.reply"); n != 180 {
		t.Errorf("OutputTokens = %d, want 180", n)
	}
	clk.now = clk.now.Add(4 * time.Minute)
	s.OutputTokens(ctx, "p1", "support.reply")
	if _, _, o := f.loads(); o != 1 {
		t.Fatalf("output tokens twice within 5 minutes: %d loads, want 1", o)
	}
	s.OutputTokens(ctx, "p1", "support.other")
	clk.now = clk.now.Add(time.Minute)
	s.OutputTokens(ctx, "p1", "support.reply")
	if _, _, o := f.loads(); o != 3 {
		t.Fatalf("another operation, then 5 minutes: %d loads, want 3", o)
	}
}

// A load that fails serves the priors, logs one Warn line, and is not tried again for 30 seconds; nor is a failed
// output-token read, which answers 0.
func TestStatsLoadError(t *testing.T) {
	ctx := context.Background()
	f := &statsFake{err: errors.New("the database is away"), output: 99,
		chunks: []core.BatchChunkStat{{Vendor: "fake-a", VendorModel: "s1", Samples: 50, TurnaroundSamples: 50, TurnaroundS: 5}}}
	var buf bytes.Buffer
	d, clk := statsDeps(f, &buf)
	s := statsOf(t, d)
	prior := priorStats(core.LaneBatch, statsBlock)
	for range 3 {
		if got := s.Stats(ctx, "p1", statsBatchA, "small-1", 0.95, prior); got != prior {
			t.Fatalf("a failed load = %+v, want the prior %+v", got, prior)
		}
		clk.now = clk.now.Add(9 * time.Second)
	}
	if c, _, _ := f.loads(); c != 1 {
		t.Fatalf("within 30 seconds of a failed load: %d loads, want 1", c)
	}
	if n := strings.Count(buf.String(), "level=WARN"); n != 1 || !strings.Contains(buf.String(), "batch stats: the database is away") {
		t.Fatalf("log = %q, want one Warn line naming the error", buf.String())
	}
	clk.now = clk.now.Add(3 * time.Second) // 30 seconds after the failed load
	s.Stats(ctx, "p1", statsBatchA, "small-1", 0.95, prior)
	if c, _, _ := f.loads(); c != 2 {
		t.Fatalf("30 seconds after a failed load: %d loads, want 2", c)
	}

	if n := s.OutputTokens(ctx, "p1", "support.reply"); n != 0 {
		t.Errorf("a failed output-token read = %d, want 0", n)
	}
	clk.now = clk.now.Add(29 * time.Second)
	s.OutputTokens(ctx, "p1", "support.reply")
	if _, _, o := f.loads(); o != 1 {
		t.Errorf("within 30 seconds of a failed read: %d reads, want 1", o)
	}

	// A load cut short by its caller's context is neither logged nor kept.
	f.mu.Lock()
	f.err = context.Canceled
	f.mu.Unlock()
	buf.Reset()
	clk.now = clk.now.Add(time.Hour)
	cut, cancel := context.WithCancel(ctx)
	cancel()
	s.Stats(cut, "p1", statsBatchA, "small-1", 0.95, prior)
	s.Stats(cut, "p1", statsBatchA, "small-1", 0.95, prior)
	if c, _, _ := f.loads(); c != 4 || buf.Len() != 0 {
		t.Errorf("cancelled loads: %d loads and log %q, want each tried and nothing logged", c, buf.String())
	}
}

// The demo route listed in model name order and route order, each tier's entries in order, filtered by model and
// by vendor; a batch entry shows its vendor's batches in flight and effective max_active (a block's 0 as 20),
// and a sync or flex entry 0 for both. A vendor with no batch block has no batch entry to list.
func TestBatchTargetsList(t *testing.T) {
	ctx := context.Background()
	entry := func(vendor, model, lane string) core.RouteVendor {
		return core.RouteVendor{Vendor: vendor, VendorModel: model, Lane: lane}
	}
	f := &statsFake{
		inFlight: map[string]int{"fake-a": 3},
		chunks:   []core.BatchChunkStat{{Vendor: "fake-a", VendorModel: "s1", Samples: 12, TurnaroundSamples: 12, TurnaroundS: 40}},
		snap: &core.Snapshot{Project: "p1",
			Vendors: map[string]core.VendorSpec{
				"fake-a": {Adapter: "openai", Batch: &core.VendorBatch{ExpectedMinutes: 1, CancelMinutes: 1}},
				"fake-b": {Adapter: "anthropic", Batch: &core.VendorBatch{API: "anthropic", MaxActive: 5}},
				"fake-c": {Adapter: "openai"},
			},
			Models: map[string]core.ModelSpec{
				"small-1": {Route: []core.Tier{
					{Vendors: []core.RouteVendor{entry("fake-a", "s1", ""), entry("fake-a", "s1", core.LaneFlex), entry("fake-a", "s1", core.LaneBatch)}},
					{Vendors: []core.RouteVendor{entry("fake-b", "small-one", core.LaneSync), entry("fake-b", "small-one", core.LaneBatch)}},
				}},
				"emb-1": {Route: []core.Tier{{Vendors: []core.RouteVendor{entry("fake-a", "e1", core.LaneSync), entry("fake-a", "e1", core.LaneBatch)}}}},
				"z-1":   {Route: []core.Tier{{Vendors: []core.RouteVendor{entry("fake-c", "z", core.LaneSync), entry("fake-c", "z", core.LaneBatch)}}}},
			}},
	}
	d, _ := statsDeps(f, new(bytes.Buffer))
	part := targetsPart{e: &Env{Deps: d, Steps: buildSteps(d)}}
	list := func(filter core.TargetFilter) []core.TargetView {
		t.Helper()
		out, err := part.Targets(ctx, "p1", filter)
		if err != nil {
			t.Fatalf("Targets(%+v): %v", filter, err)
		}
		return out
	}
	names := func(views []core.TargetView) []string {
		out := []string{}
		for _, v := range views {
			out = append(out, v.Model+" "+v.Target.String()+" "+v.Target.VendorModel)
		}
		return out
	}

	all := list(core.TargetFilter{})
	want := []string{"emb-1 fake-a@sync e1", "emb-1 fake-a@batch e1", "small-1 fake-a@sync s1", "small-1 fake-a@flex s1",
		"small-1 fake-a@batch s1", "small-1 fake-b@sync small-one", "small-1 fake-b@batch small-one", "z-1 fake-c@sync z"}
	if !reflect.DeepEqual(names(all), want) {
		t.Fatalf("targets\n got %q\nwant %q", names(all), want)
	}
	for _, v := range all {
		inFlight, maxActive, tier := 0, 0, 0
		switch v.Target.String() {
		case "fake-a@batch":
			inFlight, maxActive = 3, 20
		case "fake-b@batch":
			maxActive = 5
		}
		if v.Target.Vendor == "fake-b" {
			tier = 1
		}
		if v.InFlight != inFlight || v.MaxActive != maxActive || v.Tier != tier {
			t.Errorf("%s %s: in flight %d, max active %d, tier %d; want %d, %d, %d", v.Model, v.Target, v.InFlight, v.MaxActive, v.Tier,
				inFlight, maxActive, tier)
		}
	}
	measuredA, emb, flexA := all[4].Stats, all[1].Stats, all[3].Stats
	if measuredA.Source != sourceMeasured || measuredA.Samples != 12 || measuredA.TurnaroundS != 40 {
		t.Errorf("small-1 fake-a@batch = %+v, want measured over 12 samples", measuredA)
	}
	if want := priorStats(core.LaneBatch, statsBlock); emb != want {
		t.Errorf("emb-1 fake-a@batch (e1, not measured) = %+v, want the prior %+v", emb, want)
	}
	if want := priorStats(core.LaneFlex, core.VendorBatch{}); flexA != want {
		t.Errorf("small-1 fake-a@flex = %+v, want the prior %+v", flexA, want)
	}
	for _, c := range f.confidences {
		if c != defaultConfidence {
			t.Errorf("stats read at confidence %v, want %v", c, defaultConfidence)
		}
	}

	if got, want := names(list(core.TargetFilter{Model: "small-1", Vendor: "fake-a"})),
		[]string{"small-1 fake-a@sync s1", "small-1 fake-a@flex s1", "small-1 fake-a@batch s1"}; !reflect.DeepEqual(got, want) {
		t.Errorf("model small-1, vendor fake-a: %q, want %q", got, want)
	}
	if got, want := names(list(core.TargetFilter{Vendor: "fake-b"})),
		[]string{"small-1 fake-b@sync small-one", "small-1 fake-b@batch small-one"}; !reflect.DeepEqual(got, want) {
		t.Errorf("vendor fake-b: %q, want %q", got, want)
	}
	if got := list(core.TargetFilter{Vendor: "fake-x"}); got == nil || len(got) != 0 {
		t.Errorf("no target: %#v, want an empty list", got)
	}
	if _, err := part.Targets(ctx, "p1", core.TargetFilter{Model: "big-9"}); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("an unknown model: %v, want ErrNotFound", err)
	}

	// The part reads the Stats step in use when it runs: a step put in place later is seen.
	part.e.Steps.Stats = priorOnly{}
	if got := list(core.TargetFilter{Model: "small-1"})[2].Stats; got != priorStats(core.LaneBatch, statsBlock) {
		t.Errorf("after the step is replaced: %+v, want the prior", got)
	}
}
