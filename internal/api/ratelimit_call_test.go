// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/ratelimit"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/simple"
	"github.com/Ken-Technology/bobr/internal/wsproto"
)

type rlClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *rlClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }

// rlLimiter is a rate limiter on a fake clock, whose waits move the clock on and end at once.
func rlLimiter() *ratelimit.Limiter {
	clk := &rlClock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	return ratelimit.New(ratelimit.Options{Clock: clk, After: func(d time.Duration) <-chan time.Time {
		clk.mu.Lock()
		clk.t = clk.t.Add(d)
		clk.mu.Unlock()
		ch := make(chan time.Time, 1)
		ch <- clk.Now()
		return ch
	}})
}

// rlSlice boots the slice with rlLimiter and writes rate limit per-tenant with spec.
func rlSlice(t *testing.T, spec string) (*servertest.Server, *fakevendor.Vendor) {
	t.Helper()
	srv, fv := slice(t, func(p *api.Parts) { p.RateLimiter = rlLimiter() })
	tbStatus(t, srv, http.StatusOK, "PUT", "/admin/v1/objects/rate_limit/per-tenant", `{"spec":`+spec+`}`, core.HeaderReason, "test")
	return srv, fv
}

// wantRateRefused checks the headers of a call a rate limit refused.
func wantRateRefused(t *testing.T, resp *http.Response, retryAfter, limit string) {
	t.Helper()
	if resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") != retryAfter ||
		resp.Header.Get(core.HeaderShouldRetry) != "true" || resp.Header.Get(core.HeaderRateLimit) != limit ||
		resp.Header.Get(core.HeaderRateWait) != "" {
		t.Fatalf("got %d %v", resp.StatusCode, resp.Header)
	}
}

// A full bucket with no wait refuses the call with 429 rate_limited before any vendor, and records a refused row.
func TestRateLimitRefusesCall(t *testing.T) {
	srv, fv := rlSlice(t, `{"split_by":["tenant"],"rpm":1}`)
	if resp, body := chat(t, srv, sayHi, core.HeaderTenant, "acme"); resp.StatusCode != http.StatusOK {
		t.Fatalf("first call: %d %s", resp.StatusCode, body)
	}
	resp, body := chat(t, srv, sayHi, core.HeaderTenant, "acme")
	wantOpenAIError(t, resp, body, http.StatusTooManyRequests, core.CodeRateLimited, "rate limit per-tenant is full for tenant=acme (rpm 1)")
	wantRateRefused(t, resp, "60", `name="per-tenant", bucket="tenant=acme", rpm=1, action=refused`)
	if row := oneRow(t, srv, resp); row.Status != "refused" || row.ErrorKind != core.ErrLimited {
		t.Fatalf("row %+v", row)
	}
	if n := len(fv.Requests()); n != 1 {
		t.Fatalf("the vendor got %d requests, want 1", n)
	}
	if resp, body := chat(t, srv, sayHi, core.HeaderTenant, "globex"); resp.StatusCode != http.StatusOK {
		t.Fatalf("another tenant: %d %s", resp.StatusCode, body)
	}
}

// With wait_ms the call waits for room and then goes to the vendor; the answer says how long it waited.
func TestRateLimitWaitsThenSends(t *testing.T) {
	srv, fv := rlSlice(t, `{"split_by":["tenant"],"rpm":1,"wait_ms":120000}`)
	resp, _ := chat(t, srv, sayHi, core.HeaderTenant, "acme")
	if resp.Header.Get(core.HeaderRateWait) != "" || resp.Header.Get(core.HeaderRateLimit) != "" {
		t.Fatalf("first call: %v", resp.Header)
	}
	resp, body := chat(t, srv, sayHi, core.HeaderTenant, "acme")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderRateWait) != "60000" ||
		resp.Header.Get(core.HeaderRateLimit) != `name="per-tenant", bucket="tenant=acme", rpm=1, action=waited` {
		t.Fatalf("second call: %d %v %s", resp.StatusCode, resp.Header, body)
	}
	if n := len(fv.Requests()); n != 2 {
		t.Fatalf("the vendor got %d requests, want 2", n)
	}
}

