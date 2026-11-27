// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptcache

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/promptcache/sim"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// explainT0 is when the call each test explains starts its attempt: whole microseconds, as Postgres keeps them.
var explainT0 = time.Date(2026, 11, 22, 9, 0, 0, 0, time.UTC)

// explainAutoRules is the rules of a case that sets none: every block of 64 tokens from 256 tokens on, kept 2 seconds.
var explainAutoRules = core.PromptCacheRules{Mode: core.PromptCacheAuto, BlockTokens: 64, MinTokens: 256, TTLSeconds: 2}

// explainRegistry holds project demo's snapshot.
type explainRegistry struct{ snap *core.Snapshot }

func (r explainRegistry) Snapshot(project string) (*core.Snapshot, error) {
	if project != r.snap.Project {
		return nil, core.Errorf(core.ErrNotFound, "project %s does not exist", project)
	}
	return r.snap, nil
}

// explainSnapshot is project demo: fake-a on openai and fake-b on anthropic, model small-1 routed to fake-a then
// fake-b (vendor model m1 at both) with rules at both and prompt_cache as given, group support, and operation
// support.reply with the response cache on at scope (tenant or project).
func explainSnapshot(rules core.PromptCacheRules, promptCache bool, scope string) *core.Snapshot {
	a, b := rules, rules
	return &core.Snapshot{
		Project: "demo",
		Vendors: map[string]core.VendorSpec{"fake-a": {Adapter: "openai"}, "fake-b": {Adapter: "anthropic"}},
		Models: map[string]core.ModelSpec{"small-1": {Types: []core.OperationType{core.TypeChat},
			Capabilities: core.Capabilities{PromptCache: promptCache}, Route: []core.Tier{
				{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "m1", PromptCacheRules: &a}}},
				{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "m1", PromptCacheRules: &b}}},
			}}},
		Groups: map[string]core.GroupSpec{"support": {}},
		Operations: map[string]core.OperationSpec{"support.reply": {Group: "support", Type: core.TypeChat,
			Settings: core.Settings{Model: "small-1", Cache: &core.CachePolicy{Response: true, Scope: scope}}}},
	}
}

// explainMarks turns (offset, hash) pairs into marks.
func explainMarks(pairs ...[2]int) []core.Mark {
	m := make([]core.Mark, 0, len(pairs))
	for _, p := range pairs {
		m = append(m, core.Mark{Offset: p[0], Hash: uint64(p[1])})
	}
	return m
}

// explainPromptMarks is the marks of a prompt of n bytes, every 256 bytes and at its end. Its first shared bytes
// are the same in every prompt (a mark's hash is its offset); after them it is its own (the offset plus id << 32).
func explainPromptMarks(n, shared, id int) []core.Mark {
	hash := func(o int) int {
		if o <= shared {
			return o
		}
		return o + id<<32
	}
	var pairs [][2]int
	for o := 256; o < n; o += 256 {
		pairs = append(pairs, [2]int{o, hash(o)})
	}
	return explainMarks(append(pairs, [2]int{n, hash(n)})...)
}

// explainCall is one recorded call of support.reply in project demo: its ledger row and its fingerprint.
type explainCall struct {
	id          string
	vendor      string
	start       time.Time // the attempt's start, and the fingerprint's
	latency     time.Duration
	ttft        time.Duration
	bytes       int // the prompt's length
	shared      int // the bytes every prompt has in common; see explainPromptMarks
	uniq        int // the id of the rest
	breakpoints []core.Breakpoint
	affinity    uint64
	usage       core.Usage
	status      core.CacheStatus
	reason      string
	tenant      string
	parts       core.ComponentHashes
	project     string // "" means demo
	failed      bool   // the attempt failed with a 429
}

