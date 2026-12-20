// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// flexModel is small-1 with tier 0 fake-a on sync and fake-a on flex (service tier flex, at half the sync
// price), and tier 1 fake-b on sync.
const flexModel = `{"spec":{"types":["chat"],"price":{"input":1,"output":2},` +
	`"capabilities":{"thinking_levels":["low","medium","high"]},"route":[` +
	`{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"},` +
	`{"vendor":"fake-a","vendor_model":"small-1","lane":"flex","service_tier":"flex","price":{"input":0.5,"output":1}}]},` +
	`{"vendors":[{"vendor":"fake-b","vendor_model":"small-1"}]}]}}`

// flexModelWith is flexModel with extra, JSON fields that start with a comma, on its flex entry.
func flexModelWith(extra string) string {
	return strings.Replace(flexModel, `"service_tier":"flex",`, `"service_tier":"flex"`+extra+`,`, 1)
}

// The cost of the fake's default answer (12 prompt and 5 completion tokens) on small-1, by lane.
const (
	flexCostUSD = 11e-6
	syncCostUSD = 22e-6
)

// flexSetup is a server with the slice's vendors, small-1 on flexModel and support.reply with
// flex.min_deadline_ms 300000.
type flexSetup struct {
	srv  *servertest.Server
	a, b *fakevendor.Vendor
}

func newFlexSetup(t *testing.T, tweaks ...func(*api.Parts)) *flexSetup {
	t.Helper()
	s := &flexSetup{srv: servertest.Start(t, tweaks...), a: fakevendor.Start(t), b: fakevendor.Start(t)}
	s.srv.RegisterSlice(t, s.a, s.b)
	s.putModel(t, "small-1", flexModel)
	s.srv.MustCLI(t, "set", "operation", "support.reply", "--patch", `{"settings":{"flex":{"min_deadline_ms":300000}}}`,
		"--reason", "test: flex first")
	return s
}

// putModel writes model name with spec through the admin API.
func (s *flexSetup) putModel(t *testing.T, name, spec string) {
	t.Helper()
	resp, body := s.srv.Do(t, "PUT", "/admin/v1/objects/model/"+name, spec, core.HeaderReason, "test: a flex entry")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("put %s: %d %s", name, resp.StatusCode, body)
	}
}

// flexAnswer is the part of a native answer, 200 or error, the tests read.
type flexAnswer struct {
	CallID   string  `json:"call_id"`
	CostUSD  float64 `json:"cost_usd"`
	Attempts []struct {
		Attempt   int            `json:"attempt"`
		Status    string         `json:"status"`
		ErrorKind core.ErrorKind `json:"error_kind"`
		CostUSD   float64        `json:"cost_usd"`
	} `json:"attempts"`
	Error struct {
		Code    string         `json:"code"`
		Message string         `json:"message"`
		Kind    core.ErrorKind `json:"kind"`
	} `json:"error"`
}

// call sends one native call on op with deadline_ms deadline (0 for none) and the header pairs.
func (s *flexSetup) call(t *testing.T, op string, deadline int64, header ...string) (*http.Response, flexAnswer) {
	t.Helper()
	return s.callFor(t, op, "", deadline, header...)
}

// callFor is call for tenant ("" names none).
func (s *flexSetup) callFor(t *testing.T, op, tenant string, deadline int64, header ...string) (*http.Response, flexAnswer) {
	t.Helper()
	body := fmt.Sprintf(`{"operation":%q,"tenant":%q,"request":{"messages":[{"role":"user","content":[{"type":"text","text":"Summarize the ticket"}]}]},`+
		`"deadline_ms":%d}`, op, tenant, deadline)
	resp, raw := s.srv.Do(t, "POST", "/v1/calls", body, header...)
	var out flexAnswer
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("native answer %d: %v: %s", resp.StatusCode, err, raw)
	}
	return resp, out
}

