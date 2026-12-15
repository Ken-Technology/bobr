// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/ratelimit"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/simple"
)

// entryLimit is the rate limit at entry most tests name: one request a minute per tenant.
const entryLimit = `{"split_by":["tenant"],"rpm":1,"at":"entry"}`

// rateNote is the rows' left_out when fake-a's entry is left out for tenant acme's full minute of per-entry.
const rateNote = "left out for rate limit per-entry, full for tenant=acme (rpm 1): fake-a small-1"

// entryLimitRoute boots bobr with a rate limiter on a frozen clock (rlLimiter, which only a wait moves on), and the
// rate limiter given (nil for that one), writes rate limit per-entry with spec, and routes small-1 to fake-a, then
// fake-b, one tier each, both OpenAI-format, with entryA and entryB added to the entries ("" for none). Each tweak
// then changes the parts.
func entryLimitRoute(t *testing.T, rl core.RateLimiter, spec, entryA, entryB string, tweaks ...func(*api.Parts)) (*servertest.Server,
	*fakevendor.Vendor, *fakevendor.Vendor) {
	t.Helper()
	if rl == nil {
		rl = rlLimiter()
	}
	srv := servertest.Start(t, append([]func(*api.Parts){func(p *api.Parts) { p.RateLimiter = rl }}, tweaks...)...)
	fakeA, fakeB := fakevendor.Start(t), fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	routePut(t, srv, "vendor", "fake-b", `{"adapter":"openai","base_url":"`+fakeB.URL+`/v1","key_ref":"fake-b"}`)
	srv.MustCLI(t, "vendor", "key", "set", "fake-b", "--value", "sk-fake-b")
	routePut(t, srv, "rate_limit", "per-entry", spec)
	routePut(t, srv, "model", "small-1", `{"types":["chat"],"capabilities":{"thinking_levels":["low","medium","high"]},"price":{"input":1,"output":2},"route":[`+
		`{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"`+entryA+`}]},`+
		`{"vendors":[{"vendor":"fake-b","vendor_model":"small-1"`+entryB+`}]}]}`)
	return srv, fakeA, fakeB
}

// wantServed fails unless resp is a 200 from vendor whose rows are one attempt there, in tier, with left_out note.
func wantServed(t *testing.T, srv *servertest.Server, what string, resp *http.Response, body []byte, vendor string, tier int, note string) {
	t.Helper()
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != vendor || resp.Header.Get(core.HeaderRateLimit) != "" {
		t.Fatalf("%s: status %d vendor %q rate limit %q: %s", what, resp.StatusCode, resp.Header.Get(core.HeaderVendor),
			resp.Header.Get(core.HeaderRateLimit), body)
	}
	rows := routeAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
	if len(rows) != 1 || rows[0].Vendor != vendor || rows[0].Status != "ok" || rows[0].Tier != tier || rows[0].LeftOut != note {
		t.Fatalf("%s: rows = %+v", what, rows)
	}
}

// msgsFor is msgsPost with tenant's header.
func msgsFor(t *testing.T, srv *servertest.Server, tenant, body string) (*http.Response, []byte) {
	t.Helper()
	return srv.Do(t, "POST", "/v1/messages", body,
		"Authorization", "", "x-api-key", srv.AdminKey, "anthropic-version", "2023-06-01",
		core.HeaderOperation, "support.reply", core.HeaderTenant, tenant)
}

const (
	msgsHi   = `{"model":"small-1","max_tokens":64,"messages":[{"role":"user","content":"Say hi"}]}`
	nativeHi = `{"operation":"support.reply","tenant":"acme","request":{"messages":[{"role":"user","content":[{"type":"text","text":"Say hi"}]}]}}`
	streamHi = `{"model":"small-1","stream":true,"messages":[{"role":"user","content":"Say hi"}]}`
)

// TestEntryRateLimitLeavesOutAnEntry: fake-a's entry names a rate limit at entry of one request a minute per tenant.
// Tenant acme's first call takes it at fake-a. Its next calls, streamed, on /v1/messages and native, leave fake-a
// out before routing: fake-b answers each as the call's one attempt, in its configured tier 1, and the rows name
// fake-a in left_out. Another tenant has its own minute, and a call with no tenant is not counted.
func TestEntryRateLimitLeavesOutAnEntry(t *testing.T) {
	srv, fakeA, fakeB := entryLimitRoute(t, nil, entryLimit, `,"rate_limit":"per-entry"`, "")

	resp, body := chat(t, srv, sayHi, core.HeaderTenant, "acme")
	wantServed(t, srv, "first", resp, body, "fake-a", 0, "")

	stream := streamPostWith(t, srv, streamHi, core.HeaderTenant, "acme")
	if text, _, _ := streamText(t, streamEvents(t, stream)); text == "" || stream.Header.Get(core.HeaderVendor) != "fake-b" {
		t.Fatalf("stream: text %q, vendor %q", text, stream.Header.Get(core.HeaderVendor))
	}
	if rows := routeAttempts(t, srv, stream.Header.Get(core.HeaderCallID)); len(rows) != 1 || rows[0].Vendor != "fake-b" || rows[0].Tier != 1 || rows[0].LeftOut != rateNote {
		t.Fatalf("stream: rows = %+v", rows)
	}
	resp, body = msgsFor(t, srv, "acme", msgsHi)
	wantServed(t, srv, "messages", resp, body, "fake-b", 1, rateNote)
	resp, body = srv.Do(t, "POST", "/v1/calls", nativeHi)
	wantServed(t, srv, "native", resp, body, "fake-b", 1, rateNote)
	if len(fakeA.Requests()) != 1 || len(fakeB.Requests()) != 3 {
		t.Fatalf("fake-a got %d requests, fake-b %d", len(fakeA.Requests()), len(fakeB.Requests()))
	}

	resp, body = chat(t, srv, sayHi, core.HeaderTenant, "globex")
	wantServed(t, srv, "another tenant", resp, body, "fake-a", 0, "")
	for i := range 2 {
		resp, body = chat(t, srv, sayHi)
		wantServed(t, srv, fmt.Sprintf("no tenant %d", i), resp, body, "fake-a", 0, "")
	}
}

