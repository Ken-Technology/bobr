// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptcache

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"hash"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// applyTestMAC is the keyed hash of the tests.
func applyTestMAC() hash.Hash { return hmac.New(sha256.New, []byte("test key")) }

// applyTestApplier is the apply step with applyTestMAC.
var applyTestApplier = NewApplier(applyTestMAC)

// applyTestInput is a call of demo's support.reply, default variant, as tenant t1.
func applyTestInput() core.PlanInput {
	return core.PlanInput{CallID: "call-1", Project: "demo", Tenant: "t1",
		Resolved: &core.Resolved{Operation: "support.reply", Variant: "default"}}
}

// applyTestPlan is plan 42 with p.
func applyTestPlan(p core.CachePlan) *core.CachePlanRecord {
	return &core.CachePlanRecord{ID: 42, Project: "demo", Operation: "support.reply", Variant: "default", Plan: p, Active: true}
}

// applyText is one text part.
func applyText(s string) core.ContentPart { return core.ContentPart{Type: core.PartText, Text: s} }

// applyTestRequest has 2 tools, 2 system parts and 4 messages of 2 parts each.
func applyTestRequest() *core.Request {
	req := &core.Request{
		Tools:  []core.Tool{{Name: "lookup"}, {Name: "reply"}},
		System: []core.ContentPart{applyText("You are a helper."), applyText("Answer briefly.")},
	}
	for i := 1; i <= 4; i++ {
		role := core.RoleUser
		if i%2 == 0 {
			role = core.RoleAssistant
		}
		req.Messages = append(req.Messages, core.Message{Role: role,
			Content: []core.ContentPart{applyText(fmt.Sprintf("m%d a", i)), applyText(fmt.Sprintf("m%d b", i))}})
	}
	return req
}

// applyHints lists every hinted position of req as "tool:i", "system:i" or "message:i:j" with its seconds.
func applyHints(req *core.Request) []string {
	var out []string
	for i, t := range req.Tools {
		if t.Cache != nil {
			out = append(out, fmt.Sprintf("tool:%d=%d", i, t.Cache.TTLSeconds))
		}
	}
	for i, p := range req.System {
		if p.Cache != nil {
			out = append(out, fmt.Sprintf("system:%d=%d", i, p.Cache.TTLSeconds))
		}
	}
	for i, m := range req.Messages {
		for j, p := range m.Content {
			if p.Cache != nil {
				out = append(out, fmt.Sprintf("message:%d:%d=%d", i, j, p.Cache.TTLSeconds))
			}
		}
	}
	return out
}

// applyRun applies plan with applyTestApplier; nil h means empty hints.
func applyRun(in core.PlanInput, plan *core.CachePlanRecord, fp *core.Fingerprint, req *core.Request, h *core.RouteHints) int64 {
	if h == nil {
		h = &core.RouteHints{}
	}
	return applyTestApplier.Apply(context.Background(), in, plan, fp, req, h)
}

func TestApplyBreakpointsAtPositions(t *testing.T) {
	req := applyTestRequest()
	plan := applyTestPlan(core.CachePlan{TTL: core.CacheTTLLong, Breakpoints: []string{"tools", "system", "message:2", "message:-1"}})
	if id := applyRun(applyTestInput(), plan, nil, req, nil); id != 42 {
		t.Fatalf("plan id %d, want 42", id)
	}
	want := "tool:1=3600 system:1=3600 message:1:1=3600 message:3:1=3600"
	if got := strings.Join(applyHints(req), " "); got != want {
		t.Errorf("hints %q, want %q", got, want)
	}
	if req.PromptCacheKey != "" {
		t.Errorf("PromptCacheKey %q with no affinity", req.PromptCacheKey)
	}
}

