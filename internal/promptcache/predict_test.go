// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptcache

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/promptcache/sim"
	"github.com/Ken-Technology/bobr/internal/store"
)

// predictT0 is the start of the tests' refresh window: 10:00 UTC, so a window of a few minutes stays in one day.
var predictT0 = time.Date(2026, 11, 10, 10, 0, 0, 0, time.UTC)

// predictFakeStore is the store methods the reporter reads, over memory. Any other method panics.
type predictFakeStore struct {
	core.Store
	mu      sync.Mutex
	calls   []core.PrefixCall
	fits    []core.CacheCalibration
	fitsErr error
	plans   []core.CachePlanRecord
	rows    []core.CachePrediction
	usage   []core.DailyCacheUsage // added to what the calls give
	puts    int                    // PutCachePredictions calls with at least one row
	delay   time.Duration          // PrefixCalls waits this long, or until its context ends
}

func (s *predictFakeStore) ListProjects(context.Context) ([]string, error) {
	return []string{"demo"}, nil
}

func (s *predictFakeStore) PrefixCalls(ctx context.Context, q core.PrefixQuery) ([]core.PrefixCall, error) {
	if s.delay > 0 {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(s.delay):
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []core.PrefixCall
	for _, pc := range s.calls {
		if pc.Project == q.Project && pc.Operation == q.Operation && (q.Variant == "" || pc.Variant == q.Variant) &&
			(q.Vendor == "" || pc.Vendor == q.Vendor) && !pc.StartedAt.Before(q.Since) && pc.StartedAt.Before(q.Until) {
			out = append(out, pc)
		}
	}
	slices.SortStableFunc(out, func(a, b core.PrefixCall) int { return a.StartedAt.Compare(b.StartedAt) })
	if q.Limit > 0 && len(out) > q.Limit {
		out = out[len(out)-q.Limit:]
	}
	return out, nil
}

func (s *predictFakeStore) ListCacheCalibrations(context.Context, string) ([]core.CacheCalibration, error) {
	return s.fits, s.fitsErr
}

func (s *predictFakeStore) ActiveCachePlans(context.Context) ([]core.CachePlanRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.plans), nil
}

// predictEndDay is the first day after a window that ends at until, as the store counts days.
func predictEndDay(until time.Time) time.Time {
	end := predictDayOf(until)
	if !end.Equal(until.UTC()) {
		end = end.Add(predictDay)
	}
	return end
}

func (s *predictFakeStore) ListCachePredictions(_ context.Context, q core.CachePredictionQuery) ([]core.CachePrediction, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []core.CachePrediction{}
	for _, r := range s.rows {
		if r.Project == q.Project && (q.Operation == "" || r.Operation == q.Operation) && (q.Variant == "" || r.Variant == q.Variant) &&
			!r.Day.Before(predictDayOf(q.Since)) && r.Day.Before(predictEndDay(q.Until)) {
			out = append(out, r)
		}
	}
	slices.SortStableFunc(out, func(a, b core.CachePrediction) int {
		return cmp.Or(a.Day.Compare(b.Day), cmp.Compare(a.Operation, b.Operation), cmp.Compare(a.Variant, b.Variant),
			cmp.Compare(a.Vendor, b.Vendor), cmp.Compare(a.VendorModel, b.VendorModel), cmp.Compare(a.PlanID, b.PlanID))
	})
	return out, nil
}

func (s *predictFakeStore) PutCachePredictions(_ context.Context, rows []core.CachePrediction) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(rows) > 0 {
		s.puts++
	}
	keep := func(new, old *float64) *float64 { return cmp.Or(new, old) }
	for _, r := range rows {
		r.Day = predictDayOf(r.Day)
		i := slices.IndexFunc(s.rows, func(o core.CachePrediction) bool {
			return o.Project == r.Project && o.Operation == r.Operation && predictKeyOf(o) == predictKeyOf(r)
		})
		if i < 0 {
			s.rows = append(s.rows, r)
			continue
		}
		o := s.rows[i]
		r.PredictedRead, r.PredictedWrite = keep(r.PredictedRead, o.PredictedRead), keep(r.PredictedWrite, o.PredictedWrite)
		r.ModeledRead, r.AchievedRead, r.AchievedWrite = keep(r.ModeledRead, o.ModeledRead), keep(r.AchievedRead, o.AchievedRead),
			keep(r.AchievedWrite, o.AchievedWrite)
		s.rows[i] = r
	}
	return nil
}