// The Anthropic route answers a rate_limit_error and the native route code rate_limited with kind limited, each
// with Retry-After and x-should-retry: true.
func TestRateLimitRefusalFormats(t *testing.T) {
	srv, fv := rlSlice(t, `{"rpm":1}`)
	if resp, body := chat(t, srv, sayHi); resp.StatusCode != http.StatusOK {
		t.Fatalf("first call: %d %s", resp.StatusCode, body)
	}
	const limit = `name="per-tenant", rpm=1, action=refused`
	resp, body := msgsPost(t, srv, `{"model":"small-1","max_tokens":64,"messages":[{"role":"user","content":"Say hi"}]}`)
	wantRateRefused(t, resp, "60", limit)
	if v := decode(t, body); at(v, "type") != "error" || at(v, "error", "type") != "rate_limit_error" ||
		at(v, "error", "message") != "rate limit per-tenant is full for all calls (rpm 1)" {
		t.Fatalf("anthropic: %s", body)
	}
	resp, body = srv.Do(t, "POST", "/v1/calls",
		`{"operation":"support.reply","request":{"messages":[{"role":"user","content":[{"type":"text","text":"Say hi"}]}]}}`)
	wantRateRefused(t, resp, "60", limit)
	if v := decode(t, body); at(v, "error", "code") != core.CodeRateLimited || at(v, "error", "kind") != string(core.ErrLimited) {
		t.Fatalf("native: %s", body)
	}
	if n := len(fv.Requests()); n != 1 {
		t.Fatalf("the vendor got %d requests, want 1", n)
	}
}

// A streamed answer carries the wait in its headers, and an observe limit marks the call it would have held.
func TestRateLimitStreamAndObserve(t *testing.T) {
	srv, _ := rlSlice(t, `{"split_by":["tenant"],"rpm":1,"wait_ms":120000}`)
	tbStatus(t, srv, http.StatusOK, "PUT", "/admin/v1/objects/rate_limit/trial", `{"spec":{"rpm":1,"mode":"observe"}}`, core.HeaderReason, "test")
	stream := `{"model":"small-1","stream":true,"messages":[{"role":"user","content":"Say hi"}]}`
	if resp, body := chat(t, srv, stream, core.HeaderTenant, "acme"); resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderRateLimit) != "" {
		t.Fatalf("first call: %d %v %s", resp.StatusCode, resp.Header, body)
	}
	resp, body := chat(t, srv, stream, core.HeaderTenant, "acme")
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") ||
		resp.Header.Get(core.HeaderRateWait) != "60000" ||
		resp.Header.Get(core.HeaderRateLimit) != `name="per-tenant", bucket="tenant=acme", rpm=1, action=waited` {
		t.Fatalf("streamed call: %d %v %s", resp.StatusCode, resp.Header, body)
	}
	// The wait moved the clock on a minute, so trial has room for one more call.
	if resp, body := chat(t, srv, sayHi, core.HeaderTenant, "globex"); resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderRateLimit) != "" {
		t.Fatalf("third call: %d %v %s", resp.StatusCode, resp.Header, body)
	}
	resp, body = chat(t, srv, sayHi, core.HeaderTenant, "initech") // per-tenant has room; trial is full
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderRateWait) != "" ||
		resp.Header.Get(core.HeaderRateLimit) != `name="trial", rpm=1, action=observed` {
		t.Fatalf("observed call: %d %v %s", resp.StatusCode, resp.Header, body)
	}
}