func TestApplyCopiesSlices(t *testing.T) {
	req := applyTestRequest()
	tools, system, messages := req.Tools, req.System, req.Messages
	content2, content4 := req.Messages[1].Content, req.Messages[3].Content
	plan := applyTestPlan(core.CachePlan{Breakpoints: []string{"tools", "system", "message:2", "message:-1"}})
	if id := applyRun(applyTestInput(), plan, nil, req, nil); id != 42 {
		t.Fatalf("plan id %d, want 42", id)
	}
	caller := &core.Request{Tools: tools, System: system, Messages: messages}
	if h := applyHints(caller); len(h) != 0 {
		t.Errorf("the caller's slices hold hints: %v", h)
	}
	for _, c := range [][]core.ContentPart{content2, content4} {
		for _, p := range c {
			if p.Cache != nil {
				t.Errorf("the caller's message content holds a hint")
			}
		}
	}
	if len(applyHints(req)) != 4 {
		t.Errorf("the request holds %v, want 4 hints", applyHints(req))
	}
}

func TestApplyShortTTL(t *testing.T) {
	for _, ttl := range []string{"", core.CacheTTLShort} {
		req := applyTestRequest()
		applyRun(applyTestInput(), applyTestPlan(core.CachePlan{TTL: ttl, Breakpoints: []string{"system"}}), nil, req, nil)
		if got := strings.Join(applyHints(req), " "); got != "system:1=300" {
			t.Errorf("ttl %q: hints %q, want system:1=300", ttl, got)
		}
	}
}

func TestApplyCallerHintWins(t *testing.T) {
	req := applyTestRequest()
	req.Messages[0].Content[0].Cache = &core.CacheHint{TTLSeconds: 60}
	plan := applyTestPlan(core.CachePlan{TTL: core.CacheTTLLong, Breakpoints: []string{"tools", "system"}, Affinity: "tenant"})
	if id := applyRun(applyTestInput(), plan, nil, req, nil); id != 42 {
		t.Fatalf("plan id %d, want 42 (the key was set)", id)
	}
	if got := strings.Join(applyHints(req), " "); got != "message:0:0=60" {
		t.Errorf("hints %q, want only the caller's message:0:0=60", got)
	}
	if !strings.HasPrefix(req.PromptCacheKey, "bobr-ten-") {
		t.Errorf("PromptCacheKey %q, want a tenant key", req.PromptCacheKey)
	}

	// With breakpoints only, the caller's hint leaves nothing to do.
	req = applyTestRequest()
	req.Tools[0].Cache = &core.CacheHint{}
	if id := applyRun(applyTestInput(), applyTestPlan(core.CachePlan{Breakpoints: []string{"system"}}), nil, req, nil); id != 0 {
		t.Errorf("plan id %d, want 0", id)
	}
	if got := strings.Join(applyHints(req), " "); got != "tool:0=0" {
		t.Errorf("hints %q, want only the caller's tool:0=0", got)
	}
}

// TestApplyCallerTopLevelHintWins checks a caller's automatic caching in Anthropic's format (a top-level
// cache_control) counts as a hint, and the same field in another format does not.
func TestApplyCallerTopLevelHintWins(t *testing.T) {
	plan := applyTestPlan(core.CachePlan{Breakpoints: []string{"system"}, Affinity: "tenant"})
	req := applyTestRequest()
	req.Format, req.Extra = "anthropic", map[string]json.RawMessage{"cache_control": json.RawMessage(`{"type":"ephemeral"}`)}
	if id := applyRun(applyTestInput(), plan, nil, req, nil); id != 42 {
		t.Fatalf("plan id %d, want 42 (the key was set)", id)
	}
	if h := applyHints(req); len(h) != 0 {
		t.Errorf("hints %v next to the caller's top-level cache_control, want none", h)
	}
	if !strings.HasPrefix(req.PromptCacheKey, "bobr-ten-") {
		t.Errorf("PromptCacheKey %q, want a tenant key", req.PromptCacheKey)
	}

	req = applyTestRequest()
	req.Format, req.Extra = "openai", map[string]json.RawMessage{"cache_control": json.RawMessage(`{"type":"ephemeral"}`)}
	applyRun(applyTestInput(), plan, nil, req, nil)
	if got := strings.Join(applyHints(req), " "); got != "system:1=300" {
		t.Errorf("openai format: hints %q, want system:1=300", got)
	}
}

