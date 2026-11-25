// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptcache

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/promptcache/sim"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// laneNow is the clock of every lanes test: fixed, never the wall clock.
var laneNow = time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)

type laneClock struct{ now time.Time }

func (c laneClock) Now() time.Time { return c.now }

// laneRegistry answers the snapshot of project demo.
type laneRegistry struct{ snap *core.Snapshot }

func (r laneRegistry) Snapshot(project string) (*core.Snapshot, error) {
	if project != "demo" {
		return nil, core.Errorf(core.ErrNotFound, "project %s not found", project)
	}
	return r.snap, nil
}

// laneRules is the prompt cache of every fake-a entry.
var laneRules = core.PromptCacheRules{Mode: core.PromptCacheAuto, BlockTokens: 64, MinTokens: 256, TTLSeconds: 2}

// laneSnapshot is project demo: vendors fake-a (openai) and fake-b (anthropic), model small-1 with a sync
// entry on fake-a, then a tier with a flex entry on fake-a at its own price and a batch entry on fake-b,
// and operation support.reply in group support.
func laneSnapshot() *core.Snapshot {
	rules := laneRules
	model := core.ModelSpec{
		Types:        []core.OperationType{core.TypeChat},
		Capabilities: core.Capabilities{PromptCache: true},
		Price:        core.Price{Input: 1, CacheRead: 0.1, CacheWrite: 1.25},
		Route: []core.Tier{
			{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "small-1", PromptCacheRules: &rules}}},
			{Vendors: []core.RouteVendor{
				{Vendor: "fake-a", VendorModel: "small-1", Lane: core.LaneFlex, PromptCacheRules: &rules,
					Price: &core.Price{Input: 0.5, CacheRead: 0.05, CacheWrite: 0.625}},
				{Vendor: "fake-b", VendorModel: "small-1", Lane: core.LaneBatch},
			}},
		},
	}
	return &core.Snapshot{
		Project: "demo",
		Vendors: map[string]core.VendorSpec{"fake-a": {Adapter: "openai"}, "fake-b": {Adapter: "anthropic"}},
		Models:  map[string]core.ModelSpec{"small-1": model},
		Groups:  map[string]core.GroupSpec{"support": {}},
		Operations: map[string]core.OperationSpec{
			"support.reply": {Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: "small-1"}},
		},
	}
}

// laneSeen is one call of the fake fingerprinter.
type laneSeen struct {
	callID string
	req    *core.Request
	key    string // req.PromptCacheKey at the call
}

// laneFingerprinter gives each request 4,096 bytes whose first 3,072 are equal across requests and whose
// rest is the request's own, and nil for a request whose first message is "skip".
type laneFingerprinter struct {
	mu   sync.Mutex
	seen []laneSeen
}

func (f *laneFingerprinter) Fingerprint(_ context.Context, in core.PlanInput, req *core.Request) *core.Fingerprint {
	f.mu.Lock()
	f.seen = append(f.seen, laneSeen{callID: in.CallID, req: req, key: req.PromptCacheKey})
	f.mu.Unlock()
	if laneText(req) == "skip" {
		return nil
	}
	n, _ := strconv.Atoi(strings.TrimPrefix(in.CallID, "predict-"))
	return &core.Fingerprint{CallID: in.CallID, PromptBytes: 4096, Signature: 1, Marks: laneMarks(n)}
}

// laneMarks is the marks of request n: 3,072 shared bytes, then 1,024 of its own.
func laneMarks(n int) []core.Mark { return sim.SyntheticMarks(3072, 1024, 1, uint64(n)) }

func laneText(req *core.Request) string {
	if len(req.Messages) == 0 || len(req.Messages[0].Content) == 0 {
		return ""
	}
	return req.Messages[0].Content[0].Text
}

// laneSource has plan rec for (demo, support.reply, default) when ok.
type laneSource struct {
	rec core.CachePlanRecord
	ok  bool
}