// TestEntryRateLimitTakenOnlyWhenTried: the rate limit is on fake-b's entry, the second tier. A call fake-a serves
// spends none of fake-b's minute: when fake-a fails the next call, fake-b still takes it. That try spent the minute,
// so on the call after, fake-b's try is refused before it is sent, and fake-a's failure is the answer. fake-a's row,
// the call's only one, was written before fake-b's try, so it does not name fake-b: only the rows written after a
// refusal do.
func TestEntryRateLimitTakenOnlyWhenTried(t *testing.T) {
	srv, fakeA, fakeB := entryLimitRoute(t, nil, entryLimit, "", `,"rate_limit":"per-entry"`)

	resp, body := chat(t, srv, sayHi, core.HeaderTenant, "acme")
	wantServed(t, srv, "served by fake-a", resp, body, "fake-a", 0, "")

	fakeA.SetDefault(fakevendor.Reply{Status: http.StatusInternalServerError})
	resp, body = chat(t, srv, sayHi, core.HeaderTenant, "acme")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-b" || len(fakeB.Requests()) != 1 {
		t.Fatalf("fake-a failing: status %d vendor %q, fake-b got %d requests: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), len(fakeB.Requests()), body)
	}

	resp, body = chat(t, srv, sayHi, core.HeaderTenant, "acme")
	if resp.StatusCode != http.StatusBadGateway || resp.Header.Get(core.HeaderVendor) != "fake-a" || len(fakeB.Requests()) != 1 {
		t.Fatalf("fake-b's minute spent: status %d vendor %q, fake-b got %d requests: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), len(fakeB.Requests()), body)
	}
	if rows := routeAttempts(t, srv, resp.Header.Get(core.HeaderCallID)); len(rows) != 1 || rows[0].Vendor != "fake-a" || rows[0].Status != "error" || rows[0].LeftOut != "" {
		t.Fatalf("rows = %+v", rows)
	}
}

// TestEntryRateLimitFailedTryCounts: a try the vendor answers with an error was sent, so it spends the minute: after
// fake-a's 500, acme's next call leaves fake-a out.
func TestEntryRateLimitFailedTryCounts(t *testing.T) {
	srv, fakeA, _ := entryLimitRoute(t, nil, entryLimit, `,"rate_limit":"per-entry"`, "")
	fakeA.Script(fakevendor.Reply{Status: http.StatusInternalServerError})
	resp, body := chat(t, srv, sayHi, core.HeaderTenant, "acme")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-b" || resp.Header.Get(core.HeaderFellBack) != "true" {
		t.Fatalf("first: status %d vendor %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
	}
	resp, body = chat(t, srv, sayHi, core.HeaderTenant, "acme")
	wantServed(t, srv, "after the failed try", resp, body, "fake-b", 1, rateNote)
	if n := len(fakeA.Requests()); n != 1 {
		t.Fatalf("fake-a got %d requests, want the failed one", n)
	}
}

// TestEntryRateLimitNoEntryLeft: both entries name per-entry, so they share its buckets: acme's first call takes the
// minute at fake-a, and its next calls find no entry left. Each is refused as a full rate limit refuses a call, in
// every format, streamed or not: 429 rate_limited with Retry-After and X-Bobr-Rate-Limit, nothing sent, and one
// refused row of kind limited, with no vendor, naming both entries.
func TestEntryRateLimitNoEntryLeft(t *testing.T) {
	srv, fakeA, fakeB := entryLimitRoute(t, nil, entryLimit, `,"rate_limit":"per-entry"`, `,"rate_limit":"per-entry"`)
	resp, body := chat(t, srv, sayHi, core.HeaderTenant, "acme")
	wantServed(t, srv, "first", resp, body, "fake-a", 0, "")

	const (
		mark = `name="per-entry", bucket="tenant=acme", rpm=1, action=refused`
		msg  = "rate limit per-entry is full for tenant=acme (rpm 1) at its route entries, and no other route entry is left"
		note = "left out for rate limit per-entry, full for tenant=acme (rpm 1): fake-a small-1, fake-b small-1"
	)
	wantRow := func(what string, resp *http.Response) {
		t.Helper()
		if row := oneRow(t, srv, resp); row.Status != "refused" || row.ErrorKind != core.ErrLimited || row.Vendor != "" || row.LeftOut != note {
			t.Fatalf("%s: row %+v", what, row)
		}
	}
	resp, body = chat(t, srv, sayHi, core.HeaderTenant, "acme")
	wantOpenAIError(t, resp, body, http.StatusTooManyRequests, core.CodeRateLimited, msg)
	wantRateRefused(t, resp, "60", mark)
	wantRow("chat", resp)

	stream := streamPostWith(t, srv, streamHi, core.HeaderTenant, "acme")
	sbody, _ := io.ReadAll(stream.Body)
	wantOpenAIError(t, stream, sbody, http.StatusTooManyRequests, core.CodeRateLimited, msg)
	wantRateRefused(t, stream, "60", mark)
	wantRow("stream", stream)

	resp, body = msgsFor(t, srv, "acme", msgsHi)
	wantRateRefused(t, resp, "60", mark)
	if v := decode(t, body); at(v, "error", "type") != "rate_limit_error" || at(v, "error", "message") != msg {
		t.Fatalf("messages: %s", body)
	}
	wantRow("messages", resp)

	resp, body = srv.Do(t, "POST", "/v1/calls", nativeHi)
	wantRateRefused(t, resp, "60", mark)
	if v := decode(t, body); at(v, "error", "code") != core.CodeRateLimited || at(v, "error", "kind") != string(core.ErrLimited) {
		t.Fatalf("native: %s", body)
	}
	wantRow("native", resp)

	if len(fakeA.Requests()) != 1 || len(fakeB.Requests()) != 0 {
		t.Fatalf("fake-a got %d requests, fake-b %d", len(fakeA.Requests()), len(fakeB.Requests()))
	}
}

// TestEntryRateLimitSensitiveNoteAndMetric: a sensitive operation's row keeps the note, which holds no request text;
// /metrics counts each entry left out, by vendor, model and rate limit.
func TestEntryRateLimitSensitiveNoteAndMetric(t *testing.T) {
	srv, _, _ := entryLimitRoute(t, nil, entryLimit, `,"rate_limit":"per-entry"`, "")
	srv.MustCLI(t, "op", "add", "support.secret", "--group", "support", "--model", "small-1", "--sensitive")
	for _, want := range []string{"fake-a", "fake-b"} {
		resp, body := chat(t, srv, sayHi, core.HeaderOperation, "support.secret", core.HeaderTenant, "acme")
		if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != want {
			t.Fatalf("status %d vendor %q, want %s: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), want, body)
		}
		rows := routeAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
		if want == "fake-b" && (len(rows) != 1 || !rows[0].Sensitive || rows[0].LeftOut != rateNote) {
			t.Fatalf("rows = %+v", rows)
		}
	}
	reader, _ := rolesNewKey(t, srv, "reader", core.RoleRead)
	resp, body := srv.Do(t, "GET", "/metrics", "", rolesAs(reader)...)
	if want := `bobr_rate_limit_left_out_total{project="demo",model="small-1",rate_limit="per-entry",vendor="fake-a"} 1` + "\n"; resp.StatusCode != http.StatusOK ||
		!strings.Contains(string(body), want) || strings.Contains(string(body), `bobr_input_left_out_total{`) {
		t.Fatalf("GET /metrics: %d, want %q:\n%s", resp.StatusCode, want, body)
	}
}

// roomyLimiter is a rate limiter whose entry buckets always say they have room at step 3a, so each try finds out at
// TakeTry, as a call does when another call took the last request between its step 3a and its try.
type roomyLimiter struct{ *ratelimit.Limiter }

func (roomyLimiter) Room(core.EntryBucket) time.Duration { return 0 }

// TestEntryRateLimitTakenAtTheTry: when the minute is spent between step 3a and the try, the try takes nothing and
// sends nothing: the call leaves fake-a out there, as step 3a would have, with no row for the try, and fake-b answers
// as the call's one attempt, in its configured tier 1, its row naming fake-a in left_out.
func TestEntryRateLimitTakenAtTheTry(t *testing.T) {
	srv, fakeA, fakeB := entryLimitRoute(t, roomyLimiter{rlLimiter()}, entryLimit, `,"rate_limit":"per-entry"`, "")
	resp, body := chat(t, srv, sayHi, core.HeaderTenant, "acme")
	wantServed(t, srv, "first", resp, body, "fake-a", 0, "")

	resp, body = chat(t, srv, sayHi, core.HeaderTenant, "acme")
	wantServed(t, srv, "at the try", resp, body, "fake-b", 1, rateNote)
	if resp.Header.Get(core.HeaderFellBack) == "true" {
		t.Fatal("X-Bobr-Fell-Back on a call fake-a sent nothing for")
	}
	if len(fakeA.Requests()) != 1 || len(fakeB.Requests()) != 1 {
		t.Fatalf("fake-a got %d requests, fake-b %d", len(fakeA.Requests()), len(fakeB.Requests()))
	}
}

// TestEntryRateLimitConcurrent: 20 calls of one tenant at once against fake-a's 5 a minute: exactly 5 reach fake-a,
// and fake-b serves the rest, whichever of step 3a and the try finds the bucket empty.
func TestEntryRateLimitConcurrent(t *testing.T) {
	srv, fakeA, fakeB := entryLimitRoute(t, nil, `{"split_by":["tenant"],"rpm":5,"at":"entry"}`, `,"rate_limit":"per-entry"`, "")
	const n = 20
	codes := make(chan int, n)
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			req, _ := http.NewRequest("POST", srv.URL+"/v1/chat/completions", strings.NewReader(sayHi))
			req.Header.Set("Authorization", "Bearer "+srv.AdminKey)
			req.Header.Set(core.HeaderOperation, "support.reply")
			req.Header.Set(core.HeaderTenant, "acme")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				codes <- 0
				return
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			codes <- resp.StatusCode
		})
	}
	wg.Wait()
	close(codes)
	for c := range codes {
		if c != http.StatusOK {
			t.Fatalf("a call answered %d", c)
		}
	}
	if a, b := len(fakeA.Requests()), len(fakeB.Requests()); a != 5 || b != n-5 {
		t.Fatalf("fake-a got %d requests, fake-b %d; want 5 and %d", a, b, n-5)
	}
}

