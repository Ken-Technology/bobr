// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptcache

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/promptcache/sim"
	"github.com/Ken-Technology/bobr/internal/store"
)

// leversT0 is when the first test call starts; the clock reads a day later.
var leversT0 = time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC)

// The vendors' cache rules and the models' prices, shaped like the acceptance setup.
var (
	leversPriceA = core.Price{Input: 1, CacheRead: 0.1, CacheWrite: 1.25}
	leversPriceB = core.Price{Input: 3, CacheRead: 0.3, CacheWrite: 3.75, CacheWriteLong: 6}
)

func leversRulesA() *core.PromptCacheRules {
	return &core.PromptCacheRules{Mode: core.PromptCacheAuto, BlockTokens: 64, MinTokens: 256, TTLSeconds: 2,
		Affinity: core.AffinityPromptCacheKey}
}

func leversRulesB() *core.PromptCacheRules {
	return &core.PromptCacheRules{Mode: core.PromptCacheBreakpoints, MinTokens: 256, TTLSeconds: 1, LongTTLSeconds: 10,
		ReadableAt: core.ReadableAtEnd, Affinity: core.AffinityNone}
}

// leversStore is a store with fingerprinted calls and calibrations in memory.
type leversStore struct {
	core.Store
	mu      sync.Mutex
	calls   []core.PrefixCall
	fits    []core.CacheCalibration
	fitErr  error
	queries []core.PrefixQuery
}

func (s *leversStore) PrefixCalls(_ context.Context, q core.PrefixQuery) ([]core.PrefixCall, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.queries = append(s.queries, q)
	var out []core.PrefixCall
	for _, pc := range s.calls {
		if pc.Project == q.Project && pc.Operation == q.Operation && (q.Variant == "" || pc.Variant == q.Variant) &&
			!pc.StartedAt.Before(q.Since) && pc.StartedAt.Before(q.Until) {
			out = append(out, pc)
		}
	}
	slices.SortStableFunc(out, func(a, b core.PrefixCall) int { return a.StartedAt.Compare(b.StartedAt) })
	limit := q.Limit
	if limit == 0 {
		limit = 50000
	}
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out, nil
}

func (s *leversStore) ListCacheCalibrations(_ context.Context, project string) ([]core.CacheCalibration, error) {
	return s.fits, s.fitErr
}

// leversRegistry serves one snapshot, of project demo.
type leversRegistry struct{ snap *core.Snapshot }

func (r *leversRegistry) Snapshot(project string) (*core.Snapshot, error) {
	if project != "demo" {
		return nil, core.Errorf(core.ErrNotFound, "no project %s", project)
	}
	return r.snap, nil
}

type leversClock struct{ t time.Time }

func (c *leversClock) Now() time.Time { return c.t }

// leversSnapshot is project demo: fake-a (openai) on small-1, which support.reply runs; fake-b (anthropic)
// on small-b, which support.long runs.
func leversSnapshot() *core.Snapshot {
	chat := []core.OperationType{core.TypeChat}
	return &core.Snapshot{
		Project: "demo",
		Vendors: map[string]core.VendorSpec{"fake-a": {Adapter: "openai"}, "fake-b": {Adapter: "anthropic"}},
		Models: map[string]core.ModelSpec{
			"small-1": {Types: chat, Price: leversPriceA, Route: []core.Tier{{Vendors: []core.RouteVendor{
				{Vendor: "fake-a", VendorModel: "small-1", PromptCacheRules: leversRulesA()}}}}},
			"small-b": {Types: chat, Price: leversPriceB, Route: []core.Tier{{Vendors: []core.RouteVendor{
				{Vendor: "fake-b", VendorModel: "small-b", PromptCacheRules: leversRulesB()}}}}},
		},
		Groups: map[string]core.GroupSpec{"support": {}},
		Operations: map[string]core.OperationSpec{
			"support.reply": {Group: "support", Settings: core.Settings{Model: "small-1"}},
			"support.long":  {Group: "support", Settings: core.Settings{Model: "small-b"}},
		},
	}
}