func (s laneSource) Plan(project, operation, variant string) (core.CachePlanRecord, bool) {
	if !s.ok || project != "demo" || operation != "support.reply" || variant != core.DefaultVariant {
		return core.CachePlanRecord{}, false
	}
	return s.rec, true
}

// laneApplied is one call of the fake applier.
type laneApplied struct {
	plan int64
	req  *core.Request
}

// laneApplier sets PromptCacheKey "planned" on the request and returns the plan's id.
type laneApplier struct {
	mu    sync.Mutex
	calls []laneApplied
}

func (a *laneApplier) Apply(_ context.Context, _ core.PlanInput, plan *core.CachePlanRecord, _ *core.Fingerprint, req *core.Request, _ *core.RouteHints) int64 {
	a.mu.Lock()
	a.calls = append(a.calls, laneApplied{plan: plan.ID, req: req})
	a.mu.Unlock()
	req.PromptCacheKey = "planned"
	return plan.ID
}

// laneFixture is a predictor on a fresh ledger, with the fakes it was built on.
type laneFixture struct {
	st    core.Store
	fp    *laneFingerprinter
	apply *laneApplier
	src   laneSource
}

func newLaneFixture(t *testing.T) *laneFixture {
	return &laneFixture{st: testdb.Store(t), fp: &laneFingerprinter{}, apply: &laneApplier{}}
}

// lanes builds a new predictor, so nothing it kept from an earlier one carries over.
func (f *laneFixture) lanes() *Lanes {
	chain := Chain{Fingerprint: f.fp, Source: f.src, Apply: f.apply, Hold: NoHold{}, Record: NoRecord{}}
	return NewLanes(f.st, laneRegistry{laneSnapshot()}, chain, laneClock{laneNow}, slog.New(slog.DiscardHandler))
}

// laneRequests is n requests, each with its own text.
func laneRequests(n int) []*core.Request {
	out := make([]*core.Request, n)
	for i := range out {
		out[i] = laneRequest("question " + strconv.Itoa(i+1))
	}
	return out
}

func laneRequest(text string) *core.Request {
	return &core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: text}}}}}
}

func lanePredict(t *testing.T, l *Lanes, n int, lanes ...string) []core.LanePrediction {
	t.Helper()
	rows, err := l.Predict(context.Background(), core.CachePredictInput{Project: "demo", Operation: "support.reply",
		Requests: laneRequests(n), Lanes: lanes})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != len(lanes) {
		t.Fatalf("%d rows, want %d", len(rows), len(lanes))
	}
	for i, r := range rows {
		if r.Lane != lanes[i] {
			t.Fatalf("row %d is lane %s, want %s", i, r.Lane, lanes[i])
		}
	}
	return rows
}

