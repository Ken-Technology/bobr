// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// wantProblem checks that err wraps ErrInvalid and holds "<field>: <msg>".
func wantProblem(t *testing.T, label string, err error, field, msg string) {
	t.Helper()
	if err == nil {
		t.Errorf("%s: accepted, want %s: %s", label, field, msg)
		return
	}
	if want := field + ": " + msg; !strings.Contains(err.Error(), want) {
		t.Errorf("%s: %v, want it to hold %q", label, err, want)
	}
}

func TestCachePolicyValidate(t *testing.T) {
	no := false
	for _, ok := range []CachePolicy{
		{},
		{Scope: CacheScopeProject, Sampling: true, Buckets: 2, IgnoreFields: []string{"user_ref"}, Plan: CachePlanOff, HoldMS: 60000, Predict: &no},
		{Buckets: 20},
		{Scope: CacheScopeTenant, Plan: CachePlanAuto, IgnoreFields: []string{"A-z_09"}},
	} {
		if err := ValidateSettings(Settings{Cache: &ok}); err != nil {
			t.Errorf("%+v: %v", ok, err)
		}
	}
	many := make([]string, 33)
	for i := range many {
		many[i] = fmt.Sprintf("f%d", i)
	}
	for _, c := range []struct {
		name   string
		policy CachePolicy
		field  string
		msg    string
	}{
		{"scope tenants", CachePolicy{Scope: "tenants"}, "settings.cache.scope", `must be tenant or project, got "tenants"`},
		{"buckets 1", CachePolicy{Buckets: 1}, "settings.cache.buckets", "must be 0, or 2 to 20, got 1"},
		{"buckets 21", CachePolicy{Buckets: 21}, "settings.cache.buckets", "must be 0, or 2 to 20, got 21"},
		{"buckets -1", CachePolicy{Buckets: -1}, "settings.cache.buckets", "must be 0, or 2 to 20, got -1"},
		{"33 ignore fields", CachePolicy{IgnoreFields: many}, "settings.cache.ignore_fields", "at most 32 names, got 33"},
		{"ignore field with a space", CachePolicy{IgnoreFields: []string{"ok", "a b"}}, "settings.cache.ignore_fields[1]",
			`must be a field name of 1 to 64 letters, digits, '_' or '-', got "a b"`},
		{"ignore field too long", CachePolicy{IgnoreFields: []string{strings.Repeat("a", 65)}}, "settings.cache.ignore_fields[0]",
			"must be a field name of 1 to 64 letters, digits, '_' or '-'"},
		{"ignore field twice", CachePolicy{IgnoreFields: []string{"user_ref", "x", "user_ref"}}, "settings.cache.ignore_fields[2]",
			"field user_ref is listed twice"},
		{"plan on", CachePolicy{Plan: "on"}, "settings.cache.plan", `must be auto or off, got "on"`},
		{"hold_ms -1", CachePolicy{HoldMS: -1}, "settings.cache.hold_ms", "must be 0 to 60000, got -1"},
		{"hold_ms 60001", CachePolicy{HoldMS: 60001}, "settings.cache.hold_ms", "must be 0 to 60000, got 60001"},
	} {
		err := ValidateSettings(Settings{Cache: &c.policy})
		if err != nil && !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v does not wrap ErrInvalid", c.name, err)
		}
		wantProblem(t, c.name, err, c.field, c.msg)
	}

	// The same checks run at every level, under that level's field.
	_, err := DecodeSpec(KindOperation, json.RawMessage(`{"group":"g","type":"chat","variants":[{"name":"a","weight":1,"settings":{"cache":{"plan":"on"}}}]}`))
	wantProblem(t, "variant", err, "variants[0].settings.cache.plan", `must be auto or off, got "on"`)
}