// explainBase is a call on fake-a of 4,096 bytes at 0.25 tokens a byte, whose first 3,072 bytes every prompt shares.
func explainBase(start time.Time, uniq int) explainCall {
	return explainCall{id: core.NewID(), vendor: "fake-a", start: start, latency: 500 * time.Millisecond, bytes: 4096,
		shared: 3072, uniq: uniq, usage: core.Usage{InputTokens: 1024, OutputTokens: 20}, status: core.CacheOff, tenant: "t1",
		parts: core.ComponentHashes{System: 1, Messages: 2, Parameters: 3, Extra: 4, Model: 5}}
}

// explainSeed writes each call's ledger row and fingerprint.
func explainSeed(t *testing.T, st *store.PG, calls ...explainCall) {
	t.Helper()
	ctx := context.Background()
	var rows []core.CallRow
	var fps []core.Fingerprint
	for _, c := range calls {
		project := c.project
		if project == "" {
			project = "demo"
		}
		row := core.CallRow{ID: c.id, CallID: c.id, Attempt: 1, Project: project, StartedAt: c.start,
			Operation: "support.reply", Group: "support", Variant: "default", Type: core.TypeChat, Model: "small-1", ModelVersion: 1,
			Vendor: c.vendor, VendorModel: "m1", Status: "ok", HTTPStatus: 200, FinishReason: "stop", Usage: c.usage,
			CostSource: core.CostPriceTable, LatencyMS: c.latency.Milliseconds(), TTFTMS: c.ttft.Milliseconds(),
			CacheStatus: c.status, CacheReason: c.reason, Tenant: c.tenant, Trusted: true, Source: "gateway", Lane: core.LaneSync}
		if c.failed {
			row.Status, row.ErrorKind, row.HTTPStatus, row.FinishReason = "error", core.ErrRateLimit, 429, ""
		}
		rows = append(rows, row)
		if c.bytes > 0 {
			fps = append(fps, core.Fingerprint{CallID: c.id, Project: project, Operation: "support.reply", Variant: "default",
				StartedAt: c.start, PromptBytes: c.bytes, Signature: 7, Affinity: c.affinity, Breakpoints: c.breakpoints,
				Parts: c.parts, Marks: explainPromptMarks(c.bytes, c.shared, c.uniq)})
		}
	}
	if _, err := st.InsertCalls(ctx, rows); err != nil {
		t.Fatal(err)
	}
	if err := st.PutFingerprints(ctx, fps); err != nil {
		t.Fatal(err)
	}
}

// explainOf explains one call or fails the test.
func explainOf(t *testing.T, st *store.PG, snap *core.Snapshot, callID string) *core.CacheExplanation {
	t.Helper()
	got, err := NewExplainer(st, explainRegistry{snap}, nil).Explain(context.Background(), "demo", callID)
	if err != nil {
		t.Fatalf("Explain: %v", err)
	}
	if got.CallID != callID {
		t.Fatalf("call_id %s, want %s", got.CallID, callID)
	}
	return got
}

// explainEntry is a stored entry of support.reply, variant default, in project demo.
func explainEntry(key byte, scope, source string, at time.Time, parts core.ComponentHashes) core.CacheEntry {
	return core.CacheEntry{Key: bytes.Repeat([]byte{key}, 32), BaseKey: bytes.Repeat([]byte{key}, 32), Project: "demo",
		Scope: scope, Operation: "support.reply", Variant: "default", Parts: parts, Answer: []byte("sealed"), SizeBytes: 6,
		SourceCallID: source, Vendor: "fake-a", VendorModel: "m1", CreatedAt: at, ExpiresAt: at.Add(time.Hour)}
}