// TestEntryRateLimitOverrides: a key with the grant rate-limits:per-entry sets the tenants' own minutes in
// bucket_limits, and nothing else. A tenant set to 0 is not limited, one set to 2 gets two tries a minute at fake-a.
func TestEntryRateLimitOverrides(t *testing.T) {
	srv, fakeA, _ := entryLimitRoute(t, nil, entryLimit, `,"rate_limit":"per-entry"`, "")
	planKey := tbNewKey(t, srv, `{"name":"plan-sync","role":"call","grants":["rate-limits:per-entry"]}`)
	tbStatus(t, srv, http.StatusOK, "PATCH", "/admin/v1/objects/rate_limit/per-entry", `{"patch":{"bucket_limits":{"acme":0,"globex":2}}}`,
		rolesAs(planKey, core.HeaderReason, "plan sync")...)
	resp, body := srv.Do(t, "PATCH", "/admin/v1/objects/rate_limit/per-entry", `{"patch":{"at":"call"}}`, rolesAs(planKey, core.HeaderReason, "x")...)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "this change to rate_limit per-entry needs the admin role")

	for i := range 3 {
		resp, body := chat(t, srv, sayHi, core.HeaderTenant, "acme")
		wantServed(t, srv, fmt.Sprintf("acme %d", i), resp, body, "fake-a", 0, "")
	}
	for i, want := range []string{"fake-a", "fake-a", "fake-b"} {
		resp, body := chat(t, srv, sayHi, core.HeaderTenant, "globex")
		if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != want {
			t.Fatalf("globex %d: status %d vendor %q, want %s: %s", i, resp.StatusCode, resp.Header.Get(core.HeaderVendor), want, body)
		}
	}
	if n := len(fakeA.Requests()); n != 5 {
		t.Fatalf("fake-a got %d requests, want 5", n)
	}
}

// TestEntryRateLimitWrites: a route entry names a rate limit that exists and counts at entry. A missing name, a
// limit that counts calls, a model of another type, a lane batch entry, an entry of a pool tier, a bad name and an at
// entry limit that waits or only observes are refused; so are deleting a limit an entry names and turning it back to
// at call.
func TestEntryRateLimitWrites(t *testing.T) {
	srv, _, _ := entryLimitRoute(t, nil, entryLimit, `,"rate_limit":"per-entry"`, "")
	routePut(t, srv, "rate_limit", "per-call", `{"rpm":60}`)
	model := func(entry string) string {
		return `{"spec":{"types":["chat"],"price":{"input":1,"output":2},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"` + entry + `}]}]}}`
	}
	for _, c := range []struct{ kind, name, body, want string }{
		{"model", "small-2", model(`,"rate_limit":"nope"`), "model small-2 route[0].vendors[0] names rate limit nope, which does not exist"},
		{"model", "small-2", model(`,"rate_limit":"per-call"`), "names rate limit per-call, which counts calls, not tries at an entry: set its at to entry"},
		{"model", "small-2", model(`,"rate_limit":"Per Entry"`), "route[0].vendors[0].rate_limit: must be a rate limit name"},
		{"model", "small-2", model(`,"rate_limit":"per-entry","lane":"batch"`), "route[0].vendors[0].rate_limit: applies to live calls only"},
		{"model", "small-2", `{"spec":{"types":["chat"],"price":{"input":1,"output":2},"route":[{"pool":{"initial":1},"vendors":[` +
			`{"vendor":"fake-a","vendor_model":"small-1","rate_limit":"per-entry"}]}]}}`, "route[0].vendors[0].rate_limit: not supported on pool tiers"},
		{"model", "emb-2", `{"spec":{"types":["embedding"],"price":{"input":1},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"e","rate_limit":"per-entry"}]}]}}`,
			"route[0].vendors[0].rate_limit: applies to chat and evaluation calls only"},
		{"rate_limit", "waits", `{"spec":{"rpm":5,"at":"entry","wait_ms":1000}}`, "wait_ms: must be 0 with at entry"},
		{"rate_limit", "watches", `{"spec":{"rpm":5,"at":"entry","mode":"observe"}}`, "mode: must be enforce with at entry"},
		{"rate_limit", "where", `{"spec":{"rpm":5,"at":"tier"}}`, "at: must be call or entry"},
		{"rate_limit", "per-entry", `{"spec":{"split_by":["tenant"],"rpm":1}}`, "names rate limit per-entry, which counts calls, not tries at an entry"},
	} {
		resp, body := srv.Do(t, "PUT", "/admin/v1/objects/"+c.kind+"/"+c.name, c.body, core.HeaderReason, "test")
		if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), c.want) {
			t.Fatalf("%s %s %s: %d %s, want 400 with %q", c.kind, c.name, c.body, resp.StatusCode, body, c.want)
		}
	}
	resp, body := srv.Do(t, "DELETE", "/admin/v1/objects/rate_limit/per-entry", "", core.HeaderReason, "test")
	if resp.StatusCode != http.StatusConflict || !strings.Contains(string(body), "rate_limit per-entry is still used by model small-1") {
		t.Fatalf("delete: %d %s", resp.StatusCode, body)
	}
	// An evaluation model takes it.
	routePut(t, srv, "model", "judge-2", `{"types":["evaluation"],"capabilities":{"json_schema":true},"price":{"input":1,"output":2},"route":[{"vendors":[`+
		`{"vendor":"fake-a","vendor_model":"j","via":"chat","rate_limit":"per-entry"}]}]}`)
	// A registry file loads a new rate limit at entry and the entry that names it in one apply, and the export keeps
	// both fields.
	registryfileApplyOK(t, srv, "application/yaml", "", "kind: rate_limit\nname: file-entry\nspec: {split_by: [tenant], rpm: 600, at: entry, bucket_limits: {acme: 0}}\n---\n"+
		"kind: model\nname: small-3\nspec:\n  types: [chat]\n  price: {input: 1, output: 2}\n  route:\n    - vendors:\n        - {vendor: fake-a, vendor_model: small-1, rate_limit: file-entry}\n")
	var gotLimit, gotEntry bool
	for _, d := range registryfileExportJSON(t, srv) {
		gotLimit = gotLimit || d.Kind == core.KindRateLimit && d.Name == "file-entry" && strings.Contains(string(d.Spec), `"at":"entry"`)
		gotEntry = gotEntry || d.Kind == core.KindModel && d.Name == "small-3" && strings.Contains(string(d.Spec), `"rate_limit":"file-entry"`)
	}
	if !gotLimit || !gotEntry {
		t.Fatalf("export: rate limit %v, entry %v", gotLimit, gotEntry)
	}
}

// evalEntryLimitSetup is evalLimitSetup with rate limit judge-tenant (per-entry's spec) written first, and fake-a,
// an OpenAI-format chat vendor, for via chat entries.
func evalEntryLimitSetup(t *testing.T, tiers ...string) (*servertest.Server, *fakevendor.Vendor, *fakevendor.Vendor, *fakevendor.Vendor) {
	t.Helper()
	srv := servertest.Start(t, func(p *api.Parts) { p.RateLimiter = rlLimiter() })
	fj, fw, fa := fakevendor.Start(t), fakevendor.Start(t), fakevendor.Start(t)
	fj.Key = "k-j"
	put(t, srv, "vendor", "fake-j", mappedJudgeX(t, fj.URL, false))
	srv.MustCLI(t, "vendor", "key", "set", "fake-j", "--value", "k-j")
	srv.MustCLI(t, "vendor", "add", "fake-w", "--adapter", "wire", "--base-url", fw.URL+"/wire")
	srv.RegisterSlice(t, fa, nil)
	routePut(t, srv, "rate_limit", "judge-tenant", entryLimit)
	put(t, srv, "model", "judge-lim", `{"types":["evaluation"],"capabilities":{"json_schema":true},"price":{"per_unit":0.01,"unit_kind":"vendor_unit","input":1,"output":2},`+
		`"route":[`+strings.Join(tiers, ",")+`]}`)
	srv.MustCLI(t, "group", "add", "leads")
	srv.MustCLI(t, "op", "add", "lead.lim", "--group", "leads", "--type", "evaluation", "--model", "judge-lim")
	return srv, fj, fw, fa
}