// A realtime socket passes through the rate limits like any call, so the 101 that opens it carries the wait and
// the limit that held it, or the observe limit that would have.
func TestRateLimitRealtimeHeaders(t *testing.T) {
	srv, _, _, _ := rtSetup(t, func(p *api.Parts) { p.RateLimiter = rlLimiter() })
	tbStatus(t, srv, http.StatusOK, "PUT", "/admin/v1/objects/rate_limit/per-tenant",
		`{"spec":{"split_by":["tenant"],"rpm":1,"wait_ms":120000}}`, core.HeaderReason, "test")
	tbStatus(t, srv, http.StatusOK, "PUT", "/admin/v1/objects/rate_limit/trial", `{"spec":{"rpm":1,"mode":"observe"}}`, core.HeaderReason, "test")
	open := func(tenant string) http.Header {
		t.Helper()
		conn, resp := realtimeDial(t, srv, "/v1/realtime/listen?model=live-m", core.HeaderOperation, "call.live", core.HeaderTenant, tenant)
		_ = conn.WriteRaw(wsproto.CloseFrame(wsproto.CloseNormal, "", true))
		return resp.Header
	}
	if h := open("acme"); h.Get(core.HeaderRateWait) != "" || h.Get(core.HeaderRateLimit) != "" {
		t.Fatalf("first socket: %v", h)
	}
	if h := open("acme"); h.Get(core.HeaderRateWait) != "60000" ||
		h.Get(core.HeaderRateLimit) != `name="per-tenant", bucket="tenant=acme", rpm=1, action=waited` {
		t.Fatalf("socket that waited: %v", h)
	}
	// The wait moved the clock on a minute, so trial has room for one more socket.
	if h := open("globex"); h.Get(core.HeaderRateLimit) != "" {
		t.Fatalf("third socket: %v", h)
	}
	if h := open("initech"); h.Get(core.HeaderRateWait) != "" || h.Get(core.HeaderRateLimit) != `name="trial", rpm=1, action=observed` {
		t.Fatalf("observed socket: %v", h)
	}
	// With no wait_ms, the upgrade is refused like any call. acme's bucket is still empty: the minute refilled the
	// request the second socket waited for.
	tbStatus(t, srv, http.StatusOK, "PUT", "/admin/v1/objects/rate_limit/per-tenant",
		`{"spec":{"split_by":["tenant"],"rpm":1}}`, core.HeaderReason, "test")
	_, _, err := realtimeTry(t, srv, "/v1/realtime/listen?model=live-m", core.HeaderOperation, "call.live", core.HeaderTenant, "acme")
	var he *wsproto.HandshakeError
	if !errors.As(err, &he) || he.Status != http.StatusTooManyRequests || he.Header.Get("Retry-After") != "60" ||
		he.Header.Get(core.HeaderError) != core.CodeRateLimited ||
		he.Header.Get(core.HeaderRateLimit) != `name="per-tenant", bucket="tenant=acme", rpm=1, action=refused` {
		t.Fatalf("refused socket: %v", err)
	}
}

// bobr's own catalog probe is not a customer call: a limit over all calls that traffic filled neither refuses nor
// counts it, so a full limit never reads as a model that failed its probe.
func TestRateLimitSkipsCatalogProbe(t *testing.T) {
	srv, fv := rlSlice(t, `{"rpm":1}`)
	if resp, body := chat(t, srv, sayHi); resp.StatusCode != http.StatusOK {
		t.Fatalf("first call: %d %s", resp.StatusCode, body)
	}
	row, err := api.New(srv.Parts).Probe(context.Background(), "demo", "small-1", "fake-a")
	if err != nil || row.Status != "ok" || row.Vendor != "fake-a" {
		t.Fatalf("probe row status=%q kind=%q vendor=%q msg=%q: %v", row.Status, row.ErrorKind, row.Vendor, row.ErrorMessage, err)
	}
	if n := len(fv.Requests()); n != 2 {
		t.Fatalf("the vendor got %d requests, want 2", n)
	}
	// The probe took no request from the limit: it is still full from the first call, not over it.
	resp, body := chat(t, srv, sayHi)
	wantOpenAIError(t, resp, body, http.StatusTooManyRequests, core.CodeRateLimited, "rate limit per-tenant is full for all calls (rpm 1)")
	wantRateRefused(t, resp, "60", `name="per-tenant", rpm=1, action=refused`)
}

// recLimiter records what each call asked the rate limiter and lets it through.
type recLimiter struct {
	simple.RateLimiter // every entry bucket has room
	mu                 sync.Mutex
	got                []core.RateLimitInput
}

func (r *recLimiter) Take(_ context.Context, in core.RateLimitInput) core.RateLimitTake {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.got = append(r.got, in)
	return core.RateLimitTake{}
}

func (r *recLimiter) calls() []core.RateLimitInput {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]core.RateLimitInput(nil), r.got...)
}