func TestApplySkipsMissingPositions(t *testing.T) {
	req := applyTestRequest()
	req.Tools = nil
	req.Messages[1].Content = nil
	plan := applyTestPlan(core.CachePlan{Breakpoints: []string{"tools", "message:9", "message:-9", "message:2"}})
	if id := applyRun(applyTestInput(), plan, nil, req, nil); id != 0 {
		t.Errorf("plan id %d, want 0", id)
	}
	if h := applyHints(req); len(h) != 0 {
		t.Errorf("hints %v, want none", h)
	}

	// The positions that exist still get theirs.
	req = applyTestRequest()
	req.System = nil
	plan = applyTestPlan(core.CachePlan{Breakpoints: []string{"system", "message:9", "message:-4"}})
	if id := applyRun(applyTestInput(), plan, nil, req, nil); id != 42 {
		t.Errorf("plan id %d, want 42", id)
	}
	if got := strings.Join(applyHints(req), " "); got != "message:0:1=300" {
		t.Errorf("hints %q, want message:0:1=300", got)
	}
}

var applyHex16 = regexp.MustCompile(`^[0-9a-f]{16}$`)

// applyKeyFor applies an affinity plan to a fresh request and returns its key.
func applyKeyFor(t *testing.T, plan core.CachePlan, in core.PlanInput, fp *core.Fingerprint, sessionID string) string {
	t.Helper()
	req := applyTestRequest()
	h := &core.RouteHints{SessionID: sessionID}
	before := *h
	id := applyRun(in, applyTestPlan(plan), fp, req, h)
	if !reflect.DeepEqual(*h, before) {
		t.Errorf("Apply changed the route hints: %+v, was %+v", *h, before)
	}
	if (id == 42) != (req.PromptCacheKey != "") {
		t.Errorf("plan id %d with key %q", id, req.PromptCacheKey)
	}
	if got := AffinityKey(applyTestMAC, plan, in, fp, sessionID); got != req.PromptCacheKey {
		t.Errorf("AffinityKey %q, Apply set %q", got, req.PromptCacheKey)
	}
	return req.PromptCacheKey
}

func TestAffinityKeys(t *testing.T) {
	sig := core.CachePlan{Affinity: "signature"}
	if got := applyKeyFor(t, sig, applyTestInput(), &core.Fingerprint{Signature: 0x0123456789abcdef}, ""); got != "bobr-sig-0123456789abcdef" {
		t.Errorf("signature key %q", got)
	}
	if got := applyKeyFor(t, sig, applyTestInput(), nil, ""); got != "" {
		t.Errorf("signature key with no fingerprint %q, want none", got)
	}
	if got := applyKeyFor(t, sig, applyTestInput(), &core.Fingerprint{}, ""); got != "" {
		t.Errorf("signature key with signature 0 %q, want none", got)
	}

	for _, c := range []struct {
		affinity, prefix string
		set              func(in *core.PlanInput, v string) string // sets v on in, returns the session id
	}{
		{"tenant", "bobr-ten-", func(in *core.PlanInput, v string) string { in.Tenant = v; return "" }},
		{"entity", "bobr-ent-", func(in *core.PlanInput, v string) string { in.Entity = v; return "" }},
		{"session", "bobr-ses-", func(in *core.PlanInput, v string) string { return v }},
	} {
		plan := core.CachePlan{Affinity: c.affinity}
		key := func(v string) string {
			in := applyTestInput()
			in.Tenant = ""
			sid := c.set(&in, v)
			return applyKeyFor(t, plan, in, nil, sid)
		}
		k1, again, k2 := key("t1"), key("t1"), key("t2")
		if !strings.HasPrefix(k1, c.prefix) || !applyHex16.MatchString(strings.TrimPrefix(k1, c.prefix)) {
			t.Errorf("%s key %q, want %s and 16 hex characters", c.affinity, k1, c.prefix)
		}
		if k1 != again || k1 == k2 {
			t.Errorf("%s keys %q, %q, %q: want the same twice and another for t2", c.affinity, k1, again, k2)
		}
		if strings.Contains(strings.TrimPrefix(k1, c.prefix), "t1") {
			t.Errorf("%s key %q holds the name", c.affinity, k1)
		}
		if got := key(""); got != "" {
			t.Errorf("%s key with no value %q, want none", c.affinity, got)
		}
	}

	for _, none := range []string{"", "none"} {
		if got := applyKeyFor(t, core.CachePlan{Affinity: none, AffinitySplit: 4}, applyTestInput(), &core.Fingerprint{Signature: 1}, "s"); got != "" {
			t.Errorf("affinity %q key %q, want none", none, got)
		}
	}
}