// evalFor posts an evaluation of "hello" on lead.lim for tenant.
func evalFor(t *testing.T, srv *servertest.Server, tenant string) (*http.Response, []byte) {
	t.Helper()
	return srv.Do(t, "POST", "/v1/evaluations", evalLimitBody("hello", "", ""), core.HeaderOperation, "lead.lim", core.HeaderTenant, tenant)
}

// TestEntryRateLimitEvaluation: an evaluation-only model counts the tries at its entries whatever adapter serves them:
// a mapped vendor, a wire vendor and a via chat one. Each tenant's second call leaves the limited entry out, and the
// next tier answers; with both entries limited, the call answers 429 rate_limited in bobr's admin format and sends
// nothing.
func TestEntryRateLimitEvaluation(t *testing.T) {
	const limited = `,"rate_limit":"judge-tenant"}`
	viaChat := `{"vendor":"fake-a","vendor_model":"small-x","via":"chat"`
	srv, fj, fw, fa := evalEntryLimitSetup(t, `{"vendors":[`+judgeJ+limited+`]}`, `{"vendors":[`+judgeW+`}]}`)
	for _, c := range []struct {
		tenant, route, first, next, note string
		firstV                           *fakevendor.Vendor
	}{
		{"acme", `[{"vendors":[` + judgeJ + limited + `]},{"vendors":[` + judgeW + `}]}]`, "fake-j", "fake-w",
			"left out for rate limit judge-tenant, full for tenant=acme (rpm 1): fake-j judge-x", fj},
		{"globex", `[{"vendors":[` + judgeW + limited + `]},{"vendors":[` + judgeJ + `}]}]`, "fake-w", "fake-j",
			"left out for rate limit judge-tenant, full for tenant=globex (rpm 1): fake-w judge-w", fw},
		{"initech", `[{"vendors":[` + viaChat + limited + `]},{"vendors":[` + judgeW + `}]}]`, "fake-a", "fake-w",
			"left out for rate limit judge-tenant, full for tenant=initech (rpm 1): fake-a small-x", fa},
	} {
		put(t, srv, "model", "judge-lim", `{"types":["evaluation"],"capabilities":{"json_schema":true},"price":{"per_unit":0.01,"unit_kind":"vendor_unit","input":1,"output":2},`+
			`"route":`+c.route+`}`)
		if c.firstV == fa {
			fa.SetDefault(fakevendor.Reply{Text: `{"verdicts":[{"item":"a","answers":[{"question":"q1","kind":"boolean","boolean":true,"probability":0.9}]}]}`})
		}
		resp, body := evalFor(t, srv, c.tenant)
		if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != c.first {
			t.Fatalf("%s first: %d vendor %q: %s", c.tenant, resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
		}
		seen := len(c.firstV.Requests())
		resp, body = evalFor(t, srv, c.tenant)
		if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != c.next || len(c.firstV.Requests()) != seen {
			t.Fatalf("%s next: %d vendor %q, %s got %d more requests: %s", c.tenant, resp.StatusCode, resp.Header.Get(core.HeaderVendor),
				c.first, len(c.firstV.Requests())-seen, body)
		}
		if rows := routeAttempts(t, srv, resp.Header.Get(core.HeaderCallID)); len(rows) != 1 || rows[0].Vendor != c.next || rows[0].Tier != 1 || rows[0].LeftOut != c.note {
			t.Fatalf("%s next: rows = %+v", c.tenant, rows)
		}
	}

	put(t, srv, "model", "judge-lim", `{"types":["evaluation"],"price":{"per_unit":0.01,"unit_kind":"vendor_unit"},"route":[`+
		`{"vendors":[`+judgeJ+limited+`]},{"vendors":[`+judgeW+limited+`]}]}`)
	if resp, body := evalFor(t, srv, "umbrella"); resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-j" {
		t.Fatalf("umbrella first: %d vendor %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
	}
	sent := len(fj.Requests()) + len(fw.Requests())
	resp, body := evalFor(t, srv, "umbrella")
	wantRateRefused(t, resp, "60", `name="judge-tenant", bucket="tenant=umbrella", rpm=1, action=refused`)
	if v := decode(t, body); at(v, "error", "code") != core.CodeRateLimited || at(v, "error", "kind") != string(core.ErrLimited) {
		t.Fatalf("no entry left: %s", body)
	}
	if n := len(fj.Requests()) + len(fw.Requests()); n != sent {
		t.Fatalf("no entry left: the vendors got %d more requests", n-sent)
	}
	if row := oneRow(t, srv, resp); row.Status != "refused" || row.ErrorKind != core.ErrLimited || row.Type != core.TypeEvaluation ||
		row.LeftOut != "left out for rate limit judge-tenant, full for tenant=umbrella (rpm 1): fake-j judge-x, fake-w judge-w" {
		t.Fatalf("no entry left: row %+v", row)
	}
}

// TestEntryRateLimitFlexGoesOnSync: the flex entry names the rate limit. Acme's first native call runs on flex and
// takes its minute; its next finds the flex entry full, so the flex run has no entry and sends nothing, and, as when
// flex is busy, the call goes on to sync, which answers. With every entry naming the limit, globex's second call finds
// the sync entries full too: the sync run's 429 is the answer, and nothing more is sent.
func TestEntryRateLimitFlexGoesOnSync(t *testing.T) {
	s := newFlexSetup(t, func(p *api.Parts) { p.RateLimiter = rlLimiter() })
	routePut(t, s.srv, "rate_limit", "per-entry", entryLimit)
	s.putModel(t, "small-1", flexModelWith(`,"rate_limit":"per-entry"`))
	resp, out := s.callFor(t, "support.reply", "acme", 600000)
	wantLane(t, resp, out, http.StatusOK, core.LaneFlex)

	resp, out = s.callFor(t, "support.reply", "acme", 600000)
	wantLane(t, resp, out, http.StatusOK, core.LaneSync)
	rows := s.rows(t, out.CallID)
	if len(rows) != 2 || rows[0].Lane != core.LaneFlex || rows[0].Status != "refused" || rows[0].ErrorKind != core.ErrLimited ||
		rows[0].LeftOut != rateNote || rows[1].Status != "ok" || rows[1].Lane != core.LaneSync || rows[1].LeftOut != "" {
		t.Fatalf("rows = %+v", rows)
	}
	if reqs := flexChats(s.a); len(reqs) != 2 || strings.Contains(string(reqs[1].Body), `"service_tier":"flex"`) {
		t.Fatalf("fake-a got %d chat requests, want the flex one, then one on sync", len(reqs))
	}
	if resp.Header.Get(core.HeaderRateLimit) != "" {
		t.Fatalf("X-Bobr-Rate-Limit %q on an answer sync served", resp.Header.Get(core.HeaderRateLimit))
	}

	s.putModel(t, "small-1", strings.ReplaceAll(flexModel, `"vendor_model":"small-1"`, `"vendor_model":"small-1","rate_limit":"per-entry"`))
	resp, out = s.callFor(t, "support.reply", "globex", 600000)
	wantLane(t, resp, out, http.StatusOK, core.LaneFlex)
	sent := len(flexChats(s.a)) + len(s.b.Requests())
	resp, out = s.callFor(t, "support.reply", "globex", 600000)
	wantLane(t, resp, out, http.StatusTooManyRequests, core.LaneSync)
	wantRateRefused(t, resp, "60", `name="per-entry", bucket="tenant=globex", rpm=1, action=refused`)
	if out.Error.Code != core.CodeRateLimited || out.Error.Kind != core.ErrLimited {
		t.Fatalf("both lanes full: %+v", out)
	}
	rows = s.rows(t, resp.Header.Get(core.HeaderCallID))
	if len(rows) != 2 || rows[0].Lane != core.LaneFlex || rows[0].Status != "refused" || rows[1].Lane != core.LaneSync ||
		rows[1].Status != "refused" || rows[1].ErrorKind != core.ErrLimited || rows[1].Vendor != "" ||
		rows[1].LeftOut != "left out for rate limit per-entry, full for tenant=globex (rpm 1): fake-a small-1, fake-b small-1" {
		t.Fatalf("rows = %+v", rows)
	}
	if got := len(flexChats(s.a)) + len(s.b.Requests()); got != sent {
		t.Fatalf("%d more requests sent with every entry full", got-sent)
	}
}

// TestEntryRateLimitAfterInputLimit: fake-a names no rate limit and takes no input over 300 tokens, and fake-b names
// per-entry. A long input leaves fake-a out, so once acme's minute at fake-b is spent, every entry left names a full
// limit at entry: the call is refused at its start, before the call-level limit per-call, two a minute, takes from
// acme's bucket. Acme's next short call still has its second request there, and fake-a serves it.
func TestEntryRateLimitAfterInputLimit(t *testing.T) {
	srv, fakeA, fakeB := entryLimitRoute(t, nil, entryLimit, `,"max_input_tokens":300`, `,"rate_limit":"per-entry"`)
	routePut(t, srv, "rate_limit", "per-call", `{"split_by":["tenant"],"rpm":2}`)
	resp, body := chat(t, srv, chatBody(longInput, false), core.HeaderTenant, "acme")
	wantServed(t, srv, "first long call", resp, body, "fake-b", 1, noteA)
	resp, body = chat(t, srv, chatBody(longInput, false), core.HeaderTenant, "acme")
	wantRateRefused(t, resp, "60", `name="per-entry", bucket="tenant=acme", rpm=1, action=refused`)
	if row := oneRow(t, srv, resp); row.Status != "refused" || row.ErrorKind != core.ErrLimited ||
		row.LeftOut != noteA+"; left out for rate limit per-entry, full for tenant=acme (rpm 1): fake-b small-1" {
		t.Fatalf("second long call: row %+v: %s", row, body)
	}
	resp, body = chat(t, srv, sayHi, core.HeaderTenant, "acme")
	wantServed(t, srv, "short call", resp, body, "fake-a", 0, "")
	if a, b := len(fakeA.Requests()), len(fakeB.Requests()); a != 1 || b != 1 {
		t.Fatalf("fake-a got %d requests, fake-b %d; want 1 each", a, b)
	}
}

// TestEntryRateLimitFlexMarkAtTheTry: the flex entry names per-entry, and every call finds room at step 3a
// (roomyLimiter), so a flex run that finds the entry full is refused at its try, after step 3b counted the call. When
// sync serves the call, its 200 carries no refused mark. When every sync entry names sync-entry, full too, the sync
// run's 429 is the answer, and its X-Bobr-Rate-Limit names the sync bucket, as its Retry-After and message do.
func TestEntryRateLimitFlexMarkAtTheTry(t *testing.T) {
	s := newFlexSetup(t, func(p *api.Parts) { p.RateLimiter = roomyLimiter{rlLimiter()} })
	routePut(t, s.srv, "rate_limit", "per-entry", entryLimit)
	routePut(t, s.srv, "rate_limit", "sync-entry", entryLimit)
	s.putModel(t, "small-1", flexModelWith(`,"rate_limit":"per-entry"`))
	resp, out := s.callFor(t, "support.reply", "acme", 600000)
	wantLane(t, resp, out, http.StatusOK, core.LaneFlex)
	resp, out = s.callFor(t, "support.reply", "acme", 600000)
	wantLane(t, resp, out, http.StatusOK, core.LaneSync)
	if m := resp.Header.Get(core.HeaderRateLimit); m != "" {
		t.Fatalf("X-Bobr-Rate-Limit %q on a 200 sync served", m)
	}
	if rows := s.rows(t, out.CallID); len(rows) != 2 || rows[0].Lane != core.LaneFlex || rows[0].Status != "refused" ||
		rows[1].Lane != core.LaneSync || rows[1].Status != "ok" {
		t.Fatalf("rows = %+v", rows)
	}

	s.putModel(t, "small-1", strings.ReplaceAll(flexModelWith(`,"rate_limit":"per-entry"`), `"vendor_model":"small-1"}`,
		`"vendor_model":"small-1","rate_limit":"sync-entry"}`))
	resp, out = s.callFor(t, "support.reply", "globex", 600000, core.HeaderLane, core.LaneSync)
	wantLane(t, resp, out, http.StatusOK, core.LaneSync)
	resp, out = s.callFor(t, "support.reply", "globex", 600000)
	wantLane(t, resp, out, http.StatusOK, core.LaneFlex)
	resp, out = s.callFor(t, "support.reply", "globex", 600000)
	wantLane(t, resp, out, http.StatusTooManyRequests, core.LaneSync)
	wantRateRefused(t, resp, "60", `name="sync-entry", bucket="tenant=globex", rpm=1, action=refused`)
	if !strings.Contains(out.Error.Message, "rate limit sync-entry is full for tenant=globex") {
		t.Fatalf("both lanes full: %+v", out)
	}
}

// TestEntryRateLimitFlexFullSyncOverInput: the flex entry names per-entry, and the input is over every sync entry's
// max_input_tokens. Once acme's minute at flex is spent, the flex entry is full at step 3a: the flex run's 429 is the
// answer, as when flex is busy, with its Retry-After and its X-Bobr-Rate-Limit.
func TestEntryRateLimitFlexFullSyncOverInput(t *testing.T) {
	s := newFlexSetup(t, func(p *api.Parts) { p.RateLimiter = rlLimiter() })
	routePut(t, s.srv, "rate_limit", "per-entry", entryLimit)
	s.putModel(t, "small-1", strings.ReplaceAll(flexModelWith(`,"rate_limit":"per-entry"`), `"vendor_model":"small-1"}`,
		`"vendor_model":"small-1","max_input_tokens":1}`))
	resp, out := s.callFor(t, "support.reply", "acme", 600000)
	wantLane(t, resp, out, http.StatusOK, core.LaneFlex)
	resp, out = s.callFor(t, "support.reply", "acme", 600000)
	wantLane(t, resp, out, http.StatusTooManyRequests, core.LaneFlex)
	wantRateRefused(t, resp, "60", `name="per-entry", bucket="tenant=acme", rpm=1, action=refused`)
	if out.Error.Code != core.CodeRateLimited {
		t.Fatalf("flex full, sync over input: %+v", out)
	}
}

// TestEntryRateLimitFlexConcurrentMark: 40 native calls of acme's at once, the flex entry naming a rate limit at entry
// of 3 a minute. Step 3a reserves nothing, so calls that saw room there lose at the flex try and go on to sync. Every
// call is answered 200, 3 on flex, and no answer carries a refused mark.
func TestEntryRateLimitFlexConcurrentMark(t *testing.T) {
	s := newFlexSetup(t, func(p *api.Parts) { p.RateLimiter = rlLimiter() })
	routePut(t, s.srv, "rate_limit", "per-entry", `{"split_by":["tenant"],"rpm":3,"at":"entry"}`)
	s.putModel(t, "small-1", flexModelWith(`,"rate_limit":"per-entry"`))
	s.srv.Settle(t)
	const n = 40
	type answer struct {
		status     int
		lane, mark string
	}
	answers := make(chan answer, n)
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			req, _ := http.NewRequest("POST", s.srv.URL+"/v1/calls", strings.NewReader(`{"operation":"support.reply","tenant":"acme",`+
				`"request":{"messages":[{"role":"user","content":[{"type":"text","text":"Summarize the ticket"}]}]},"deadline_ms":600000}`))
			req.Header.Set("Authorization", "Bearer "+s.srv.AdminKey)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				answers <- answer{}
				return
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			answers <- answer{resp.StatusCode, resp.Header.Get(core.HeaderLane), resp.Header.Get(core.HeaderRateLimit)}
		})
	}
	wg.Wait()
	close(answers)
	onFlex := 0
	for a := range answers {
		if a.status != http.StatusOK || a.mark != "" {
			t.Fatalf("a call answered %d on %q with X-Bobr-Rate-Limit %q", a.status, a.lane, a.mark)
		}
		if a.lane == core.LaneFlex {
			onFlex++
		}
	}
	if onFlex != 3 {
		t.Fatalf("%d calls served on flex, want 3", onFlex)
	}
}