// Only gateway calls the cache did not answer are counted, on either live lane: no batch row, playground or eval
// call.
func TestRateLimitCountsGatewayCallsOnly(t *testing.T) {
	rec := &recLimiter{}
	srv, _ := slice(t, func(p *api.Parts) { p.RateLimiter = rec })
	if resp, body := chat(t, srv, sayHi, core.HeaderTenant, "acme"); resp.StatusCode != http.StatusOK {
		t.Fatalf("gateway call: %d %s", resp.StatusCode, body)
	}
	got := rec.calls()
	if len(got) != 1 || got[0].Project != "demo" || got[0].Snap == nil ||
		got[0].Call != (core.RateLimitCall{Group: "support", Operation: "support.reply", Model: "small-1", Tenant: "acme"}) {
		t.Fatalf("gateway call: %+v", got)
	}

	// A call on lane flex runs on the model's flex entry, so small-1 gets one.
	srv.MustCLI(t, "set", "model", "small-1", "--patch", `{"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"},`+
		`{"vendor":"fake-a","vendor_model":"small-1","lane":"flex","service_tier":"flex"}]}]}`, "--reason", "r")
	a := api.New(srv.Parts)
	callIn := func() api.CallInput {
		return api.CallInput{Principal: core.Principal{Project: "demo", Name: "runner", Kind: "key", Role: core.RoleAdmin},
			Operation: "support.reply", Tenant: "acme", Request: &core.Request{Messages: []core.Message{{Role: core.RoleUser,
				Content: []core.ContentPart{{Type: core.PartText, Text: "hi"}}}}}}
	}
	for name, set := range map[string]func(*api.CallInput){
		"eval":              func(in *api.CallInput) { in.Source = core.SourceEval },
		"playground":        func(in *api.CallInput) { in.Source = core.SourcePlayground },
		"batch row":         func(in *api.CallInput) { in.JobID = "j1" },
		"batch row on flex": func(in *api.CallInput) { in.JobID, in.Lane = "j1", core.LaneFlex },
	} {
		in := callIn()
		set(&in)
		if res := a.Call(context.Background(), in); res.Err != nil {
			t.Fatalf("%s: %v", name, res.Err)
		}
		if n := len(rec.calls()); n != 1 {
			t.Fatalf("%s: the rate limiter was asked %d times, want 1", name, n)
		}
	}
	// A live call on the flex lane counts like one on sync.
	in := callIn()
	in.Lane = core.LaneFlex
	if res := a.Call(context.Background(), in); res.Err != nil {
		t.Fatalf("flex lane: %v", res.Err)
	}
	if got := rec.calls(); len(got) != 2 || got[1].Call != got[0].Call {
		t.Fatalf("flex lane: %+v", got)
	}

	hits := &recLimiter{}
	srv, fv := slice(t, func(p *api.Parts) { p.RateLimiter, p.Cache = hits, hitCache{storedAt: time.Now()} })
	if resp, body := chat(t, srv, sayHi, core.HeaderTenant, "acme"); resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderCache) != "hit" {
		t.Fatalf("cache hit: %d %s", resp.StatusCode, body)
	}
	if n := len(hits.calls()); n != 0 || len(fv.Requests()) != 0 {
		t.Fatalf("cache hit: the rate limiter was asked %d times", n)
	}
}

// A limit means the same whatever lane serves the call. A call forced onto flex with X-Bobr-Lane is counted, so a
// key cannot skip its limit with the header, and so is a flex-first call: once, whether flex serves it or it moves
// on to sync.
func TestRateLimitCountsFlexCalls(t *testing.T) {
	putLimit := func(t *testing.T, s *flexSetup, spec string) {
		t.Helper()
		tbStatus(t, s.srv, http.StatusOK, "PUT", "/admin/v1/objects/rate_limit/per-tenant", `{"spec":`+spec+`}`, core.HeaderReason, "test")
	}
	for name, header := range map[string][]string{"forced flex": {core.HeaderLane, "flex"}, "flex first": nil} {
		t.Run(name, func(t *testing.T) {
			s := newFlexSetup(t, func(p *api.Parts) { p.RateLimiter = rlLimiter() })
			putLimit(t, s, `{"split_by":["tenant"],"rpm":1}`)
			resp, out := s.callFor(t, "support.reply", "acme", 600000, header...)
			wantLane(t, resp, out, http.StatusOK, core.LaneFlex)
			resp, out = s.callFor(t, "support.reply", "acme", 600000, header...)
			wantLane(t, resp, out, http.StatusTooManyRequests, core.LaneFlex)
			wantRateRefused(t, resp, "60", `name="per-tenant", bucket="tenant=acme", rpm=1, action=refused`)
			// The refusal is the call's answer: it never moves on to sync, where the same limit counts it.
			if rows := s.rows(t, resp.Header.Get(core.HeaderCallID)); out.Error.Code != core.CodeRateLimited || len(rows) != 1 ||
				rows[0].Status != "refused" || rows[0].ErrorKind != core.ErrLimited {
				t.Fatalf("second call: %+v, rows %+v", out, rows)
			}
			if n := len(flexChats(s.a)) + len(flexChats(s.b)); n != 1 {
				t.Fatalf("the vendors got %d chat requests, want 1", n)
			}
		})
	}

	// A flex run that fails busy moves on to sync as the same call, counted once: by the flex run, which reached
	// the limits first. So is one whose flex run is refused on privacy.
	for name, privacy := range map[string][]string{"busy flex": nil, "privacy": {core.HeaderPrivacy, "no-training"}} {
		t.Run(name, func(t *testing.T) {
			rec := &recLimiter{}
			s := newFlexSetup(t, func(p *api.Parts) { p.RateLimiter = rec })
			if privacy != nil {
				s.srv.MustCLI(t, "set", "vendor", "fake-a", "--patch",
					`{"privacy":{"no_training":"account","evidence":"assumed for this test, not proven"}}`, "--reason", "test: no training")
			} else {
				s.a.Script(fakevendor.Reply{Status: http.StatusTooManyRequests})
			}
			resp, out := s.callFor(t, "support.reply", "acme", 600000, privacy...)
			wantLane(t, resp, out, http.StatusOK, core.LaneSync)
			if rows := s.rows(t, out.CallID); len(rows) != 2 || rows[0].Lane != core.LaneFlex || rows[1].Lane != core.LaneSync {
				t.Fatalf("rows %+v, want a flex row, then a sync row", rows)
			}
			if got := rec.calls(); len(got) != 1 || got[0].Call.Tenant != "acme" {
				t.Fatalf("the rate limiter was asked %d times, want once: %+v", len(got), got)
			}
		})
	}

	// The answer of a call that waited on its flex run, then moved on to sync, carries that wait.
	t.Run("wait carried to sync", func(t *testing.T) {
		s := newFlexSetup(t, func(p *api.Parts) { p.RateLimiter = rlLimiter() })
		putLimit(t, s, `{"split_by":["tenant"],"rpm":1,"wait_ms":120000}`)
		resp, out := s.callFor(t, "support.reply", "acme", 0, core.HeaderLane, "sync")
		wantLane(t, resp, out, http.StatusOK, core.LaneSync)
		s.a.Script(fakevendor.Reply{Status: http.StatusTooManyRequests})
		resp, out = s.callFor(t, "support.reply", "acme", 600000)
		wantLane(t, resp, out, http.StatusOK, core.LaneSync)
		if resp.Header.Get(core.HeaderRateWait) != "60000" || len(out.Attempts) != 2 ||
			resp.Header.Get(core.HeaderRateLimit) != `name="per-tenant", bucket="tenant=acme", rpm=1, action=waited` {
			t.Fatalf("answer %v %+v", resp.Header, out)
		}
	})
}