// rows returns the ledger rows of one call, by attempt.
func (s *flexSetup) rows(t *testing.T, callID string) []core.CallRow {
	t.Helper()
	resp, body := s.srv.Do(t, "GET", "/admin/v1/calls/"+callID, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get call %q: %d %s", callID, resp.StatusCode, body)
	}
	var out struct {
		Attempts []core.CallRow `json:"attempts"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	return out.Attempts
}

// flexChats is the chat requests v received.
func flexChats(v *fakevendor.Vendor) []fakevendor.Request {
	return slices.DeleteFunc(v.Requests(), func(r fakevendor.Request) bool { return r.Path != "/v1/chat/completions" })
}

// wantLane fails unless resp answers status with X-Bobr-Lane lane.
func wantLane(t *testing.T, resp *http.Response, out flexAnswer, status int, lane string) {
	t.Helper()
	if resp.StatusCode != status || resp.Header.Get(core.HeaderLane) != lane {
		t.Fatalf("answer %d lane %q, want %d %q: %+v", resp.StatusCode, resp.Header.Get(core.HeaderLane), status, lane, out)
	}
}

func TestLongDeadlineRunsFlex(t *testing.T) {
	s := newFlexSetup(t)
	resp, out := s.call(t, "support.reply", 600000)
	wantLane(t, resp, out, http.StatusOK, core.LaneFlex)
	reqs := flexChats(s.a)
	if len(reqs) != 1 || !strings.Contains(string(reqs[0].Body), `"service_tier":"flex"`) {
		t.Fatalf("fake-a got %d chat requests, want one with service tier flex: %+v", len(reqs), reqs)
	}
	rows := s.rows(t, out.CallID)
	if len(rows) != 1 || rows[0].Lane != core.LaneFlex || rows[0].Status != "ok" || rows[0].CostUSD != flexCostUSD {
		t.Fatalf("rows %+v, want one ok flex row at %v", rows, flexCostUSD)
	}
	if out.CostUSD != flexCostUSD || resp.Header.Get(core.HeaderFellBack) != "" {
		t.Fatalf("cost %v fell back %q", out.CostUSD, resp.Header.Get(core.HeaderFellBack))
	}
}

func TestShortDeadlineRunsSync(t *testing.T) {
	s := newFlexSetup(t)
	resp, out := s.call(t, "support.reply", 60000)
	wantLane(t, resp, out, http.StatusOK, core.LaneSync)
	reqs := flexChats(s.a)
	if len(reqs) != 1 || strings.Contains(string(reqs[0].Body), "service_tier") {
		t.Fatalf("fake-a got %+v, want one request without a service tier", reqs)
	}
	if rows := s.rows(t, out.CallID); len(rows) != 1 || rows[0].Lane != core.LaneSync || rows[0].CostUSD != syncCostUSD {
		t.Fatalf("rows %+v, want one sync row", rows)
	}
}

func TestNoSettingRunsSync(t *testing.T) {
	s := newFlexSetup(t)
	s.srv.MustCLI(t, "op", "add", "support.plain", "--group", "support", "--model", "small-1")
	resp, out := s.call(t, "support.plain", 600000)
	wantLane(t, resp, out, http.StatusOK, core.LaneSync)
	if reqs := flexChats(s.a); len(reqs) != 1 || strings.Contains(string(reqs[0].Body), "service_tier") {
		t.Fatalf("fake-a got %+v, want one request without a service tier", reqs)
	}
}

// An operation that names a family plans flex first on the family's current model's route.
func TestFamilyRunsFlex(t *testing.T) {
	s := newFlexSetup(t)
	s.srv.MustCLI(t, "set", "family", "small", "--spec", `{"catalog_family": "acme/small", "current": "small-1", "follow": "latest"}`,
		"--reason", "test: a family")
	s.srv.MustCLI(t, "op", "set", "support.reply", "--model", "small", "--reason", "test: the family")
	resp, out := s.call(t, "support.reply", 600000)
	wantLane(t, resp, out, http.StatusOK, core.LaneFlex)
	if rows := s.rows(t, out.CallID); len(rows) != 1 || rows[0].Lane != core.LaneFlex || rows[0].Model != "small-1" || rows[0].Family != "small" {
		t.Fatalf("rows %+v, want one flex row on small-1 of family small", rows)
	}
}

func TestModelWithoutFlexRunsSync(t *testing.T) {
	s := newFlexSetup(t)
	// plain-1 has the low support.reply asks for: a switch to a model without the operation's level is refused.
	s.srv.MustCLI(t, "model", "add", "plain-1", "--tier", "fake-a", "--price-input", "1", "--price-output", "2", "--thinking-levels", "low")
	s.srv.MustCLI(t, "set", "operation", "support.reply", "--patch", `{"settings":{"model":"plain-1"}}`, "--reason", "test: no flex entry")
	resp, out := s.call(t, "support.reply", 600000)
	wantLane(t, resp, out, http.StatusOK, core.LaneSync)
	if rows := s.rows(t, out.CallID); len(rows) != 1 || rows[0].Lane != core.LaneSync || rows[0].Model != "plain-1" {
		t.Fatalf("rows %+v, want one sync row on plain-1", rows)
	}
}

// The plan follows the model and the vendors the call runs on: a per-call pick of a model without a flex entry,
// or a vendor order that names no vendor with one, runs on sync, not an error.
func TestPickOrVendorOrderWithoutFlexRunsSync(t *testing.T) {
	s := newFlexSetup(t)
	s.srv.MustCLI(t, "model", "add", "plain-1", "--tier", "fake-a", "--price-input", "1", "--price-output", "2")
	s.srv.MustCLI(t, "set", "group", "support", "--patch", `{"settings":{"picks":{"models":[{"model":"plain-1"}]}}}`,
		"--reason", "test: a pick")
	resp, out := s.call(t, "support.reply", 600000, core.HeaderPick, "plain-1")
	wantLane(t, resp, out, http.StatusOK, core.LaneSync)
	if rows := s.rows(t, out.CallID); len(rows) != 1 || rows[0].Model != "plain-1" {
		t.Fatalf("rows %+v, want one sync row on plain-1", rows)
	}

	s.srv.MustCLI(t, "set", "operation", "support.reply", "--patch", `{"settings":{"vendors":["fake-b"]}}`,
		"--reason", "test: fake-b only")
	resp, out = s.call(t, "support.reply", 600000)
	wantLane(t, resp, out, http.StatusOK, core.LaneSync)
	if resp.Header.Get(core.HeaderVendor) != "fake-b" || len(out.Attempts) != 1 {
		t.Fatalf("vendor %q, attempts %+v, want one on fake-b", resp.Header.Get(core.HeaderVendor), out.Attempts)
	}
}

func TestHeaderForcesSync(t *testing.T) {
	s := newFlexSetup(t)
	resp, out := s.call(t, "support.reply", 600000, core.HeaderLane, "sync")
	wantLane(t, resp, out, http.StatusOK, core.LaneSync)
	if reqs := flexChats(s.a); len(reqs) != 1 || strings.Contains(string(reqs[0].Body), "service_tier") {
		t.Fatalf("fake-a got %+v, want one request without a service tier", reqs)
	}
}

func TestHeaderForcesFlex(t *testing.T) {
	s := newFlexSetup(t)
	resp, out := s.call(t, "support.reply", 0, core.HeaderLane, " flex ")
	wantLane(t, resp, out, http.StatusOK, core.LaneFlex)
	if reqs := flexChats(s.a); len(reqs) != 1 || !strings.Contains(string(reqs[0].Body), `"service_tier":"flex"`) {
		t.Fatalf("fake-a got %+v, want one flex request", reqs)
	}
}

func TestBadLaneHeaderIsRefused(t *testing.T) {
	rec := &endObserver{}
	s := newFlexSetup(t, func(p *api.Parts) { p.Observer = rec })
	resp, out := s.call(t, "support.reply", 600000, core.HeaderLane, "batch")
	if resp.StatusCode != http.StatusBadRequest || out.Error.Code != "invalid" || out.Error.Message != "X-Bobr-Lane must be flex or sync" {
		t.Fatalf("answer %d %+v, want 400 invalid", resp.StatusCode, out.Error)
	}
	if n := len(s.a.Requests()) + len(s.b.Requests()); n != 0 {
		t.Fatalf("the vendors got %d requests, want none", n)
	}
	callID := resp.Header.Get(core.HeaderCallID)
	if rows := s.rows(t, callID); len(rows) != 1 || rows[0].Status != "refused" || rows[0].ErrorKind != core.ErrBadRequest ||
		rows[0].Operation != "support.reply" {
		t.Fatalf("rows %+v, want one refused row", rows)
	}
	// The observer hears about the refused call once.
	rec.mu.Lock()
	defer rec.mu.Unlock()
	heard := 0
	for _, e := range rec.ends {
		if e.CallID == callID {
			heard++
		}
	}
	if heard != 1 {
		t.Fatalf("the observer heard the call %d times, want once", heard)
	}
}

// fake-a answers the flex request 429. Without Retry-After the gate keeps fake-a's circuit closed (see
// TestOpenFlexCircuitFallsBackToSync for one with it), so fake-a serves the sync run: attempt 1 on flex, attempt 2
// on sync, one call.
func TestBusyFlexFallsBackToSync(t *testing.T) {
	s := newFlexSetup(t)
	s.a.Script(fakevendor.Reply{Status: http.StatusTooManyRequests})
	resp, out := s.call(t, "support.reply", 600000)
	wantLane(t, resp, out, http.StatusOK, core.LaneSync)
	if resp.Header.Get(core.HeaderFellBack) != "true" {
		t.Fatalf("X-Bobr-Fell-Back %q, want true", resp.Header.Get(core.HeaderFellBack))
	}
	at := out.Attempts
	if len(at) != 2 || at[0].Attempt != 1 || at[0].Status != "error" || at[0].ErrorKind != core.ErrRateLimit ||
		at[1].Attempt != 2 || at[1].Status != "ok" {
		t.Fatalf("attempts %+v, want a rate-limited flex attempt, then an ok sync one", at)
	}
	reqs := flexChats(s.a)
	if len(reqs) != 2 || !strings.Contains(string(reqs[0].Body), `"service_tier":"flex"`) ||
		strings.Contains(string(reqs[1].Body), "service_tier") {
		t.Fatalf("fake-a got %+v, want a flex request, then a sync one", reqs)
	}
	rows := s.rows(t, out.CallID)
	if len(rows) != 2 || rows[0].Lane != core.LaneFlex || rows[0].ErrorKind != core.ErrRateLimit ||
		rows[1].Lane != core.LaneSync || rows[1].Status != "ok" || rows[0].CallID != rows[1].CallID || rows[0].ID == rows[1].ID {
		t.Fatalf("rows %+v, want a flex row and a sync row of one call", rows)
	}
	// Money: the answer's cost is every billed attempt's.
	if sum := rows[0].CostUSD + rows[1].CostUSD; out.CostUSD != sum || out.CostUSD != syncCostUSD ||
		resp.Header.Get(core.HeaderCost) != strconv.FormatFloat(sum, 'f', -1, 64) {
		t.Fatalf("cost %v (header %q), want the rows' sum %v", out.CostUSD, resp.Header.Get(core.HeaderCost), sum)
	}
}

// A 429 with Retry-After opens the gate's circuit for fake-a on small-1, which the gate keeps per model and vendor,
// not per lane: the sync run skips fake-a and fake-b serves it. The next flex-first call finds the circuit open on
// flex and falls back the same way, so one busy answer never fails the calls behind it.
func TestOpenFlexCircuitFallsBackToSync(t *testing.T) {
	s := newFlexSetup(t)
	s.a.Script(fakevendor.Reply{Status: http.StatusTooManyRequests, RetryAfter: "30"})
	for i, first := range []core.ErrorKind{core.ErrRateLimit, core.ErrCircuitOpen} {
		resp, out := s.call(t, "support.reply", 600000)
		wantLane(t, resp, out, http.StatusOK, core.LaneSync)
		rows := s.rows(t, out.CallID)
		if resp.Header.Get(core.HeaderFellBack) != "true" || resp.Header.Get(core.HeaderVendor) != "fake-b" || len(rows) != 3 ||
			rows[0].Lane != core.LaneFlex || rows[0].ErrorKind != first ||
			rows[1].Lane != core.LaneSync || rows[1].Vendor != "fake-a" || rows[1].ErrorKind != core.ErrCircuitOpen ||
			rows[2].Lane != core.LaneSync || rows[2].Vendor != "fake-b" || rows[2].Status != "ok" || rows[2].Attempt != 3 {
			t.Fatalf("call %d: rows %+v", i+1, rows)
		}
	}
	if n := len(flexChats(s.a)); n != 1 {
		t.Fatalf("fake-a got %d chat requests, want the one flex request", n)
	}
}

func TestForcedFlexDoesNotFallBack(t *testing.T) {
	s := newFlexSetup(t)
	s.a.Script(fakevendor.Reply{Status: http.StatusTooManyRequests, RetryAfter: "1"})
	resp, out := s.call(t, "support.reply", 600000, core.HeaderLane, "flex")
	wantLane(t, resp, out, http.StatusTooManyRequests, core.LaneFlex)
	if reqs := flexChats(s.a); len(reqs) != 1 || len(s.b.Requests()) != 0 {
		t.Fatalf("fake-a got %d chat requests and fake-b %d, want one flex request", len(reqs), len(s.b.Requests()))
	}
	if rows := s.rows(t, resp.Header.Get(core.HeaderCallID)); len(rows) != 1 || rows[0].Lane != core.LaneFlex {
		t.Fatalf("rows %+v, want one flex row", rows)
	}
}

// A security rule: a call with a privacy requirement never runs on flex. The requirement is set as tenancy
// sets one: fake-a claims no training, and the call asks for it with X-Bobr-Privacy.
func TestPrivacyFallsBackOrRefuses(t *testing.T) {
	s := newFlexSetup(t)
	s.srv.MustCLI(t, "set", "vendor", "fake-a", "--patch",
		`{"privacy":{"no_training":"account","evidence":"assumed for this test, not proven"}}`, "--reason", "test: no training")

	resp, out := s.call(t, "support.reply", 600000, core.HeaderPrivacy, "no-training")
	wantLane(t, resp, out, http.StatusOK, core.LaneSync)
	rows := s.rows(t, out.CallID)
	if len(rows) != 2 || rows[0].Lane != core.LaneFlex || rows[0].Status != "refused" || rows[0].ErrorKind != core.ErrPrivacy ||
		rows[1].Lane != core.LaneSync || rows[1].Status != "ok" || rows[1].Attempt != 2 {
		t.Fatalf("rows %+v, want a refused flex row, then an ok sync row", rows)
	}
	if reqs := flexChats(s.a); len(reqs) != 1 || strings.Contains(string(reqs[0].Body), "service_tier") {
		t.Fatalf("fake-a got %+v, want one sync request", reqs)
	}

	s.a.Reset()
	resp, out = s.call(t, "support.reply", 600000, core.HeaderPrivacy, "no-training", core.HeaderLane, "flex")
	if resp.StatusCode != http.StatusBadRequest || out.Error.Code != "privacy_unmet" || resp.Header.Get(core.HeaderLane) != core.LaneFlex {
		t.Fatalf("forced flex with a requirement: %d %q %+v", resp.StatusCode, resp.Header.Get(core.HeaderLane), out.Error)
	}
	if n := len(s.a.Requests()) + len(s.b.Requests()); n != 0 {
		t.Fatalf("the vendors got %d requests, want none", n)
	}
}

// flexTargets is a batch target stats part with one sync target of small-1, whose latency p95 is p95ms; 0
// answers no target. With fail set it answers an error.
type flexTargets struct {
	p95ms atomic.Int64
	fail  atomic.Bool
}

func (f *flexTargets) Targets(_ context.Context, _ string, filter core.TargetFilter) ([]core.TargetView, error) {
	if f.fail.Load() {
		return nil, errors.New("the target stats are not built")
	}
	p95 := f.p95ms.Load()
	if p95 == 0 || filter.Model != "small-1" {
		return nil, nil
	}
	return []core.TargetView{
		{Target: core.TargetKey{Vendor: "fake-a", VendorModel: "small-1", Lane: core.LaneSync}, Model: "small-1",
			Stats: core.TargetStats{LatencyP95MS: float64(p95)}},
		{Target: core.TargetKey{Vendor: "fake-a", VendorModel: "small-1", Lane: core.LaneFlex}, Model: "small-1",
			Stats: core.TargetStats{LatencyP95MS: 900_000}}, // a flex target never counts
	}, nil
}

func TestSyncP95FromTargetsBoundsFlex(t *testing.T) {
	targets := &flexTargets{}
	s := newFlexSetup(t, func(p *api.Parts) { p.Batch.Targets = targets })

	// The sync p95 is 298 s: the flex run has what that and the 1 s margin leave of 300 s, 1 s, and times out. The
	// margin leaves sync its p95, so the same call goes on to sync.
	targets.p95ms.Store(298_000)
	s.a.Script(fakevendor.Reply{Delay: 1500 * time.Millisecond})
	resp, out := s.call(t, "support.reply", 300000)
	wantLane(t, resp, out, http.StatusOK, core.LaneSync)
	rows := s.rows(t, out.CallID)
	if len(rows) != 2 || rows[0].Lane != core.LaneFlex || rows[0].ErrorKind != core.ErrTimeout ||
		rows[1].Lane != core.LaneSync || rows[1].Status != "ok" || resp.Header.Get(core.HeaderFellBack) != "true" {
		t.Fatalf("rows %+v, want a flex row that timed out, then an ok sync row", rows)
	}

	// Without the part's answer the sync p95 is 20 s, and the same call is served on flex.
	targets.p95ms.Store(0)
	s.a.Reset()
	s.a.Script(fakevendor.Reply{Delay: 1500 * time.Millisecond})
	resp, out = s.call(t, "support.reply", 300000)
	wantLane(t, resp, out, http.StatusOK, core.LaneFlex)
	if len(out.Attempts) != 1 {
		t.Fatalf("attempts %+v, want one", out.Attempts)
	}
}

// The deadline rule: a deadline no longer than the sync p95 and the 1 s margin runs on sync, and a targets read
// that fails is the 20 s default, never a failed call.
func TestDeadlineWithinSyncP95RunsSync(t *testing.T) {
	targets := &flexTargets{}
	s := newFlexSetup(t, func(p *api.Parts) { p.Batch.Targets = targets })
	targets.p95ms.Store(299_500)
	resp, out := s.call(t, "support.reply", 300000)
	wantLane(t, resp, out, http.StatusOK, core.LaneSync)

	targets.fail.Store(true)
	s.srv.MustCLI(t, "set", "operation", "support.reply", "--patch", `{"settings":{"flex":{"min_deadline_ms":10000}}}`,
		"--reason", "test: a short minimum")
	resp, out = s.call(t, "support.reply", 21000)
	wantLane(t, resp, out, http.StatusOK, core.LaneSync)
	resp, out = s.call(t, "support.reply", 25000)
	wantLane(t, resp, out, http.StatusOK, core.LaneFlex)
	reqs := flexChats(s.a)
	if len(reqs) != 3 || strings.Contains(string(reqs[0].Body), "service_tier") || strings.Contains(string(reqs[1].Body), "service_tier") ||
		!strings.Contains(string(reqs[2].Body), `"service_tier":"flex"`) {
		t.Fatalf("fake-a got %+v, want two sync requests, then a flex one", reqs)
	}
}

// A tenant's own key is never bypassed on flex: with acme's exclusive key for fake-a, a long-deadline call is
// refused on flex (the flex entries run on the operator's key) and served on sync on acme's key, which acme pays;
// a forced flex answers 400 and sends nothing.
func TestTenantKeyRunsSync(t *testing.T) {
	s := newFlexSetup(t)
	s.a.Keys = []string{"acme-key-1"}
	putTenantKey(t, s.srv, "acme", "fake-a", acmeKeyID, "acme-key-1", core.KeyModeExclusive)

	resp, out := s.callFor(t, "support.reply", "acme", 600000)
	wantLane(t, resp, out, http.StatusOK, core.LaneSync)
	if resp.Header.Get(core.HeaderPayer) != core.PayerTenant || lastAuth(t, s.a) != "Bearer acme-key-1" {
		t.Fatalf("payer %q, authorization %q, want acme's key", resp.Header.Get(core.HeaderPayer), lastAuth(t, s.a))
	}
	rows := s.rows(t, out.CallID)
	if len(rows) != 2 || rows[0].Lane != core.LaneFlex || rows[0].Status != "refused" || rows[0].ErrorKind != core.ErrPrivacy ||
		rows[1].Lane != core.LaneSync || rows[1].Status != "ok" || rows[1].Payer != core.PayerTenant || rows[1].TenantKeyID != acmeKeyID {
		t.Fatalf("rows %+v, want a refused flex row, then an ok sync row on acme's key", rows)
	}
	if reqs := flexChats(s.a); len(reqs) != 1 || strings.Contains(string(reqs[0].Body), "service_tier") {
		t.Fatalf("fake-a got %+v, want one sync request", reqs)
	}

	s.a.Reset()
	resp, out = s.callFor(t, "support.reply", "acme", 600000, core.HeaderLane, "flex")
	if resp.StatusCode != http.StatusBadRequest || out.Error.Code != "privacy_unmet" || resp.Header.Get(core.HeaderLane) != core.LaneFlex {
		t.Fatalf("forced flex on a tenant key: %d %q %+v", resp.StatusCode, resp.Header.Get(core.HeaderLane), out.Error)
	}
	if n := len(s.a.Requests()) + len(s.b.Requests()); n != 0 {
		t.Fatalf("the vendors got %d requests, want none", n)
	}
}

// The plan reads the registry only; the call's own resolve may choose another model. acme's stored pick of
// plain-1, which has no flex entry, is refused on flex and served on sync, not answered 400.
func TestStoredPickWithoutFlexRunsSync(t *testing.T) {
	s := newFlexSetup(t)
	s.srv.MustCLI(t, "model", "add", "plain-1", "--tier", "fake-a", "--price-input", "1", "--price-output", "2")
	s.srv.MustCLI(t, "set", "group", "support", "--patch", `{"settings":{"picks":{"models":[{"model":"plain-1"}]}}}`,
		"--reason", "test: a pick")
	s.srv.MustCLI(t, "pick", "set", "--op", "support.reply", "--tenant", "acme", "--model", "plain-1")
	resp, out := s.callFor(t, "support.reply", "acme", 600000)
	wantLane(t, resp, out, http.StatusOK, core.LaneSync)
	rows := s.rows(t, out.CallID)
	if n := len(rows); n != 2 || rows[0].Lane != core.LaneFlex || rows[0].Status != "refused" ||
		rows[1].Lane != core.LaneSync || rows[1].Status != "ok" || rows[1].Model != "plain-1" {
		t.Fatalf("rows %+v, want a refused flex row, then an ok sync row on plain-1", rows)
	}
	if reqs := flexChats(s.a); len(reqs) != 1 || strings.Contains(string(reqs[0].Body), "service_tier") {
		t.Fatalf("fake-a got %+v, want one sync request", reqs)
	}
}

// A call bobr refuses as it is (here a session id over 256 bytes) is refused once, on sync, with one row.
func TestInvalidCallIsRefusedOnce(t *testing.T) {
	s := newFlexSetup(t)
	resp, out := s.call(t, "support.reply", 600000, core.HeaderSession, strings.Repeat("s", 300))
	if resp.StatusCode != http.StatusBadRequest || out.Error.Code != "invalid" || resp.Header.Get(core.HeaderLane) != core.LaneSync {
		t.Fatalf("answer %d %q %+v, want 400 invalid on sync", resp.StatusCode, resp.Header.Get(core.HeaderLane), out.Error)
	}
	if rows := s.rows(t, resp.Header.Get(core.HeaderCallID)); len(rows) != 1 || rows[0].Status != "refused" {
		t.Fatalf("rows %+v, want one refused row", rows)
	}
}

// Money: the answer's cost includes every billed attempt of both runs. The flex entry retries an empty answer:
// fake-a bills an empty answer cut at the token limit, then answers 429, and sync serves the call.
func TestFlexCostCountsEveryBilledAttempt(t *testing.T) {
	s := newFlexSetup(t)
	s.putModel(t, "small-1", flexModelWith(`,"on":{"empty_output":"retry"}`))
	s.a.Script(fakevendor.Reply{Body: `{"id":"x","model":"small-1","choices":[{"index":0,"message":{"role":"assistant","content":""},` +
		`"finish_reason":"length"}],"usage":{"prompt_tokens":50,"completion_tokens":512,"completion_tokens_details":{"reasoning_tokens":512}}}`},
		fakevendor.Reply{Status: http.StatusTooManyRequests})
	resp, out := s.call(t, "support.reply", 600000)
	wantLane(t, resp, out, http.StatusOK, core.LaneSync)
	rows := s.rows(t, out.CallID)
	if len(rows) != 3 || rows[0].Lane != core.LaneFlex || rows[0].ErrorKind != core.ErrEmptyOutput ||
		rows[1].Lane != core.LaneFlex || rows[1].ErrorKind != core.ErrRateLimit || rows[2].Lane != core.LaneSync || rows[2].Status != "ok" {
		t.Fatalf("rows %+v, want a billed flex attempt, a rate-limited one, then an ok sync one", rows)
	}
	// 50 input and 512 output tokens at the flex price (0.5 and 1 per million), then the sync answer.
	if rows[0].CostUSD != 0.000537 || out.CostUSD != 0.000559 || resp.Header.Get(core.HeaderCost) != "0.000559" {
		t.Fatalf("flex row cost %v, answer cost %v (header %q), want 0.000537 and 0.000559",
			rows[0].CostUSD, out.CostUSD, resp.Header.Get(core.HeaderCost))
	}
}

// Every busy flex failure falls back, not only a 429: a 404 (unavailable), the flex entry's own timeout_ms, and
// bobr's own rpm limit on the flex entry (limited).
func TestOtherBusyFlexFallsBackToSync(t *testing.T) {
	for _, c := range []struct {
		name, entry string
		reply       *fakevendor.Reply
		kind        core.ErrorKind
	}{
		{"unavailable", ``, &fakevendor.Reply{Status: http.StatusNotFound}, core.ErrUnavailable},
		{"timeout_ms", `,"timeout_ms":300`, &fakevendor.Reply{Delay: 1500 * time.Millisecond}, core.ErrTimeout},
		{"limited", `,"limits":{"rpm":1}`, nil, core.ErrLimited},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newFlexSetup(t)
			s.putModel(t, "small-1", flexModelWith(c.entry))
			if c.reply != nil {
				s.a.Script(*c.reply)
			} else {
				resp, out := s.call(t, "support.reply", 600000) // spends the flex entry's one request a minute
				wantLane(t, resp, out, http.StatusOK, core.LaneFlex)
			}
			resp, out := s.call(t, "support.reply", 600000)
			wantLane(t, resp, out, http.StatusOK, core.LaneSync)
			rows := s.rows(t, out.CallID)
			if len(rows) != 2 || rows[0].Lane != core.LaneFlex || rows[0].ErrorKind != c.kind ||
				rows[1].Lane != core.LaneSync || rows[1].Status != "ok" || resp.Header.Get(core.HeaderFellBack) != "true" {
				t.Fatalf("rows %+v, want a flex row of kind %s, then an ok sync row", rows, c.kind)
			}
		})
	}
}

// An operation's own privacy requirement runs on sync straight away: no refused flex row first.
func TestOperationPrivacyRunsSync(t *testing.T) {
	s := newFlexSetup(t)
	s.srv.MustCLI(t, "set", "vendor", "fake-a", "--patch",
		`{"privacy":{"no_training":"account","evidence":"assumed for this test, not proven"}}`, "--reason", "test: no training")
	s.srv.MustCLI(t, "set", "operation", "support.reply", "--patch", `{"settings":{"privacy":{"no_training":true}}}`,
		"--reason", "test: a requirement")
	resp, out := s.call(t, "support.reply", 600000)
	wantLane(t, resp, out, http.StatusOK, core.LaneSync)
	if rows := s.rows(t, out.CallID); len(rows) != 1 || rows[0].Lane != core.LaneSync || rows[0].Status != "ok" {
		t.Fatalf("rows %+v, want one ok sync row", rows)
	}
}

// A per-call pick of another model clears the operation's vendor order, as tenancy does: the picked model's flex
// entry counts even when the order names only a vendor without one.
func TestPickOfAnotherModelRunsItsFlex(t *testing.T) {
	s := newFlexSetup(t)
	s.putModel(t, "alt-1", flexModel)
	s.srv.MustCLI(t, "set", "group", "support", "--patch", `{"settings":{"picks":{"models":[{"model":"alt-1"}]}}}`,
		"--reason", "test: a pick")
	s.srv.MustCLI(t, "set", "operation", "support.reply", "--patch", `{"settings":{"vendors":["fake-b"]}}`,
		"--reason", "test: fake-b only")
	resp, out := s.call(t, "support.reply", 600000, core.HeaderPick, "alt-1")
	wantLane(t, resp, out, http.StatusOK, core.LaneFlex)
	if rows := s.rows(t, out.CallID); len(rows) != 1 || rows[0].Model != "alt-1" || rows[0].Lane != core.LaneFlex {
		t.Fatalf("rows %+v, want one flex row on alt-1", rows)
	}
}