func TestSettingsSpecCacheValidate(t *testing.T) {
	for _, ok := range []string{
		`{}`,
		`{"cache_hot_share":0.9,"cache_warm_share":0.6,"cache_fingerprint_days":90,"cache_notify":["ops","hook"]}`,
		`{"cache_max_bytes":1,"cache_max_ttl_seconds":60,"cache_hot_share":1,"cache_warm_share":1}`,
		`{"cache_warm_share":0.8}`,
	} {
		if _, err := DecodeSpec(KindSettings, json.RawMessage(ok)); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, c := range []struct {
		spec, field, msg string
	}{
		{`{"cache_max_bytes":-1}`, "cache_max_bytes", "must be >= 0"},
		{`{"cache_max_ttl_seconds":-1}`, "cache_max_ttl_seconds", "must be >= 0"},
		{`{"cache_hot_share":1.5}`, "cache_hot_share", "must be 0 to 1, got 1.5"},
		{`{"cache_hot_share":-0.1}`, "cache_hot_share", "must be 0 to 1, got -0.1"},
		{`{"cache_warm_share":1.5}`, "cache_warm_share", "must be 0 to 1, got 1.5"},
		{`{"cache_warm_share":0.9}`, "cache_warm_share", "must be at most cache_hot_share (0.8), got 0.9"},
		{`{"cache_hot_share":0.4,"cache_warm_share":0.5}`, "cache_warm_share", "must be at most cache_hot_share (0.4), got 0.5"},
		{`{"cache_fingerprint_days":91}`, "cache_fingerprint_days", "must be 0 to 90, got 91"},
		{`{"cache_fingerprint_days":-1}`, "cache_fingerprint_days", "must be 0 to 90, got -1"},
		{`{"cache_notify":["a","b","c","d","e","f","g","h","i"]}`, "cache_notify", "at most 8 channels, got 9"},
		{`{"cache_notify":["ops","Ops!"]}`, "cache_notify[1]", `must be a channel name, got "Ops!"`},
		{`{"cache_notify":["ops","hook","ops"]}`, "cache_notify[2]", "channel ops is listed twice"},
	} {
		_, err := DecodeSpec(KindSettings, json.RawMessage(c.spec))
		wantProblem(t, c.spec, err, c.field, c.msg)
	}
}

func TestPromptCacheRulesValidate(t *testing.T) {
	for _, adapter := range []string{"anthropic", "openai", "gemini"} {
		if err := DefaultPromptCacheRules(adapter).Validate(); err != nil {
			t.Errorf("the %s default: %v", adapter, err)
		}
	}
	if err := (*PromptCacheRules)(nil).Validate(); err != nil {
		t.Errorf("nil rules: %v", err)
	}
	for _, c := range []struct {
		name  string
		rules PromptCacheRules
		field string
		msg   string
	}{
		{"no mode", PromptCacheRules{}, "prompt_cache_rules.mode", `must be auto, breakpoints or none, got ""`},
		{"mode lru", PromptCacheRules{Mode: "lru"}, "prompt_cache_rules.mode", `must be auto, breakpoints or none, got "lru"`},
		{"block_tokens -1", PromptCacheRules{Mode: "auto", BlockTokens: -1}, "prompt_cache_rules.block_tokens", "must be >= 0"},
		{"min_tokens -1", PromptCacheRules{Mode: "auto", MinTokens: -1}, "prompt_cache_rules.min_tokens", "must be >= 0"},
		{"ttl_seconds -1", PromptCacheRules{Mode: "auto", TTLSeconds: -1}, "prompt_cache_rules.ttl_seconds", "must be >= 0"},
		{"long_ttl_seconds -1", PromptCacheRules{Mode: "auto", LongTTLSeconds: -1}, "prompt_cache_rules.long_ttl_seconds", "must be >= 0"},
		{"max_breakpoints -1", PromptCacheRules{Mode: "auto", MaxBreakpoints: -1}, "prompt_cache_rules.max_breakpoints", "must be >= 0"},
		{"lookback_blocks -1", PromptCacheRules{Mode: "auto", LookbackBlocks: -1}, "prompt_cache_rules.lookback_blocks", "must be >= 0"},
		{"overflow_rpm -1", PromptCacheRules{Mode: "auto", OverflowRPM: -1}, "prompt_cache_rules.overflow_rpm", "must be >= 0"},
		{"long under short", PromptCacheRules{Mode: "breakpoints", TTLSeconds: 300, LongTTLSeconds: 10},
			"prompt_cache_rules.long_ttl_seconds", "must be 0 or at least ttl_seconds (300), got 10"},
		{"readable_at start", PromptCacheRules{Mode: "auto", ReadableAt: "start"}, "prompt_cache_rules.readable_at",
			`must be end or first_byte, got "start"`},
		{"affinity cookie", PromptCacheRules{Mode: "auto", Affinity: "cookie"}, "prompt_cache_rules.affinity",
			`must be prompt_cache_key, none or header:<name>, got "cookie"`},
		{"affinity header with no name", PromptCacheRules{Mode: "auto", Affinity: "header:"}, "prompt_cache_rules.affinity",
			`must be prompt_cache_key, none or header:<name>, got "header:"`},
		{"affinity header with a space", PromptCacheRules{Mode: "auto", Affinity: "header:x y"}, "prompt_cache_rules.affinity",
			`must be prompt_cache_key, none or header:<name>, got "header:x y"`},
		{"affinity header too long", PromptCacheRules{Mode: "auto", Affinity: "header:" + strings.Repeat("x", 65)},
			"prompt_cache_rules.affinity", "must be prompt_cache_key, none or header:<name>"},
	} {
		err := c.rules.Validate()
		if err != nil && !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v does not wrap ErrInvalid", c.name, err)
		}
		wantProblem(t, c.name, err, c.field, c.msg)
	}
	// A header that carries a vendor key, or that bobr or the HTTP client sets, is refused in any case.
	for _, name := range []string{"Authorization", "authorization", "X-Api-Key", "api-key", "Host", "Content-Length",
		"X-Bobr-Call-Id", "x-bobr-anything"} {
		err := (&PromptCacheRules{Mode: "auto", Affinity: "header:" + name}).Validate()
		wantProblem(t, "affinity header "+name, err, "prompt_cache_rules.affinity",
			"must not send the key in "+name+", a header that carries a vendor key or that bobr sets itself")
	}
	for _, ok := range []PromptCacheRules{
		{Mode: "auto", Affinity: "header:x-session-affinity"},
		{Mode: "auto", Affinity: "header:x-bobr"},
		{Mode: "auto", Affinity: "header:" + strings.Repeat("x", 64)},
		{Mode: "breakpoints", TTLSeconds: 300, LongTTLSeconds: 300, ReadableAt: "end", Affinity: "none"},
		{Mode: "none"},
	} {
		if err := ok.Validate(); err != nil {
			t.Errorf("%+v: %v", ok, err)
		}
	}

	// On a model, the rules are checked at the route vendor's path.
	_, err := DecodeSpec(KindModel, json.RawMessage(`{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","prompt_cache_rules":{"mode":"lru"}}]}]}`))
	wantProblem(t, "model", err, "route[0].vendors[0].prompt_cache_rules.mode", `must be auto, breakpoints or none, got "lru"`)
	if _, err := DecodeSpec(KindModel, json.RawMessage(`{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","prompt_cache_rules":{"mode":"auto","block_tokens":64}}]}]}`)); err != nil {
		t.Errorf("valid rules on a model: %v", err)
	}
}

