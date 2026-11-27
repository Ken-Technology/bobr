// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptcache

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/promptcache/sim"
)

// calibrateT0 is when the first recorded call of a test starts.
var calibrateT0 = time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)

// calibrateNow is the clock's time: two days after calibrateT0.
var calibrateNow = calibrateT0.Add(48 * time.Hour)

// calibrateSince and calibrateUntil are the window the tests ask for.
var calibrateSince, calibrateUntil = calibrateT0.Add(-time.Hour), calibrateT0.Add(30 * time.Hour)

// calibrateRulesA and calibrateRulesB are the prompt caches of fake-a and fake-b: every block of 64 tokens from
// 256 tokens on, kept 2 seconds. fake-a takes an affinity key; fake-b does not.
var (
	calibrateRulesA = core.PromptCacheRules{Mode: core.PromptCacheAuto, BlockTokens: 64, MinTokens: 256, TTLSeconds: 2,
		Affinity: core.AffinityPromptCacheKey}
	calibrateRulesB = core.PromptCacheRules{Mode: core.PromptCacheAuto, BlockTokens: 64, MinTokens: 256, TTLSeconds: 2,
		Affinity: core.AffinityNone}
)

// calibrateAdapters is each test vendor's adapter.
var calibrateAdapters = map[string]string{"fake-a": "openai", "fake-b": "anthropic"}

// calibrateSnapshot is a project with fake-a on openai and fake-b on anthropic, model small-1 routed to fake-a
// then fake-b (vendor model m1 at both), and the operations support.reply and support.long on small-1.
func calibrateSnapshot(project string) *core.Snapshot {
	a, b := calibrateRulesA, calibrateRulesB
	op := core.OperationSpec{Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: "small-1"}}
	return &core.Snapshot{
		Project: project,
		Vendors: map[string]core.VendorSpec{"fake-a": {Adapter: "openai"}, "fake-b": {Adapter: "anthropic"}},
		Models: map[string]core.ModelSpec{"small-1": {Types: []core.OperationType{core.TypeChat}, Route: []core.Tier{
			{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "m1", PromptCacheRules: &a}}},
			{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "m1", PromptCacheRules: &b}}},
		}}},
		Operations: map[string]core.OperationSpec{"support.reply": op, "support.long": op},
	}
}

// calibrateRegistry is a registry of fixed snapshots.
type calibrateRegistry map[string]*core.Snapshot

func (r calibrateRegistry) Snapshot(project string) (*core.Snapshot, error) {
	if s, ok := r[project]; ok {
		return s, nil
	}
	return nil, core.Errorf(core.ErrNotFound, "project %s does not exist", project)
}

// calibrateStore is the store methods the calibrator uses, over recorded calls in memory.
type calibrateStore struct {
	core.Store
	mu       sync.Mutex
	calls    map[string][]core.PrefixCall // by project, oldest first
	fail     map[string]error             // PrefixCalls's error by project
	queries  []core.PrefixQuery
	puts     []core.CacheCalibration
	projects []string
}

func (s *calibrateStore) PrefixCalls(_ context.Context, q core.PrefixQuery) ([]core.PrefixCall, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.queries = append(s.queries, q)
	if err := s.fail[q.Project]; err != nil {
		return nil, err
	}
	var out []core.PrefixCall
	for _, pc := range s.calls[q.Project] {
		if pc.Operation == q.Operation && (q.Vendor == "" || pc.Vendor == q.Vendor) &&
			!pc.AttemptAt.Before(q.Since) && pc.AttemptAt.Before(q.Until) {
			out = append(out, pc)
		}
	}
	return out, nil
}

func (s *calibrateStore) PutCacheCalibration(_ context.Context, c core.CacheCalibration) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c.ID = int64(41 + len(s.puts))
	s.puts = append(s.puts, c)
	return c.ID, nil
}