// TestEntryRateLimitLostRaceAnswers429: both entries name per-entry, and every call finds room at step 3a
// (roomyLimiter), so each finds out at its tries. One call takes the minute; every other is refused at both tries,
// nothing sent, and answers what step 3a answers when every entry is full: 429 rate_limited with Retry-After and
// X-Bobr-Rate-Limit, never a vendor's 503 limited. With the real limiter, concurrent calls get only 200s and 429s.
func TestEntryRateLimitLostRaceAnswers429(t *testing.T) {
	const n = 30
	for _, c := range []struct {
		name string
		rl   core.RateLimiter
	}{{"at the try", roomyLimiter{rlLimiter()}}, {"either", nil}} {
		t.Run(c.name, func(t *testing.T) {
			srv, fakeA, fakeB := entryLimitRoute(t, c.rl, entryLimit, `,"rate_limit":"per-entry"`, `,"rate_limit":"per-entry"`)
			type answer struct {
				status            int
				retry, mark, body string
				callID            string
			}
			answers := make(chan answer, n)
			var wg sync.WaitGroup
			for range n {
				wg.Go(func() {
					req, _ := http.NewRequest("POST", srv.URL+"/v1/chat/completions", strings.NewReader(sayHi))
					req.Header.Set("Authorization", "Bearer "+srv.AdminKey)
					req.Header.Set(core.HeaderOperation, "support.reply")
					req.Header.Set(core.HeaderTenant, "acme")
					resp, err := http.DefaultClient.Do(req)
					if err != nil {
						answers <- answer{}
						return
					}
					body, _ := io.ReadAll(resp.Body)
					resp.Body.Close()
					answers <- answer{resp.StatusCode, resp.Header.Get("Retry-After"), resp.Header.Get(core.HeaderRateLimit), string(body),
						resp.Header.Get(core.HeaderCallID)}
				})
			}
			wg.Wait()
			close(answers)
			ok, refused := 0, 0
			var oneRefused string
			for a := range answers {
				switch a.status {
				case http.StatusOK:
					ok++
				case http.StatusTooManyRequests:
					refused++
					oneRefused = a.callID
					if a.retry != "60" || a.mark != `name="per-entry", bucket="tenant=acme", rpm=1, action=refused` ||
						!strings.Contains(a.body, `"code":"rate_limited"`) {
						t.Fatalf("429: Retry-After %q, X-Bobr-Rate-Limit %q: %s", a.retry, a.mark, a.body)
					}
				default:
					t.Fatalf("a call answered %d: %s", a.status, a.body)
				}
			}
			if ok != 1 || refused != n-1 || len(fakeA.Requests())+len(fakeB.Requests()) != 1 {
				t.Fatalf("%d 200s and %d 429s, %d requests sent; want 1, %d and 1", ok, refused, len(fakeA.Requests())+len(fakeB.Requests()), n-1)
			}
			srv.Settle(t)
			const note = "left out for rate limit per-entry, full for tenant=acme (rpm 1): fake-a small-1, fake-b small-1"
			if rows := routeAttempts(t, srv, oneRefused); len(rows) != 1 || rows[0].Status != "refused" || rows[0].ErrorKind != core.ErrLimited ||
				rows[0].Vendor != "" || rows[0].LeftOut != note {
				t.Fatalf("a refused call's rows = %+v", rows)
			}
		})
	}
}