// laneWantSim is what sim's schedule mode gives for n fake requests on fake-a: read and write tokens, each
// summed over the calls and rounded once.
func laneWantSim(t *testing.T, n, slots int, latency time.Duration) (read, write int64) {
	t.Helper()
	calls := make([]sim.Call, n)
	for i := range calls {
		calls[i] = sim.Call{ID: strconv.Itoa(i + 1), Vendor: "fake-a", Latency: latency, PromptBytes: 4096,
			Marks: laneMarks(i + 1), Signature: 1}
	}
	r, err := sim.Run(sim.Input{Calls: calls, Options: sim.Options{Mode: sim.ModeSchedule, Slots: slots},
		Vendors: map[string]sim.Vendor{"fake-a": {Adapter: "openai", Rules: laneRules, Replicas: 1, Stickiness: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	return int64(math.Round(r.ReadTokens)), int64(math.Round(r.WriteTokens + r.WriteLongTokens))
}

// laneWantCost is the cost formula with a short write.
func laneWantCost(p core.Price, prompt, read, write int64) float64 {
	return (float64(prompt-read-write)*p.Input + float64(read)*p.CacheRead + float64(write)*p.CacheWrite) / 1e6
}

func laneNear(a, b float64) bool { return math.Abs(a-b) <= 1e-12 }

// laneWantRow checks a row's tokens, shares and cost.
func laneWantRow(t *testing.T, r core.LanePrediction, calls int, read, write int64, cost *float64) {
	t.Helper()
	prompt := int64(calls) * 1024
	if r.Calls != calls || r.PromptTokens != prompt || r.ReadTokens != read || r.WriteTokens != write {
		t.Errorf("%s: calls %d prompt %d read %d write %d, want %d %d %d %d", r.Lane, r.Calls, r.PromptTokens,
			r.ReadTokens, r.WriteTokens, calls, prompt, read, write)
	}
	if !laneNear(r.ReadShare, float64(read)/float64(prompt)) || !laneNear(r.WriteShare, float64(write)/float64(prompt)) {
		t.Errorf("%s: shares %g %g, want %g %g", r.Lane, r.ReadShare, r.WriteShare, float64(read)/float64(prompt),
			float64(write)/float64(prompt))
	}
	switch {
	case cost == nil && r.InputCostUSD != nil:
		t.Errorf("%s: input cost %g, want null", r.Lane, *r.InputCostUSD)
	case cost != nil && (r.InputCostUSD == nil || !laneNear(*r.InputCostUSD, *cost)):
		t.Errorf("%s: input cost %v, want %g", r.Lane, r.InputCostUSD, *cost)
	}
}

func TestLanesValidate(t *testing.T) {
	l := newLaneFixture(t).lanes()
	withNil := laneRequests(5)
	withNil[3] = nil
	for _, c := range []struct {
		name string
		in   core.CachePredictInput
		want string
	}{
		{"no operation", core.CachePredictInput{Requests: laneRequests(1), Lanes: []string{"sync"}}, "operation is required"},
		{"no requests", core.CachePredictInput{Operation: "support.reply", Lanes: []string{"sync"}}, "requests: give 1 to 10000, got 0"},
		{"too many requests", core.CachePredictInput{Operation: "support.reply", Requests: make([]*core.Request, 10001), Lanes: []string{"sync"}},
			"requests: give 1 to 10000, got 10001"},
		{"a nil request", core.CachePredictInput{Operation: "support.reply", Requests: withNil, Lanes: []string{"sync"}}, "requests[3] is empty"},
		{"no lanes", core.CachePredictInput{Operation: "support.reply", Requests: laneRequests(1)}, "lanes: give 1 to 3 of sync, flex, batch"},
		{"an unknown lane", core.CachePredictInput{Operation: "support.reply", Requests: laneRequests(1), Lanes: []string{"sync", "fast"}},
			`lanes: "fast" is not sync, flex or batch`},
		{"a lane twice", core.CachePredictInput{Operation: "support.reply", Requests: laneRequests(1), Lanes: []string{"sync", "batch", "sync"}},
			"lanes: sync is listed twice"},
	} {
		c.in.Project = "demo"
		_, err := l.Predict(context.Background(), c.in)
		if !errors.Is(err, core.ErrInvalid) || err.Error() != c.want {
			t.Errorf("%s: %v, want invalid %q", c.name, err, c.want)
		}
	}
	for _, in := range []core.CachePredictInput{
		{Project: "demo", Operation: "support.nope", Requests: laneRequests(1), Lanes: []string{"sync"}},
		{Project: "demo", Operation: "support.reply", Variant: "nope", Requests: laneRequests(1), Lanes: []string{"sync"}},
	} {
		if _, err := l.Predict(context.Background(), in); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("operation %s variant %q: %v, want not found", in.Operation, in.Variant, err)
		}
	}
}

func TestLanesNoFingerprint(t *testing.T) {
	l := newLaneFixture(t).lanes()
	in := core.CachePredictInput{Project: "demo", Operation: "support.reply", Lanes: []string{"sync"},
		Requests: []*core.Request{laneRequest("skip"), laneRequest("skip")}}
	_, err := l.Predict(context.Background(), in)
	want := "none of the requests could be fingerprinted: is cache.predict off for this operation, or is fingerprinting not on this server yet?"
	if !errors.Is(err, core.ErrInvalid) || err.Error() != want {
		t.Fatalf("all nil: %v, want invalid %q", err, want)
	}
	in.Requests = []*core.Request{laneRequest("one"), laneRequest("skip"), laneRequest("three")}
	rows, err := l.Predict(context.Background(), in)
	if err != nil || len(rows) != 1 || rows[0].Calls != 2 || rows[0].PromptTokens != 2048 {
		t.Fatalf("one of three nil: %+v %v, want 2 calls of 1,024 tokens", rows, err)
	}
}

func TestLanesSync(t *testing.T) {
	r := lanePredict(t, newLaneFixture(t).lanes(), 20, core.LaneSync)[0]
	read, write := laneWantSim(t, 20, 1, 2000*time.Millisecond)
	// By hand: the first call writes its 1,024 tokens; each next one starts as the last ends, reads the
	// 768 shared tokens and writes its own 256.
	if read != 19*768 || write != 1024+19*256 {
		t.Fatalf("sim gives read %d write %d, want %d %d", read, write, 19*768, 1024+19*256)
	}
	cost := laneWantCost(core.Price{Input: 1, CacheRead: 0.1, CacheWrite: 1.25}, 20*1024, read, write)
	laneWantRow(t, r, 20, read, write, &cost)
	if r.Estimate {
		t.Error("the sync row is an estimate")
	}
}

// laneRow is an ok sync call of support.reply on fake-a at at, latency ms long.
func laneRow(at time.Time, latency int64) core.CallRow {
	id := core.NewID()
	return core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "demo", StartedAt: at, Operation: "support.reply",
		Group: "support", Variant: core.DefaultVariant, Type: core.TypeChat, Model: "small-1", Vendor: "fake-a",
		VendorModel: "small-1", Status: "ok", CostSource: core.CostPriceTable, LatencyMS: latency,
		CacheStatus: core.CacheOff, Trusted: true, Source: core.SourceGateway, Lane: core.LaneSync}
}

func laneInsert(t *testing.T, st core.Store, rows []core.CallRow) {
	t.Helper()
	if n, err := st.InsertCalls(context.Background(), rows); err != nil || n != int64(len(rows)) {
		t.Fatalf("insert: %d %v", n, err)
	}
}

func TestLanesRecordedTiming(t *testing.T) {
	f := newLaneFixture(t)
	var rows []core.CallRow
	start := laneNow.Add(-50 * time.Minute)
	for g := range 10 { // 40 calls: 4 at once, a group every 2 seconds, 800 ms each
		for range 4 {
			rows = append(rows, laneRow(start.Add(time.Duration(g)*2*time.Second), 800))
		}
	}
	// Rows that would change the timing if they counted: each a burst of 50 at once, 5 s long.
	burst := func(at time.Time, edit func(*core.CallRow)) {
		for range 50 {
			r := laneRow(at, 5000)
			edit(&r)
			rows = append(rows, r)
		}
	}
	burst(laneNow.Add(-8*24*time.Hour), func(*core.CallRow) {})
	burst(laneNow.Add(-30*time.Minute), func(r *core.CallRow) { r.Operation = "support.summary" })
	burst(laneNow.Add(-30*time.Minute), func(r *core.CallRow) { r.Lane = core.LaneBatch })
	burst(laneNow.Add(-30*time.Minute), func(r *core.CallRow) { r.Status, r.ErrorKind = "error", core.ErrServer })
	laneInsert(t, f.st, rows)

	l := f.lanes()
	got := l.laneTiming(context.Background(), "demo", "support.reply")
	if got.slots != 4 || got.latency != 800*time.Millisecond || got.firstByte != 0 {
		t.Fatalf("timing %+v, want 4 slots and 800 ms, no first byte", got)
	}
	r := lanePredict(t, l, 20, core.LaneSync)[0]
	read, write := laneWantSim(t, 20, 4, 800*time.Millisecond)
	cost := laneWantCost(core.Price{Input: 1, CacheRead: 0.1, CacheWrite: 1.25}, 20*1024, read, write)
	laneWantRow(t, r, 20, read, write, &cost)
	if empty := newLaneFixture(t).lanes().laneTiming(context.Background(), "demo", "support.reply"); empty.slots != 1 ||
		empty.latency != 2000*time.Millisecond {
		t.Errorf("empty ledger timing %+v, want 1 slot and 2,000 ms", empty)
	}
}

func TestLanesFlex(t *testing.T) {
	rows := lanePredict(t, newLaneFixture(t).lanes(), 20, core.LaneFlex, core.LaneSync)
	read, write := laneWantSim(t, 20, 1, 4000*time.Millisecond)
	cost := laneWantCost(core.Price{Input: 0.5, CacheRead: 0.05, CacheWrite: 0.625}, 20*1024, read, write)
	laneWantRow(t, rows[0], 20, read, write, &cost)
	if rows[1].InputCostUSD == nil || laneNear(*rows[1].InputCostUSD, cost) {
		t.Errorf("the sync row costs %v, want the model's price, not the flex entry's %g", rows[1].InputCostUSD, cost)
	}
}

// laneUsageRows is n ok rows of fake-b in lane, each of 1,000 prompt tokens of which read are cache reads.
func laneUsageRows(n int, lane string, read int64) []core.CallRow {
	rows := make([]core.CallRow, n)
	for i := range rows {
		r := laneRow(laneNow.Add(-time.Duration(i+1)*time.Hour), 1000)
		r.Operation, r.Vendor, r.Lane = "support.summary", "fake-b", lane
		r.Usage = core.Usage{InputTokens: 1000 - read, CacheReadTokens: read, OutputTokens: 10}
		rows[i] = r
	}
	return rows
}

func TestLanesBatchFactor(t *testing.T) {
	f := newLaneFixture(t)
	rows := lanePredict(t, f.lanes(), 20, core.LaneBatch, core.LaneSync)
	batch, syncRow := rows[0], rows[1]
	read := int64(math.Round(float64(syncRow.ReadTokens) * 0.5))
	laneWantRow(t, batch, 20, read, syncRow.WriteTokens, nil)
	if !batch.Estimate {
		t.Error("with no batch rows, estimate is false")
	}
	if syncRow.Estimate {
		t.Error("the sync row is an estimate")
	}

	laneInsert(t, f.st, append(laneUsageRows(250, core.LaneBatch, 240), laneUsageRows(250, core.LaneSync, 600)...))
	l := f.lanes()
	if f := l.laneBatchFactor(context.Background(), "demo", "fake-b"); !laneNear(f.factor, 0.4) || f.estimate {
		t.Fatalf("factor %g estimate %v, want 0.4 and false", f.factor, f.estimate)
	}
	batch = lanePredict(t, l, 20, core.LaneBatch)[0]
	laneWantRow(t, batch, 20, int64(math.Round(float64(syncRow.ReadTokens)*0.4)), syncRow.WriteTokens, nil)
	if batch.Estimate {
		t.Error("with 250 batch rows, estimate is true")
	}
	// Under 200 batch rows the factor stays the default.
	g := newLaneFixture(t)
	laneInsert(t, g.st, append(laneUsageRows(199, core.LaneBatch, 240), laneUsageRows(250, core.LaneSync, 600)...))
	if f := g.lanes().laneBatchFactor(context.Background(), "demo", "fake-b"); f.factor != 0.5 || !f.estimate {
		t.Errorf("199 batch rows: factor %g estimate %v, want 0.5 and true", f.factor, f.estimate)
	}
}

func TestLanesPlanInForce(t *testing.T) {
	f := newLaneFixture(t)
	f.src = laneSource{rec: core.CachePlanRecord{ID: 7, Project: "demo", Operation: "support.reply",
		Variant: core.DefaultVariant, Plan: core.CachePlan{TTL: core.CacheTTLLong}, Active: true}, ok: true}
	reqs := laneRequests(3)
	if _, err := f.lanes().Predict(context.Background(), core.CachePredictInput{Project: "demo", Operation: "support.reply",
		Requests: reqs, Lanes: []string{core.LaneSync}}); err != nil {
		t.Fatal(err)
	}
	if len(f.apply.calls) != 3 || len(f.fp.seen) != 6 {
		t.Fatalf("%d applies and %d fingerprints, want 3 and 6", len(f.apply.calls), len(f.fp.seen))
	}
	for i, req := range reqs {
		a, first, second := f.apply.calls[i], f.fp.seen[2*i], f.fp.seen[2*i+1]
		if a.plan != 7 || a.req == req {
			t.Errorf("request %d: applied plan %d on the caller's request %v, want plan 7 on a copy", i, a.plan, a.req == req)
		}
		if req.PromptCacheKey != "" {
			t.Errorf("request %d: the caller's request has key %q after Predict", i, req.PromptCacheKey)
		}
		if first.req != req || second.req != a.req || second.key != "planned" {
			t.Errorf("request %d: fingerprinted %p then %p (key %q), want %p then the applied copy %p", i, first.req,
				second.req, second.key, req, a.req)
		}
		if want := "predict-" + strconv.Itoa(i+1); first.callID != want || second.callID != want {
			t.Errorf("request %d: call ids %s and %s, want %s", i, first.callID, second.callID, want)
		}
	}

	g := newLaneFixture(t)
	lanePredict(t, g.lanes(), 3, core.LaneSync)
	if len(g.apply.calls) != 0 || len(g.fp.seen) != 3 {
		t.Errorf("no plan: %d applies and %d fingerprints, want 0 and 3", len(g.apply.calls), len(g.fp.seen))
	}
}

func TestLanesCost(t *testing.T) {
	p := core.Price{Input: 1, CacheRead: 0.1, CacheWrite: 1.25, CacheWriteLong: 2}
	for _, c := range []struct {
		name  string
		p     core.Price
		long  bool
		want  float64
		write int64
	}{
		{"short", p, false, (500*1 + 300*0.1 + 200*1.25) / 1e6, 200},
		{"long", p, true, (500*1 + 300*0.1 + 200*2.0) / 1e6, 200},
		{"long with no long price bills at cache write", core.Price{Input: 1, CacheRead: 0.1, CacheWrite: 1.25}, true, (500*1 + 300*0.1 + 200*1.25) / 1e6, 200},
		{"no cache prices bill at input", core.Price{Input: 1}, true, 1000 / 1e6, 200},
		{"more read and written than the prompt", p, false, (300*0.1 + 800*1.25) / 1e6, 800},
	} {
		if got := laneCost(c.p, 1000, 300, c.write, c.long); !laneNear(got, c.want) {
			t.Errorf("%s: %g, want %g", c.name, got, c.want)
		}
	}
}

func TestLanesFast(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	start := time.Now()
	rows, err := newLaneFixture(t).lanes().Predict(ctx, core.CachePredictInput{Project: "demo", Operation: "support.reply",
		Requests: laneRequests(100), Lanes: []string{core.LaneSync, core.LaneFlex, core.LaneBatch}})
	if err != nil || len(rows) != 3 {
		t.Fatalf("%+v %v, want three rows", rows, err)
	}
	if took := time.Since(start); took >= 2*time.Second {
		t.Errorf("took %s, want under 2 s", took)
	}
}