func (s *calibrateStore) ListCacheCalibrations(_ context.Context, project string) ([]core.CacheCalibration, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []core.CacheCalibration
	for _, c := range s.puts {
		if c.Project == project {
			out = append(out, c)
		}
	}
	return out, nil
}

func (s *calibrateStore) ListProjects(context.Context) ([]string, error) { return s.projects, nil }

// calibrateClock is a clock the test sets.
type calibrateClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *calibrateClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// calibrateFixture is a calibrator over project demo's calls, and its log.
type calibrateFixture struct {
	c     *Calibrator
	store *calibrateStore
	log   *bytes.Buffer
}

// calibrateSetup builds a calibrator for projects demo and other, with calls as demo's recorded calls.
func calibrateSetup(calls []core.PrefixCall) calibrateFixture {
	st := &calibrateStore{calls: map[string][]core.PrefixCall{"demo": calls}, fail: map[string]error{},
		projects: []string{"demo", "other"}}
	reg := calibrateRegistry{"demo": calibrateSnapshot("demo"), "other": calibrateSnapshot("other")}
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	return calibrateFixture{c: NewCalibrator(st, reg, &calibrateClock{now: calibrateNow}, log), store: st, log: &buf}
}

// calibrate runs Calibrate on demo over the test window, failing the test on an error.
func (f calibrateFixture) calibrate(t *testing.T, in core.CacheCalibrateInput) []core.CacheCalibration {
	t.Helper()
	if in.Project == "" {
		in.Project = "demo"
	}
	if in.Since.IsZero() && in.Until.IsZero() {
		in.Since, in.Until = calibrateSince, calibrateUntil
	}
	fits, err := f.c.Calibrate(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	if fits == nil {
		t.Fatal("fits are nil, want a slice")
	}
	return fits
}

// calibrateCalls is n ok calls of support.reply on fake-a (vendor model m1): call i is on signature
// i mod signatures (plus 1, so no signature is 0), starts gap after the one before and takes 300 ms. Each prompt
// is 2,100 bytes: 2,000 its signature shares, then 100 of its own. Its usage is its 525 prompt tokens as input,
// nothing read, until calibrateAchieved writes another. keyed sends the signature as the affinity key.
func calibrateCalls(n, signatures int, gap time.Duration, keyed bool) []core.PrefixCall {
	calls := make([]core.PrefixCall, n)
	for i := range calls {
		sig := uint64(i%signatures) + 1
		at := calibrateT0.Add(time.Duration(i) * gap)
		pc := core.PrefixCall{
			Fingerprint: core.Fingerprint{CallID: fmt.Sprintf("c%05d", i), Project: "demo", Operation: "support.reply",
				Variant: "default", StartedAt: at, PromptBytes: 2100, Signature: sig, Marks: sim.SyntheticMarks(2000, 100, sig, uint64(i))},
			AttemptAt: at, Vendor: "fake-a", VendorModel: "m1", Lane: core.LaneSync, Status: "ok", LatencyMS: 300,
			Usage: core.Usage{InputTokens: 525},
		}
		if keyed {
			pc.Affinity = sig
		}
		calls[i] = pc
	}
	return calls
}

// calibrateAchieved writes into each call's usage what the simulator says it read and wrote under replicas and
// stickiness at its vendor's rules, rounded, the rest of its prompt as input: recorded calls whose vendor behaved
// exactly as that pair says. The calls are one operation's.
func calibrateAchieved(t *testing.T, calls []core.PrefixCall, replicas int, stickiness float64) {
	t.Helper()
	calibrateAchievedAt(t, calls, replicas, stickiness, sim.DefaultTokensPerByte)
}

// calibrateAchievedAt is calibrateAchieved for prompts of tokensPerByte tokens a byte.
func calibrateAchievedAt(t *testing.T, calls []core.PrefixCall, replicas int, stickiness, tokensPerByte float64) {
	t.Helper()
	vendors := map[string]sim.Vendor{}
	in := make([]sim.Call, len(calls))
	for i, pc := range calls {
		rules := calibrateRulesA
		if pc.Vendor == "fake-b" {
			rules = calibrateRulesB
		}
		vendors[pc.Vendor] = sim.Vendor{Adapter: calibrateAdapters[pc.Vendor], Rules: rules, Replicas: replicas, Stickiness: stickiness}
		in[i] = sim.FromPrefixCall(pc, tokensPerByte)
	}
	res, err := sim.Run(sim.Input{Calls: in, Vendors: vendors, Options: sim.Options{Mode: sim.ModeReplay}})
	if err != nil {
		t.Fatal(err)
	}
	for i, cr := range res.Calls {
		read, write := int64(math.Round(cr.ReadTokens)), int64(math.Round(cr.WriteTokens+cr.WriteLongTokens))
		calls[i].Usage = core.Usage{InputTokens: int64(cr.PromptTokens) - read - write, CacheReadTokens: read, CacheWriteTokens: write}
	}
}

// calibrateOne checks that fits is one fit of vendor/m1 and returns it.
func calibrateOne(t *testing.T, fits []core.CacheCalibration, vendor string) core.CacheCalibration {
	t.Helper()
	if len(fits) != 1 || fits[0].Vendor != vendor || fits[0].VendorModel != "m1" || fits[0].Project != "demo" {
		t.Fatalf("fits %+v, want one of demo's %s/m1", fits, vendor)
	}
	return fits[0]
}

func TestCalibrateFindsReplicas(t *testing.T) {
	for _, replicas := range []int{4, 1, 16} {
		t.Run(fmt.Sprint(replicas), func(t *testing.T) {
			// 20 signatures 30 ms apart: each signature every 0.6 s, inside the 2-second lifetime.
			calls := calibrateCalls(600, 20, 30*time.Millisecond, false)
			calibrateAchieved(t, calls, replicas, 1)
			f := calibrateSetup(calls)
			fit := calibrateOne(t, f.calibrate(t, core.CacheCalibrateInput{}), "fake-a")
			// Stickiness is not searched: no call sent a key, and fake-a declares prompt_cache_key.
			if fit.Replicas != replicas || fit.Stickiness != 1 || fit.Calls != 600 || fit.Error >= 0.02 {
				t.Errorf("fit %+v, want replicas %d, stickiness 1, calls 600, error below 0.02", fit, replicas)
			}
			if !fit.WindowStart.Equal(calibrateSince) || !fit.WindowEnd.Equal(calibrateUntil) || !fit.ComputedAt.Equal(calibrateNow) {
				t.Errorf("window %v to %v computed %v, want %v to %v computed %v", fit.WindowStart, fit.WindowEnd, fit.ComputedAt,
					calibrateSince, calibrateUntil, calibrateNow)
			}
			if len(f.store.puts) != 1 || f.store.puts[0].ID != fit.ID || fit.ID == 0 {
				t.Errorf("puts %+v, want the fit stored with its id", f.store.puts)
			}
		})
	}
}

func TestCalibrateFindsStickiness(t *testing.T) {
	for _, tc := range []struct {
		stickiness float64
		replicas   int // stickiness 1 sends every call home: no replica count does better than one, so the tie keeps 1
	}{{0.5, 4}, {1, 1}} {
		t.Run(fmt.Sprint(tc.stickiness), func(t *testing.T) {
			calls := calibrateCalls(600, 20, 30*time.Millisecond, true)
			calibrateAchieved(t, calls, 4, tc.stickiness)
			fit := calibrateOne(t, calibrateSetup(calls).calibrate(t, core.CacheCalibrateInput{}), "fake-a")
			if fit.Replicas != tc.replicas || fit.Stickiness != tc.stickiness || fit.Error >= 0.02 {
				t.Errorf("fit %+v, want replicas %d, stickiness %g", fit, tc.replicas, tc.stickiness)
			}
		})
	}
}

func TestCalibrateStickinessWithoutKeys(t *testing.T) {
	calls := calibrateCalls(600, 20, 30*time.Millisecond, false)
	for i := range calls {
		calls[i].Vendor = "fake-b"
	}
	calibrateAchieved(t, calls, 2, 0)
	fit := calibrateOne(t, calibrateSetup(calls).calibrate(t, core.CacheCalibrateInput{}), "fake-b")
	// fake-b's affinity is none and no call sent a key: stickiness is 0, not searched.
	if fit.Stickiness != 0 || fit.Replicas != 2 {
		t.Errorf("fit %+v, want replicas 2, stickiness 0", fit)
	}
}

func TestCalibrateSkipsSmallGroups(t *testing.T) {
	calls := calibrateCalls(500, 20, 30*time.Millisecond, false)
	f := calibrateSetup(calls[:499])
	if fits := f.calibrate(t, core.CacheCalibrateInput{}); len(fits) != 0 || len(f.store.puts) != 0 {
		t.Errorf("499 calls: fits %+v, puts %d; want none", fits, len(f.store.puts))
	}
	f = calibrateSetup(calls)
	if fits := f.calibrate(t, core.CacheCalibrateInput{}); len(fits) != 1 || len(f.store.puts) != 1 {
		t.Errorf("500 calls: fits %+v, puts %d; want one", fits, len(f.store.puts))
	}

	// 600 calls, of which 150 failed and 100 ran in the batch lane: 350 count.
	calls = calibrateCalls(600, 20, 30*time.Millisecond, false)
	for i := range 150 {
		calls[i].Status = "error"
	}
	for i := 150; i < 250; i++ {
		calls[i].Lane = core.LaneBatch
	}
	f = calibrateSetup(calls)
	if fits := f.calibrate(t, core.CacheCalibrateInput{}); len(fits) != 0 {
		t.Errorf("350 ok calls out of the batch lane: fits %+v, want none", fits)
	}
}

func TestCalibrateKeepsNewest5000(t *testing.T) {
	calls := calibrateCalls(6000, 20, 30*time.Millisecond, false)
	// The newest 5,000 behaved as 4 replicas. The oldest 1,000, a day earlier, claim to have read nearly
	// everything: were they kept, their cell would add at least 0.02 to the error.
	calibrateAchieved(t, calls[1000:], 4, 1)
	for i := range 1000 {
		calls[i].AttemptAt = calls[i].AttemptAt.Add(-24 * time.Hour)
		calls[i].Usage = core.Usage{InputTokens: 13, CacheReadTokens: 512}
	}
	f := calibrateSetup(calls)
	fit := calibrateOne(t, f.calibrate(t, core.CacheCalibrateInput{Since: calibrateT0.Add(-48 * time.Hour), Until: calibrateUntil}), "fake-a")
	if fit.Calls != 5000 || fit.Replicas != 4 || fit.Error >= 0.02 {
		t.Errorf("fit %+v, want calls 5000, replicas 4, error below 0.02", fit)
	}
}

func TestCalibrateTieGoesToFewerReplicas(t *testing.T) {
	for _, keyed := range []bool{false, true} {
		// Every call its own signature: nothing is ever read, so every pair models the ledger exactly.
		calls := calibrateCalls(600, 600, 30*time.Millisecond, keyed)
		calibrateAchieved(t, calls, 8, 0.5)
		fit := calibrateOne(t, calibrateSetup(calls).calibrate(t, core.CacheCalibrateInput{}), "fake-a")
		if fit.Replicas != 1 || fit.Stickiness != 1 || fit.Error != 0 {
			t.Errorf("keyed %v: fit %+v, want replicas 1, stickiness 1, error 0", keyed, fit)
		}
	}
}

func TestCalibrateErrorIsTokenWeighted(t *testing.T) {
	// Every call its own signature, so every modeled share is 0. Prompts of 2,400 bytes.
	calls := calibrateCalls(500, 500, 30*time.Millisecond, false)
	for i := range calls {
		pc := &calls[i]
		pc.PromptBytes = 2400
		pc.Marks = sim.SyntheticMarks(2300, 100, pc.Signature, uint64(i))
		if i < 100 { // day 1: 1,200 tokens each, half read; the long writes count in the prompt
			pc.Usage = core.Usage{InputTokens: 300, CacheReadTokens: 600, CacheWriteLongTokens: 300}
		} else { // day 2: 600 tokens each, a tenth read
			pc.Operation = "support.long"
			pc.AttemptAt = pc.AttemptAt.Add(24 * time.Hour)
			pc.Usage = core.Usage{InputTokens: 540, CacheReadTokens: 60}
		}
	}
	fit := calibrateOne(t, calibrateSetup(calls).calibrate(t, core.CacheCalibrateInput{}), "fake-a")
	// Weighted by calls it would be (100*0.5 + 400*0.1) / 500 = 0.18; without the long writes, day 1 would read
	// 600 of 900 tokens and the error would be 0.2545.
	want := (120000*0.5 + 240000*0.1) / 360000
	if math.Abs(fit.Error-want) > 1e-9 || fit.Calls != 500 {
		t.Errorf("fit %+v, want error %g over 500 calls", fit, want)
	}
}

// TestCalibrateRecordedTokensPerByte checks that a call is replayed at its own tokens per byte, from its usage
// and size: prompts of 1,000 bytes with 900 shared, recorded as 500 tokens. At the default 0.25 the shared
// prefix is 225 tokens, under fake-a's 256-token minimum, so no pair would model a read and the fit would be
// noise; at 0.5 it is 450 tokens, and the fit finds the 4 replicas.
func TestCalibrateRecordedTokensPerByte(t *testing.T) {
	calls := calibrateCalls(600, 20, 30*time.Millisecond, false)
	for i := range calls {
		calls[i].PromptBytes = 1000
		calls[i].Marks = sim.SyntheticMarks(900, 100, calls[i].Signature, uint64(i))
	}
	calibrateAchievedAt(t, calls, 4, 1, 0.5)
	if u := calls[0].Usage; u.InputTokens+u.CacheReadTokens+u.CacheWriteTokens != 500 {
		t.Fatalf("usage %+v, want 500 prompt tokens", u)
	}
	fit := calibrateOne(t, calibrateSetup(calls).calibrate(t, core.CacheCalibrateInput{}), "fake-a")
	if fit.Replicas != 4 || fit.Error >= 0.02 {
		t.Errorf("fit %+v, want replicas 4, error below 0.02", fit)
	}
}

// TestCalibrateSkipsCallsWithoutTokens checks that a vendor model whose calls the ledger gives no prompt tokens
// (a vendor that reports no usage) gets no fit: every pair would score 0, which reads as a perfect fit.
func TestCalibrateSkipsCallsWithoutTokens(t *testing.T) {
	calls := calibrateCalls(1000, 20, 30*time.Millisecond, false)
	for i := 500; i < 1000; i++ {
		calls[i].Vendor = "fake-b"
		calls[i].Usage = core.Usage{}
	}
	f := calibrateSetup(calls)
	calibrateOne(t, f.calibrate(t, core.CacheCalibrateInput{}), "fake-a")
	if len(f.store.puts) != 1 || f.store.puts[0].Vendor != "fake-a" {
		t.Errorf("puts %+v, want fake-a's fit only", f.store.puts)
	}
	if log := f.log.String(); !strings.Contains(log, "level=DEBUG") || !strings.Contains(log, "no prompt tokens") ||
		!strings.Contains(log, "vendor=fake-b") {
		t.Errorf("log %q, want a debug line saying fake-b has no prompt tokens", log)
	}
}

func TestCalibrateDryRunStoresNothing(t *testing.T) {
	calls := calibrateCalls(1000, 20, 30*time.Millisecond, false)
	for i := 500; i < 1000; i++ {
		calls[i].Vendor = "fake-b"
	}
	f := calibrateSetup(calls)
	fits := f.calibrate(t, core.CacheCalibrateInput{DryRun: true})
	if len(fits) != 2 || fits[0].ID != 0 || fits[1].ID != 0 || len(f.store.puts) != 0 {
		t.Fatalf("dry run: fits %+v, puts %d; want two fits with id 0 and no put", fits, len(f.store.puts))
	}
	fits = f.calibrate(t, core.CacheCalibrateInput{})
	if len(fits) != 2 || len(f.store.puts) != 2 || fits[0].Vendor != "fake-a" || fits[1].Vendor != "fake-b" ||
		fits[0].ID != f.store.puts[0].ID || fits[1].ID != f.store.puts[1].ID || fits[0].ID == fits[1].ID {
		t.Fatalf("fits %+v, puts %+v; want one put per fit, the fits carrying their ids", fits, f.store.puts)
	}
	got, err := f.c.List(context.Background(), "demo")
	if err != nil || len(got) != 2 {
		t.Fatalf("list: %+v %v", got, err)
	}
	if got, err := f.c.List(context.Background(), "other"); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("list of a project with no fits: %v %v, want an empty slice", got, err)
	}
}