func TestDefaultPromptCacheRules(t *testing.T) {
	want := map[string]PromptCacheRules{
		"anthropic": {Mode: PromptCacheBreakpoints, MinTokens: 1024, TTLSeconds: 300, LongTTLSeconds: 3600, MaxBreakpoints: 4,
			LookbackBlocks: 20, ReadableAt: ReadableAtFirstByte, Affinity: AffinityNone},
		"openai": {Mode: PromptCacheAuto, BlockTokens: 128, MinTokens: 1024, TTLSeconds: 300, ReadableAt: ReadableAtEnd,
			Affinity: AffinityPromptCacheKey, OverflowRPM: 15},
		"gemini": {Mode: PromptCacheNone},
		"":       {Mode: PromptCacheNone},
	}
	for adapter, w := range want {
		got := DefaultPromptCacheRules(adapter)
		if !reflect.DeepEqual(*got, w) {
			t.Errorf("DefaultPromptCacheRules(%q):\n got  %+v\n want %+v", adapter, *got, w)
		}
		if again := DefaultPromptCacheRules(adapter); again == got {
			t.Errorf("DefaultPromptCacheRules(%q) returned the same pointer twice", adapter)
		}
	}
	// A caller's change to its copy never reaches the next caller's.
	DefaultPromptCacheRules("openai").MinTokens = 1
	if DefaultPromptCacheRules("openai").MinTokens != 1024 {
		t.Error("a change to a returned copy changed the default")
	}

	if got := (RouteVendor{}).CacheRules("openai"); !reflect.DeepEqual(got, want["openai"]) {
		t.Errorf("RouteVendor{}.CacheRules(openai) = %+v", got)
	}
	own := PromptCacheRules{Mode: PromptCacheAuto, BlockTokens: 64, MinTokens: 256, TTLSeconds: 2}
	if got := (RouteVendor{PromptCacheRules: &own}).CacheRules("anthropic"); !reflect.DeepEqual(got, own) {
		t.Errorf("CacheRules with rules set = %+v, want %+v", got, own)
	}
}