func TestAffinitySplit(t *testing.T) {
	plan := core.CachePlan{Affinity: "tenant", AffinitySplit: 4}
	base := AffinityKey(applyTestMAC, core.CachePlan{Affinity: "tenant"}, applyTestInput(), nil, "")
	counts := map[string]int{}
	for i := range 200 {
		in := applyTestInput()
		in.UnitKey = fmt.Sprintf("unit-%d", i)
		key := AffinityKey(applyTestMAC, plan, in, nil, "")
		suffix, ok := strings.CutPrefix(key, base)
		if !ok {
			t.Fatalf("split key %q does not start with %q", key, base)
		}
		counts[suffix]++
		if again := AffinityKey(applyTestMAC, plan, in, nil, ""); again != key {
			t.Errorf("unit %s: %q then %q", in.UnitKey, key, again)
		}
	}
	if len(counts) != 4 {
		t.Errorf("suffixes %v, want exactly -0 to -3", counts)
	}
	for _, s := range []string{"-0", "-1", "-2", "-3"} {
		if counts[s] < 20 {
			t.Errorf("suffix %s %d times, want at least 20 (%v)", s, counts[s], counts)
		}
	}

	// With no unit key, the call id decides.
	byCall := map[string]bool{}
	for i := range 50 {
		in := applyTestInput()
		in.CallID = fmt.Sprintf("call-%d", i)
		key := AffinityKey(applyTestMAC, plan, in, nil, "")
		if again := AffinityKey(applyTestMAC, plan, in, nil, ""); again != key {
			t.Errorf("call %s: %q then %q", in.CallID, key, again)
		}
		byCall[key] = true
	}
	if len(byCall) < 2 {
		t.Errorf("50 call ids gave %d keys, want the call id to decide", len(byCall))
	}
	in := applyTestInput()
	in.UnitKey = "unit-7"
	unitKey := AffinityKey(applyTestMAC, plan, in, nil, "")
	in.CallID = "another-call"
	if got := AffinityKey(applyTestMAC, plan, in, nil, ""); got != unitKey {
		t.Errorf("with a unit key the call id changed the key: %q, %q", unitKey, got)
	}

	for _, k := range []int{0, 1} {
		if got := AffinityKey(applyTestMAC, core.CachePlan{Affinity: "tenant", AffinitySplit: k}, in, nil, ""); got != base {
			t.Errorf("split %d: %q, want %q", k, got, base)
		}
	}
}

func TestApplyKeepsCallerKey(t *testing.T) {
	req := applyTestRequest()
	req.PromptCacheKey = "mine"
	if id := applyRun(applyTestInput(), applyTestPlan(core.CachePlan{Affinity: "tenant"}), nil, req, nil); id != 0 {
		t.Errorf("plan id %d, want 0", id)
	}
	if req.PromptCacheKey != "mine" {
		t.Errorf("PromptCacheKey %q, want mine", req.PromptCacheKey)
	}
}

