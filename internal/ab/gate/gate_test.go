// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package gate_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/ab"
	"github.com/Ken-Technology/bobr/internal/ab/gate"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evalgate"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

func op(group, evalGate string, vs ...core.Variant) core.OperationSpec {
	return core.OperationSpec{Group: group, Type: core.TypeChat, Settings: core.Settings{EvalGate: evalGate}, Variants: vs}
}

func vr(name string, weight int) core.Variant { return core.Variant{Name: name, Weight: weight} }

func TestRaised(t *testing.T) {
	two := func(def, concise int) core.OperationSpec {
		return op("support", "", vr("default", def), vr("concise", concise))
	}
	ptr := func(s core.OperationSpec) *core.OperationSpec { return &s }
	cases := []struct {
		name   string
		before *core.OperationSpec
		after  core.OperationSpec
		want   []string
	}{
		{"a nil before", nil, two(0, 100), nil},
		{"concise 0 to 10", ptr(two(100, 0)), two(100, 10), []string{"concise"}},
		{"concise 10 to 50", ptr(two(90, 10)), two(50, 50), []string{"concise"}},
		{"concise 50 to 50", ptr(two(50, 50)), two(50, 50), nil},
		{"concise 50 to 0", ptr(two(50, 50)), two(50, 0), nil},
		{"a variant added at 10", ptr(op("support", "", vr("default", 100))), two(100, 10), []string{"concise"}},
		{"a variant added at 0", ptr(op("support", "", vr("default", 100))), two(100, 0), nil},
		{"default 90 to 100, the stable variant", ptr(two(90, 10)), two(100, 10), nil},
		{"no variants is default at 100", ptr(op("support", "")), two(100, 10), []string{"concise"}},
		{"default at 0 is not stable", ptr(two(0, 100)), two(50, 100), []string{"default"}},
		{"in name order", ptr(op("support", "", vr("default", 100), vr("b", 0), vr("a", 0))),
			op("support", "", vr("default", 80), vr("b", 10), vr("a", 10)), []string{"a", "b"}},
		{"default 90 to 0 drains the stable variant", ptr(two(90, 10)), two(0, 10), []string{"concise"}},
		{"the stable variant removed", ptr(two(90, 10)), op("support", "", vr("concise", 10)), []string{"concise"}},
		{"concise 10 to 0 leaves the stable variant", ptr(two(90, 10)), two(90, 0), nil},
		{"a drain names only the variants left above 0", ptr(op("support", "", vr("default", 80), vr("a", 10), vr("b", 10))),
			op("support", "", vr("default", 0), vr("a", 10), vr("b", 0)), []string{"a"}},
		{"a drain that leaves nothing live", ptr(two(90, 10)), two(0, 0), nil},
		{"default at 0 before drains nothing", ptr(two(0, 100)), two(0, 100), nil},
		{"no variants is default at 100, drained", ptr(op("support", "")), op("support", "", vr("default", 0), vr("concise", 10)), []string{"concise"}},
	}
	for _, c := range cases {
		if got := gate.Raised(c.before, c.after); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: Raised %q, want %q", c.name, got, c.want)
		}
	}
}