func TestExplainResponseMiss(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	c := explainBase(explainT0, 1)
	c.status, c.reason = core.CacheMiss, "not_found"
	explainSeed(t, st, c)
	t1, t2 := core.CacheScopeOfTenant("t1"), core.CacheScopeOfTenant("t2")
	a := explainEntry(1, t1, core.NewID(), explainT0.Add(-2*time.Minute), core.ComponentHashes{System: 1, Messages: 9, Parameters: 3, Extra: 4, Model: 5})
	b := explainEntry(2, t1, core.NewID(), explainT0.Add(-time.Minute), core.ComponentHashes{System: 1, Messages: 9, Parameters: 3, Extra: 4, Model: 8})
	own := explainEntry(3, t1, c.id, explainT0.Add(time.Second), c.parts)
	other := explainEntry(4, t2, core.NewID(), explainT0.Add(-30*time.Second), c.parts)
	shared := explainEntry(5, core.CacheSharedScope, core.NewID(), explainT0.Add(-3*time.Minute),
		core.ComponentHashes{System: 1, Messages: 2, Parameters: 3, Extra: 4, Model: 6})
	if err := st.PutCacheEntries(ctx, []core.CacheEntry{a, b, own, other, shared}); err != nil {
		t.Fatal(err)
	}

	got := explainOf(t, st, explainSnapshot(explainAutoRules, true, core.CacheScopeTenant), c.id)
	rc := got.ResponseCache
	if rc.Status != core.CacheMiss || rc.Reason != "not_found" || rc.Nearest == nil {
		t.Fatalf("response cache %+v, want a miss for not_found with a nearest entry", rc)
	}
	if n := rc.Nearest; n.SourceCallID != a.SourceCallID || !n.StoredAt.Equal(a.CreatedAt) || !reflect.DeepEqual(n.Differs, []string{"messages"}) {
		t.Errorf("nearest %+v, want entry A (source %s, stored %v, differs [messages])", *n, a.SourceCallID, a.CreatedAt)
	}

	// With the operation's cache scope project, the entries are read from scope p.
	got = explainOf(t, st, explainSnapshot(explainAutoRules, true, core.CacheScopeProject), c.id)
	if n := got.ResponseCache.Nearest; n == nil || n.SourceCallID != shared.SourceCallID || !reflect.DeepEqual(n.Differs, []string{"model"}) {
		t.Errorf("project scope: nearest %+v, want the entry of scope p, differs [model]", n)
	}

	// An entry with equal parts differs in nothing: [], not null.
	same := explainEntry(6, core.CacheSharedScope, core.NewID(), explainT0.Add(-4*time.Minute), c.parts)
	if err := st.PutCacheEntries(ctx, []core.CacheEntry{same}); err != nil {
		t.Fatal(err)
	}
	got = explainOf(t, st, explainSnapshot(explainAutoRules, true, core.CacheScopeProject), c.id)
	body, err := json.Marshal(got.ResponseCache.Nearest)
	if err != nil {
		t.Fatal(err)
	}
	if n := got.ResponseCache.Nearest; n == nil || n.SourceCallID != same.SourceCallID || !bytes.Contains(body, []byte(`"differs":[]`)) {
		t.Errorf("equal parts: nearest %s, want the equal entry with differs []", body)
	}
}

func TestExplainResponseOtherStatuses(t *testing.T) {
	st := testdb.Store(t)
	snap := explainSnapshot(explainAutoRules, true, core.CacheScopeTenant)
	hit := explainBase(explainT0, 1)
	hit.status = core.CacheHit
	bypass := explainBase(explainT0.Add(time.Second), 2)
	bypass.status, bypass.reason = core.CacheBypass, "tools"
	bare := explainBase(explainT0.Add(2*time.Second), 3)
	bare.status, bare.reason, bare.bytes = core.CacheMiss, "not_found", 0 // no fingerprint
	explainSeed(t, st, hit, bypass, bare)
	if err := st.PutCacheEntries(context.Background(), []core.CacheEntry{
		explainEntry(1, core.CacheScopeOfTenant("t1"), core.NewID(), explainT0.Add(-time.Minute), hit.parts)}); err != nil {
		t.Fatal(err)
	}

	if got := explainOf(t, st, snap, hit.id); got.ResponseCache.Status != core.CacheHit || got.ResponseCache.Nearest != nil {
		t.Errorf("hit: %+v, want status hit and no nearest", got.ResponseCache)
	}
	if got := explainOf(t, st, snap, bypass.id); got.ResponseCache.Status != core.CacheBypass || got.ResponseCache.Reason != "tools" ||
		got.ResponseCache.Nearest != nil {
		t.Errorf("bypass: %+v, want bypass for tools and no nearest", got.ResponseCache)
	}
	got := explainOf(t, st, snap, bare.id)
	if got.ResponseCache.Status != core.CacheMiss || got.ResponseCache.Nearest != nil || got.PromptCache != nil {
		t.Errorf("a miss with no fingerprint: %+v, prompt %+v; want no nearest and no prompt half", got.ResponseCache, got.PromptCache)
	}
}