func TestCalibrateVendorFilter(t *testing.T) {
	calls := calibrateCalls(1000, 20, 30*time.Millisecond, false)
	for i := 500; i < 1000; i++ {
		calls[i].Vendor = "fake-b"
	}
	f := calibrateSetup(calls)
	calibrateOne(t, f.calibrate(t, core.CacheCalibrateInput{Vendor: "fake-b"}), "fake-b")
	if len(f.store.queries) != 2 {
		t.Fatalf("queries %+v, want one per operation", f.store.queries)
	}
	for _, q := range f.store.queries {
		if q.Vendor != "fake-b" || q.Project != "demo" {
			t.Errorf("query %+v, want vendor fake-b of demo", q)
		}
	}

	_, err := f.c.Calibrate(context.Background(), core.CacheCalibrateInput{Project: "demo", Vendor: "nope"})
	if !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), "no vendor nope in this project") {
		t.Errorf("vendor nope: %v, want invalid: no vendor nope in this project", err)
	}
}

func TestCalibrateWindow(t *testing.T) {
	calls := calibrateCalls(500, 20, 30*time.Millisecond, false)
	f := calibrateSetup(calls)
	fits, err := f.c.Calibrate(context.Background(), core.CacheCalibrateInput{Project: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	week := calibrateNow.Add(-7 * 24 * time.Hour)
	for _, q := range f.store.queries {
		if !q.Since.Equal(week) || !q.Until.Equal(calibrateNow) {
			t.Errorf("query %+v, want the 7 days before %v", q, calibrateNow)
		}
	}
	if fit := calibrateOne(t, fits, "fake-a"); !fit.WindowStart.Equal(week) || !fit.WindowEnd.Equal(calibrateNow) {
		t.Errorf("fit window %v to %v, want %v to %v", fit.WindowStart, fit.WindowEnd, week, calibrateNow)
	}

	// Until alone: since is the 7 days before it.
	f.store.queries = nil
	if _, err := f.c.Calibrate(context.Background(), core.CacheCalibrateInput{Project: "demo", Until: calibrateUntil}); err != nil {
		t.Fatal(err)
	}
	if q := f.store.queries[0]; !q.Since.Equal(calibrateUntil.Add(-7*24*time.Hour)) || !q.Until.Equal(calibrateUntil) {
		t.Errorf("until alone: query %+v, want the 7 days before %v", q, calibrateUntil)
	}

	month := 31 * 24 * time.Hour
	for _, tc := range []struct {
		since, until time.Time
		want         string
	}{
		{calibrateNow.Add(-month - time.Second), calibrateNow, "the window is at most 31 days"},
		{calibrateNow, calibrateNow, "until must be after since"},
		{calibrateNow, calibrateNow.Add(-time.Hour), "until must be after since"},
		{calibrateNow.Add(time.Hour), time.Time{}, "until must be after since"}, // until left out: now
	} {
		_, err := f.c.Calibrate(context.Background(), core.CacheCalibrateInput{Project: "demo", Since: tc.since, Until: tc.until})
		if !errors.Is(err, core.ErrInvalid) || err.Error() != tc.want {
			t.Errorf("since %v until %v: %v, want invalid: %s", tc.since, tc.until, err, tc.want)
		}
	}
	if _, err := f.c.Calibrate(context.Background(), core.CacheCalibrateInput{Project: "demo", Since: calibrateNow.Add(-month),
		Until: calibrateNow}); err != nil {
		t.Errorf("a window of exactly 31 days: %v", err)
	}
}

func TestCalibrateTimeout(t *testing.T) {
	calls := calibrateCalls(600, 20, 30*time.Millisecond, false)
	calibrateAchieved(t, calls, 4, 1)
	f := calibrateSetup(calls)
	f.c.budget = time.Millisecond
	fits := f.calibrate(t, core.CacheCalibrateInput{})
	if len(fits) != 0 || len(f.store.puts) != 0 {
		t.Errorf("fits %+v, puts %d; want none", fits, len(f.store.puts))
	}
	if log := f.log.String(); !strings.Contains(log, "level=WARN") || !strings.Contains(log, "vendor=fake-a") ||
		!strings.Contains(log, "vendor_model=m1") {
		t.Errorf("log %q, want a warning naming fake-a/m1", log)
	}
}

func TestCalibrateJob(t *testing.T) {
	demo := calibrateCalls(500, 20, 30*time.Millisecond, false)
	other := calibrateCalls(500, 20, 30*time.Millisecond, false)
	for i := range other {
		other[i].Project = "other"
	}
	f := calibrateSetup(demo)
	f.store.calls["other"] = other

	job := f.c.Job()
	if job.Name != "cache.calibrate" || job.Every != 24*time.Hour || job.PerProcess || job.Run == nil {
		t.Fatalf("job %+v, want cache.calibrate every 24 hours in one process at a time", job)
	}
	if err := job.Run(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	week := calibrateNow.Add(-7 * 24 * time.Hour)
	if len(f.store.puts) != 2 {
		t.Fatalf("puts %+v, want one per project", f.store.puts)
	}
	for i, project := range []string{"demo", "other"} {
		p := f.store.puts[i]
		if p.Project != project || !p.WindowStart.Equal(week) || !p.WindowEnd.Equal(calibrateNow) {
			t.Errorf("put %d: %+v, want %s over the 7 days before %v", i, p, project, calibrateNow)
		}
	}

	// A project whose calls cannot be read is logged, and the other still gets its fit.
	f.store.puts = nil
	f.store.fail["demo"] = errors.New("connection refused")
	if err := job.Run(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if len(f.store.puts) != 1 || f.store.puts[0].Project != "other" {
		t.Errorf("puts %+v, want other's fit only", f.store.puts)
	}
	if log := f.log.String(); !strings.Contains(log, "level=WARN") || !strings.Contains(log, "project=demo") ||
		!strings.Contains(log, "connection refused") {
		t.Errorf("log %q, want a warning for demo with its error", log)
	}
}

func TestCalibrateSkipsVendorsWithoutCache(t *testing.T) {
	calls := calibrateCalls(1000, 20, 30*time.Millisecond, false)
	for i := 500; i < 1000; i++ {
		calls[i].Vendor = "fake-gone" // left the registry since
	}
	f := calibrateSetup(calls)
	off := calibrateRulesA
	off.Mode = core.PromptCacheNone
	reg := calibrateRegistry{"demo": calibrateSnapshot("demo")}
	reg["demo"].Models["small-1"].Route[0].Vendors[0].PromptCacheRules = &off
	f.c.reg = reg
	if fits := f.calibrate(t, core.CacheCalibrateInput{}); len(fits) != 0 || len(f.store.puts) != 0 {
		t.Errorf("fits %+v, want none: fake-a caches nothing and fake-gone is not in the registry", fits)
	}
}