func (s *predictFakeStore) DailyCacheUsage(_ context.Context, q core.CachePredictionQuery) ([]core.DailyCacheUsage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	type key struct {
		op, variant, vendor, model, lane string
		plan                             int64
		day                              time.Time
	}
	sums := map[key]*core.DailyCacheUsage{}
	var out []core.DailyCacheUsage
	for _, pc := range s.calls {
		if pc.Project != q.Project || (q.Operation != "" && pc.Operation != q.Operation) || pc.Status != "ok" || pc.Vendor == "" ||
			pc.StartedAt.Before(q.Since) || !pc.StartedAt.Before(q.Until) {
			continue
		}
		k := key{pc.Operation, pc.Variant, pc.Vendor, pc.VendorModel, pc.Lane, pc.CachePlanID, predictDayOf(pc.StartedAt)}
		u := sums[k]
		if u == nil {
			u = &core.DailyCacheUsage{Operation: k.op, Variant: k.variant, Vendor: k.vendor, VendorModel: k.model, Lane: k.lane,
				PlanID: k.plan, Day: k.day}
			sums[k] = u
		}
		u.Calls++
		u.InputTokens += pc.Usage.InputTokens
		u.CacheReadTokens += pc.Usage.CacheReadTokens
		u.CacheWriteTokens += pc.Usage.CacheWriteTokens
		u.CacheWriteLongTokens += pc.Usage.CacheWriteLongTokens
	}
	for _, u := range sums {
		out = append(out, *u)
	}
	for _, u := range s.usage {
		if (q.Operation == "" || u.Operation == q.Operation) && !u.Day.Before(predictDayOf(q.Since)) && u.Day.Before(q.Until) {
			out = append(out, u)
		}
	}
	return out, nil
}

// list is every stored row, sorted as ListCachePredictions sorts.
func (s *predictFakeStore) list() []core.CachePrediction {
	got, _ := s.ListCachePredictions(context.Background(), core.CachePredictionQuery{Project: "demo",
		Since: time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC), Until: time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)})
	return got
}

// predictFakeRegistry answers one snapshot.
type predictFakeRegistry struct{ snap *core.Snapshot }

func (g predictFakeRegistry) Snapshot(project string) (*core.Snapshot, error) {
	if project != g.snap.Project {
		return nil, core.Errorf(core.ErrNotFound, "project %s not found", project)
	}
	return g.snap, nil
}

// predictSnap is project demo: vendor fake-a on the openai adapter with the given rules on its route entry
// (nil: the openai defaults, auto with 128-token blocks, a 1,024-token minimum and 300 s), model small-1
// routed to it, group support and operation support.reply on small-1.
func predictSnap(rules *core.PromptCacheRules, settings core.SettingsSpec) *core.Snapshot {
	return &core.Snapshot{
		Project:  "demo",
		Settings: settings,
		Vendors:  map[string]core.VendorSpec{"fake-a": {Adapter: "openai", BaseURL: "http://127.0.0.1:9/v1"}},
		Models: map[string]core.ModelSpec{"small-1": {Types: []core.OperationType{core.TypeChat}, Route: []core.Tier{
			{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "small-1", PromptCacheRules: rules}}}}}},
		Groups:     map[string]core.GroupSpec{"support": {}},
		Operations: map[string]core.OperationSpec{"support.reply": {Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: "small-1"}}},
	}
}

// predictRecAlerter records every raise and answers err.
type predictRecAlerter struct {
	mu     sync.Mutex
	events []core.CacheAlert
	err    error
}

func (a *predictRecAlerter) Raise(_ context.Context, n core.Notifier, ev core.CacheAlert) error {
	if n == nil {
		return errors.New("no notifier")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.events = append(a.events, ev)
	return a.err
}

func (a *predictRecAlerter) got() []core.CacheAlert {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.events)
}

// predictNotifier drops every notification.
type predictNotifier struct{}

func (predictNotifier) Notify(context.Context, string, string, core.Notification) error { return nil }

// predictClock is a settable clock.
type predictClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *predictClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *predictClock) set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t
}

// predictEnv is a reporter on the fakes, bound to an API with a notifier, its clock 2 hours after predictT0.
type predictEnv struct {
	store  *predictFakeStore
	alerts *predictRecAlerter
	clock  *predictClock
	r      *Reporter
	a      *api.API
}

func predictNewEnv(t *testing.T, rules *core.PromptCacheRules, settings core.SettingsSpec) *predictEnv {
	t.Helper()
	e := &predictEnv{store: &predictFakeStore{}, alerts: &predictRecAlerter{}, clock: &predictClock{t: predictT0.Add(2 * time.Hour)}}
	e.r = NewReporter(e.store, predictFakeRegistry{predictSnap(rules, settings)}, e.alerts, e.clock, nil)
	e.a = api.New(api.Parts{Notifier: predictNotifier{}})
	e.r.Bind(e.a)
	return e
}

// refresh refreshes support.reply over [since, until) and fails the test on an error.
func (e *predictEnv) refresh(t *testing.T, since, until time.Time) *core.CacheRefreshResult {
	t.Helper()
	res, err := e.r.Refresh(context.Background(), core.CacheRefreshInput{Project: "demo", Operation: "support.reply", Since: since, Until: until})
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	return res
}

