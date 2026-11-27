// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/cli"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/mcp"
	"github.com/Ken-Technology/bobr/internal/registry"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// The acceptance demo, as internal/ab/report's tests build it: the helpers there are in another package's
// tests, so the few this test needs are repeated here.

// verdictDraft is the acceptance demo's experiment: cost per call decides, error rate guards.
const verdictDraft = `{"operation":"support.draft","primary":{"metric":"cost_per_call"},"guardrails":[{"metric":"error_rate","max_worse":0.02}]}`

// verdictDemo is bobr with operation support.draft (default on small-1, concise with max_tokens 256, then each
// variant of more, as JSON) and the draft experiment draft-concise, whose spec is spec (verdictDraft when
// empty). The report job is taken out, so only the test's reads compute and store reports: a plain read
// answers the stored report, and a job round between a phase's start and the test's write of its calls would
// store a report of the phase with no calls (no_control).
func verdictDemo(t *testing.T, spec string, more ...string) *servertest.Server {
	t.Helper()
	if spec == "" {
		spec = verdictDraft
	}
	srv := servertest.Start(t, func(p *api.Parts) {
		p.Jobs = slices.DeleteFunc(p.Jobs, func(j api.Job) bool { return j.Name == "ab.report" })
	})
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	variants := append([]string{`{"name":"default","weight":100}`, `{"name":"concise","weight":0,"settings":{"max_tokens":256}}`}, more...)
	verdictDo(t, srv, "PUT", "/admin/v1/objects/operation/support.draft", `{"spec":{"group":"support","type":"chat","settings":{"model":"small-1"},`+
		`"variants":[`+strings.Join(variants, ",")+`]}}`)
	verdictDo(t, srv, "PUT", "/admin/v1/objects/experiment/draft-concise", `{"spec":`+spec+`}`)
	return srv
}

// verdictDo sends one admin write with a reason and wants 200.
func verdictDo(t *testing.T, srv *servertest.Server, method, path, body string) {
	t.Helper()
	if resp, b := srv.Do(t, method, path, body, core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
		t.Fatalf("%s %s: %d %s", method, path, resp.StatusCode, b)
	}
}

// verdictArms is draft-concise's two arms at weights def and concise.
func verdictArms(def, concise int) []core.Variant {
	return []core.Variant{{Name: "default", Weight: def}, {Name: "concise", Weight: concise}}
}

// verdictPhase sets the weights of draft-concise to those of vs through the start or ramp route and returns
// when the phase it started began.
func verdictPhase(t *testing.T, srv *servertest.Server, route string, vs []core.Variant) time.Time {
	t.Helper()
	weights := map[string]int{}
	for _, v := range vs {
		weights[v.Name] = v.Weight
	}
	body, err := json.Marshal(map[string]any{"weights": weights})
	if err != nil {
		t.Fatal(err)
	}
	verdictDo(t, srv, "POST", "/admin/v1/experiments/draft-concise/"+route, string(body))
	resp, body := srv.Do(t, "GET", "/admin/v1/experiments/draft-concise", "")
	var d core.ExperimentDetail
	if err := json.Unmarshal(body, &d); err != nil || resp.StatusCode != http.StatusOK || len(d.Phases) == 0 {
		t.Fatalf("experiment draft-concise: %d %s", resp.StatusCode, body)
	}
	return d.Phases[len(d.Phases)-1].Start
}

// verdictCost is what the fake vendor's call for unit costs in arm: h is the first 4 bytes of SHA-256 of
// "Draft for <unit>", big-endian.
func verdictCost(arm, unit string) float64 {
	sum := sha256.Sum256([]byte("Draft for " + unit))
	h := binary.BigEndian.Uint32(sum[:4])
	if arm == "default" {
		return 400*3e-6 + float64(150+h%100)*15e-6
	}
	return 400*0.5e-6 + float64(60+h%40)*2e-6
}

// verdictSwapped gives each arm the other arm's cost: concise costs more.
func verdictSwapped(arm, unit string) float64 {
	if arm == "default" {
		return verdictCost("concise", unit)
	}
	return verdictCost("default", unit)
}

// verdictCalls writes one call for each unit u<from> to u<to> that keep picks straight to the ledger, as the
// gateway writes it, in the arm draft-concise draws from vs: the i-th at at plus i microseconds, costing
// cost(arm, unit). It returns the time of the last.
func verdictCalls(t *testing.T, srv *servertest.Server, from, to int, vs []core.Variant, at time.Time, cost func(arm, unit string) float64, keep func(arm string) bool) time.Time {
	t.Helper()
	var rows []core.CallRow
	last := at
	for i := from; i <= to; i++ {
		unit := fmt.Sprintf("u%04d", i)
		arm := registry.PickVariant("draft-concise", vs, unit).Name
		if keep != nil && !keep(arm) {
			continue
		}
		last = at.Add(time.Duration(i) * time.Microsecond)
		id := core.NewID()
		rows = append(rows, core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "demo", StartedAt: last, Operation: "support.draft",
			Group: "support", Variant: arm, Type: core.TypeChat, Model: "small-1", Vendor: "fake-a", VendorModel: "a-small", Status: "ok",
			CostUSD: cost(arm, unit), CostSource: core.CostPriceTable, LatencyMS: 100, CacheStatus: core.CacheOff, UnitKey: unit,
			Trusted: true, Source: "gateway", Experiment: "draft-concise"})
	}
	if n, err := srv.Store.InsertCalls(context.Background(), rows); err != nil || n != int64(len(rows)) {
		t.Fatalf("insert %d rows: %d, %v", len(rows), n, err)
	}
	return last
}