func TestExplainCauses(t *testing.T) {
	ms := time.Millisecond
	cStart := explainT0
	breakpointRules := core.PromptCacheRules{Mode: core.PromptCacheBreakpoints, MinTokens: 256, TTLSeconds: 300}
	for _, tc := range []struct {
		name        string
		rules       *core.PromptCacheRules // nil: explainAutoRules
		noCache     bool                   // the model's prompt_cache is false
		edit        func(p, c *explainCall)
		noPrevious  bool
		cause       core.CacheMissCause
		sharedBytes int
	}{
		{name: "hit", edit: func(p, c *explainCall) {
			p.shared, c.shared = 4096, 4096
			c.usage = core.Usage{InputTokens: 124, CacheReadTokens: 900}
		}, cause: core.CauseHit, sharedBytes: 4096},
		{name: "no_cache by mode", rules: &core.PromptCacheRules{Mode: core.PromptCacheNone}, cause: core.CauseNoCache, sharedBytes: 3072},
		{name: "no_cache by capability", noCache: true, cause: core.CauseNoCache, sharedBytes: 3072},
		{name: "below_minimum", edit: func(p, c *explainCall) { c.usage = core.Usage{InputTokens: 200} },
			cause: core.CauseBelowMinimum, sharedBytes: 3072},
		{name: "first_call with none before", noPrevious: true, cause: core.CauseFirstCall},
		{name: "first_call under the minimum", edit: func(p, c *explainCall) { p.shared, c.shared = 512, 512 },
			cause: core.CauseFirstCall, sharedBytes: 512},
		{name: "other_vendor", edit: func(p, c *explainCall) { p.vendor = "fake-b" }, cause: core.CauseOtherVendor, sharedBytes: 3072},
		{name: "in_flight", edit: func(p, c *explainCall) { p.start, p.latency = cStart.Add(-time.Second), 3*time.Second },
			cause: core.CauseInFlight, sharedBytes: 3072},
		{name: "readable at the first byte", rules: &core.PromptCacheRules{Mode: core.PromptCacheAuto, BlockTokens: 64, MinTokens: 256,
			TTLSeconds: 2, ReadableAt: core.ReadableAtFirstByte}, edit: func(p, c *explainCall) {
			p.start, p.latency, p.ttft = cStart.Add(-time.Second), 3*time.Second, 500*ms
		}, cause: core.CauseOtherReplica, sharedBytes: 3072},
		{name: "expired", edit: func(p, c *explainCall) { p.start = cStart.Add(-5500 * ms) }, cause: core.CauseExpired, sharedBytes: 3072},
		{name: "kept by the long lifetime", rules: &core.PromptCacheRules{Mode: core.PromptCacheAuto, BlockTokens: 64, MinTokens: 256,
			TTLSeconds: 2, LongTTLSeconds: 10}, edit: func(p, c *explainCall) {
			p.start = cStart.Add(-5500 * ms)
			p.breakpoints = []core.Breakpoint{{Mark: 15, TTL: core.CacheTTLLong}}
		}, cause: core.CauseOtherReplica, sharedBytes: 3072},
		{name: "prefix_changed", rules: &breakpointRules, edit: func(p, c *explainCall) {
			p.shared, c.shared = 2048, 2048
			p.breakpoints = []core.Breakpoint{{Mark: 13, TTL: core.CacheTTLShort}} // the mark at 3,584 bytes
		}, cause: core.CausePrefixChanged, sharedBytes: 2048},
		{name: "a breakpoint within the shared bytes", rules: &breakpointRules, edit: func(p, c *explainCall) {
			p.shared, c.shared = 2048, 2048
			p.breakpoints = []core.Breakpoint{{Mark: 3, TTL: core.CacheTTLShort}} // the mark at 1,024 bytes
		}, cause: core.CauseOtherReplica, sharedBytes: 2048},
		{name: "a keyed anthropic call's end breakpoint, past the shared bytes", rules: &breakpointRules, edit: func(p, c *explainCall) {
			p.vendor, c.vendor, p.affinity = "fake-b", "fake-b", 42
		}, cause: core.CausePrefixChanged, sharedBytes: 3072},
		{name: "a keyed anthropic call's end breakpoint, all shared", rules: &breakpointRules, edit: func(p, c *explainCall) {
			p.vendor, c.vendor, p.affinity = "fake-b", "fake-b", 42
			p.shared, c.shared = 4096, 4096
		}, cause: core.CauseOtherReplica, sharedBytes: 4096},
		{name: "other_replica", cause: core.CauseOtherReplica, sharedBytes: 3072},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := testdb.Store(t)
			rules := explainAutoRules
			if tc.rules != nil {
				rules = *tc.rules
			}
			p, c := explainBase(cStart.Add(-1500*ms), 1), explainBase(cStart, 2) // P ends 1 s before C starts
			if tc.edit != nil {
				tc.edit(&p, &c)
			}
			if tc.noPrevious {
				explainSeed(t, st, c)
			} else {
				explainSeed(t, st, p, c)
			}
			got := explainOf(t, st, explainSnapshot(rules, !tc.noCache, core.CacheScopeTenant), c.id).PromptCache
			if got == nil {
				t.Fatal("no prompt half")
			}
			ratio := float64(c.usage.InputTokens+c.usage.CacheReadTokens) / float64(c.bytes)
			wantPrev, wantShared, wantFirst := p.id, int64(math.Round(float64(tc.sharedBytes)*ratio)), tc.sharedBytes
			switch {
			case tc.noPrevious:
				wantPrev, wantFirst = "", 0
			case tc.sharedBytes == c.bytes:
				wantFirst = -1
			}
			if got.Cause != tc.cause || got.PreviousCallID != wantPrev || got.SharedTokens != wantShared || got.FirstDifference != wantFirst {
				t.Errorf("got cause %s, previous %q, shared %d tokens, first difference %d; want %s, %q, %d, %d",
					got.Cause, got.PreviousCallID, got.SharedTokens, got.FirstDifference, tc.cause, wantPrev, wantShared, wantFirst)
			}
			if got.Vendor != c.vendor || got.ReadTokens != c.usage.CacheReadTokens {
				t.Errorf("vendor %s, read %d; want %s, %d", got.Vendor, got.ReadTokens, c.vendor, c.usage.CacheReadTokens)
			}
		})
	}
}