// predictCalls builds n ok calls of support.reply on fake-a, gap apart from start, with latency 300 ms. Call i
// is on signature i mod signatures: 8,000 bytes that every call of the signature shares, then 400 bytes of its
// own. Each reports 2,100 prompt tokens (0.25 a byte), of which read is the cache-read share.
func predictCalls(n, signatures int, gap time.Duration, start time.Time, read float64) []core.PrefixCall {
	readTok := int64(math.Round(2100 * read))
	out := make([]core.PrefixCall, n)
	for i := range n {
		sig := uint64(i%signatures) + 1
		marks := sim.SyntheticMarks(8000, 400, sig, uint64(i)+1)
		var signature uint64
		for _, m := range marks {
			if m.Offset == 8000 && m.PartEnd {
				signature = m.Hash
			}
		}
		at := start.Add(time.Duration(i) * gap)
		out[i] = core.PrefixCall{
			Fingerprint: core.Fingerprint{CallID: fmt.Sprintf("call-%d-%d", start.UnixNano(), i), Project: "demo",
				Operation: "support.reply", Variant: core.DefaultVariant, StartedAt: at, PromptBytes: 8400, Signature: signature, Marks: marks},
			AttemptAt: at, Vendor: "fake-a", VendorModel: "small-1", Lane: core.LaneSync, Status: "ok", LatencyMS: 300,
			Usage: core.Usage{InputTokens: 2100 - readTok, CacheReadTokens: readTok},
		}
	}
	return out
}

// predictNear reports whether p is set and within 1e-9 of want.
func predictNear(p *float64, want float64) bool { return p != nil && math.Abs(*p-want) < 1e-9 }

// predictF prints a share or "nil".
func predictF(p *float64) string {
	if p == nil {
		return "nil"
	}
	return fmt.Sprintf("%.4f", *p)
}

func TestRefreshWritesRows(t *testing.T) {
	e := predictNewEnv(t, nil, core.SettingsSpec{})
	e.store.calls = predictCalls(120, 1, time.Second, predictT0, 0.6)
	res := e.refresh(t, predictT0, predictT0.Add(time.Hour))

	rows := e.store.list()
	if res.Rows != 1 || len(rows) != 1 {
		t.Fatalf("result %+v, rows %+v: want one row", res, rows)
	}
	r := rows[0]
	if !r.Day.Equal(predictDayOf(predictT0)) || r.PlanID != 0 || r.Calls != 120 || r.Variant != core.DefaultVariant ||
		r.Vendor != "fake-a" || r.VendorModel != "small-1" || r.CalibrationID != 0 || !r.ComputedAt.Equal(e.clock.Now()) {
		t.Fatalf("row %+v", r)
	}
	if r.ModeledRead == nil || *r.ModeledRead <= 0.8 {
		t.Errorf("modeled_read %s, want above 0.8: a serial stream reads after its first call", predictF(r.ModeledRead))
	}
	if !predictNear(r.AchievedRead, 0.6) || !predictNear(r.AchievedWrite, 0) {
		t.Errorf("achieved %s / %s, want the usage's 0.6 / 0", predictF(r.AchievedRead), predictF(r.AchievedWrite))
	}
	if r.PredictedRead == nil || r.ModeledRead == nil || *r.PredictedRead != *r.ModeledRead || r.PredictedWrite == nil {
		t.Errorf("predicted %s / %s, want modeled_read %s: the window stands in for a history under 50 calls",
			predictF(r.PredictedRead), predictF(r.PredictedWrite), predictF(r.ModeledRead))
	}
	if r.Tier != core.TierHot {
		t.Errorf("tier %q, want hot", r.Tier)
	}
	if got := e.alerts.got(); len(got) != 0 {
		t.Errorf("alerts %+v, want none", got)
	}
}

func TestRefreshPredictsFromHistory(t *testing.T) {
	e := predictNewEnv(t, nil, core.SettingsSpec{})
	history := predictCalls(60, 60, time.Minute, predictT0.Add(-2*predictDay), 0.5)
	e.store.calls = append(history, predictCalls(120, 1, time.Second, predictT0, 0.6)...)
	e.refresh(t, predictT0, predictT0.Add(time.Hour))

	rows := e.store.list()
	if len(rows) != 1 {
		t.Fatalf("rows %+v", rows)
	}
	r := rows[0]
	if r.PredictedRead == nil || *r.PredictedRead >= 0.1 {
		t.Errorf("predicted_read %s, want below 0.1: the history's prompts share nothing", predictF(r.PredictedRead))
	}
	if r.ModeledRead == nil || *r.ModeledRead <= 0.8 {
		t.Errorf("modeled_read %s, want above 0.8", predictF(r.ModeledRead))
	}
	if r.Tier != core.TierCold {
		t.Errorf("tier %q, want cold: graded by the predicted share", r.Tier)
	}
}