func TestCacheDefaults(t *testing.T) {
	var nilPolicy *CachePolicy
	if nilPolicy.TTL() != 7*24*time.Hour || !nilPolicy.PlanOn() || !nilPolicy.PredictOn() || nilPolicy.ResponseOn() ||
		nilPolicy.ProjectScope() || nilPolicy.Hold() != 0 {
		t.Errorf("nil policy: ttl %v plan %v predict %v response %v project %v hold %v", nilPolicy.TTL(), nilPolicy.PlanOn(),
			nilPolicy.PredictOn(), nilPolicy.ResponseOn(), nilPolicy.ProjectScope(), nilPolicy.Hold())
	}
	zero := &CachePolicy{}
	if zero.TTL() != DefaultCacheTTL || !zero.PlanOn() || !zero.PredictOn() || zero.ResponseOn() || zero.ProjectScope() {
		t.Errorf("zero policy: ttl %v plan %v predict %v response %v project %v", zero.TTL(), zero.PlanOn(), zero.PredictOn(),
			zero.ResponseOn(), zero.ProjectScope())
	}
	no, yes := false, true
	set := &CachePolicy{Response: true, TTLSeconds: 2, Scope: CacheScopeProject, Plan: CachePlanOff, Predict: &no, HoldMS: 5000}
	if set.TTL() != 2*time.Second || set.PlanOn() || set.PredictOn() || set.Hold() != 5*time.Second || !set.ResponseOn() || !set.ProjectScope() {
		t.Errorf("set policy: ttl %v plan %v predict %v hold %v response %v project %v", set.TTL(), set.PlanOn(), set.PredictOn(),
			set.Hold(), set.ResponseOn(), set.ProjectScope())
	}
	if !(&CachePolicy{Predict: &yes}).PredictOn() || !(&CachePolicy{Plan: CachePlanAuto}).PlanOn() {
		t.Error("predict true or plan auto reads as off")
	}

	want := CacheLimits{MaxBytes: 1 << 30, MaxTTL: 30 * 24 * time.Hour, HotShare: 0.80, WarmShare: 0.50, FingerprintDays: 14}
	if got := (*SettingsSpec)(nil).CacheLimits(); !reflect.DeepEqual(got, want) {
		t.Errorf("nil settings: %+v, want %+v", got, want)
	}
	if got := (&SettingsSpec{}).CacheLimits(); !reflect.DeepEqual(got, want) {
		t.Errorf("zero settings: %+v, want %+v", got, want)
	}
	spec := &SettingsSpec{CacheMaxBytes: 5, CacheMaxTTLSeconds: 60, CacheHotShare: 0.9, CacheWarmShare: 0.6,
		CacheFingerprintDays: 3, CacheNotify: []string{"ops"}}
	got := spec.CacheLimits()
	if !reflect.DeepEqual(got, CacheLimits{MaxBytes: 5, MaxTTL: time.Minute, HotShare: 0.9, WarmShare: 0.6, FingerprintDays: 3,
		Notify: []string{"ops"}}) {
		t.Errorf("set settings: %+v", got)
	}
	got.Notify[0] = "changed"
	if spec.CacheNotify[0] != "ops" {
		t.Error("CacheLimits shares Notify with the settings")
	}

	// A count of seconds too large for a time.Duration saturates instead of wrapping to a negative lifetime.
	const huge = 1 << 62
	if ttl := (&CachePolicy{TTLSeconds: huge}).TTL(); ttl != math.MaxInt64 {
		t.Errorf("ttl_seconds %d: TTL %v, want the largest duration", huge, ttl)
	}
	if maxTTL := (&SettingsSpec{CacheMaxTTLSeconds: huge}).CacheLimits().MaxTTL; maxTTL != math.MaxInt64 {
		t.Errorf("cache_max_ttl_seconds %d: MaxTTL %v, want the largest duration", huge, maxTTL)
	}
	edge := int(math.MaxInt64 / int64(time.Second))
	if ttl := (&CachePolicy{TTLSeconds: edge}).TTL(); ttl != time.Duration(edge)*time.Second {
		t.Errorf("ttl_seconds %d: TTL %v, want %d seconds", edge, ttl, edge)
	}

	if got := CacheScopeOfTenant("t1"); got != "t:t1" {
		t.Errorf("CacheScopeOfTenant(t1) = %q", got)
	}
}