func TestExplainPicksTheLongestPrefix(t *testing.T) {
	st := testdb.Store(t)
	first := explainBase(explainT0.Add(-3*time.Second), 11)  // shares 3,072 bytes
	later := explainBase(explainT0.Add(-2*time.Second), 12)  // shares 3,072 bytes, later
	newest := explainBase(explainT0.Add(-1*time.Second), 13) // shares 1,024 bytes, newest
	newest.shared = 1024
	c := explainBase(explainT0, 2)
	explainSeed(t, st, first, later, newest, c)
	got := explainOf(t, st, explainSnapshot(explainAutoRules, true, core.CacheScopeTenant), c.id).PromptCache
	if got == nil || got.PreviousCallID != later.id || got.FirstDifference != 3072 || got.SharedTokens != 768 {
		t.Fatalf("prompt half %+v, want previous %s (the later of the two sharing 3,072 bytes), 768 tokens", got, later.id)
	}
}

// TestExplainPrefersACallItCouldRead checks explain names, of the calls the explained one could have read, the one
// sharing the longest prefix, before an older twin sharing more whose entry expired and a newer call on another vendor.
func TestExplainPrefersACallItCouldRead(t *testing.T) {
	st := testdb.Store(t)
	twin := explainBase(explainT0.Add(-10*time.Second), 2)            // the whole prompt, long expired
	readable := explainBase(explainT0.Add(-1500*time.Millisecond), 1) // 3,072 bytes, ended 1 s ago
	other := explainBase(explainT0.Add(-1200*time.Millisecond), 2)    // the whole prompt, on fake-b
	other.vendor = "fake-b"
	c := explainBase(explainT0, 2)
	explainSeed(t, st, twin, readable, other, c)
	got := explainOf(t, st, explainSnapshot(explainAutoRules, true, core.CacheScopeTenant), c.id).PromptCache
	if got == nil || got.PreviousCallID != readable.id || got.FirstDifference != 3072 || got.SharedTokens != 768 ||
		got.Cause != core.CauseOtherReplica {
		t.Fatalf("prompt half %+v, want previous %s (the call it could have read), 3,072 bytes, 768 tokens, other_replica",
			got, readable.id)
	}

	// With none it could have read, the call sharing the longest prefix, the latest on a tie: the one on fake-b.
	st = testdb.Store(t)
	c = explainBase(explainT0, 2)
	explainSeed(t, st, twin, other, c)
	got = explainOf(t, st, explainSnapshot(explainAutoRules, true, core.CacheScopeTenant), c.id).PromptCache
	if got == nil || got.PreviousCallID != other.id || got.FirstDifference != -1 || got.Cause != core.CauseOtherVendor {
		t.Fatalf("prompt half %+v, want previous %s on fake-b, the whole prompt shared, other_vendor", got, other.id)
	}
}

