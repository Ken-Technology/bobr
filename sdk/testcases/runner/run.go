// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package runner runs the shared SDK test cases of sdk/testcases/cases. For each case it boots bobr on a
// fresh test database, a fake vendor fake-a, the registry of acceptance step 2 with the variant cases'
// operations (fixtures.go) and a gateway proxy it can stop and start; then it drives an SDK through the
// driver protocol (sdk/testcases/README.md) and checks what the SDK answered and what the vendor, the
// gateway and the ledger saw.
package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// Features is what optional routes this bobr serves.
type Features struct {
	Resolve      bool // GET /admin/v1/resolve is built (task 04); when false, the gateway stands in for it
	Stream       bool // POST /v1/chat/completions answers a stream (task 10)
	LedgerIngest bool // POST /v1/ledger/calls is built (task 21)
}

var (
	probeOnce sync.Once
	probed    Features
)

// Probe asks a bobr of its own, once per test binary, which optional features it serves.
// It logs the result on every call, so each test's output says why cases were skipped.
func Probe(t *testing.T) Features {
	t.Helper()
	probeOnce.Do(func() { probed = probe(t) })
	standIn := "off"
	if !probed.Resolve {
		standIn = "on"
	}
	t.Logf("bobr serves: resolve %v (resolve stand-in %s), stream %v, ledger ingest %v",
		probed.Resolve, standIn, probed.Stream, probed.LedgerIngest)
	return probed
}

func probe(t *testing.T) Features {
	t.Helper()
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	var f Features
	resp, body := srv.Do(t, "GET", "/admin/v1/resolve?operation=support.reply", "")
	f.Resolve = resp.StatusCode == http.StatusOK
	t.Logf("probe: GET /admin/v1/resolve: %d %s", resp.StatusCode, strings.TrimSpace(string(body)))
	resp, body = srv.Do(t, "POST", "/v1/chat/completions", `{"stream": true, "messages": [{"role": "user", "content": "hi"}]}`,
		core.HeaderOperation, "support.reply")
	f.Stream = resp.StatusCode == http.StatusOK && strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream")
	t.Logf("probe: POST /v1/chat/completions with stream true: %d %s", resp.StatusCode, cut(strings.TrimSpace(string(body)), 200))
	resp, body = srv.Do(t, "POST", "/v1/ledger/calls", `{"calls": []}`)
	f.LedgerIngest = resp.StatusCode != http.StatusNotFound
	t.Logf("probe: POST /v1/ledger/calls: %d %s", resp.StatusCode, strings.TrimSpace(string(body)))
	return f
}

// Run runs every case of dir as a subtest, each with a fresh bobr, fake vendor, gateway and driver.
// A case whose RunCase returns problems fails with one t.Errorf line per problem.
func Run(t *testing.T, dir string, newDriver func(t *testing.T) Driver) {
	t.Helper()
	cases, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	f := Probe(t)
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			for _, p := range RunCase(t, c, f, newDriver) {
				t.Errorf("%s", p)
			}
		})
	}
}

// RunCase runs one case on fixtures it starts under t (bobr, fake vendor, gateway, driver) and returns
// one line per problem, each starting "case <name>, step <n> (<kind>): ". It stops at the first failing step.
// It skips t (t.Skipf) when the case needs a feature f lacks. The config message is step 0.
func RunCase(t *testing.T, c Case, f Features, newDriver func(t *testing.T) Driver) []string {
	t.Helper()
	for _, need := range c.Needs {
		if (need == "stream" && !f.Stream) || (need == "ledger_ingest" && !f.LedgerIngest) {
			t.Skipf("needs %s, which this bobr does not serve yet", need)
		}
	}

	srv := servertest.Start(t, lockResolver)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	registerCaseOperations(t, srv)
	gw := StartGateway(t, srv.URL)
	if !f.Resolve {
		gw.Serve("GET /admin/v1/resolve", ResolveStandIn(srv))
	}
	c, err := placeholders(c, map[string]string{
		"{{fake_a_url}}": fakeA.URL, "{{gateway_url}}": gw.URL(), "{{temp_dir}}": t.TempDir(),
	})
	if err != nil {
		return []string{fmt.Sprintf("case %s, step 0 (config): %v", c.Name, err)}
	}

	r := &caseRun{t: t, c: c, srv: srv, fakeA: fakeA, gw: gw, newDriver: newDriver}
	defer r.closeDriver()
	if problems := r.start(); len(problems) > 0 {
		return r.label(0, "config", problems)
	}
	for i, s := range c.Steps {
		kind, _ := s.Kind()
		if problems := r.step(s); len(problems) > 0 {
			return r.label(i+1, kind, problems)
		}
	}
	return nil
}