// toggleLimiter is a rate limiter whose entry buckets are all full while full is set, whatever they hold.
type toggleLimiter struct {
	*ratelimit.Limiter
	full atomic.Bool
}

func (l *toggleLimiter) Room(b core.EntryBucket) time.Duration {
	if l.full.Load() {
		return time.Minute
	}
	return l.Limiter.Room(b)
}

func (l *toggleLimiter) TakeTry(b core.EntryBucket) (func(), time.Duration) {
	if l.full.Load() {
		return nil, time.Minute
	}
	return l.Limiter.TakeTry(b)
}

// TestEntryRateLimitKeepsTheSessionPin: a session pinned on fake-a stays pinned through a minute its bucket is full.
// The call in that minute goes to fake-b, which does not take the pin, and the session's calls go back to fake-a as
// soon as its bucket has room. A session's first call made while fake-a is full pins fake-b, as any first call pins
// the entry that serves it.
func TestEntryRateLimitKeepsTheSessionPin(t *testing.T) {
	rl := &toggleLimiter{Limiter: rlLimiter()}
	srv, _, _ := entryLimitRoute(t, rl, `{"split_by":["tenant"],"rpm":600,"at":"entry"}`, `,"rate_limit":"per-entry"`, "")
	call := func(what, session, want string) {
		t.Helper()
		resp, body := chat(t, srv, sayHi, core.HeaderTenant, "acme", core.HeaderSession, session)
		if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != want {
			t.Fatalf("%s: status %d vendor %q, want %s: %s", what, resp.StatusCode, resp.Header.Get(core.HeaderVendor), want, body)
		}
	}
	call("first", "s-1", "fake-a")
	rl.full.Store(true)
	call("full", "s-1", "fake-b")
	call("a new session while full", "s-2", "fake-b")
	rl.full.Store(false)
	for i := range 3 {
		call(fmt.Sprintf("room again %d", i), "s-1", "fake-a")
	}
	call("the new session", "s-2", "fake-b")
}

// settleRec wraps an admitter and records each attempt it admits and each settle of one, by vendor.
type settleRec struct {
	core.Admitter
	mu      sync.Mutex
	admits  []string
	settles []string
}

func (r *settleRec) Admit(ctx context.Context, in core.AdmitInput) core.Admission {
	adm := r.Admitter.Admit(ctx, in)
	r.mu.Lock()
	r.admits = append(r.admits, in.Target.Vendor)
	r.mu.Unlock()
	if settle := adm.Settle; settle != nil {
		adm.Settle = func(cost float64) {
			r.mu.Lock()
			r.settles = append(r.settles, fmt.Sprintf("%s=%g", in.Target.Vendor, cost))
			r.mu.Unlock()
			settle(cost)
		}
	}
	return adm
}

// TestEntryRateLimitRefusalReservesNothing: a budget holds money for each attempt it admits, session s-1 is pinned to
// fake-a, whose entry names the limit, and acme's minute there is spent after the first call. The pinned entry goes
// first, and its bucket refuses the try before it is admitted: no hold is taken for it, so none is settled, and the
// attempt fake-b then serves is settled with its own row's cost.
func TestEntryRateLimitRefusalReservesNothing(t *testing.T) {
	rec := &settleRec{}
	srv, fakeA, fakeB := entryLimitRoute(t, nil, entryLimit, `,"rate_limit":"per-entry"`, "", func(p *api.Parts) {
		rec.Admitter = p.Admitter
		p.Admitter = rec
	})
	putBudget(t, srv, "roomy", `{"match":{"operation":["support.reply"]},"limit":100,"hard":true}`)
	srv.WaitBudgetState(t)
	for i, want := range []string{"fake-a", "fake-b", "fake-b"} {
		resp, body := chat(t, srv, sayHi, core.HeaderTenant, "acme", core.HeaderSession, "s-1")
		note := ""
		if i > 0 {
			note = rateNote
		}
		wantServed(t, srv, fmt.Sprintf("call %d", i+1), resp, body, want, map[string]int{"fake-a": 0, "fake-b": 1}[want], note)
		rows := routeAttempts(t, srv, resp.Header.Get(core.HeaderCallID))
		rec.mu.Lock()
		admits, settles := slices.Clone(rec.admits), slices.Clone(rec.settles)
		rec.mu.Unlock()
		if wantSettle := fmt.Sprintf("%s=%g", want, rows[0].CostUSD); rows[0].CostUSD == 0 || len(admits) != i+1 || admits[i] != want ||
			len(settles) != i+1 || settles[i] != wantSettle {
			t.Fatalf("call %d: admits %v, settles %v, want %s admitted and settled as %s", i+1, admits, settles, want, wantSettle)
		}
	}
	if len(fakeA.Requests()) != 1 || len(fakeB.Requests()) != 2 {
		t.Fatalf("fake-a got %d requests, fake-b %d", len(fakeA.Requests()), len(fakeB.Requests()))
	}
}