// TestExplainSkipsFailedCalls checks a previous call whose attempt failed is neither named nor replayed: the vendor
// cached nothing for it.
func TestExplainSkipsFailedCalls(t *testing.T) {
	st := testdb.Store(t)
	p := explainBase(explainT0.Add(-1500*time.Millisecond), 1)      // 3,072 bytes
	failed := explainBase(explainT0.Add(-1000*time.Millisecond), 2) // the whole prompt, but a 429
	failed.failed = true
	c := explainBase(explainT0, 2)
	explainSeed(t, st, p, failed, c)
	got := explainOf(t, st, explainSnapshot(explainAutoRules, true, core.CacheScopeTenant), c.id).PromptCache
	if got == nil || got.PreviousCallID != p.id || got.FirstDifference != 3072 {
		t.Fatalf("prompt half %+v, want previous %s sharing 3,072 bytes, not the failed call", got, p.id)
	}
	if want := explainReplay(t, st, 1, 0, p.id, c.id); got.ModeledTokens != want {
		t.Errorf("modeled %d tokens, want %d from replaying P and C alone", got.ModeledTokens, want)
	}
}

// explainReplay is the read tokens sim's replay gives the last of the calls, each at 0.25 tokens a byte, on fake-a's
// vendor model m1 with the auto rules and the given replicas and stickiness.
func explainReplay(t *testing.T, st *store.PG, replicas int, stickiness float64, ids ...string) int64 {
	t.Helper()
	var calls []sim.Call
	for _, id := range ids {
		pc, err := st.GetFingerprint(context.Background(), "demo", id)
		if err != nil {
			t.Fatal(err)
		}
		call := sim.FromPrefixCall(*pc, 0.25)
		call.Vendor = "fake-a\x00m1"
		calls = append(calls, call)
	}
	res, err := sim.Run(sim.Input{Calls: calls, Options: sim.Options{Mode: sim.ModeReplay}, Vendors: map[string]sim.Vendor{
		"fake-a\x00m1": {Adapter: "openai", Rules: explainAutoRules, Replicas: replicas, Stickiness: stickiness}}})
	if err != nil {
		t.Fatal(err)
	}
	return int64(math.Round(res.Calls[len(res.Calls)-1].ReadTokens))
}