func TestApplySensitiveAndZeroRetention(t *testing.T) {
	plan := applyTestPlan(core.CachePlan{Breakpoints: []string{"system"}, Affinity: "tenant"})
	for _, c := range []struct {
		name      string
		sensitive bool
		privacy   *core.PrivacyNeed
		applies   bool
	}{
		{"zero retention", false, &core.PrivacyNeed{ZDR: true}, false},
		{"sensitive", true, nil, false},
		{"both", true, &core.PrivacyNeed{ZDR: true}, false},
		{"other privacy need", false, &core.PrivacyNeed{NoTraining: true}, true},
		{"neither", false, nil, true},
	} {
		in := applyTestInput()
		in.Resolved.Sensitive, in.Resolved.Privacy = c.sensitive, c.privacy
		req := applyTestRequest()
		id := applyRun(in, plan, nil, req, nil)
		if c.applies {
			if id != 42 || len(applyHints(req)) != 1 || req.PromptCacheKey == "" {
				t.Errorf("%s: plan id %d, hints %v, key %q: want the plan applied", c.name, id, applyHints(req), req.PromptCacheKey)
			}
			continue
		}
		if id != 0 || len(applyHints(req)) != 0 || req.PromptCacheKey != "" {
			t.Errorf("%s: plan id %d, hints %v, key %q: want nothing", c.name, id, applyHints(req), req.PromptCacheKey)
		}
	}

	// A sensitive call's own hint passes as sent.
	in := applyTestInput()
	in.Resolved.Sensitive = true
	req := applyTestRequest()
	req.System[0].Cache = &core.CacheHint{TTLSeconds: 120}
	if id := applyRun(in, plan, nil, req, nil); id != 0 {
		t.Errorf("plan id %d, want 0", id)
	}
	if got := strings.Join(applyHints(req), " "); got != "system:0=120" || req.PromptCacheKey != "" {
		t.Errorf("hints %q key %q, want the caller's system:0=120 and no key", got, req.PromptCacheKey)
	}
}

func TestApplyPlanOff(t *testing.T) {
	in := applyTestInput()
	in.Resolved.Settings.Cache = &core.CachePolicy{Plan: core.CachePlanOff}
	req := applyTestRequest()
	plan := applyTestPlan(core.CachePlan{Breakpoints: []string{"system"}, Affinity: "tenant"})
	if id := applyRun(in, plan, nil, req, nil); id != 0 || len(applyHints(req)) != 0 || req.PromptCacheKey != "" {
		t.Errorf("plan off: plan id %d, hints %v, key %q", id, applyHints(req), req.PromptCacheKey)
	}

	// auto and no cache block both apply.
	for _, pol := range []*core.CachePolicy{nil, {Plan: core.CachePlanAuto}} {
		in.Resolved.Settings.Cache = pol
		req := applyTestRequest()
		if id := applyRun(in, plan, nil, req, nil); id != 42 {
			t.Errorf("policy %+v: plan id %d, want 42", pol, id)
		}
	}
}

func TestApplyNothingToApply(t *testing.T) {
	plan := applyTestPlan(core.CachePlan{Breakpoints: []string{"system"}, Affinity: "tenant"})
	if id := applyRun(applyTestInput(), nil, nil, applyTestRequest(), nil); id != 0 {
		t.Errorf("nil plan: %d", id)
	}
	if id := applyRun(applyTestInput(), plan, nil, nil, nil); id != 0 {
		t.Errorf("nil request: %d", id)
	}
	in := applyTestInput()
	in.Resolved = nil
	if id := applyRun(in, plan, nil, applyTestRequest(), nil); id != 0 {
		t.Errorf("nil resolved: %d", id)
	}
	req := applyTestRequest()
	if id := applyTestApplier.Apply(context.Background(), applyTestInput(), plan, nil, req, nil); id != 42 || req.PromptCacheKey == "" {
		t.Errorf("nil hints: plan id %d key %q", id, req.PromptCacheKey)
	}
}