func TestRefreshSplitsByPlan(t *testing.T) {
	e := predictNewEnv(t, nil, core.SettingsSpec{})
	calls := predictCalls(120, 1, time.Second, predictT0, 0.6)
	for i := 60; i < 120; i++ {
		calls[i].CachePlanID = 7
	}
	e.store.calls = calls
	day := predictDayOf(predictT0)
	stale := core.CachePrediction{Project: "demo", Operation: "support.reply", Variant: core.DefaultVariant, Vendor: "fake-a",
		VendorModel: "small-1", Day: day, Calls: 33, AchievedRead: new(0.1), Tier: core.TierWarm, PlanID: 9, ComputedAt: day.Add(time.Hour)}
	e.store.rows = []core.CachePrediction{stale}
	res := e.refresh(t, predictT0, predictT0.Add(time.Hour))

	rows := e.store.list()
	if res.Rows != 3 || len(rows) != 3 {
		t.Fatalf("result %+v, rows %+v: want plans 0, 7 and 9", res, rows)
	}
	var sum int64
	for i, want := range []int64{0, 7, 9} {
		if rows[i].PlanID != want {
			t.Fatalf("row %d is plan %d, want %d", i, rows[i].PlanID, want)
		}
		sum += rows[i].Calls
		if rows[i].Tier != rows[0].Tier {
			t.Errorf("row %d tier %q, want the pass's %q on every row", i, rows[i].Tier, rows[0].Tier)
		}
		if !rows[i].ComputedAt.Equal(e.clock.Now()) {
			t.Errorf("row %d computed at %v", i, rows[i].ComputedAt)
		}
	}
	if rows[0].Calls != 60 || rows[1].Calls != 60 || sum != 120 {
		t.Errorf("calls %d + %d + %d, want 60 + 60 + 0", rows[0].Calls, rows[1].Calls, rows[2].Calls)
	}
	if rows[2].Calls != 0 || !predictNear(rows[2].AchievedRead, 0.1) {
		t.Errorf("plan 9 row %+v: want calls 0 and its shares kept", rows[2])
	}
	if rows[1].PredictedRead == nil || rows[1].ModeledRead == nil {
		t.Errorf("plan 7 row %+v: want its shares", rows[1])
	}
}

func TestTiers(t *testing.T) {
	limits := (&core.SettingsSpec{}).CacheLimits()
	if got := predictGrade(0.85, limits); got != core.TierHot {
		t.Errorf("0.85 by default: %q, want hot", got)
	}
	if got := predictGrade(0.85, (&core.SettingsSpec{CacheHotShare: 0.9}).CacheLimits()); got != core.TierWarm {
		t.Errorf("0.85 with cache_hot_share 0.9: %q, want warm", got)
	}
	if got := predictGrade(0.5, limits); got != core.TierWarm {
		t.Errorf("0.5 by default: %q, want warm", got)
	}
	if got := predictGrade(0.49, limits); got != core.TierCold {
		t.Errorf("0.49 by default: %q, want cold", got)
	}

	// tier refreshes support.reply over a window holding calls and answers the tier every written row carries.
	tier := func(t *testing.T, rules *core.PromptCacheRules, settings core.SettingsSpec, calls []core.PrefixCall) core.CacheTier {
		t.Helper()
		e := predictNewEnv(t, rules, settings)
		e.store.calls = calls
		e.refresh(t, predictT0, predictT0.Add(time.Hour))
		rows := e.store.list()
		if len(rows) == 0 {
			t.Fatal("no rows written")
		}
		for _, r := range rows {
			if r.Tier != rows[0].Tier {
				t.Fatalf("rows %+v: want one tier on every row", rows)
			}
		}
		return rows[0].Tier
	}
	serial := predictCalls(120, 1, time.Second, predictT0, 0.6)
	t.Run("hot share from settings", func(t *testing.T) {
		if got := tier(t, nil, core.SettingsSpec{CacheHotShare: 0.95}, serial); got != core.TierWarm {
			t.Errorf("tier %q, want warm under cache_hot_share 0.95", got)
		}
	})
	t.Run("mode none", func(t *testing.T) {
		if got := tier(t, &core.PromptCacheRules{Mode: core.PromptCacheNone}, core.SettingsSpec{}, serial); got != core.TierNone {
			t.Errorf("tier %q, want none", got)
		}
	})
	t.Run("under the minimum", func(t *testing.T) {
		short := predictCalls(120, 1, time.Second, predictT0, 0.6)
		for i := range short {
			short[i].PromptBytes, short[i].Marks = 3000, sim.SyntheticMarks(2600, 400, 1, uint64(i)+1)
			short[i].Usage = core.Usage{InputTokens: 750}
		}
		if got := tier(t, nil, core.SettingsSpec{}, short); got != core.TierNone {
			t.Errorf("tier %q, want none: 750 tokens is under min_tokens 1024", got)
		}
	})
	t.Run("few calls", func(t *testing.T) {
		if got := tier(t, nil, core.SettingsSpec{}, predictCalls(40, 1, time.Second, predictT0, 0.6)); got != core.TierUnknown {
			t.Errorf("tier %q, want unknown under 50 calls in 7 days", got)
		}
	})
}