// TestEntryRateLimitMovesOnPastABudgetsHeldRoute: fake-a's entry names the limit with on: {limited: stop}, and acme's
// bucket is always full. Once a soft budget on fake-b is spent, the budget router holds fake-b back to a later route,
// so the call's first run is fake-a alone, whose try the full bucket refuses. That moves the call on whatever fake-a's
// rule says, in the budget router too: fake-b serves it from the later route, marked over, never a 429.
func TestEntryRateLimitMovesOnPastABudgetsHeldRoute(t *testing.T) {
	srv, fakeA, fakeB := entryLimitRoute(t, fullLimiter{wait: time.Second}, entryLimit, `,"rate_limit":"per-entry","on":{"limited":"stop"}`, "")
	putBudget(t, srv, "fake-b-soft", `{"match":{"vendor":["fake-b"]},"limit":0.00001}`)
	srv.WaitBudgetState(t)
	resp, body := chat(t, srv, sayHi, core.HeaderTenant, "acme")
	wantServed(t, srv, "the budget's first call", resp, body, "fake-b", 1, rateNote)
	resp, body = chat(t, srv, sayHi, core.HeaderTenant, "acme")
	if hdr := resp.Header.Get(core.HeaderBudget); resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-b" ||
		!strings.Contains(hdr, `name="fake-b-soft"`) || !strings.Contains(hdr, "action=over") {
		t.Fatalf("budget spent: status %d vendor %q budget %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), hdr, body)
	}
	if rows := routeAttempts(t, srv, resp.Header.Get(core.HeaderCallID)); len(rows) != 1 || rows[0].Vendor != "fake-b" ||
		rows[0].BudgetAction != core.BudgetOver || rows[0].LeftOut != rateNote {
		t.Fatalf("budget spent: rows = %+v", rows)
	}
	if len(fakeA.Requests()) != 0 || len(fakeB.Requests()) != 2 {
		t.Fatalf("fake-a got %d requests, fake-b %d", len(fakeA.Requests()), len(fakeB.Requests()))
	}
}

// TestEntryRateLimitDecidedAtTheTry: fake-b's entry names the limit, and its minute is spent when the call starts.
// fake-a, tried first, times out; by then fake-b's minute has refilled, so fake-b takes the call. Step 3a did not
// leave fake-b out for being full at the start: only every entry being full then refuses a call there.
func TestEntryRateLimitDecidedAtTheTry(t *testing.T) {
	clk := &rlClock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	srv, fakeA, fakeB := entryLimitRoute(t, ratelimit.New(ratelimit.Options{Clock: clk}), entryLimit, `,"timeout_ms":300`, `,"rate_limit":"per-entry"`)
	fakeA.Script(fakevendor.Reply{Status: http.StatusInternalServerError})
	resp, body := chat(t, srv, sayHi, core.HeaderTenant, "acme")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-b" {
		t.Fatalf("first: status %d vendor %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
	}

	fakeA.Script(fakevendor.Reply{Delay: 3 * time.Second})
	refilled := make(chan struct{})
	go func() { // fake-b's minute refills while fake-a holds the call
		defer close(refilled)
		for deadline := time.Now().Add(10 * time.Second); len(fakeA.Requests()) < 2 && time.Now().Before(deadline); {
			time.Sleep(5 * time.Millisecond)
		}
		clk.mu.Lock()
		clk.t = clk.t.Add(61 * time.Second)
		clk.mu.Unlock()
	}()
	resp, body = chat(t, srv, sayHi, core.HeaderTenant, "acme")
	<-refilled
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-b" || len(fakeB.Requests()) != 2 {
		t.Fatalf("refilled: status %d vendor %q, fake-b got %d requests: %s", resp.StatusCode, resp.Header.Get(core.HeaderVendor), len(fakeB.Requests()), body)
	}
	if rows := routeAttempts(t, srv, resp.Header.Get(core.HeaderCallID)); len(rows) != 2 || rows[0].Vendor != "fake-a" || rows[0].ErrorKind != core.ErrTimeout ||
		rows[1].Vendor != "fake-b" || rows[1].Status != "ok" || rows[1].LeftOut != "" {
		t.Fatalf("rows = %+v", rows)
	}
}

// TestEntryRateLimitTenantKeyNotCounted: a tenant whose calls run on its own key for fake-a (exclusive mode) is not
// counted in the operator's per-tenant limit on fake-a's entry: the tenant's key has a rate of its own. Its calls all
// reach fake-a on its key, while another tenant on the operator's key is limited as before.
func TestEntryRateLimitTenantKeyNotCounted(t *testing.T) {
	if !keyRoutingOpen() {
		t.Skip("the call path does not open tenant keys")
	}
	srv, fakeA, _ := entryLimitRoute(t, nil, entryLimit, `,"rate_limit":"per-entry"`, "")
	fakeA.Keys = append(fakeA.Keys, "acme-key-1")
	putTenantKey(t, srv, "acme", "fake-a", acmeKeyID, "acme-key-1", core.KeyModeExclusive)
	for i := range 3 {
		resp, body := chat(t, srv, sayHi, core.HeaderTenant, "acme")
		if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-a" {
			t.Fatalf("acme %d: status %d vendor %q: %s", i, resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
		}
		if rows := routeAttempts(t, srv, resp.Header.Get(core.HeaderCallID)); len(rows) != 1 || rows[0].TenantKeyID != acmeKeyID || rows[0].LeftOut != "" {
			t.Fatalf("acme %d: rows = %+v", i, rows)
		}
	}
	for i, want := range []string{"fake-a", "fake-b"} {
		resp, body := chat(t, srv, sayHi, core.HeaderTenant, "globex")
		if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != want {
			t.Fatalf("globex %d: status %d vendor %q, want %s: %s", i, resp.StatusCode, resp.Header.Get(core.HeaderVendor), want, body)
		}
	}
}

// TestEntryRateLimitGivesBackTheGateToken: fake-a's entry also has limits.rpm 2. A try its rate limit at entry
// refuses was let through by the gate, which took an rpm token; it sent nothing, so the token comes back, and another
// tenant's call still finds one at fake-a.
func TestEntryRateLimitGivesBackTheGateToken(t *testing.T) {
	srv, fakeA, _ := entryLimitRoute(t, nil, entryLimit, `,"rate_limit":"per-entry","limits":{"rpm":2}`, "")
	for i, c := range []struct{ tenant, want string }{{"acme", "fake-a"}, {"acme", "fake-b"}, {"globex", "fake-a"}} {
		resp, body := chat(t, srv, sayHi, core.HeaderTenant, c.tenant)
		if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != c.want {
			t.Fatalf("call %d (%s): status %d vendor %q, want %s: %s", i, c.tenant, resp.StatusCode, resp.Header.Get(core.HeaderVendor), c.want, body)
		}
	}
	if n := len(fakeA.Requests()); n != 2 {
		t.Fatalf("fake-a got %d requests, want 2", n)
	}
}

// fullLimiter is a rate limiter whose entry buckets are all full, each with room again after wait.
type fullLimiter struct {
	simple.RateLimiter
	wait time.Duration
}

func (l fullLimiter) Room(core.EntryBucket) time.Duration { return l.wait }

func (l fullLimiter) TakeTry(core.EntryBucket) (func(), time.Duration) { return nil, l.wait }