func TestComponentHashes(t *testing.T) {
	h := ComponentHashes{System: 1, Messages: 0x0102030405060708, Parameters: 3, Extra: 4, Model: 1<<64 - 1}
	b := h.Bytes()
	if len(b) != 40 {
		t.Fatalf("Bytes is %d bytes", len(b))
	}
	if b[7] != 1 || b[8] != 1 || b[15] != 8 || b[39] != 0xff {
		t.Errorf("Bytes is not big-endian in field order: %x", b)
	}
	back, err := ParseComponentHashes(b)
	if err != nil || back != h {
		t.Errorf("ParseComponentHashes = %+v, %v; want %+v", back, err, h)
	}
	for _, n := range []int{0, 39, 41} {
		if _, err := ParseComponentHashes(make([]byte, n)); !errors.Is(err, ErrInvalid) {
			t.Errorf("%d bytes: %v, want ErrInvalid", n, err)
		}
	}
	o := h
	o.Messages, o.Model = 9, 9
	if got := h.Differs(o); !slices.Equal(got, []string{"messages", "model"}) {
		t.Errorf("Differs = %v", got)
	}
	all := ComponentHashes{System: 9, Messages: 9, Parameters: 9, Extra: 9, Model: 9}
	if got := (ComponentHashes{}).Differs(all); !slices.Equal(got, []string{"system", "messages", "parameters", "extra", "model"}) {
		t.Errorf("Differs of all = %v", got)
	}
	if got := h.Differs(h); len(got) != 0 {
		t.Errorf("Differs of equal hashes = %v", got)
	}
}

func TestCachePlanValidate(t *testing.T) {
	for _, ok := range []CachePlan{
		{},
		{TTL: CacheTTLLong, Breakpoints: []string{"system", "message:-1"}, Affinity: "signature", AffinitySplit: 4},
		{TTL: CacheTTLShort, Breakpoints: []string{"tools", "system", "message:1000", "message:-1000"}, Affinity: "none", AffinitySplit: 64},
		{Affinity: "tenant"}, {Affinity: "entity"}, {Affinity: "session", WarmFirst: true},
	} {
		if err := ok.Validate(); err != nil {
			t.Errorf("%+v: %v", ok, err)
		}
	}
	for _, c := range []struct {
		name string
		plan CachePlan
		msg  string
	}{
		{"ttl", CachePlan{TTL: "forever"}, `plan: ttl must be short or long, got "forever"`},
		{"five breakpoints", CachePlan{Breakpoints: []string{"tools", "system", "message:1", "message:2", "message:3"}},
			"plan: at most 4 breakpoints, got 5"},
		{"unknown breakpoint", CachePlan{Breakpoints: []string{"user"}}, `plan: breakpoint "user" must be tools, system or message:N`},
		{"message 0", CachePlan{Breakpoints: []string{"message:0"}}, `plan: breakpoint "message:0" must be tools, system or message:N`},
		{"message 1001", CachePlan{Breakpoints: []string{"message:1001"}}, `plan: breakpoint "message:1001" must be tools, system or message:N`},
		{"message -1001", CachePlan{Breakpoints: []string{"message:-1001"}}, `plan: breakpoint "message:-1001" must be tools, system or message:N`},
		{"message not a number", CachePlan{Breakpoints: []string{"message:x"}}, `plan: breakpoint "message:x" must be tools, system or message:N`},
		{"message with a plus", CachePlan{Breakpoints: []string{"message:+1"}}, `plan: breakpoint "message:+1" must be tools, system or message:N`},
		{"breakpoint twice", CachePlan{Breakpoints: []string{"message:-1", "system", "message:-1"}}, "plan: breakpoint message:-1 is listed twice"},
		{"affinity", CachePlan{Affinity: "user"}, `plan: affinity must be none, signature, tenant, entity or session, got "user"`},
		{"split -1", CachePlan{AffinitySplit: -1}, "plan: affinity_split must be 0 to 64, got -1"},
		{"split 65", CachePlan{AffinitySplit: 65}, "plan: affinity_split must be 0 to 64, got 65"},
	} {
		err := c.plan.Validate()
		if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), c.msg) {
			t.Errorf("%s: %v, want ErrInvalid holding %q", c.name, err, c.msg)
		}
	}
	err := CachePlan{TTL: "x", AffinitySplit: 65}.Validate()
	if want := `plan: ttl must be short or long, got "x"; plan: affinity_split must be 0 to 64, got 65`; err == nil || err.Error() != want {
		t.Errorf("two problems: %v, want %q", err, want)
	}
}

func TestKindCacheIsChangeOnly(t *testing.T) {
	if KindCache != "cache" {
		t.Errorf("KindCache = %q", KindCache)
	}
	if !slices.Contains(ChangeOnlyKinds, KindCache) {
		t.Error("KindCache is not in ChangeOnlyKinds")
	}
	if slices.Contains(AllKinds, KindCache) || changeRoleKinds[KindCache] {
		t.Error("KindCache is a registry kind")
	}
	if _, err := DecodeSpec(KindCache, json.RawMessage(`{}`)); err == nil {
		t.Error("DecodeSpec knows kind cache")
	}
}