func TestRefreshRaisesBelowPrediction(t *testing.T) {
	for _, tc := range []struct {
		calls int
		want  int
	}{{250, 1}, {150, 0}} {
		t.Run(fmt.Sprint(tc.calls), func(t *testing.T) {
			e := predictNewEnv(t, nil, core.SettingsSpec{})
			history := predictCalls(60, 1, time.Minute, predictT0.Add(-predictDay), 0.9)
			e.store.calls = append(history, predictCalls(tc.calls, 1, time.Second, predictT0, 0.2)...)
			res := e.refresh(t, predictT0, predictT0.Add(time.Hour))
			got := e.alerts.got()
			if len(got) != tc.want || res.Alerts != tc.want {
				t.Fatalf("result %+v, alerts %+v: want %d", res, got, tc.want)
			}
			if tc.want == 0 {
				return
			}
			ev := got[0]
			if ev.Type != core.AlertBelowPrediction || ev.Project != "demo" || ev.Operation != "support.reply" ||
				ev.Variant != core.DefaultVariant || !ev.Day.Equal(predictDayOf(predictT0)) {
				t.Fatalf("event %+v", ev)
			}
			var body map[string]any
			if err := json.Unmarshal(ev.Body, &body); err != nil {
				t.Fatal(err)
			}
			keys := make([]string, 0, len(body))
			for k := range body {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			if want := []string{"achieved_read", "calls", "plan_id", "predicted_read", "vendor", "vendor_model"}; !slices.Equal(keys, want) {
				t.Fatalf("body keys %v, want %v", keys, want)
			}
			if body["vendor"] != "fake-a" || body["vendor_model"] != "small-1" || body["calls"] != float64(tc.calls) ||
				body["plan_id"] != float64(0) || math.Abs(body["achieved_read"].(float64)-0.2) > 1e-9 ||
				body["predicted_read"].(float64) < 0.8 {
				t.Errorf("body %s", ev.Body)
			}
		})
	}
}

func TestRefreshRaisesTierChanged(t *testing.T) {
	for _, tc := range []struct {
		name  string
		old   core.CacheTier // "" stores no row
		raise bool
	}{{"warm to hot", core.TierWarm, true}, {"same tier", core.TierHot, false}, {"no stored row", "", false}} {
		t.Run(tc.name, func(t *testing.T) {
			e := predictNewEnv(t, nil, core.SettingsSpec{})
			e.store.calls = predictCalls(120, 1, time.Second, predictT0, 0.6)
			if tc.old != "" {
				day := predictDayOf(predictT0).Add(-predictDay)
				e.store.rows = []core.CachePrediction{{Project: "demo", Operation: "support.reply", Variant: core.DefaultVariant,
					Vendor: "fake-a", VendorModel: "small-1", Day: day, Calls: 80, PredictedRead: new(0.6), Tier: tc.old,
					ComputedAt: day.Add(25 * time.Hour)}}
			}
			until := predictT0.Add(time.Hour)
			res := e.refresh(t, predictT0, until)
			got := e.alerts.got()
			if !tc.raise {
				if len(got) != 0 || res.Alerts != 0 {
					t.Fatalf("alerts %+v, want none", got)
				}
				return
			}
			if len(got) != 1 || res.Alerts != 1 {
				t.Fatalf("result %+v, alerts %+v: want one", res, got)
			}
			ev := got[0]
			if ev.Type != core.AlertTierChanged || ev.Variant != "" || ev.Operation != "support.reply" ||
				!ev.Day.Equal(predictDayOf(until)) || string(ev.Body) != `{"old_tier":"warm","new_tier":"hot"}` {
				t.Fatalf("event %+v, body %s", ev, ev.Body)
			}
		})
	}
}

func TestRefreshAlertFailureGoesOn(t *testing.T) {
	e := predictNewEnv(t, nil, core.SettingsSpec{})
	e.alerts.err = errors.New("alert store down")
	history := predictCalls(60, 1, time.Minute, predictT0.Add(-predictDay), 0.9)
	e.store.calls = append(history, predictCalls(250, 1, time.Second, predictT0, 0.2)...)
	res := e.refresh(t, predictT0, predictT0.Add(time.Hour))
	if res.Rows != 1 || res.Alerts != 0 || len(e.alerts.got()) != 1 {
		t.Fatalf("result %+v, raises %d: want the row written, one raise tried and none counted", res, len(e.alerts.got()))
	}

	// Without Bind there is no notifier, so nothing is raised.
	e = predictNewEnv(t, nil, core.SettingsSpec{})
	e.r.bound.Store(nil)
	e.store.calls = append(history, predictCalls(250, 1, time.Second, predictT0, 0.2)...)
	if res = e.refresh(t, predictT0, predictT0.Add(time.Hour)); res.Rows != 1 || res.Alerts != 0 || len(e.alerts.got()) != 0 {
		t.Fatalf("unbound: result %+v, raises %d", res, len(e.alerts.got()))
	}
}

func TestRefreshUsesFit(t *testing.T) {
	modeled := func(t *testing.T, fits []core.CacheCalibration, fitsErr error) core.CachePrediction {
		t.Helper()
		e := predictNewEnv(t, nil, core.SettingsSpec{})
		e.store.fits, e.store.fitsErr = fits, fitsErr
		e.store.calls = predictCalls(120, 20, time.Second, predictT0, 0.5)
		e.refresh(t, predictT0, predictT0.Add(time.Hour))
		rows := e.store.list()
		if len(rows) != 1 || rows[0].ModeledRead == nil {
			t.Fatalf("rows %+v", rows)
		}
		return rows[0]
	}
	one := modeled(t, nil, store.ErrNotBuilt)
	if one.CalibrationID != 0 {
		t.Errorf("calibration id %d with no fit store, want 0", one.CalibrationID)
	}
	fit := core.CacheCalibration{ID: 42, Project: "demo", Vendor: "fake-a", VendorModel: "small-1", Replicas: 4, Stickiness: 1,
		ComputedAt: predictT0.Add(-time.Hour)}
	older := fit
	older.ID, older.Replicas, older.ComputedAt = 41, 1, predictT0.Add(-48*time.Hour)
	other := fit
	other.ID, other.VendorModel = 43, "small-2"
	four := modeled(t, []core.CacheCalibration{older, fit, other}, nil)
	if four.CalibrationID != 42 {
		t.Errorf("calibration id %d, want the newest fit of small-1, 42", four.CalibrationID)
	}
	if *four.ModeledRead > *one.ModeledRead-0.15 {
		t.Errorf("modeled_read %.4f with 4 replicas, want well below %.4f with 1", *four.ModeledRead, *one.ModeledRead)
	}
}

func TestReportSums(t *testing.T) {
	e := predictNewEnv(t, nil, core.SettingsSpec{})
	d1 := time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)
	d0, d2, d3 := d1.AddDate(0, 0, -10), d1.AddDate(0, 0, 1), d1.AddDate(0, 0, 2)
	row := func(variant, vendor string, day time.Time, calls int64, pred, mod, ach *float64, tier core.CacheTier, plan int64, at time.Time) core.CachePrediction {
		return core.CachePrediction{Project: "demo", Operation: "support.reply", Variant: variant, Vendor: vendor, VendorModel: "small-1",
			Day: day, Calls: calls, PredictedRead: pred, PredictedWrite: pred, ModeledRead: mod, AchievedRead: ach, AchievedWrite: ach,
			Tier: tier, PlanID: plan, CalibrationID: plan * 10, ComputedAt: at}
	}
	newest := row("default", "fake-a", d3, 100, nil, new(0.9), new(0.7), core.TierHot, 3, d3.Add(time.Hour))
	newest.VendorModel = "small-1-v2"
	e.store.rows = []core.CachePrediction{
		row("default", "fake-a", d0, 50, new(0.9), new(0.8), new(0.4), core.TierHot, 1, d0.Add(25*time.Hour)), // before the window
		row("default", "fake-a", d1, 100, new(0.8), new(0.7), new(0.5), core.TierWarm, 1, d1.Add(25*time.Hour)),
		row("default", "fake-a", d2, 300, new(0.6), nil, new(0.5), core.TierWarm, 2, d2.Add(25*time.Hour)),
		row("b", "fake-a", d2, 100, new(0.6), new(0.6), new(0.5), core.TierWarm, 2, d2.Add(25*time.Hour)),
		newest,
		row("default", "fake-b", d2, 10, new(0.5), nil, nil, core.TierWarm, 0, d2.Add(time.Hour)),
	}
	usage := func(day time.Time, vendor, lane string, tokens int64) core.DailyCacheUsage {
		return core.DailyCacheUsage{Operation: "support.reply", Variant: "default", Vendor: vendor, VendorModel: "small-1", Lane: lane,
			Day: day, Calls: 1, InputTokens: tokens / 2, CacheReadTokens: tokens / 2}
	}
	e.store.usage = []core.DailyCacheUsage{
		usage(d0, "fake-a", core.LaneSync, 1000),
		usage(d1, "fake-a", core.LaneSync, 1000),
		usage(d1, "fake-a", core.LaneBatch, 9000), // left out of the weights
		usage(d2, "fake-a", core.LaneSync, 3000),
		usage(d2, "fake-b", core.LaneSync, 3000),
	}

	rep, err := e.r.Report(context.Background(), core.CacheReportInput{Project: "demo", Operation: "support.reply", Since: d1, Until: d3.Add(12 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Rows) != 3 {
		t.Fatalf("rows %+v, want b/fake-a, default/fake-a and default/fake-b", rep.Rows)
	}
	b, a, fb := rep.Rows[0], rep.Rows[1], rep.Rows[2]
	if b.Variant != "b" || a.Variant != "default" || a.Vendor != "fake-a" || fb.Vendor != "fake-b" {
		t.Fatalf("order: %+v", rep.Rows)
	}
	// Days with both shares, for support.reply on fake-a: d0 |0.9-0.4| = 0.5 at 1000 tokens, d1 |0.8-0.5| = 0.3 at 1000
	// (the batch lane's 9000 left out), d2 |0.6-0.5| = 0.1 at 3000.
	wantErr := (0.5*1000 + 0.3*1000 + 0.1*3000) / 5000
	if a.Calls != 500 || !predictNear(a.PredictedRead, (100*0.8+300*0.6)/400) || !predictNear(a.ModeledRead, (100*0.7+100*0.9)/200) ||
		!predictNear(a.AchievedRead, (100*0.5+300*0.5+100*0.7)/500.0) || !predictNear(a.Error30d, wantErr) {
		t.Errorf("default/fake-a: calls %d, predicted %s, modeled %s, achieved %s, error %s (want 500, 0.65, 0.8, 0.54, %.4f)", a.Calls,
			predictF(a.PredictedRead), predictF(a.ModeledRead), predictF(a.AchievedRead), predictF(a.Error30d), wantErr)
	}
	if a.Tier != core.TierHot || a.PlanID != 3 || a.CalibrationID != 30 || a.VendorModel != "small-1-v2" ||
		a.ComputedAt == nil || !a.ComputedAt.Equal(d3.Add(time.Hour)) {
		t.Errorf("default/fake-a newest: %+v, want the d3 row's", a)
	}
	if b.Calls != 100 || !predictNear(b.Error30d, wantErr) {
		t.Errorf("b/fake-a: %+v: want error_30d %.4f across variants", b, wantErr)
	}
	if fb.Error30d != nil || fb.AchievedRead != nil || !predictNear(fb.PredictedRead, 0.5) {
		t.Errorf("default/fake-b: %+v: want no error_30d and no achieved share", fb)
	}

	// No row in the window: an empty list.
	rep, err = e.r.Report(context.Background(), core.CacheReportInput{Project: "demo", Since: d3.AddDate(0, 0, 5), Until: d3.AddDate(0, 0, 6)})
	if err != nil || rep.Rows == nil || len(rep.Rows) != 0 {
		t.Fatalf("empty window: %+v %v", rep, err)
	}
	// The window must not end before it starts.
	if _, err = e.r.Report(context.Background(), core.CacheReportInput{Project: "demo", Since: d2, Until: d1}); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("until before since: %v, want ErrInvalid", err)
	}
}

func TestRefreshWindow(t *testing.T) {
	e := predictNewEnv(t, nil, core.SettingsSpec{})
	ctx := context.Background()
	for _, tc := range []struct {
		since, until time.Time
		msg          string
	}{
		{predictT0, predictT0, "until must be after since"},
		{predictT0.Add(-32 * predictDay), predictT0, "the window is at most 31 days"},
	} {
		_, err := e.r.Refresh(ctx, core.CacheRefreshInput{Project: "demo", Since: tc.since, Until: tc.until})
		if !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), tc.msg) {
			t.Errorf("window %v to %v: %v, want ErrInvalid %q", tc.since, tc.until, err, tc.msg)
		}
	}
	// No window given: the 24 hours to now, here empty, for every operation.
	res, err := e.r.Refresh(ctx, core.CacheRefreshInput{Project: "demo"})
	if err != nil || res.Rows != 0 {
		t.Fatalf("default window: %+v %v", res, err)
	}
}