// leversNew is a Levers on an empty store (whose calibrations are not built) and leversSnapshot.
func leversNew() (*Levers, *leversStore, *leversRegistry) {
	st := &leversStore{fitErr: store.ErrNotBuilt}
	reg := &leversRegistry{snap: leversSnapshot()}
	return NewLevers(st, reg, &leversClock{t: leversT0.Add(24 * time.Hour)}, nil), st, reg
}

// leversFit makes the store answer one fit for a vendor model.
func leversFit(st *leversStore, vendor, model string, replicas int, stickiness float64) {
	st.fits = append(st.fits, core.CacheCalibration{Vendor: vendor, VendorModel: model, Replicas: replicas,
		Stickiness: stickiness, ComputedAt: leversT0})
	st.fitErr = nil
}

// leversCalls is n ok calls on vendor, call i on signature i mod signatures and gap after the one before,
// 300 ms each: 2,000 shared bytes and 100 of their own, 525 prompt tokens, no key, no breakpoints, plan 0.
// fake-a's calls are support.reply's on small-1, fake-b's support.long's on small-b.
func leversCalls(n, signatures int, gap time.Duration, vendor string) []core.PrefixCall {
	op, model := "support.reply", "small-1"
	if vendor == "fake-b" {
		op, model = "support.long", "small-b"
	}
	out := make([]core.PrefixCall, n)
	for i := range out {
		at := leversT0.Add(time.Duration(i) * gap)
		marks := sim.SyntheticMarks(2000, 100, uint64(i%signatures)+1, uint64(i)+1)
		var sig uint64
		for _, m := range marks {
			if m.PartEnd && m.Offset == 2000 {
				sig = m.Hash
			}
		}
		out[i] = core.PrefixCall{
			Fingerprint: core.Fingerprint{CallID: fmt.Sprintf("call-%05d", i), Project: "demo", Operation: op,
				Variant: core.DefaultVariant, StartedAt: at, PromptBytes: 2100, Signature: sig, Marks: marks},
			AttemptAt: at, Vendor: vendor, VendorModel: model, Status: "ok", LatencyMS: 300,
			Usage: core.Usage{InputTokens: 525},
		}
	}
	return out
}

// leversSimVendorA is the sim.Vendor the levers build for fake-a under a fit.
func leversSimVendorA(replicas int, stickiness float64) sim.Vendor {
	return sim.Vendor{Adapter: "openai", Rules: *leversRulesA(), Replicas: replicas, Stickiness: stickiness, Price: leversPriceA}
}

// leversRecorded is sim.Run of the calls as recorded on fake-a.
func leversRecorded(t *testing.T, pcs []core.PrefixCall, v sim.Vendor) sim.Result {
	t.Helper()
	calls := make([]sim.Call, len(pcs))
	for i, pc := range pcs {
		calls[i] = sim.FromPrefixCall(pc, 0.25)
	}
	r, err := sim.Run(sim.Input{Calls: calls, Vendors: map[string]sim.Vendor{"fake-a": v}, Options: sim.Options{Mode: sim.ModeReplay}})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func leversNear(a, b float64) bool { return math.Abs(a-b) <= 1e-9*math.Max(1, math.Abs(b)) }

// leversRows is the table as "lever=value" strings.
func leversRows(rows []core.CacheLeverResult) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.Lever + "=" + r.Value
	}
	return out
}

// leversRow is the table's row of lever and value.
func leversRow(t *testing.T, rows []core.CacheLeverResult, lever, value string) core.CacheLeverResult {
	t.Helper()
	for _, r := range rows {
		if r.Lever == lever && r.Value == value {
			return r
		}
	}
	t.Fatalf("no row %s=%s in %v", lever, value, leversRows(rows))
	return core.CacheLeverResult{}
}