// The JSON contract of the cache types. They join contractCases here, so the cache workstream's cases live
// with its tests and the shared contract file changes only in the cases of the fields it added.
func init() { contractCases = append(contractCases, cacheContractCases...) }

var (
	hashes      = ComponentHashes{System: 1, Messages: 2, Parameters: 3, Extra: 4, Model: 5}
	fingerprint = Fingerprint{CallID: "c1", Project: "p", Operation: "o", Variant: "v", StartedAt: t0, PromptBytes: 2048,
		Signature: 7, Affinity: 8, Breakpoints: []Breakpoint{{Mark: 1, TTL: CacheTTLShort}}, Parts: hashes,
		Marks: []Mark{{Offset: 1024, Hash: 9, PartEnd: true}}}
	cachePlan = CachePlan{TTL: CacheTTLLong, Breakpoints: []string{"system"}, Affinity: "signature", AffinitySplit: 2, WarmFirst: true}
	simRun    = CacheSimulatedRun{Plan: &cachePlan, ReadShare: 0.5, WriteShare: 0.1, InputCostUSDDay: 3, AddedWaitMS: 20}
	opStats   = CacheOperationStats{Operation: "o", Calls: 10, Statuses: map[string]int64{"hit": 4}, HitRate: 0.4,
		BypassReasons: map[string]int64{"tools": 1}, SavedUSD: 0.2, SavedMS: 300, Entries: 4, Bytes: 4096}
	reportRow = CacheReportRow{Operation: "o", Variant: "v", Vendor: "fake-a", VendorModel: "vm", Calls: 10,
		PredictedRead: f(0.5), PredictedWrite: f(0.1), ModeledRead: f(0.4), AchievedRead: f(0.45), AchievedWrite: f(0.1),
		Tier: TierWarm, Error30d: f(0.05), PlanID: 3, CalibrationID: 4, ComputedAt: &t1}
	nearest      = CacheNearestEntry{SourceCallID: "c0", StoredAt: t0, Differs: []string{"messages"}}
	respExplain  = ResponseCacheExplanation{Status: CacheMiss, Reason: "first", Nearest: &nearest}
	promptExpl   = PromptCacheExplanation{Vendor: "fake-a", ReadTokens: 1, ModeledTokens: 2, PreviousCallID: "c0", SharedTokens: 3, FirstDifference: 40, Cause: CauseExpired}
	alertDeliver = CacheAlertDelivery{State: "failed", Error: "timeout", At: t1}
)