// placeholders replaces each key of with by its value in every string of c.
func placeholders(c Case, with map[string]string) (Case, error) {
	b, err := json.Marshal(c)
	if err != nil {
		return c, err
	}
	s := string(b)
	for k, v := range with {
		quoted, _ := json.Marshal(v) // the value as it sits inside a JSON string
		s = strings.ReplaceAll(s, k, string(quoted[1:len(quoted)-1]))
	}
	var out Case
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		return c, fmt.Errorf("replace the placeholders: %v", err)
	}
	return out, nil
}

// caseRun is one case being run.
type caseRun struct {
	t         *testing.T
	c         Case
	srv       *servertest.Server
	fakeA     *fakevendor.Vendor
	gw        *Gateway
	newDriver func(t *testing.T) Driver
	d         Driver
}

func (r *caseRun) label(n int, kind string, problems []string) []string {
	out := make([]string, len(problems))
	for i, p := range problems {
		out[i] = fmt.Sprintf("case %s, step %d (%s): %s", r.c.Name, n, kind, p)
	}
	return out
}

// start starts a driver and sends it the config message, which it must answer {"ok": true}.
func (r *caseRun) start() []string {
	r.d = r.newDriver(r.t)
	key := r.c.Key
	if key == "" {
		key = r.srv.AdminKey
	}
	vendorKeys := r.c.VendorKeys
	if vendorKeys == nil {
		vendorKeys = map[string]string{"fake-a": "sk-fake-a"}
	}
	msg := map[string]any{
		"op": "config", "url": r.gw.URL(), "key": key, "vendor_keys": vendorKeys,
		"timeout_ms": 5000, "resolve_ttl_ms": 300000,
	}
	if r.c.ConfigPath != "" {
		msg["config_path"] = r.c.ConfigPath
	}
	ans, err := r.d.Send(msg)
	if err != nil {
		return []string{err.Error()}
	}
	return matchAnswer(map[string]any{"ok": true}, ans)
}

// matchAnswer is Match, then the whole answer when it differs: it shows what went wrong, an SDK error's message included.
func matchAnswer(want any, ans map[string]any) []string {
	out := Match(want, ans)
	if len(out) > 0 {
		out = append(out, "the driver answered "+cut(show(ans), 2000))
	}
	return out
}

func (r *caseRun) closeDriver() {
	if r.d == nil {
		return
	}
	if err := r.d.Close(); err != nil {
		r.t.Logf("case %s: %v", r.c.Name, err)
	}
	r.d = nil
}

// step runs one step and returns its problems.
func (r *caseRun) step(s Step) []string {
	switch {
	case s.SDK != nil:
		ans, err := r.d.Send(s.SDK)
		if err != nil {
			return []string{err.Error()}
		}
		if s.Expect == nil {
			return nil
		}
		return matchAnswer(s.Expect, ans)
	case s.Gateway != "":
		switch s.Gateway {
		case "stop":
			r.gw.Stop()
		case "start":
			r.gw.Start()
		case "unavailable":
			r.gw.Unavailable()
		}
	case s.SDKRestart:
		r.closeDriver()
		return r.start()
	case s.VendorScript != nil:
		replies := make([]fakevendor.Reply, len(s.VendorScript))
		for i, rs := range s.VendorScript {
			replies[i] = fakevendor.Reply{Status: rs.Status, RetryAfter: rs.RetryAfter, Body: rs.Body, Text: rs.Text,
				Delay: time.Duration(rs.DelayMS) * time.Millisecond}
		}
		r.fakeA.Script(replies...)
	case s.ExpectVendor != nil:
		return r.expectVendor(s.ExpectVendor)
	case s.ExpectGateway != nil:
		return r.expectGateway(s.ExpectGateway)
	case s.ExpectLedger != nil:
		return r.expectLedger(s.ExpectLedger)
	}
	return nil
}