func TestJobDayPasses(t *testing.T) {
	e := predictNewEnv(t, nil, core.SettingsSpec{})
	today := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	e.clock.set(today.Add(5 * time.Minute))
	for d := 3; d >= 1; d-- {
		e.store.calls = append(e.store.calls, predictCalls(60, 1, time.Minute, today.AddDate(0, 0, -d).Add(10*time.Hour), 0.7)...)
	}
	dayBefore := today.AddDate(0, 0, -1)
	// What the job wrote at the start of the day before: its prediction stays.
	e.store.rows = []core.CachePrediction{{Project: "demo", Operation: "support.reply", Variant: core.DefaultVariant, Vendor: "fake-a",
		VendorModel: "small-1", Day: dayBefore, PredictedRead: new(0.42), PredictedWrite: new(0.05), Tier: core.TierWarm,
		ComputedAt: dayBefore.Add(5 * time.Minute)}}
	job := e.r.Job()
	if job.Name != "cache.predict" || job.Every != 10*time.Minute || job.PerProcess {
		t.Fatalf("job %+v", job)
	}
	run := func() {
		t.Helper()
		if err := job.Run(context.Background(), e.a); err != nil {
			t.Fatal(err)
		}
	}

	run()
	rows := e.store.list()
	if len(rows) != 4 {
		t.Fatalf("rows %+v, want 3 closed days and today", rows)
	}
	for i, r := range rows[:3] {
		day := today.AddDate(0, 0, i-3)
		if !r.Day.Equal(day) || r.Calls != 60 || r.ModeledRead == nil || !predictNear(r.AchievedRead, 0.7) || r.PredictedRead == nil ||
			!r.ComputedAt.Equal(e.clock.Now()) {
			t.Errorf("closed day %s: %+v, modeled %s, achieved %s", day.Format(time.DateOnly), r, predictF(r.ModeledRead), predictF(r.AchievedRead))
		}
	}
	if !predictNear(rows[2].PredictedRead, 0.42) || !predictNear(rows[2].PredictedWrite, 0.05) {
		t.Errorf("the day before: predicted %s / %s, want the stored 0.42 / 0.05", predictF(rows[2].PredictedRead), predictF(rows[2].PredictedWrite))
	}
	now := rows[3]
	if !now.Day.Equal(today) || now.Calls != 0 || now.PredictedRead == nil || now.PredictedWrite == nil || now.ModeledRead != nil ||
		now.AchievedRead != nil || now.PlanID != 0 || now.VendorModel != "small-1" {
		t.Errorf("today: %+v, want predicted only, calls 0, plan 0", now)
	}
	for _, r := range rows {
		if r.Tier != now.Tier || r.Tier != core.TierHot {
			t.Errorf("row of %s: tier %q, want hot on every row of the pass", r.Day.Format(time.DateOnly), r.Tier)
		}
	}
	// The stored row was warm and the pass grades hot.
	if got := e.alerts.got(); len(got) != 1 || got[0].Type != core.AlertTierChanged || !got[0].Day.Equal(today) {
		t.Errorf("alerts %+v, want one tier change on today", got)
	}

	puts := e.store.puts
	e.clock.set(today.Add(15 * time.Minute))
	run()
	if e.store.puts != puts || len(e.store.list()) != 4 {
		t.Fatalf("a second round wrote %d times, rows %d: want nothing new", e.store.puts-puts, len(e.store.list()))
	}

	e.store.plans = []core.CachePlanRecord{{ID: 5, Project: "demo", Operation: "support.reply", Variant: core.DefaultVariant, Active: true}}
	run()
	rows = e.store.list()
	if len(rows) != 5 || rows[4].PlanID != 5 || !rows[4].Day.Equal(today) || rows[4].PredictedRead == nil || rows[4].Calls != 0 {
		t.Fatalf("after plan 5 became active: %+v, want a today row for plan 5", rows)
	}
}