// TestEntryRateLimitIgnoresTheLimitedRule: fake-a's entry names the limit, and its bucket is always full, with room
// again in a second; fake-b's entry names none, so the call starts and fake-a's try decides. Whatever fake-a's own
// rule for limited says, its full bucket moves the call on to the next entry at once: stop does not end the call,
// retry does not wait at fake-a, and next_tier does not pass over fake-a's tier mate.
func TestEntryRateLimitIgnoresTheLimitedRule(t *testing.T) {
	rl := fullLimiter{wait: time.Second}
	for _, c := range []struct{ name, on string }{{"stop", "stop"}, {"retry", "retry"}} {
		t.Run(c.name, func(t *testing.T) {
			srv, fakeA, fakeB := entryLimitRoute(t, rl, entryLimit, `,"rate_limit":"per-entry","on":{"limited":"`+c.on+`"}`, "")
			start := time.Now()
			resp, body := chat(t, srv, sayHi, core.HeaderTenant, "acme")
			if took := time.Since(start); took > 700*time.Millisecond {
				t.Fatalf("served after %v: the call waited at fake-a", took)
			}
			wantServed(t, srv, c.name, resp, body, "fake-b", 1, rateNote)
			if len(fakeA.Requests()) != 0 || len(fakeB.Requests()) != 1 {
				t.Fatalf("fake-a got %d requests, fake-b %d", len(fakeA.Requests()), len(fakeB.Requests()))
			}
		})
	}
	t.Run("next_tier", func(t *testing.T) {
		srv, fakeA, fakeB := entryLimitRoute(t, rl, entryLimit, "", "")
		fakeC := fakevendor.Start(t)
		fakeC.Key = "sk-fake-c"
		srv.MustCLI(t, "vendor", "add", "fake-c", "--adapter", "openai", "--base-url", fakeC.URL+"/v1")
		srv.MustCLI(t, "vendor", "key", "set", "fake-c", "--value", "sk-fake-c")
		// fake-a is tried first nearly always (weight 1000 to 1); when fake-c is, it serves the call anyway.
		routePut(t, srv, "model", "small-1", `{"types":["chat"],"price":{"input":1,"output":2},"route":[`+
			`{"vendors":[{"vendor":"fake-a","vendor_model":"small-1","weight":1000,"rate_limit":"per-entry","on":{"limited":"next_tier"}},`+
			`{"vendor":"fake-c","vendor_model":"small-1"}]},`+
			`{"vendors":[{"vendor":"fake-b","vendor_model":"small-1"}]}]}`)
		for i := range 5 {
			resp, body := chat(t, srv, sayHi, core.HeaderTenant, "acme")
			if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderVendor) != "fake-c" {
				t.Fatalf("call %d: status %d vendor %q, want fake-c, fake-a's tier mate: %s", i, resp.StatusCode, resp.Header.Get(core.HeaderVendor), body)
			}
		}
		if len(fakeA.Requests()) != 0 || len(fakeB.Requests()) != 0 || len(fakeC.Requests()) != 5 {
			t.Fatalf("fake-a got %d requests, fake-b %d, fake-c %d", len(fakeA.Requests()), len(fakeB.Requests()), len(fakeC.Requests()))
		}
	})
}

// TestEntryRateLimitGateRefusalIsTheAnswer: both entries name the limit, with room at every step 3a (roomyLimiter),
// and fake-a's entry also has limits.rpm 2. Acme and globex spend fake-a's two requests a minute and their own minutes
// there. Acme's next call is refused by the gate at fake-a, then by its own full bucket at fake-b's try. The gate's
// refusal is the answer, with its own wait: 503 limited naming fake-a's rpm limit, Retry-After 30, never fake-b's
// bucket, with no X-Bobr-Rate-Limit. The call's one row is fake-a's refused attempt.
func TestEntryRateLimitGateRefusalIsTheAnswer(t *testing.T) {
	srv, fakeA, fakeB := entryLimitRoute(t, roomyLimiter{rlLimiter()}, entryLimit, `,"rate_limit":"per-entry","limits":{"rpm":2}`, `,"rate_limit":"per-entry"`)
	for _, tenant := range []string{"acme", "globex"} {
		resp, body := chat(t, srv, sayHi, core.HeaderTenant, tenant)
		wantServed(t, srv, tenant, resp, body, "fake-a", 0, "")
	}
	resp, body := chat(t, srv, sayHi, core.HeaderTenant, "acme")
	if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") != "30" || resp.Header.Get(core.HeaderRateLimit) != "" ||
		!strings.Contains(string(body), "rpm limit for fake-a") || strings.Contains(string(body), "rate limit per-entry is full") {
		t.Fatalf("status %d, Retry-After %q, X-Bobr-Rate-Limit %q: %s", resp.StatusCode, resp.Header.Get("Retry-After"), resp.Header.Get(core.HeaderRateLimit), body)
	}
	if rows := routeAttempts(t, srv, resp.Header.Get(core.HeaderCallID)); len(rows) != 1 || rows[0].Vendor != "fake-a" || rows[0].Status != "error" ||
		rows[0].ErrorKind != core.ErrLimited {
		t.Fatalf("rows = %+v", rows)
	}
	if len(fakeA.Requests()) != 2 || len(fakeB.Requests()) != 0 {
		t.Fatalf("fake-a got %d requests, fake-b %d", len(fakeA.Requests()), len(fakeB.Requests()))
	}
}

// TestEntryRateLimitStressWithTheGate: both entries name a limit of 5 a minute per tenant, and fake-a's entry also has
// limits.rpm 7. Four tenants send 40 calls each at once. Each tenant is served 5 times, fake-a at most 7 times, and
// every other call answers either the tenant's own 429 (Retry-After 12 and X-Bobr-Rate-Limit naming its bucket) or,
// when the gate refused it at fake-a before its bucket ran out at fake-b, the gate's 503 with the gate's own message
// and wait. No answer names a bucket it did not come from.
func TestEntryRateLimitStressWithTheGate(t *testing.T) {
	srv, fakeA, fakeB := entryLimitRoute(t, nil, `{"split_by":["tenant"],"rpm":5,"at":"entry"}`,
		`,"rate_limit":"per-entry","limits":{"rpm":7}`, `,"rate_limit":"per-entry"`)
	const tenants, each = 4, 40
	type answer struct {
		tenant            string
		status            int
		retry, mark, body string
	}
	answers := make(chan answer, tenants*each)
	var wg sync.WaitGroup
	for i := range tenants {
		tenant := fmt.Sprintf("t%d", i)
		for range each {
			wg.Go(func() {
				req, _ := http.NewRequest("POST", srv.URL+"/v1/chat/completions", strings.NewReader(sayHi))
				req.Header.Set("Authorization", "Bearer "+srv.AdminKey)
				req.Header.Set(core.HeaderOperation, "support.reply")
				req.Header.Set(core.HeaderTenant, tenant)
				if i%2 == 1 {
					req.Header.Set(core.HeaderSession, "s-"+tenant)
				}
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					answers <- answer{tenant: tenant}
					return
				}
				body, _ := io.ReadAll(resp.Body)
				resp.Body.Close()
				answers <- answer{tenant, resp.StatusCode, resp.Header.Get("Retry-After"), resp.Header.Get(core.HeaderRateLimit), string(body)}
			})
		}
	}
	wg.Wait()
	close(answers)
	served := map[string]int{}
	for a := range answers {
		switch {
		case a.status == http.StatusOK:
			served[a.tenant]++
		case a.status == http.StatusTooManyRequests:
			if want := fmt.Sprintf(`name="per-entry", bucket="tenant=%s", rpm=5, action=refused`, a.tenant); a.retry != "12" || a.mark != want ||
				!strings.Contains(a.body, `"code":"rate_limited"`) {
				t.Fatalf("%s: 429 with Retry-After %q, X-Bobr-Rate-Limit %q: %s", a.tenant, a.retry, a.mark, a.body)
			}
		case a.status == http.StatusServiceUnavailable:
			if a.mark != "" || a.retry == "" || a.retry == "12" || !strings.Contains(a.body, "rpm limit for fake-a") ||
				strings.Contains(a.body, "rate limit per-entry is full") {
				t.Fatalf("%s: 503 with Retry-After %q, X-Bobr-Rate-Limit %q: %s", a.tenant, a.retry, a.mark, a.body)
			}
		default:
			t.Fatalf("%s: a call answered %d: %s", a.tenant, a.status, a.body)
		}
	}
	for i := range tenants {
		if n := served[fmt.Sprintf("t%d", i)]; n != 5 {
			t.Fatalf("tenant t%d served %d times, want 5: %v", i, n, served)
		}
	}
	if a, b := len(fakeA.Requests()), len(fakeB.Requests()); a > 7 || a+b != tenants*5 {
		t.Fatalf("fake-a got %d requests, fake-b %d", a, b)
	}
}