func TestLeversApply(t *testing.T) {
	pc := leversCalls(1, 1, 0, "fake-a")[0]
	last := len(pc.Marks) - 1
	system := slices.IndexFunc(pc.Marks, func(m core.Mark) bool { return m.PartEnd && m.Hash == pc.Signature })
	if system < 0 || system == last {
		t.Fatalf("the test call's system mark is %d of %d", system, last)
	}
	with := func(planID int64, bps []core.Breakpoint, key uint64) core.PrefixCall {
		p := pc
		p.CachePlanID, p.Breakpoints, p.Affinity = planID, bps, key
		return p
	}
	sent := []core.Breakpoint{{Mark: last, TTL: core.CacheTTLLong}}
	cases := []struct {
		name    string
		pc      core.PrefixCall
		plan    core.CachePlan
		wantBPs []core.Breakpoint
		wantKey uint64
	}{
		{"system, short for empty", pc, core.CachePlan{Breakpoints: []string{"system"}}, []core.Breakpoint{{Mark: system, TTL: "short"}}, 0},
		{"system, long", pc, core.CachePlan{TTL: "long", Breakpoints: []string{"system"}}, []core.Breakpoint{{Mark: system, TTL: "long"}}, 0},
		{"message:-1 on the last mark", pc, core.CachePlan{Breakpoints: []string{"message:-1"}}, []core.Breakpoint{{Mark: last, TTL: "short"}}, 0},
		{"both, sorted", pc, core.CachePlan{Breakpoints: []string{"message:-1", "system"}},
			[]core.Breakpoint{{Mark: system, TTL: "short"}, {Mark: last, TTL: "short"}}, 0},
		{"a caller's breakpoints stay", with(0, sent, 0), core.CachePlan{Breakpoints: []string{"system"}}, sent, 0},
		{"a plan's are replaced", with(7, sent, 42), core.CachePlan{Breakpoints: []string{"system"}, Affinity: "signature"},
			[]core.Breakpoint{{Mark: system, TTL: "short"}}, pc.Signature},
		{"signature key", pc, core.CachePlan{Affinity: "signature"}, nil, pc.Signature},
		{"none keeps a caller's key", with(0, nil, 42), core.CachePlan{Affinity: "none"}, nil, 42},
		{"none drops a plan's key", with(7, nil, 42), core.CachePlan{Affinity: "none"}, nil, 0},
		{"a caller's key stays", with(0, nil, 42), core.CachePlan{Affinity: "signature"}, nil, 42},
	}
	for _, c := range cases {
		in := sim.FromPrefixCall(c.pc, 0.25)
		before := slices.Clone(in.Breakpoints)
		got := leversApply(in, c.pc, c.plan)
		if !reflect.DeepEqual(got.Breakpoints, c.wantBPs) && !(len(got.Breakpoints) == 0 && len(c.wantBPs) == 0) {
			t.Errorf("%s: breakpoints %v, want %v", c.name, got.Breakpoints, c.wantBPs)
		}
		if got.Affinity != c.wantKey {
			t.Errorf("%s: key %d, want %d", c.name, got.Affinity, c.wantKey)
		}
		if !reflect.DeepEqual(in.Breakpoints, before) || !reflect.DeepEqual(c.pc.Breakpoints, before) {
			t.Errorf("%s: the input call's breakpoints changed to %v", c.name, in.Breakpoints)
		}
	}

	key := func(p core.PrefixCall, plan core.CachePlan) uint64 {
		return leversApply(sim.FromPrefixCall(p, 0.25), p, plan).Affinity
	}
	tenant := func(id, tenant string) core.PrefixCall {
		p := pc
		p.CallID, p.Tenant = id, tenant
		return p
	}
	byTenant := core.CachePlan{Affinity: "tenant"}
	if a, b, c := key(tenant("x1", "t1"), byTenant), key(tenant("x2", "t1"), byTenant), key(tenant("x3", "t2"), byTenant); a == 0 || a != b || a == c {
		t.Errorf("tenant keys: t1 %d and %d, t2 %d; want one non-zero key for t1 and another for t2", a, b, c)
	}
	if k := key(tenant("x4", ""), byTenant); k != 0 {
		t.Errorf("tenant key of a call with no tenant: %d, want 0", k)
	}

	split := core.CachePlan{Affinity: "signature", AffinitySplit: 4}
	keys := map[uint64]bool{}
	for i := range 100 {
		p := pc
		p.CallID = fmt.Sprintf("split-%d", i)
		k := key(p, split)
		if k == 0 || k != key(p, split) {
			t.Fatalf("split key of call %d: %d, then %d", i, k, key(p, split))
		}
		keys[k] = true
	}
	if len(keys) < 2 || len(keys) > 4 {
		t.Errorf("a split of 4 gave %d keys over 100 calls of one signature, want 2 to 4", len(keys))
	}
}