// verdictOut is what bobr ab verdict prints.
type verdictOut struct {
	Experiment string       `json:"experiment"`
	Phase      int          `json:"phase"`
	Verdict    core.Verdict `json:"verdict"`
}

// verdictRun runs bobr ab verdict with args, wants exit code want, and reads what it printed.
func verdictRun(t *testing.T, srv *servertest.Server, want int, args ...string) verdictOut {
	t.Helper()
	out, errOut, code := srv.CLI(t, append([]string{"ab", "verdict"}, args...)...)
	if code != want {
		t.Fatalf("bobr ab verdict %s: exit %d, want %d\nstdout: %s\nstderr: %s", strings.Join(args, " "), code, want, out, errOut)
	}
	var keys map[string]json.RawMessage
	var v verdictOut
	if json.Unmarshal([]byte(out), &keys) != nil || json.Unmarshal([]byte(out), &v) != nil || len(keys) != 3 || keys["verdict"] == nil {
		t.Fatalf("bobr ab verdict %s printed %q, want experiment, phase and verdict", strings.Join(args, " "), out)
	}
	return v
}

func TestABVerdictExitCodes(t *testing.T) {
	srv := verdictDemo(t, "")

	// Phase 1 at 90/10, then phase 2 at 50/50: 1,010 and 990 units.
	p1 := verdictPhase(t, srv, "start", verdictArms(90, 10))
	last := verdictCalls(t, srv, 1, 2000, verdictArms(90, 10), p1, verdictCost, nil)
	p2 := verdictPhase(t, srv, "ramp", verdictArms(50, 50))
	if !p2.After(last) {
		t.Fatalf("phase 2 starts at %s, not after phase 1's last call at %s", p2, last)
	}
	verdictCalls(t, srv, 1, 2000, verdictArms(50, 50), p2, verdictCost, nil)

	v := verdictRun(t, srv, cli.ExitOK, "draft-concise")
	if v.Experiment != "draft-concise" || v.Phase != 2 || v.Verdict.Winner != "concise" || v.Verdict.Status != core.StatusBetter || !v.Verdict.Decided {
		t.Fatalf("phase 2: %+v, want better, winner concise", v)
	}
	if j := verdictRun(t, srv, cli.ExitOK, "draft-concise", "--json"); j.Verdict.Winner != "concise" || j.Phase != 2 {
		t.Errorf("--json: %+v, want the same verdict", j)
	}
	if p := verdictRun(t, srv, cli.ExitOK, "draft-concise", "--phase", "1"); p.Phase != 1 || p.Verdict.Winner != "concise" {
		t.Errorf("--phase 1: %+v, want phase 1, winner concise", p)
	}

	// An unknown experiment: the error object and exit 5, never a verdict.
	out, _, code := srv.CLI(t, "ab", "verdict", "nope")
	var e struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
		Verdict json.RawMessage `json:"verdict"`
	}
	if code != cli.ExitAPI || json.Unmarshal([]byte(out), &e) != nil || e.Error.Code != "not_found" || e.Verdict != nil {
		t.Errorf("an unknown experiment: exit %d, stdout %q; want 5 and a not_found error", code, out)
	}
	// Usage errors exit 2 and send nothing that could read as a verdict.
	for _, args := range [][]string{{}, {"draft-concise", "extra"}, {"draft-concise", "--phase", "-1"}, {"draft-concise", "--phase", "x"}} {
		if out, _, code := srv.CLI(t, append([]string{"ab", "verdict"}, args...)...); code != cli.ExitUsage || strings.Contains(out, "verdict\"") {
			t.Errorf("bobr ab verdict %q: exit %d, stdout %q; want 2", args, code, out)
		}
	}

	// 184 more units in default: the split check reads mismatch and the verdict untrustworthy.
	extra := 0
	verdictCalls(t, srv, 2001, 2400, verdictArms(50, 50), p2.Add(time.Millisecond), verdictCost, func(arm string) bool {
		if arm != "default" {
			return false
		}
		extra++
		return true
	})
	if extra != 184 {
		t.Fatalf("%d of u2001 to u2400 draw default, want 184", extra)
	}
	// A plain read answers the stored report, so compute it again now, as the report job's next round would.
	if resp, body := srv.Do(t, "GET", "/admin/v1/experiments/draft-concise/report?fresh=true", ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("fresh report: %d %s", resp.StatusCode, body)
	}
	if v := verdictRun(t, srv, cli.ExitUndecided, "draft-concise"); v.Verdict.Status != core.StatusUntrustworthy || v.Verdict.Decided || v.Verdict.Winner != "" {
		t.Fatalf("after 184 extra units: %+v, want untrustworthy", v)
	}

	// ab verdict is CLI-only: no MCP tool, while ab report is one.
	tools := map[string]bool{}
	for _, tool := range mcp.New(catalog.All(), "test").Tools() {
		tools[tool.Name] = true
		if tool.Name == "ab_verdict" { // calls_verdicts, the verdict rows of an evaluation call, is a tool
			t.Errorf("MCP tool %s: ab verdict is CLI-only", tool.Name)
		}
	}
	if !tools["ab_report"] {
		t.Errorf("no MCP tool ab_report among %d tools", len(tools))
	}
}