var cacheContractCases = []contractCase{
	{name: "PromptCacheRules",
		value: PromptCacheRules{Mode: "breakpoints", BlockTokens: 64, MinTokens: 256, TTLSeconds: 300, LongTTLSeconds: 3600,
			MaxBreakpoints: 4, LookbackBlocks: 20, ReadableAt: "end", Affinity: "header:x-affinity", OverflowRPM: 15},
		keys:   "mode block_tokens min_tokens ttl_seconds long_ttl_seconds max_breakpoints lookback_blocks readable_at affinity overflow_rpm",
		always: "mode"},
	{name: "ComponentHashes", value: hashes, keys: "system messages parameters extra model", always: "system messages parameters extra model"},
	{name: "Mark", value: Mark{Offset: 10, Hash: 11, PartEnd: true}, keys: "offset hash part_end", always: "offset hash"},
	{name: "Breakpoint", value: Breakpoint{Mark: 1, TTL: CacheTTLLong}, keys: "mark ttl", always: "mark ttl"},
	{name: "Fingerprint", value: fingerprint,
		keys:   "call_id project operation variant started_at prompt_bytes signature affinity breakpoints parts marks",
		always: "call_id project operation variant started_at prompt_bytes signature affinity breakpoints parts marks"},
	{name: "PrefixCall",
		value: PrefixCall{Fingerprint: fingerprint, AttemptAt: t1, Vendor: "fake-a", VendorModel: "vm", Lane: LaneSync, Status: "ok",
			LatencyMS: 100, TTFTMS: 20, Usage: usage, CachePlanID: 3, Tenant: "t", Entity: "e", SessionID: "s"},
		keys: "call_id project operation variant started_at prompt_bytes signature affinity breakpoints parts marks " +
			"attempt_at vendor vendor_model lane status latency_ms ttft_ms usage cache_plan_id tenant entity session_id",
		always: "call_id project operation variant started_at prompt_bytes signature affinity breakpoints parts marks " +
			"attempt_at vendor vendor_model lane status latency_ms ttft_ms usage cache_plan_id"},
	{name: "CachePurgeFilter", value: CachePurgeFilter{Operation: "o", Tenant: "t", All: true}, keys: "operation tenant all", always: ""},
	{name: "CachePlan", value: cachePlan, keys: "ttl breakpoints affinity affinity_split warm_first", always: "affinity_split"},
	{name: "CacheLeverResult", value: CacheLeverResult{Lever: "ttl", Value: "long", ReadShare: 0.6, USDDay: 1.5},
		keys: "lever value read_share usd_day", always: "lever value read_share usd_day"},
	{name: "CachePlanRecord",
		value: CachePlanRecord{ID: 1, Project: "p", Operation: "o", Variant: "v", Plan: cachePlan, ExpectedReadShare: 0.6,
			SavingUSDDay: 2, Levers: []CacheLeverResult{{Lever: "ttl", Value: "long"}}, Reason: "r", Active: true, CreatedAt: t0,
			EndedAt: &t1, EndReason: "replaced"},
		keys:   "id project operation variant plan expected_read_share saving_usd_day levers reason active created_at ended_at end_reason",
		always: "id project operation variant plan expected_read_share saving_usd_day levers reason active created_at"},
	{name: "CachePrediction",
		value: CachePrediction{Project: "p", Operation: "o", Variant: "v", Vendor: "fake-a", VendorModel: "vm", Day: t0, Calls: 10,
			PredictedRead: f(0.5), PredictedWrite: f(0.1), ModeledRead: f(0.4), AchievedRead: f(0.45), AchievedWrite: f(0.1),
			Tier: TierHot, PlanID: 3, CalibrationID: 4, ComputedAt: t1},
		keys: "project operation variant vendor vendor_model day calls predicted_read predicted_write modeled_read " +
			"achieved_read achieved_write tier plan_id calibration_id computed_at",
		always: "project operation variant vendor vendor_model day calls predicted_read predicted_write modeled_read " +
			"achieved_read achieved_write tier plan_id calibration_id computed_at"},
	{name: "CacheCalibration",
		value: CacheCalibration{ID: 1, Project: "p", Vendor: "fake-a", VendorModel: "vm", Replicas: 3, Stickiness: 0.9, Error: 0.05,
			Calls: 100, WindowStart: t0, WindowEnd: t1, ComputedAt: t1},
		keys:   "id project vendor vendor_model replicas stickiness error calls window_start window_end computed_at",
		always: "id project vendor vendor_model replicas stickiness error calls window_start window_end computed_at"},
	{name: "LanePrediction",
		value: LanePrediction{Lane: LaneBatch, Calls: 20, ReadShare: 0.5, WriteShare: 0.1, PromptTokens: 1000, ReadTokens: 500,
			WriteTokens: 100, InputCostUSD: f(0.01), Estimate: true},
		keys:   "lane calls read_share write_share prompt_tokens read_tokens write_tokens input_cost_usd estimate",
		always: "lane calls read_share write_share prompt_tokens read_tokens write_tokens input_cost_usd estimate"},
	{name: "CacheAlert",
		value: CacheAlert{ID: 1, Project: "p", Type: AlertTierChanged, Operation: "o", Variant: "v", Vendor: "fake-a", Day: t0, Body: raw,
			CreatedAt: t1, Delivered: map[string]CacheAlertDelivery{"ops": alertDeliver}},
		keys:   "id project type operation variant vendor day body created_at delivered",
		always: "id project type operation variant vendor day body created_at delivered"},
	{name: "CacheAlertDelivery", value: alertDeliver, keys: "state error at", always: "state at"},
	{name: "CacheExplanation", value: CacheExplanation{CallID: "c1", ResponseCache: respExplain, PromptCache: &promptExpl},
		keys: "call_id response_cache prompt_cache", always: "call_id response_cache"},
	{name: "ResponseCacheExplanation", value: respExplain, keys: "status reason nearest", always: "status"},
	{name: "CacheNearestEntry", value: nearest, keys: "source_call_id stored_at differs", always: "source_call_id stored_at differs"},
	{name: "PromptCacheExplanation", value: promptExpl,
		keys:   "vendor read_tokens modeled_tokens previous_call_id shared_tokens first_difference cause",
		always: "vendor read_tokens modeled_tokens shared_tokens first_difference cause"},
	{name: "CacheStats", value: CacheStats{Since: t0, Until: t1, Operations: []CacheOperationStats{opStats}},
		keys: "since until operations", always: "since until operations"},
	{name: "CacheOperationStats", value: opStats,
		keys:   "operation calls statuses hit_rate bypass_reasons saved_usd saved_ms entries bytes",
		always: "operation calls statuses hit_rate bypass_reasons saved_usd saved_ms entries bytes"},
	{name: "CachePurgeResult", value: CachePurgeResult{Deleted: 3, ChangeID: 9}, keys: "deleted change_id", always: "deleted change_id"},
	{name: "CacheReport", value: CacheReport{Rows: []CacheReportRow{reportRow}}, keys: "rows", always: "rows"},
	{name: "CacheReportRow", value: reportRow,
		keys: "operation variant vendor vendor_model calls predicted_read predicted_write modeled_read achieved_read achieved_write " +
			"tier error_30d plan_id calibration_id computed_at",
		always: "operation variant vendor vendor_model calls predicted_read predicted_write modeled_read achieved_read achieved_write " +
			"tier error_30d plan_id calibration_id computed_at"},
	{name: "CacheRefreshResult", value: CacheRefreshResult{Rows: 4, Alerts: 1}, keys: "rows alerts", always: "rows alerts"},
	{name: "CacheSimulateResult", value: CacheSimulateResult{Calls: 100, Baseline: simRun, Plans: []CacheSimulatedRun{simRun}},
		keys: "calls baseline plans", always: "calls baseline plans"},
	{name: "CacheSimulatedRun", value: simRun,
		keys:   "plan read_share write_share input_cost_usd_day added_wait_ms",
		always: "read_share write_share input_cost_usd_day added_wait_ms"},
}