func (r *caseRun) expectVendor(e *VendorExpect) []string {
	reqs := r.fakeA.Requests()
	var out []string
	if len(reqs) != e.Count {
		out = append(out, fmt.Sprintf("fake-a received %d requests, want %d", len(reqs), e.Count))
	}
	if e.LastHeader == nil && e.LastBody == nil {
		return out
	}
	if len(reqs) == 0 {
		return append(out, "fake-a received no request, so there is no last one to check")
	}
	last := reqs[len(reqs)-1]
	out = append(out, headerProblems("last request", last.Header, e.LastHeader)...)
	if e.LastBody != nil {
		var body any
		if err := json.Unmarshal(last.Body, &body); err != nil {
			return append(out, fmt.Sprintf("the last request's body is not JSON (%v): %q", err, cut(string(last.Body), 300)))
		}
		for _, p := range Match(e.LastBody, body) {
			out = append(out, "last body "+p)
		}
	}
	return out
}

func (r *caseRun) expectGateway(e *GatewayExpect) []string {
	var hits []SeenRequest
	for _, s := range r.gw.Seen() {
		if s.Route == e.Route {
			hits = append(hits, s)
		}
	}
	var out []string
	if len(hits) != e.Count {
		out = append(out, fmt.Sprintf("the gateway received %d requests on %s, want %d", len(hits), e.Route, e.Count))
	}
	if e.LastHeader == nil && e.LastQuery == nil {
		return out
	}
	if len(hits) == 0 {
		return append(out, fmt.Sprintf("the gateway received no request on %s, so there is no last one to check", e.Route))
	}
	last := hits[len(hits)-1]
	out = append(out, headerProblems("last request", last.Header, e.LastHeader)...)
	for _, k := range sortedKeys(e.LastQuery) {
		if got := last.Query.Get(k); got != e.LastQuery[k] {
			out = append(out, fmt.Sprintf("last request query %s: want %q, got %q", k, e.LastQuery[k], got))
		}
	}
	return out
}

// expectLedger first waits until the ledger writer has written every row it was given (Settle), so a
// row still queued counts and a case that expects N rows cannot pass before row N+1 lands. Then it
// polls project demo's ledger every 50 ms for up to 5 seconds and returns the last poll's problems
// when time runs out.
func (r *caseRun) expectLedger(e *LedgerExpect) []string {
	r.srv.Settle(r.t)
	deadline := time.Now().Add(5 * time.Second)
	for {
		out := r.ledgerProblems(e)
		if len(out) == 0 || time.Now().After(deadline) {
			return out
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (r *caseRun) ledgerProblems(e *LedgerExpect) []string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rows, _, err := r.srv.Store.ListCalls(ctx, r.srv.Project, core.CallFilter{Limit: 500})
	if err != nil {
		return []string{fmt.Sprintf("list the ledger: %v", err)}
	}
	var out []string
	if len(rows) != e.Count {
		out = append(out, fmt.Sprintf("the ledger holds %d rows, want %d", len(rows), e.Count))
	}
	got := make([]any, 0, len(e.Rows))
	for i := 0; i < len(rows) && i < len(e.Rows); i++ {
		b, err := json.Marshal(rows[i])
		if err != nil {
			return append(out, fmt.Sprintf("encode row %d: %v", i, err))
		}
		var v any
		_ = json.Unmarshal(b, &v)
		got = append(got, v)
	}
	for _, p := range Match(e.Rows, got) {
		out = append(out, "rows (newest first) "+p)
	}
	return out
}

// headerProblems checks that h holds each value of want; names are compared without case.
func headerProblems(what string, h http.Header, want map[string]string) []string {
	var out []string
	for _, k := range sortedKeys(want) {
		if got := h.Get(k); got != want[k] {
			out = append(out, fmt.Sprintf("%s header %s: want %q, got %q", what, k, want[k], got))
		}
	}
	return out
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