// TestABVerdictNoWinner: an undecided primary exits 8; a treatment that is worse exits 7.
func TestABVerdictNoWinner(t *testing.T) {
	for _, c := range []struct {
		name   string
		cost   func(arm, unit string) float64
		exit   int
		status string
	}{
		// Both arms cost as default does: the interval holds 0.
		{"undecided", func(_, unit string) float64 { return verdictCost("default", unit) }, cli.ExitUndecided, core.StatusUndecided},
		// The arms' costs swapped: concise costs more.
		{"worse", verdictSwapped, cli.ExitCheckFailed, core.StatusWorse},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := verdictDemo(t, "")
			start := verdictPhase(t, srv, "start", verdictArms(50, 50))
			verdictCalls(t, srv, 1, 2000, verdictArms(50, 50), start, c.cost, nil)
			v := verdictRun(t, srv, c.exit, "draft-concise")
			if v.Verdict.Status != c.status || v.Verdict.Winner != "" || v.Verdict.Decided != (c.exit == cli.ExitCheckFailed) || v.Phase != 1 {
				t.Fatalf("%+v, want status %s with no winner", v, c.status)
			}
		})
	}
}

// TestABVerdictGuardrailAndEquivalent: a broken guardrail exits 7 with no winner, even with nothing else decided;
// a treatment equivalent on the primary and cheaper is the winner and exits 0. Every call takes 100 ms, so
// latency_ms is the same in both arms.
func TestABVerdictGuardrailAndEquivalent(t *testing.T) {
	for _, c := range []struct {
		name, spec     string
		cost           func(arm, unit string) float64
		exit           int
		status, winner string
	}{
		// latency_ms is undecided with no mde; concise costs far more than the guardrail's 0.001 a call.
		{"guardrail", `{"operation":"support.draft","primary":{"metric":"latency_ms"},"guardrails":[{"metric":"cost_per_call","max_worse":0.001}]}`,
			verdictSwapped, cli.ExitCheckFailed, core.StatusGuardrail, ""},
		// latency_ms is equivalent within 5%, and concise is cheaper.
		{"equivalent and cheaper", `{"operation":"support.draft","primary":{"metric":"latency_ms"},"mde":0.05}`,
			verdictCost, cli.ExitOK, core.StatusEquivalent, "concise"},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := verdictDemo(t, c.spec)
			start := verdictPhase(t, srv, "start", verdictArms(50, 50))
			verdictCalls(t, srv, 1, 2000, verdictArms(50, 50), start, c.cost, nil)
			v := verdictRun(t, srv, c.exit, "draft-concise")
			if v.Verdict.Status != c.status || v.Verdict.Winner != c.winner || !v.Verdict.Decided || v.Phase != 1 {
				t.Fatalf("%+v, want status %s, winner %q, decided", v, c.status, c.winner)
			}
		})
	}
}

// TestABVerdictWorseAndEquivalent: of two treatments on the primary cost_per_call, long is worse and concise is
// equivalent to default, so not cheaper. Every arm is decided and none is the winner: the verdict is
// equivalent with no winner, and exits 7.
func TestABVerdictWorseAndEquivalent(t *testing.T) {
	srv := verdictDemo(t, `{"operation":"support.draft","primary":{"metric":"cost_per_call"},"mde":0.05}`,
		`{"name":"long","weight":0,"settings":{"max_tokens":1024}}`)
	vs := []core.Variant{{Name: "default", Weight: 34}, {Name: "concise", Weight: 33}, {Name: "long", Weight: 33}}
	start := verdictPhase(t, srv, "start", vs)
	// concise costs as default does; long costs twice as much.
	verdictCalls(t, srv, 1, 2000, vs, start, func(arm, unit string) float64 {
		if arm == "long" {
			return 2 * verdictCost("default", unit)
		}
		return verdictCost("default", unit)
	}, nil)
	v := verdictRun(t, srv, cli.ExitCheckFailed, "draft-concise")
	if v.Verdict.Status != core.StatusEquivalent || v.Verdict.Winner != "" || !v.Verdict.Decided || v.Phase != 1 ||
		v.Verdict.Arms["concise"] != core.VerdictEquivalent || v.Verdict.Arms["long"] != core.VerdictWorse {
		t.Fatalf("%+v, want equivalent with no winner: concise equivalent, long worse", v)
	}
}