func TestSimulateBaselineAndAffinity(t *testing.T) {
	l, st, _ := leversNew()
	st.calls = leversCalls(600, 20, 30*time.Millisecond, "fake-a")
	leversFit(st, "fake-a", "small-1", 4, 1)
	res, err := l.Simulate(context.Background(), core.CacheSimulateInput{Project: "demo", Operation: "support.reply",
		Plans: []core.CachePlan{{Affinity: "signature"}}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Calls != 600 || len(res.Plans) != 1 {
		t.Fatalf("calls %d, plans %d; want 600 and 1", res.Calls, len(res.Plans))
	}
	want := leversRecorded(t, st.calls, leversSimVendorA(4, 1))
	if !leversNear(res.Baseline.ReadShare, want.ReadShare) || !leversNear(res.Baseline.WriteShare, want.WriteShare) {
		t.Errorf("baseline read %v write %v, want the recorded run's %v and %v", res.Baseline.ReadShare,
			res.Baseline.WriteShare, want.ReadShare, want.WriteShare)
	}
	if res.Baseline.Plan != nil {
		t.Errorf("baseline plan %+v, want none", res.Baseline.Plan)
	}
	p := res.Plans[0]
	if p.Plan == nil || p.Plan.Affinity != "signature" {
		t.Errorf("plan run's plan %+v", p.Plan)
	}
	if p.ReadShare < res.Baseline.ReadShare+0.2 || p.InputCostUSDDay >= res.Baseline.InputCostUSDDay {
		t.Errorf("affinity signature: read %v at %v a day, baseline read %v at %v; want 0.2 more read for less", p.ReadShare,
			p.InputCostUSDDay, res.Baseline.ReadShare, res.Baseline.InputCostUSDDay)
	}
	if p.AddedWaitMS != 0 || res.Baseline.AddedWaitMS != 0 {
		t.Errorf("added wait %d and %d, want 0", res.Baseline.AddedWaitMS, p.AddedWaitMS)
	}
}

func TestSimulateRejects(t *testing.T) {
	l, st, _ := leversNew()
	now := leversT0.Add(24 * time.Hour)
	plans := func(n int) []core.CachePlan { return make([]core.CachePlan, n) }
	cases := []struct {
		in   core.CacheSimulateInput
		want string
	}{
		{core.CacheSimulateInput{Plans: plans(1)}, "operation is required"},
		{core.CacheSimulateInput{Operation: "support.reply"}, "plans must hold 1 to 24 plans"},
		{core.CacheSimulateInput{Operation: "support.reply", Plans: plans(25)}, "plans must hold 1 to 24 plans"},
		{core.CacheSimulateInput{Operation: "support.reply", Plans: []core.CachePlan{{}, {TTL: "forever"}}}, `plan 2: ttl must be short or long, got "forever"`},
		{core.CacheSimulateInput{Operation: "support.reply", Plans: []core.CachePlan{{TTL: "forever", Affinity: "plan: x"}}},
			`plan 1: ttl must be short or long, got "forever"; affinity must be none, signature, tenant, entity or session, got "plan: x"`},
		{core.CacheSimulateInput{Operation: "support.reply", Plans: []core.CachePlan{{Breakpoints: []string{"tools"}}}},
			"plan 1: only the breakpoints system and message:-1 can be simulated, got tools"},
		{core.CacheSimulateInput{Operation: "support.reply", Plans: []core.CachePlan{{Breakpoints: []string{"system", "message:2"}}}},
			"plan 1: only the breakpoints system and message:-1 can be simulated, got message:2"},
		{core.CacheSimulateInput{Operation: "support.reply", Plans: plans(1), Since: now.Add(-32 * 24 * time.Hour), Until: now},
			"the window is at most 31 days"},
		{core.CacheSimulateInput{Operation: "support.reply", Plans: plans(1), Since: now, Until: now}, "until must be after since"},
		{core.CacheSimulateInput{Operation: "support.reply", Plans: plans(1), Since: now.Add(time.Hour)}, "until must be after since"},
	}
	for _, c := range cases {
		c.in.Project = "demo"
		_, err := l.Simulate(context.Background(), c.in)
		if !errors.Is(err, core.ErrInvalid) || err.Error() != c.want {
			t.Errorf("%+v: %v, want ErrInvalid %q", c.in, err, c.want)
		}
	}
	if len(st.queries) != 0 {
		t.Errorf("refused inputs read the store %d times", len(st.queries))
	}
	_, err := l.Simulate(context.Background(), core.CacheSimulateInput{Project: "demo", Operation: "support.nope", Plans: plans(1)})
	if !errors.Is(err, core.ErrNotFound) || err.Error() != "no operation support.nope" {
		t.Errorf("unknown operation: %v, want ErrNotFound", err)
	}
}

func TestSimulateNoCalls(t *testing.T) {
	l, _, _ := leversNew()
	plans := []core.CachePlan{{Affinity: "signature"}, {TTL: "long", Breakpoints: []string{"system"}, AffinitySplit: 1}}
	res, err := l.Simulate(context.Background(), core.CacheSimulateInput{Project: "demo", Operation: "support.reply", Plans: plans})
	if err != nil {
		t.Fatal(err)
	}
	if res.Calls != 0 || res.Baseline != (core.CacheSimulatedRun{}) || len(res.Plans) != 2 {
		t.Fatalf("no calls: %+v", res)
	}
	for i, p := range res.Plans {
		if p.Plan == nil || !reflect.DeepEqual(*p.Plan, plans[i]) || p.ReadShare != 0 || p.WriteShare != 0 ||
			p.InputCostUSDDay != 0 || p.AddedWaitMS != 0 {
			t.Errorf("plan %d: %+v (%+v), want its plan and zeros", i, p, p.Plan)
		}
	}
}

func TestSimulateBusiestVariant(t *testing.T) {
	l, st, reg := leversNew()
	op := reg.snap.Operations["support.reply"]
	op.Variants = []core.Variant{{Name: "a", Weight: 50}, {Name: "b", Weight: 50}}
	reg.snap.Operations["support.reply"] = op
	st.calls = leversCalls(400, 4, 100*time.Millisecond, "fake-a")
	for i := range st.calls {
		st.calls[i].Variant = "b"
		if i%4 == 0 {
			st.calls[i].Variant = "a"
		}
	}
	res, err := l.Simulate(context.Background(), core.CacheSimulateInput{Project: "demo", Operation: "support.reply",
		Plans: []core.CachePlan{{}}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Calls != 300 {
		t.Errorf("calls %d, want variant b's 300", res.Calls)
	}
	if !slices.ContainsFunc(st.queries, func(q core.PrefixQuery) bool { return q.Variant == "b" }) {
		t.Errorf("PrefixCalls was not read for variant b: %+v", st.queries)
	}
}

func TestSimulateWarmFirst(t *testing.T) {
	l, st, _ := leversNew()
	st.calls = leversCalls(20, 1, 0, "fake-a")
	for i := range st.calls {
		st.calls[i].LatencyMS = 1000
	}
	res, err := l.Simulate(context.Background(), core.CacheSimulateInput{Project: "demo", Operation: "support.reply",
		Plans: []core.CachePlan{{WarmFirst: true}}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Baseline.ReadShare != 0 {
		t.Errorf("baseline read %v, want 0: every call starts at once", res.Baseline.ReadShare)
	}
	// Calls 2 to 20 wait for call 1, then read its 500 shared tokens rounded down to 64.
	p := res.Plans[0]
	if want := 19.0 * 448 / (20 * 525); !leversNear(p.ReadShare, want) || p.AddedWaitMS != 950 {
		t.Errorf("warm first: read %v, added wait %d ms; want %v and 950", p.ReadShare, p.AddedWaitMS, want)
	}
}

func TestSimulateCapsAt5000(t *testing.T) {
	l, st, _ := leversNew()
	st.calls = leversCalls(6000, 20, 30*time.Millisecond, "fake-a")
	since, until := leversT0.Add(-time.Hour), leversT0.Add(71*time.Hour)
	res, err := l.Simulate(context.Background(), core.CacheSimulateInput{Project: "demo", Operation: "support.reply",
		Since: since, Until: until, Plans: []core.CachePlan{{}}})
	if err != nil {
		t.Fatal(err)
	}
	// The cost a day is over the days from the first call to until: 71 hours, not the window's 72.
	newest := leversRecorded(t, st.calls[1000:], leversSimVendorA(1, 1))
	if want := newest.Cost.Total * 1.2 / (71.0 / 24); res.Calls != 6000 || !leversNear(res.Baseline.InputCostUSDDay, want) ||
		!leversNear(res.Baseline.ReadShare, newest.ReadShare) {
		t.Errorf("calls %d, cost a day %v, read %v; want 6000, %v and %v", res.Calls, res.Baseline.InputCostUSDDay,
			res.Baseline.ReadShare, want, newest.ReadShare)
	}
}

func TestSimulateWindowPastReadLimit(t *testing.T) {
	// 60,000 calls over 7 days: the store answers the newest 50,000, about 5.8 days of them.
	l, st, _ := leversNew()
	since, until := leversT0, leversT0.Add(7*24*time.Hour)
	st.calls = leversCalls(60000, 20, until.Sub(since)/60000, "fake-a")
	res, err := l.Simulate(context.Background(), core.CacheSimulateInput{Project: "demo", Operation: "support.reply",
		Since: since, Until: until, Plans: []core.CachePlan{{}}})
	if err != nil {
		t.Fatal(err)
	}
	// Each call costs the same (fake-a keeps nothing 10 s), so the true cost a day is a call's times 60,000 / 7.
	newest := leversRecorded(t, st.calls[55000:], leversSimVendorA(1, 1))
	want := newest.Cost.Total / 5000 * 60000 / 7
	if got := res.Baseline.InputCostUSDDay; math.Abs(got-want) > 1e-3*want {
		t.Errorf("cost a day %v, want %v: the calls read and the days they span must be the same stretch", got, want)
	}
	if res.Calls < 49000 || res.Calls >= 50000 {
		t.Errorf("calls %d, want the whole hours of the newest 50,000", res.Calls)
	}
}

func TestSimulateSkipsRefusedCalls(t *testing.T) {
	l, st, _ := leversNew()
	st.calls = leversCalls(50, 5, time.Second, "fake-a")
	st.calls[3].Breakpoints = []core.Breakpoint{{Mark: 0, TTL: "forever"}}
	st.calls[7].Breakpoints = []core.Breakpoint{{Mark: len(st.calls[7].Marks)}}
	st.calls[11].Marks = slices.Clone(st.calls[11].Marks)
	st.calls[11].Marks[0].Offset = 5000
	st.calls[13].Marks = slices.Clone(st.calls[13].Marks)
	slices.Reverse(st.calls[13].Marks)
	st.calls[17].LatencyMS = -1
	st.calls[19].TTFTMS = -1
	st.calls[23].PromptBytes = -1
	res, err := l.Simulate(context.Background(), core.CacheSimulateInput{Project: "demo", Operation: "support.reply",
		Plans: []core.CachePlan{{Affinity: "signature"}}})
	if err != nil {
		t.Fatalf("seven bad rows failed the run: %v", err)
	}
	if res.Calls != 43 {
		t.Errorf("calls %d, want the 43 the simulator takes", res.Calls)
	}
	ch, err := l.Choose(context.Background(), "demo", "support.reply", "", time.Time{}, time.Time{})
	if err != nil || ch.Calls != 43 {
		t.Errorf("choose: %v, calls %d; want 43", err, ch.Calls)
	}
}

func TestChooseAffinitySignature(t *testing.T) {
	l, st, _ := leversNew()
	st.calls = leversCalls(600, 20, 30*time.Millisecond, "fake-a")
	leversFit(st, "fake-a", "small-1", 4, 1)
	ch, err := l.Choose(context.Background(), "demo", "support.reply", "", time.Time{}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	want := core.CachePlan{TTL: "short", Affinity: "signature", AffinitySplit: 1}
	if ch.Best.Plan == nil || !reflect.DeepEqual(*ch.Best.Plan, want) {
		t.Fatalf("best plan %+v, want %+v", ch.Best.Plan, want)
	}
	if ch.Variant != core.DefaultVariant || ch.Calls != 600 || ch.Best.ReadShare < ch.Baseline.ReadShare+0.2 {
		t.Errorf("variant %q, calls %d, read %v against the baseline's %v", ch.Variant, ch.Calls, ch.Best.ReadShare, ch.Baseline.ReadShare)
	}
	rows := []string{"ttl=short", "breakpoints=none", "affinity=none", "affinity=signature", "warm_first=on"}
	if got := leversRows(ch.Levers); !slices.Equal(got, rows) {
		t.Errorf("levers %v, want %v", got, rows)
	}
	if r := leversRow(t, ch.Levers, "affinity", "signature"); r.USDDay != ch.Best.InputCostUSDDay || r.ReadShare != ch.Best.ReadShare {
		t.Errorf("affinity signature row %+v, best %+v", r, ch.Best)
	}
}

func TestChooseLongTTLAndSystem(t *testing.T) {
	l, st, _ := leversNew()
	st.calls = leversCalls(50, 1, 2*time.Second, "fake-b")
	ch, err := l.Choose(context.Background(), "demo", "support.long", "", time.Time{}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	want := core.CachePlan{TTL: "long", Breakpoints: []string{"system"}, AffinitySplit: 1}
	if ch.Best.Plan == nil || !reflect.DeepEqual(*ch.Best.Plan, want) {
		t.Fatalf("best plan %+v, want %+v", ch.Best.Plan, want)
	}
	rows := []string{"ttl=short", "ttl=long", "breakpoints=none", "breakpoints=system", "breakpoints=system,message:-1", "warm_first=on"}
	if got := leversRows(ch.Levers); !slices.Equal(got, rows) {
		t.Errorf("levers %v, want %v", got, rows)
	}
	// The breakpoints rows ran at the long lifetime, and the lifetime rows at system.
	res, err := l.Simulate(context.Background(), core.CacheSimulateInput{Project: "demo", Operation: "support.long", Plans: []core.CachePlan{
		{TTL: "long", Breakpoints: []string{"system", "message:-1"}}, {Breakpoints: []string{"system"}}, {TTL: "long", Breakpoints: []string{"system"}}}})
	if err != nil {
		t.Fatal(err)
	}
	for i, row := range [][2]string{{"breakpoints", "system,message:-1"}, {"ttl", "short"}, {"ttl", "long"}} {
		if r := leversRow(t, ch.Levers, row[0], row[1]); !leversNear(r.USDDay, res.Plans[i].InputCostUSDDay) {
			t.Errorf("row %s=%s costs %v a day, want %v", row[0], row[1], r.USDDay, res.Plans[i].InputCostUSDDay)
		}
	}
	if r := leversRow(t, ch.Levers, "breakpoints", "none"); !leversNear(r.USDDay, ch.Baseline.InputCostUSDDay) {
		t.Errorf("breakpoints none costs %v a day, want the baseline's %v", r.USDDay, ch.Baseline.InputCostUSDDay)
	}
}

func TestChooseSplitWhenOverflow(t *testing.T) {
	for _, rpm := range []int{15, 0} {
		l, st, reg := leversNew()
		reg.snap.Models["small-1"].Route[0].Vendors[0].PromptCacheRules.OverflowRPM = rpm
		st.calls = leversCalls(120, 1, 500*time.Millisecond, "fake-a")
		leversFit(st, "fake-a", "small-1", 4, 1)
		ch, err := l.Choose(context.Background(), "demo", "support.reply", "", time.Time{}, time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		var split []string
		for _, r := range ch.Levers {
			if r.Lever == "affinity_split" {
				split = append(split, r.Value)
			}
		}
		if want := []string{"1", "2", "4", "8"}; rpm > 0 && !slices.Equal(split, want) {
			t.Errorf("overflow_rpm %d: split rows %v, want %v (levers %v)", rpm, split, want, leversRows(ch.Levers))
		}
		if rpm == 0 && len(split) != 0 {
			t.Errorf("overflow_rpm 0: split rows %v, want none", split)
		}
	}
}

func TestChooseWarmFirstFlag(t *testing.T) {
	for _, holdMS := range []int{0, 2000} {
		l, st, reg := leversNew()
		op := reg.snap.Operations["support.reply"]
		op.Settings.Cache = &core.CachePolicy{HoldMS: holdMS}
		reg.snap.Operations["support.reply"] = op
		st.calls = leversCalls(100, 5, 50*time.Millisecond, "fake-a")
		var holds []time.Duration
		l.run = func(in sim.Input) (sim.Result, error) {
			if in.Options.WarmFirst {
				holds = append(holds, in.Options.Hold)
			}
			return sim.Run(in)
		}
		ch, err := l.Choose(context.Background(), "demo", "support.reply", "", time.Time{}, time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		if ch.Best.Plan.WarmFirst != (holdMS > 0) {
			t.Errorf("hold_ms %d: warm first %v", holdMS, ch.Best.Plan.WarmFirst)
		}
		leversRow(t, ch.Levers, "warm_first", "on")
		want := 5 * time.Second
		if holdMS > 0 {
			want = 2 * time.Second
		}
		if len(holds) != 1 || holds[0] != want {
			t.Errorf("hold_ms %d: warm first ran with holds %v, want one of %v", holdMS, holds, want)
		}
	}
}

func TestChooseAtMost24(t *testing.T) {
	l, st, reg := leversNew()
	a := reg.snap.Models["small-1"]
	a.Route[0].Vendors[0].PromptCacheRules.OverflowRPM = 15
	a.Route = append(a.Route, core.Tier{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "small-b", PromptCacheRules: leversRulesB()}}})
	reg.snap.Models["small-1"] = a
	st.calls = leversCalls(240, 2, 250*time.Millisecond, "fake-a")
	for i := range st.calls {
		st.calls[i].Tenant, st.calls[i].Entity, st.calls[i].SessionID = "t1", fmt.Sprintf("e%d", i%3), fmt.Sprintf("s%d", i%7)
	}
	leversFit(st, "fake-a", "small-1", 4, 1)
	runs := 0
	l.run = func(in sim.Input) (sim.Result, error) {
		runs++
		return sim.Run(in)
	}
	ch, err := l.Choose(context.Background(), "demo", "support.reply", "", time.Time{}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if runs > 24 {
		t.Errorf("Choose ran the simulator %d times, want at most 24", runs)
	}
	// The calls ran on fake-a, which caches on its own: every lifetime and breakpoints candidate costs the
	// same as none, and a tie goes to the value tried first.
	if p := ch.Best.Plan; p == nil || p.TTL != core.CacheTTLShort || len(p.Breakpoints) != 0 {
		t.Errorf("best plan %+v, want ttl short with no breakpoints", p)
	}
	for _, row := range []string{"ttl=long", "breakpoints=system,message:-1", "affinity=tenant", "affinity=entity", "affinity=session"} {
		if !slices.Contains(leversRows(ch.Levers), row) {
			t.Errorf("levers %v have no %s", leversRows(ch.Levers), row)
		}
	}
	if !slices.Contains(leversRows(ch.Levers), "affinity_split=8") {
		t.Errorf("levers %v have no split rows: the busy key should bring them", leversRows(ch.Levers))
	}
}
