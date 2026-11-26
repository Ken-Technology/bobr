// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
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
	resp, body := s.srv.Do(t, "PUT", "/admin/v1/objects/model/small-1", flexModel, core.HeaderReason, "test: a flex entry")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("put small-1: %d %s", resp.StatusCode, body)
	}
	s.srv.MustCLI(t, "set", "operation", "support.reply", "--patch", `{"settings":{"flex":{"min_deadline_ms":300000}}}`,
		"--reason", "test: flex first")
	return s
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
	body := fmt.Sprintf(`{"operation":%q,"request":{"messages":[{"role":"user","content":[{"type":"text","text":"Summarize the ticket"}]}]},`+
		`"deadline_ms":%d}`, op, deadline)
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

func TestModelWithoutFlexRunsSync(t *testing.T) {
	s := newFlexSetup(t)
	s.srv.MustCLI(t, "model", "add", "plain-1", "--tier", "fake-a", "--price-input", "1", "--price-output", "2")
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
	s := newFlexSetup(t)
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
// answers no target.
type flexTargets struct{ p95ms atomic.Int64 }

func (f *flexTargets) Targets(_ context.Context, _ string, filter core.TargetFilter) ([]core.TargetView, error) {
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

	// The sync p95 is 299 s: the flex run has 1 s, times out, and leaves too little time for sync.
	targets.p95ms.Store(299_000)
	s.a.Script(fakevendor.Reply{Delay: 1500 * time.Millisecond})
	resp, out := s.call(t, "support.reply", 300000)
	wantLane(t, resp, out, http.StatusGatewayTimeout, core.LaneFlex)
	if out.Error.Kind != core.ErrTimeout {
		t.Fatalf("error %+v, want kind timeout", out.Error)
	}
	if rows := s.rows(t, resp.Header.Get(core.HeaderCallID)); len(rows) != 1 || rows[0].Lane != core.LaneFlex ||
		rows[0].ErrorKind != core.ErrTimeout {
		t.Fatalf("rows %+v, want one flex row that timed out", rows)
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