// env is a test store with project demo, vendor fake-a, models small-1 and small-2, and group support.
type env struct {
	ctx context.Context
	st  *store.PG
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{ctx: context.Background(), st: testdb.Store(t)}
	admin := core.APIKey{ID: core.NewID(), Project: "demo", Name: "admin", Role: core.RoleAdmin, Prefix: "bobr_test"}
	if _, err := e.st.CreateProject(e.ctx, "demo", admin, "hash", false); err != nil {
		t.Fatal(err)
	}
	e.put(t, core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`)
	for _, m := range []string{"small-1", "small-2"} {
		e.put(t, core.KindModel, m, `{"types":["chat"],"price":{"input":1,"output":2},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"`+m+`"}]}]}`)
	}
	e.put(t, core.KindGroup, "support", `{}`)
	return e
}

func (e *env) put(t *testing.T, kind core.Kind, name, spec string) {
	t.Helper()
	if _, _, err := e.st.Put(e.ctx, core.PutObject{Project: "demo", Kind: kind, Name: name, Spec: json.RawMessage(spec),
		Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
		t.Fatalf("put %s %s: %v", kind, name, err)
	}
}

func TestGateOf(t *testing.T) {
	e := newEnv(t)
	e.put(t, core.KindGroup, "soft", `{"settings":{"eval_gate":"advisory"}}`)
	e.put(t, core.KindGroup, "strict", `{"settings":{"eval_gate":"required"}}`)
	of := func(spec core.OperationSpec) string {
		t.Helper()
		got, err := gate.Of(e.ctx, e.st, "demo", spec)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	cases := []struct {
		name string
		spec core.OperationSpec
		want string
	}{
		{"the operation's", op("support", "required"), core.EvalGateRequired},
		{"the group's", op("soft", ""), core.EvalGateAdvisory},
		{"neither", op("support", ""), core.EvalGateOff},
		{"a group not stored", op("nope", ""), core.EvalGateOff},
		{"the operation's off over the group's", op("strict", "off"), core.EvalGateOff},
	}
	for _, c := range cases {
		if got := of(c.spec); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	// The project defaults stand in after the group, as core.EvalGateOf reads them.
	e.put(t, core.KindSettings, "project", `{"defaults":{"eval_gate":"required"}}`)
	if got := of(op("support", "")); got != core.EvalGateRequired {
		t.Errorf("the project defaults': %q, want required", got)
	}
	if got := of(op("soft", "")); got != core.EvalGateAdvisory {
		t.Errorf("the group's over the project defaults': %q, want advisory", got)
	}
}

const (
	draft     = "support.draft"
	noRunMsg  = "variant concise of support.draft: suite draft-quality has no finished server run of variant:concise since its settings changed"
	baseline  = "variant:default"
	candidate = "variant:concise"
)

// suite is the spec of suite draft-quality: one required regex scorer, gate {min_n: 6, max_drop: 0.05}.
func suite(isDefault bool) core.SuiteSpec {
	return core.SuiteSpec{Operation: draft, Dataset: "gold", Default: isDefault,
		Scorers: []core.ScorerSpec{{Name: "good", Type: core.ScorerRegex, Required: true, Pattern: "^GOOD"}},
		Gate:    core.GateSpec{MinN: 6, MaxDrop: 0.05}}
}

// draftEnv is newEnv plus operation support.draft (default 100, concise 0 with max_tokens 256: the change row that
// sets concise's settings) and suite draft-quality on it, default or not.
func draftEnv(t *testing.T, isDefault bool) *env {
	t.Helper()
	e := newEnv(t)
	e.put(t, core.KindOperation, draft, `{"group":"support","type":"chat","settings":{"model":"small-1"},`+
		`"variants":[{"name":"default","weight":100},{"name":"concise","weight":0,"settings":{"max_tokens":256}}]}`)
	b, err := json.Marshal(suite(isDefault))
	if err != nil {
		t.Fatal(err)
	}
	e.put(t, core.KindSuite, "draft-quality", string(b))
	return e
}

func f(v float64) *float64 { return &v }

// summary is a run summary of concise against default on 6 cases with diff d in [lo, hi].
func summary(d, lo, hi float64) *core.RunSummary {
	side := func(name string) core.CandidateSummary {
		return core.CandidateSummary{Candidate: name, N: 6, Scored: 6, CodeScored: 6, Generated: 6,
			Score: f(1 + d), Low: f(0), High: f(1), CodeScore: f(1 + d), CodeLow: f(0), CodeHigh: f(1)}
	}
	diff := []core.PairedDiff{{Candidate: candidate, Baseline: baseline, N: 6, Diff: f(d), Low: f(lo), High: f(hi)}}
	return &core.RunSummary{Candidates: []core.CandidateSummary{side(baseline), side(candidate)}, Diffs: diff, CodeDiffs: diff}
}

var (
	passing    = func() *core.RunSummary { return summary(0, 0, 0) }
	regressing = func() *core.RunSummary { return summary(-0.667, -1, -0.333) }
)

// run writes a run of draft-quality comparing compared against variant:default, created now, then sets its status
// and summary, as a server run does when it ends.
func (e *env) run(t *testing.T, executor, status, compared string, sum *core.RunSummary) *core.EvalRun {
	t.Helper()
	spec := suite(true)
	r := &core.EvalRun{ID: core.NewID(), Project: "demo", Kind: core.RunKindRun, Suite: "draft-quality", SuiteVersion: 1,
		Specs: core.RunSpecs{Suite: &spec}, Split: core.SplitHoldout, Repeats: 1, Baseline: baseline,
		Candidates: []core.Candidate{{Kind: core.CandidateVariant, Raw: baseline, Variant: "default"},
			{Kind: core.CandidateVariant, Raw: compared, Variant: strings.TrimPrefix(compared, "variant:")}},
		Executor: executor, Status: core.RunRunning, CreatedBy: "admin", CreatedByKind: "key"}
	if err := e.st.CreateRun(e.ctx, r); err != nil {
		t.Fatal(err)
	}
	r.Status, r.Summary = status, sum
	if err := e.st.UpdateRun(e.ctx, r); err != nil {
		t.Fatal(err)
	}
	return r
}

// check runs gate.Check for a raise of concise from 0 to 10 on the stored support.draft.
func (e *env) check(t *testing.T) []core.CheckResult {
	t.Helper()
	obj, err := e.st.GetObject(e.ctx, "demo", core.KindOperation, draft)
	if err != nil {
		t.Fatal(err)
	}
	var before core.OperationSpec
	if err := json.Unmarshal(obj.Spec, &before); err != nil {
		t.Fatal(err)
	}
	after := before
	after.Variants = []core.Variant{before.Variants[0], before.Variants[1]}
	after.Variants[1].Weight = 10
	return gate.Check(e.ctx, e.st, "demo", draft, &before, after, []string{"concise"})
}

// wantFailed checks one failed eval_gate result with message msg.
func wantFailed(t *testing.T, got []core.CheckResult, msg string) {
	t.Helper()
	want := []core.CheckResult{{Name: "eval_gate", OK: false, Message: msg}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Check answered %+v, want %+v", got, want)
	}
}

func TestCheckPasses(t *testing.T) {
	e := draftEnv(t, true)
	e.run(t, core.ExecutorServer, core.RunDone, candidate, passing())
	if got := e.check(t); len(got) != 0 {
		t.Fatalf("Check answered %+v, want no failed result", got)
	}
}

func TestCheckNoDefaultSuite(t *testing.T) {
	e := draftEnv(t, false)
	e.run(t, core.ExecutorServer, core.RunDone, candidate, passing())
	wantFailed(t, e.check(t), "variant concise of support.draft: operation support.draft has no default suite")
}

func TestCheckStaleRun(t *testing.T) {
	e := draftEnv(t, true)
	e.run(t, core.ExecutorServer, core.RunDone, candidate, passing())
	e.put(t, core.KindOperation, draft, `{"group":"support","type":"chat","settings":{"model":"small-1"},`+
		`"variants":[{"name":"default","weight":100},{"name":"concise","weight":0,"settings":{"model":"small-2","max_tokens":256}}]}`)
	wantFailed(t, e.check(t), noRunMsg)
}

func TestCheckClientRunDoesNotCount(t *testing.T) {
	e := draftEnv(t, true)
	e.run(t, core.ExecutorClient, core.RunDone, candidate, passing())
	wantFailed(t, e.check(t), noRunMsg)
}

func TestCheckNewestDecides(t *testing.T) {
	e := draftEnv(t, true)
	e.run(t, core.ExecutorServer, core.RunDone, candidate, passing())
	newer := e.run(t, core.ExecutorServer, core.RunDone, candidate, regressing())
	d, err := evalgate.Decide(e.ctx, e.st, newer)
	if err != nil || d.Answer != core.GateRegression || len(d.Reasons) == 0 {
		t.Fatalf("Decide of the newer run: %+v %v, want regression with reasons", d, err)
	}
	wantFailed(t, e.check(t), "variant concise of support.draft: suite draft-quality answered regression on run "+newer.ID+": "+
		strings.Join(d.Reasons, "; "))
	if !strings.Contains(d.Reasons[0], "diff -0.667") {
		t.Errorf("reasons %q, want the diff first", d.Reasons)
	}
}

func TestCheckRunningPassedOver(t *testing.T) {
	e := draftEnv(t, true)
	e.run(t, core.ExecutorServer, core.RunDone, candidate, passing())
	e.run(t, core.ExecutorServer, core.RunRunning, candidate, nil)
	e.run(t, core.ExecutorServer, core.RunPaused, candidate, nil)
	if got := e.check(t); len(got) != 0 {
		t.Fatalf("Check answered %+v, want no failed result", got)
	}
}

func TestCheckOtherCandidate(t *testing.T) {
	e := draftEnv(t, true)
	e.run(t, core.ExecutorServer, core.RunDone, "variant:other", passing())
	wantFailed(t, e.check(t), noRunMsg)
}

// A settings change in the same write fails before any read; a variant whose settings stay passes with its run.
func TestCheckSettingsInTheWrite(t *testing.T) {
	e := draftEnv(t, true)
	e.run(t, core.ExecutorServer, core.RunDone, candidate, passing())
	obj, err := e.st.GetObject(e.ctx, "demo", core.KindOperation, draft)
	if err != nil {
		t.Fatal(err)
	}
	var before core.OperationSpec
	if err := json.Unmarshal(obj.Spec, &before); err != nil {
		t.Fatal(err)
	}
	after := op("support", "", vr("default", 90), core.Variant{Name: "concise", Weight: 10, Settings: core.Settings{Model: "small-2", MaxTokens: 256}})
	wantFailed(t, gate.Check(e.ctx, e.st, "demo", draft, &before, after, []string{"concise"}),
		"variant concise of support.draft: this write also changes its settings; change them at its current weight, run the eval, then raise it")
}

// drainEnv is draftEnv with support.draft under a required gate at default and concise weights, concise keeping
// its settings, and no run of concise.
func drainEnv(t *testing.T) *env {
	t.Helper()
	e := draftEnv(t, true)
	e.put(t, core.KindOperation, draft, drainSpec(90, 10))
	return e
}

// drainSpec is support.draft under a required gate with default and concise at the weights.
func drainSpec(def, concise int) string {
	return `{"group":"support","type":"chat","settings":{"model":"small-1","eval_gate":"required"},"variants":[` +
		`{"name":"default","weight":` + strconv.Itoa(def) + `},{"name":"concise","weight":` + strconv.Itoa(concise) + `,"settings":{"max_tokens":256}}]}`
}

// guardPut writes support.draft at the weights through the A/B guard, as role writes it.
func (e *env) guardPut(role core.Role4Key, def, concise int) error {
	_, _, err := ab.Guard(e.st).Put(e.ctx, core.PutObject{Project: "demo", Kind: core.KindOperation, Name: draft,
		Spec: json.RawMessage(drainSpec(def, concise)), Reason: "test", Actor: "agent", ActorKind: "key", ActorRole: role})
	return err
}

// wantRefused checks that err is a refusal by the eval gate (409 check_failed) with the one message msg.
func wantRefused(t *testing.T, what string, err error, msg string) {
	t.Helper()
	var ce *core.CheckError
	if !errors.Is(err, core.ErrCheckFailed) || !errors.As(err, &ce) {
		t.Fatalf("%s: %v, want a refusal by the eval gate", what, err)
	}
	wantFailed(t, ce.Checks, msg)
}

// Draining the stable variant under a required gate moves all of the traffic to the variants left above 0, so
// each needs a passing eval (finding 12).
func TestGateDrainingTheStableVariant(t *testing.T) {
	e := drainEnv(t)
	wantRefused(t, "a change key lowering default 90 to 0", e.guardPut(core.RoleChange, 0, 10), noRunMsg)
	if err := e.guardPut(core.RoleChange, 90, 0); err != nil {
		t.Fatalf("a change key lowering concise 10 to 0: %v, want it written", err)
	}
	e.put(t, core.KindOperation, draft, drainSpec(90, 10))
	if err := e.guardPut(core.RoleAdmin, 0, 10); err != nil {
		t.Fatalf("an admin lowering default 90 to 0: %v, want it written", err)
	}
}

// Pulling a stable variant that is a treatment arm of a running test always passes, as auto-stop's drain must;
// draining the test's control does not.
func TestGateDrainingAnArm(t *testing.T) {
	e := drainEnv(t)
	experiment := func(control string) {
		e.put(t, core.KindExperiment, "draft-concise", `{"operation":"support.draft","control":"`+control+`",`+
			`"primary":{"metric":"cost_per_call"},"state":"running","started_at":"2026-11-24T10:00:00Z"}`)
	}
	experiment("default")
	wantRefused(t, "draining default, the test's control", e.guardPut(core.RoleChange, 0, 10), noRunMsg)
	experiment("concise")
	if err := e.guardPut(core.RoleChange, 0, 10); err != nil {
		t.Fatalf("draining default, a treatment arm: %v, want it written", err)
	}
	e.put(t, core.KindOperation, draft, drainSpec(90, 10))
	if err := e.guardPut("", 0, 10); err != nil {
		t.Fatalf("draining default, a treatment arm, as bobr itself (auto-stop): %v, want it written", err)
	}
	// A raise of a variant's own weight is checked as before, test or not.
	e.put(t, core.KindOperation, draft, drainSpec(90, 10))
	wantRefused(t, "draining default and raising concise", e.guardPut(core.RoleChange, 0, 100), noRunMsg)
}