// explainNoFits is a store whose calibration fits do not load.
type explainNoFits struct{ *store.PG }

func (explainNoFits) ListCacheCalibrations(context.Context, string) ([]core.CacheCalibration, error) {
	return nil, errors.New("the store is down")
}

// TestExplainModeledUsesTheNewestFit checks the replay runs fake-a's vendor model at its newest fit's replicas and
// stickiness, and at 1 replica and stickiness 1 when the fits do not load.
func TestExplainModeledUsesTheNewestFit(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	p, c := explainBase(explainT0.Add(-time.Second), 1), explainBase(explainT0, 2)
	explainSeed(t, st, p, c)
	for i, fit := range []struct {
		replicas   int
		stickiness float64
	}{{1, 1}, {4, 0}} {
		at := explainT0.Add(time.Duration(i-2) * time.Hour)
		if _, err := st.PutCacheCalibration(ctx, core.CacheCalibration{Project: "demo", Vendor: "fake-a", VendorModel: "m1",
			Replicas: fit.replicas, Stickiness: fit.stickiness, Calls: 500, WindowStart: at.Add(-time.Hour), WindowEnd: at,
			ComputedAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	one, four := explainReplay(t, st, 1, 1, p.id, c.id), explainReplay(t, st, 4, 0, p.id, c.id)
	if one == four {
		t.Fatalf("1 and 4 replicas both model %d tokens: the case cannot tell them apart", one)
	}
	snap := explainSnapshot(explainAutoRules, true, core.CacheScopeTenant)
	if got := explainOf(t, st, snap, c.id).PromptCache; got == nil || got.ModeledTokens != four {
		t.Errorf("prompt half %+v, want %d modeled tokens from the newest fit (4 replicas)", got, four)
	}
	got, err := NewExplainer(explainNoFits{st}, explainRegistry{snap}, nil).Explain(ctx, "demo", c.id)
	if err != nil {
		t.Fatal(err)
	}
	if got.PromptCache == nil || got.PromptCache.ModeledTokens != one {
		t.Errorf("fits that do not load: prompt half %+v, want %d modeled tokens (1 replica)", got.PromptCache, one)
	}
}

// TestExplainVendorLeftTheRoute checks a vendor the route no longer names has its adapter's default rules.
func TestExplainVendorLeftTheRoute(t *testing.T) {
	st := testdb.Store(t)
	snap := explainSnapshot(explainAutoRules, true, core.CacheScopeTenant)
	snap.Vendors["fake-c"] = core.VendorSpec{Adapter: "anthropic"}
	p, c := explainBase(explainT0.Add(-6*time.Second), 1), explainBase(explainT0, 2)
	p.vendor, c.vendor = "fake-c", "fake-c"
	p.shared, c.shared = 4096, 4096
	explainSeed(t, st, p, c)
	// Anthropic's defaults: breakpoints from 1,024 tokens, kept 300 s. P set no breakpoint, so the vendor kept nothing
	// of it: prefix_changed. The route's rules would say expired (2 s), and no rules no_cache.
	got := explainOf(t, st, snap, c.id).PromptCache
	if got == nil || got.PreviousCallID != p.id || got.Cause != core.CausePrefixChanged {
		t.Fatalf("prompt half %+v, want previous %s and prefix_changed", got, p.id)
	}
}

// TestExplainCallNoLongerResolves checks a call whose operation left the registry is still explained, each vendor
// at its adapter's default rules whatever the model's capabilities said.
func TestExplainCallNoLongerResolves(t *testing.T) {
	st := testdb.Store(t)
	snap := explainSnapshot(explainAutoRules, false, core.CacheScopeTenant)
	delete(snap.Operations, "support.reply")
	p, c := explainBase(explainT0.Add(-6*time.Second), 1), explainBase(explainT0, 2)
	p.shared, c.shared = 4096, 4096
	c.status, c.reason = core.CacheMiss, "not_found"
	explainSeed(t, st, p, c)
	// fake-a's openai defaults: automatic from 1,024 tokens, kept 300 s, so a call 5.5 s old was there to read:
	// other_replica. The route's rules would say expired (2 s), and the model's capability no_cache.
	got := explainOf(t, st, snap, c.id)
	if got.ResponseCache.Status != core.CacheMiss || got.PromptCache == nil || got.PromptCache.PreviousCallID != p.id ||
		got.PromptCache.Cause != core.CauseOtherReplica {
		t.Fatalf("explanation %+v, prompt half %+v; want a miss, previous %s and other_replica", got.ResponseCache, got.PromptCache, p.id)
	}
}

func TestExplainModeled(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	p, c := explainBase(explainT0.Add(-time.Second), 1), explainBase(explainT0, 2)
	explainSeed(t, st, p, c)
	got := explainOf(t, st, explainSnapshot(explainAutoRules, true, core.CacheScopeTenant), c.id).PromptCache
	if got == nil {
		t.Fatal("no prompt half")
	}

	// The same two calls replayed by the simulator directly.
	pc, err := st.GetFingerprint(ctx, "demo", p.id)
	if err != nil {
		t.Fatal(err)
	}
	cc, err := st.GetFingerprint(ctx, "demo", c.id)
	if err != nil {
		t.Fatal(err)
	}
	res, err := sim.Run(sim.Input{Calls: []sim.Call{sim.FromPrefixCall(*pc, 0.25), sim.FromPrefixCall(*cc, 0.25)},
		Vendors: map[string]sim.Vendor{"fake-a": {Adapter: "openai", Rules: explainAutoRules, Replicas: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	want := int64(math.Round(res.Calls[1].ReadTokens))
	if want <= 0 || got.ModeledTokens != want {
		t.Fatalf("modeled %d tokens, want the simulator's %d (above 0)", got.ModeledTokens, want)
	}
}

func TestExplainUnknownCall(t *testing.T) {
	st := testdb.Store(t)
	c := explainBase(explainT0, 1)
	explainSeed(t, st, c)
	e := NewExplainer(st, explainRegistry{explainSnapshot(explainAutoRules, true, core.CacheScopeTenant)}, nil)
	for name, q := range map[string]struct{ project, id string }{
		"no rows":       {"demo", core.NewID()},
		"other project": {"other", c.id},
		"not a uuid":    {"demo", "abc"},
	} {
		if _, err := e.Explain(context.Background(), q.project, q.id); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("%s: %v, want ErrNotFound", name, err)
		}
	}
}

// TestExplainHoldsNoText checks the explanation's JSON names only positions, counts, ids and reasons: no hash.
func TestExplainHoldsNoText(t *testing.T) {
	st := testdb.Store(t)
	p, c := explainBase(explainT0.Add(-1500*time.Millisecond), 1), explainBase(explainT0, 2)
	c.status, c.reason = core.CacheMiss, "not_found"
	explainSeed(t, st, p, c)
	got := explainOf(t, st, explainSnapshot(explainAutoRules, true, core.CacheScopeTenant), c.id)
	body, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(body, &fields); err != nil {
		t.Fatal(err)
	}
	pc, ok := fields["prompt_cache"].(map[string]any)
	if !ok {
		t.Fatalf("no prompt_cache in %s", body)
	}
	want := []string{"cause", "first_difference", "modeled_tokens", "previous_call_id", "read_tokens", "shared_tokens", "vendor"}
	var keys []string
	for k := range pc {
		keys = append(keys, k)
	}
	if len(keys) != len(want) {
		t.Errorf("prompt_cache fields %v, want %v", keys, want)
	}
	for _, k := range want {
		if _, ok := pc[k]; !ok {
			t.Errorf("prompt_cache has no %s: %s", k, body)
		}
	}
}