func TestMarks(t *testing.T) {
	marks := []Mark{{Offset: 0, Hash: 1}, {Offset: 2048, Hash: 0xfedcba9876543210, PartEnd: true},
		{Offset: math.MaxUint32, Hash: math.MaxUint64}}
	b := MarksBytes(marks)
	if len(b) != 13*len(marks) {
		t.Fatalf("%d bytes, want %d", len(b), 13*len(marks))
	}
	// The layout other tasks read: offset uint32, hash uint64, part end byte, big-endian.
	if want := []byte{0, 0, 8, 0, 0xfe, 0xdc, 0xba, 0x98, 0x76, 0x54, 0x32, 0x10, 1}; !slices.Equal(b[13:26], want) {
		t.Fatalf("the second mark is % x, want % x", b[13:26], want)
	}
	got, err := ParseMarks(b)
	if err != nil || !reflect.DeepEqual(got, marks) {
		t.Fatalf("round trip: %+v, %v; want %+v", got, err, marks)
	}

	// No marks is an empty value, not nil: the marks column is NOT NULL, and pgx writes a nil slice as NULL.
	if b := MarksBytes(nil); b == nil || len(b) != 0 {
		t.Fatalf("no marks: %#v, want an empty non-nil slice", b)
	}
	if got, err := ParseMarks([]byte{}); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("no bytes: %#v, %v", got, err)
	}

	for _, bad := range [][]byte{b[:12], b[:14], append(slices.Clone(b), 0)} {
		if _, err := ParseMarks(bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("%d bytes: %v, want ErrInvalid", len(bad), err)
		}
	}
	bad := slices.Clone(b)
	bad[12] = 2
	if _, err := ParseMarks(bad); !errors.Is(err, ErrInvalid) {
		t.Errorf("part end byte 2: %v, want ErrInvalid", err)
	}
}

// TestDailyCacheUsageHasPlan: the ledger's daily sums split by plan, so a plan's achieved share is its
// own calls' and not the day's calls that ran with another plan or none.
func TestDailyCacheUsageHasPlan(t *testing.T) {
	var names []string
	typ := reflect.TypeFor[DailyCacheUsage]()
	for i := range typ.NumField() {
		names = append(names, typ.Field(i).Name)
	}
	want := []string{"Operation", "Variant", "Vendor", "VendorModel", "Lane", "PlanID", "Day", "Calls",
		"InputTokens", "CacheReadTokens", "CacheWriteTokens", "CacheWriteLongTokens"}
	if !slices.Equal(names, want) {
		t.Fatalf("DailyCacheUsage fields %v, want %v", names, want)
	}
}

// core.Store holds every cache store method.
var _ CacheStore = Store(nil)