// A flex-first call whose wait fits its deadline but not the flex run's share of it (the deadline less the sync
// p95 and 1 s) is answered as the same call on sync would be: the flex run is refused, and the call goes on to
// sync, which waits under the time left. Here the deadline is 75 s, the flex share 54 s and the wait 60 s.
func TestFlexFirstRateWaitLongerThanItsShareGoesOnToSync(t *testing.T) {
	const waited = `name="per-tenant", bucket="tenant=acme", rpm=1, action=waited`
	for name, header := range map[string][]string{"forced sync": {core.HeaderLane, "sync"}, "flex first": nil} {
		t.Run(name, func(t *testing.T) {
			s := newFlexSetup(t, func(p *api.Parts) { p.RateLimiter = rlLimiter() })
			s.srv.MustCLI(t, "set", "operation", "support.reply", "--patch", `{"settings":{"flex":{"min_deadline_ms":60000}}}`,
				"--reason", "test: flex first from 60 s")
			tbStatus(t, s.srv, http.StatusOK, "PUT", "/admin/v1/objects/rate_limit/per-tenant",
				`{"spec":{"split_by":["tenant"],"rpm":1,"wait_ms":120000}}`, core.HeaderReason, "test")
			resp, out := s.callFor(t, "support.reply", "acme", 0, core.HeaderLane, "sync") // takes the bucket's one token
			wantLane(t, resp, out, http.StatusOK, core.LaneSync)

			resp, out = s.callFor(t, "support.reply", "acme", 75000, header...)
			wantLane(t, resp, out, http.StatusOK, core.LaneSync)
			if resp.Header.Get(core.HeaderRateWait) != "60000" || resp.Header.Get(core.HeaderRateLimit) != waited {
				t.Fatalf("answer %v %+v", resp.Header, out)
			}
			rows := s.rows(t, out.CallID)
			if header == nil && (len(rows) != 2 || rows[0].Lane != core.LaneFlex || rows[0].Status != "refused" ||
				rows[0].ErrorKind != core.ErrLimited || rows[1].Lane != core.LaneSync || rows[1].Status != "ok") {
				t.Fatalf("rows %+v, want a refused flex row, then an ok sync row", rows)
			}
			if n := len(flexChats(s.a)) + len(flexChats(s.b)); n != 2 {
				t.Fatalf("the vendors got %d chat requests, want 2", n)
			}
		})
	}
}