func TestJobClosedDayAlerts(t *testing.T) {
	e := predictNewEnv(t, nil, core.SettingsSpec{})
	today := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	e.clock.set(today.Add(5 * time.Minute))
	day := today.AddDate(0, 0, -1)
	e.store.calls = predictCalls(250, 1, time.Second, day.Add(10*time.Hour), 0.2)
	e.store.rows = []core.CachePrediction{{Project: "demo", Operation: "support.reply", Variant: core.DefaultVariant, Vendor: "fake-a",
		VendorModel: "small-1", Day: day, PredictedRead: new(0.9), Tier: core.TierHot, ComputedAt: day.Add(5 * time.Minute)}}
	if err := e.r.Job().Run(context.Background(), e.a); err != nil {
		t.Fatal(err)
	}
	var below []core.CacheAlert
	for _, ev := range e.alerts.got() {
		if ev.Type == core.AlertBelowPrediction {
			below = append(below, ev)
		}
	}
	if len(below) != 1 || !below[0].Day.Equal(day) {
		t.Fatalf("alerts %+v, want one below_prediction on the closed day", e.alerts.got())
	}
}

func TestRefreshTimeout(t *testing.T) {
	e := predictNewEnv(t, nil, core.SettingsSpec{})
	e.r.budget = time.Millisecond
	e.store.delay = 200 * time.Millisecond
	e.store.calls = predictCalls(120, 1, time.Second, predictT0, 0.6)
	res, err := e.r.Refresh(context.Background(), core.CacheRefreshInput{Project: "demo", Operation: "support.reply",
		Since: predictT0, Until: predictT0.Add(time.Hour)})
	if err != nil || res.Rows != 0 {
		t.Fatalf("result %+v, %v: want the operation skipped, no error", res, err)
	}
	if e.store.puts != 0 || len(e.store.list()) != 0 {
		t.Fatalf("%d writes: want none", e.store.puts)
	}
	if NewReporter(e.store, nil, nil, e.clock, nil).budget != 10*time.Second {
		t.Fatal("NewReporter's budget per operation is not 10 s")
	}
}
