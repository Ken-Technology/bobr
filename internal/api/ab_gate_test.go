// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/ab"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// The eval gate on a raise: under a required gate, a write below admin that raises a variant's weight needs a
// passing server run of that variant on every default suite; advisory lets the write through with warnings.

const (
	gateOp       = "/admin/v1/objects/operation/support.draft"
	gateNoRunMsg = "variant concise of support.draft: suite draft-quality has no finished server run of variant:concise since its settings changed"
)

// gateSlice is the slice plus model small-2, operation support.draft (default 100, concise 0), the default suite
// draft-quality on it, and a change key.
func gateSlice(t *testing.T) (srv *servertest.Server, change string) {
	t.Helper()
	srv = servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	put(t, srv, "model", "small-2", `{"types":["chat"],"price":{"input":1,"output":2},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-small"}]}]}`)
	put(t, srv, "operation", "support.draft", `{"group":"support","type":"chat","settings":{"model":"small-1"},`+
		`"variants":[{"name":"default","weight":100},{"name":"concise","weight":0}]}`)
	put(t, srv, "suite", "draft-quality", gateSuite)
	change, _ = rolesNewKey(t, srv, "agent", core.RoleChange)
	return srv, change
}

// gateSuite is suite draft-quality: one required regex scorer, gate {min_n: 6, max_drop: 0.05}, the default suite.
const gateSuite = `{"operation":"support.draft","dataset":"gold","default":true,` +
	`"scorers":[{"name":"good","type":"regex","required":true,"pattern":"^GOOD"}],"gate":{"min_n":6,"max_drop":0.05}}`

// gateSet sets the eval_gate of an operation or a group with the admin key.
func gateSet(t *testing.T, srv *servertest.Server, kind, name, level string) {
	t.Helper()
	srv.MustCLI(t, "set", kind, name, "--patch", `{"settings":{"eval_gate":"`+level+`"}}`, "--reason", "gate")
}

// gateDo sends one request with key and X-Bobr-Reason: test, and returns the status and the raw body.
func gateDo(t *testing.T, srv *servertest.Server, key, method, path, body string) (int, []byte) {
	t.Helper()
	resp, raw := srv.Do(t, method, path, body, "Authorization", "Bearer "+key, core.HeaderReason, "test")
	return resp.StatusCode, raw
}

// gateRaise is the PATCH of support.draft that sets default and concise to the weights.
func gateRaise(def, concise int) string {
	return `{"patch":{"variants":[{"name":"default","weight":` + strconv.Itoa(def) + `},{"name":"concise","weight":` + strconv.Itoa(concise) + `}]}}`
}

// gateChanges returns the change rows of operation support.draft, newest first.
func gateChanges(t *testing.T, srv *servertest.Server) []core.Change {
	t.Helper()
	chs, err := srv.Store.ListChanges(context.Background(), "demo", core.KindOperation, "support.draft", 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	return chs
}

// gateAnswer is a write's answer: the error's code and checks, or the answer's warnings.
type gateAnswer struct {
	Error struct {
		Code   string             `json:"code"`
		Checks []core.CheckResult `json:"checks"`
	} `json:"error"`
	Warnings []core.CheckResult `json:"warnings"`
}

// gateDecode decodes a write's answer.
func gateDecode(t *testing.T, raw []byte) gateAnswer {
	t.Helper()
	var a gateAnswer
	if err := json.Unmarshal(raw, &a); err != nil {
		t.Fatalf("not a JSON answer: %v: %s", err, raw)
	}
	return a
}

// gateRefused checks a 409 check_failed answer with one eval_gate check whose message is msg, or names
// support.draft and concise when msg is "".
func gateRefused(t *testing.T, what string, status int, raw []byte, msg string) {
	t.Helper()
	a := gateDecode(t, raw)
	if status != http.StatusConflict || a.Error.Code != "check_failed" || len(a.Error.Checks) != 1 {
		t.Fatalf("%s: %d %s, want 409 check_failed with one check", what, status, raw)
	}
	c := a.Error.Checks[0]
	if c.Name != "eval_gate" || c.OK || c.Advisory || (msg != "" && c.Message != msg) ||
		!strings.Contains(c.Message, "support.draft") || !strings.Contains(c.Message, "concise") {
		t.Fatalf("%s: check %+v, want eval_gate naming support.draft and concise (%q)", what, c, msg)
	}
}

// gateWeights reads support.draft's weights from the store.
func gateWeights(t *testing.T, srv *servertest.Server) map[string]int {
	t.Helper()
	return opWeights(t, srv, "support.draft")
}

func TestGateOffChangesNothing(t *testing.T) {
	srv, change := gateSlice(t)
	if out, stderr, code := cliAs(t, srv, change, "variant", "set", "support.draft", "concise", "--weight", "10", "--reason", "raise"); code != 0 ||
		strings.Contains(out+stderr, "warn:") {
		t.Fatalf("variant set with no gate: exit %d, stdout %q, stderr %q", code, out, stderr)
	}
	if w := gateWeights(t, srv); w["concise"] != 10 {
		t.Fatalf("weights %v, want concise at 10", w)
	}
}

func TestGateRequiredRefusesARaise(t *testing.T) {
	srv, change := gateSlice(t)
	gateSet(t, srv, "operation", "support.draft", "required")
	put(t, srv, "experiment", "draft-concise", `{"operation":"support.draft","primary":{"metric":"cost_per_call"}}`)
	n := len(gateChanges(t, srv))

	status, raw := gateDo(t, srv, change, "PATCH", gateOp, gateRaise(100, 10))
	gateRefused(t, "PATCH", status, raw, gateNoRunMsg)
	status, raw = gateDo(t, srv, change, "PATCH", gateOp+"?dry_run=true", gateRaise(100, 10))
	gateRefused(t, "PATCH dry run", status, raw, gateNoRunMsg)

	status, raw = gateDo(t, srv, change, "POST", "/admin/v1/experiments/draft-concise/start", `{"weights":{"default":90,"concise":10}}`)
	gateRefused(t, "ab start", status, raw, gateNoRunMsg)
	if d := experimentDetail(t, srv, "draft-concise"); d.Spec.WithDefaults().State != core.ExperimentDraft {
		t.Fatalf("after the refused start: state %q, want draft", d.Spec.State)
	}
	if got := len(gateChanges(t, srv)); got != n {
		t.Fatalf("the refused writes left %d change rows of support.draft, want %d", got, n)
	}
	if w := gateWeights(t, srv); w["concise"] != 0 {
		t.Fatalf("weights %v, want concise at 0", w)
	}

	out, stderr, code := cliAs(t, srv, change, "variant", "set", "support.draft", "concise", "--weight", "10", "--model", "small-2",
		"--reason", "raise", "--json")
	if code != 5 {
		t.Fatalf("variant set with a model: exit %d, stdout %q, stderr %q, want exit 5", code, out, stderr)
	}
	gateRefused(t, "variant set with a model", http.StatusConflict, []byte(out),
		"variant concise of support.draft: this write also changes its settings; change them at its current weight, run the eval, then raise it")
}

func TestGateRequiredLetsTheRestThrough(t *testing.T) {
	srv, change := gateSlice(t)
	set := func(variant string, weight int) {
		t.Helper()
		if out, stderr, code := cliAs(t, srv, change, "variant", "set", "support.draft", variant, "--weight", strconv.Itoa(weight),
			"--reason", "test"); code != 0 {
			t.Fatalf("variant set %s --weight %d: exit %d, stdout %q, stderr %q", variant, weight, code, out, stderr)
		}
	}
	set("concise", 10)
	set("concise", 0)
	lowered := gateChanges(t, srv)[0].ID

	// The group's gate, so that reverting an operation change written before it does not unset it.
	gateSet(t, srv, "group", "support", "required")
	set("default", 90)  // a lowered weight
	set("default", 100) // the stable variant
	if out, stderr, code := cliAs(t, srv, change, "audit", "revert", strconv.FormatInt(lowered, 10), "--reason", "back"); code != 0 {
		t.Fatalf("audit revert %d: exit %d, stdout %q, stderr %q", lowered, code, out, stderr)
	}
	if w := gateWeights(t, srv); w["concise"] != 10 {
		t.Fatalf("after the revert: weights %v, want concise at 10", w)
	}
	status, raw := gateDo(t, srv, change, "PUT", "/admin/v1/objects/operation/support.new", `{"spec":{"group":"support","type":"chat",`+
		`"settings":{"model":"small-1"},"variants":[{"name":"default","weight":50},{"name":"concise","weight":50}]}}`)
	if status != http.StatusOK {
		t.Fatalf("create support.new: %d %s, want 200", status, raw)
	}
}

// gatePassingRun writes a done server run of draft-quality that compares variant:concise with variant:default on
// 6 cases with no drop, which evalgate answers pass: the run, then its status and summary.
func gatePassingRun(t *testing.T, srv *servertest.Server) {
	t.Helper()
	ctx := context.Background()
	var spec core.SuiteSpec
	if err := json.Unmarshal([]byte(gateSuite), &spec); err != nil {
		t.Fatal(err)
	}
	r := &core.EvalRun{ID: core.NewID(), Project: "demo", Kind: core.RunKindRun, Suite: "draft-quality", SuiteVersion: 1,
		Specs: core.RunSpecs{Suite: &spec}, Split: core.SplitHoldout, Repeats: 1, Baseline: "variant:default",
		Candidates: []core.Candidate{{Kind: core.CandidateVariant, Raw: "variant:default", Variant: "default"},
			{Kind: core.CandidateVariant, Raw: "variant:concise", Variant: "concise"}},
		Executor: core.ExecutorServer, Status: core.RunRunning, CreatedBy: "admin", CreatedByKind: "key"}
	if err := srv.Store.CreateRun(ctx, r); err != nil {
		t.Fatal(err)
	}
	side := func(name string) core.CandidateSummary {
		return core.CandidateSummary{Candidate: name, N: 6, Scored: 6, CodeScored: 6, Generated: 6,
			Score: float(1), Low: float(0.6), High: float(1), CodeScore: float(1), CodeLow: float(0.6), CodeHigh: float(1)}
	}
	diff := []core.PairedDiff{{Candidate: "variant:concise", Baseline: "variant:default", N: 6, Diff: float(0), Low: float(0), High: float(0)}}
	r.Status = core.RunDone
	r.Summary = &core.RunSummary{Candidates: []core.CandidateSummary{side("variant:default"), side("variant:concise")}, Diffs: diff, CodeDiffs: diff}
	if err := srv.Store.UpdateRun(ctx, r); err != nil {
		t.Fatal(err)
	}
}

func TestGateRequiredPassesWithARun(t *testing.T) {
	srv, change := gateSlice(t)
	gateSet(t, srv, "operation", "support.draft", "required")
	gatePassingRun(t, srv)
	n := len(gateChanges(t, srv))
	status, raw := gateDo(t, srv, change, "PATCH", gateOp, gateRaise(100, 10))
	if status != http.StatusOK || strings.Contains(string(raw), `"warnings"`) {
		t.Fatalf("PATCH with a passing run: %d %s, want 200 with no warnings key", status, raw)
	}
	if chs := gateChanges(t, srv); len(chs) != n+1 || chs[0].Reason != "test" {
		t.Fatalf("support.draft has %d change rows, want %d", len(chs), n+1)
	}
	if w := gateWeights(t, srv); w["concise"] != 10 {
		t.Fatalf("weights %v, want concise at 10", w)
	}
}

func TestGateAdvisoryWarns(t *testing.T) {
	srv, change := gateSlice(t)
	gateSet(t, srv, "operation", "support.draft", "advisory")
	n := len(gateChanges(t, srv))
	want := core.CheckResult{Name: "eval_gate", OK: false, Message: gateNoRunMsg, Advisory: true}

	status, raw := gateDo(t, srv, change, "PATCH", "/admin/v1/operations/support.draft/variants/concise", `{"weight":10}`)
	if a := gateDecode(t, raw); status != http.StatusOK || len(a.Warnings) != 1 || a.Warnings[0] != want {
		t.Fatalf("variant PATCH: %d %s, want 200 with the one warning %+v", status, raw, want)
	}
	if !strings.Contains(string(raw), `"advisory":true`) || !strings.Contains(string(raw), `"ok":false`) {
		t.Fatalf("variant PATCH: %s, want the warning with ok false and advisory true", raw)
	}
	if w := gateWeights(t, srv); w["concise"] != 10 {
		t.Fatalf("weights %v, want concise at 10", w)
	}
	if got := len(gateChanges(t, srv)); got != n+1 {
		t.Fatalf("support.draft has %d change rows, want %d", got, n+1)
	}

	status, raw = gateDo(t, srv, change, "PATCH", gateOp, gateRaise(80, 20))
	if a := gateDecode(t, raw); status != http.StatusOK || len(a.Warnings) != 1 || a.Warnings[0] != want {
		t.Fatalf("object PATCH: %d %s, want 200 with the one warning %+v", status, raw, want)
	}
	if w := gateWeights(t, srv); w["concise"] != 20 {
		t.Fatalf("weights %v, want concise at 20", w)
	}
}

func TestGateFromTheGroup(t *testing.T) {
	srv, change := gateSlice(t)
	gateSet(t, srv, "group", "support", "required")
	status, raw := gateDo(t, srv, change, "PATCH", gateOp, gateRaise(100, 10))
	gateRefused(t, "PATCH under the group's gate", status, raw, gateNoRunMsg)
}

func TestGateAdminSkips(t *testing.T) {
	srv, _ := gateSlice(t)
	gateSet(t, srv, "operation", "support.draft", "required")
	n := len(gateChanges(t, srv))
	resp, raw := srv.Do(t, "PATCH", gateOp, gateRaise(100, 10), core.HeaderReason, "admin raise")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("admin PATCH: %d %s, want 200", resp.StatusCode, raw)
	}
	chs := gateChanges(t, srv)
	if len(chs) != n+1 || chs[0].Reason != "admin raise" || chs[0].Actor != chs[1].Actor || chs[0].ActorKind != "key" {
		t.Fatalf("change rows %d (newest %+v), want %d, the newest by the admin key that set the gate", len(chs), chs[0], n+1)
	}

	// The experiment routes carry the caller's role too: an admin's start skips the gate.
	srv.MustCLI(t, "variant", "set", "support.draft", "concise", "--weight", "0", "--reason", "reset")
	put(t, srv, "experiment", "draft-concise", `{"operation":"support.draft","primary":{"metric":"cost_per_call"}}`)
	resp, raw = srv.Do(t, "POST", "/admin/v1/experiments/draft-concise/start", `{"weights":{"default":90,"concise":10}}`, core.HeaderReason, "start")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("admin ab start: %d %s, want 200", resp.StatusCode, raw)
	}
}

func TestGateAdvisoryCLIWarns(t *testing.T) {
	srv, change := gateSlice(t)
	gateSet(t, srv, "operation", "support.draft", "advisory")
	warn := "warn: eval_gate: " + gateNoRunMsg

	out, stderr, code := cliAs(t, srv, change, "variant", "set", "support.draft", "concise", "--weight", "10", "--reason", "raise")
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if code != 0 || len(lines) != 2 || !strings.HasPrefix(lines[0], "operation support.draft is now version ") || lines[1] != warn ||
		strings.Contains(stderr, "warn:") {
		t.Fatalf("variant set: exit %d, stdout %q, stderr %q; want the change line, then %q", code, out, stderr, warn)
	}

	out, stderr, code = cliAs(t, srv, change, "variant", "set", "support.draft", "concise", "--weight", "20", "--reason", "raise", "--json")
	var body struct {
		Changes  []core.Change      `json:"changes"`
		Warnings []core.CheckResult `json:"warnings"`
	}
	if err := json.Unmarshal([]byte(out), &body); err != nil || code != 0 || len(body.Changes) != 1 || len(body.Warnings) != 1 ||
		body.Warnings[0].Message != gateNoRunMsg || !body.Warnings[0].Advisory {
		t.Fatalf("variant set --json: exit %d, %v, stdout %q", code, err, out)
	}
	for _, line := range strings.Split(out+stderr, "\n") {
		if strings.HasPrefix(line, "warn:") {
			t.Fatalf("variant set --json printed %q", line)
		}
	}
}

// gateSpec is a spec of an operation in group support with default and concise at the weights.
func gateSpec(def, concise int) string {
	return `{"group":"support","type":"chat","settings":{"model":"small-1"},` +
		`"variants":[{"name":"default","weight":` + strconv.Itoa(def) + `},{"name":"concise","weight":` + strconv.Itoa(concise) + `}]}`
}

// gatePut is a change key's write of support.draft with spec, for tests that call the guard directly.
func gatePut(spec string) core.PutObject {
	return core.PutObject{Project: "demo", Kind: core.KindOperation, Name: "support.draft", Spec: json.RawMessage(spec),
		Reason: "test", Actor: "agent", ActorKind: "key", ActorRole: core.RoleChange}
}

// gateChecks answers the messages of the failed checks err carries, nil when it carries none.
func gateChecks(err error) []string {
	var ce *core.CheckError
	if !errors.As(err, &ce) {
		return nil
	}
	var out []string
	for _, c := range ce.Checks {
		out = append(out, c.Message)
	}
	return out
}

func TestGateDeleteAndRecreate(t *testing.T) {
	srv, change := gateSlice(t)
	gateSet(t, srv, "group", "support", "required")
	if status, raw := gateDo(t, srv, change, "DELETE", gateOp, ""); status != http.StatusOK {
		t.Fatalf("delete support.draft: %d %s, want 200", status, raw)
	}
	n := len(gateChanges(t, srv))
	status, raw := gateDo(t, srv, change, "PUT", gateOp, `{"spec":`+gateSpec(0, 100)+`}`)
	gateRefused(t, "create it again with concise at 100", status, raw, gateNoRunMsg)
	if got := len(gateChanges(t, srv)); got != n {
		t.Fatalf("the refused create left %d change rows of support.draft, want %d", got, n)
	}
	// Created again at the weights it had before the delete, it raises nothing.
	if status, raw := gateDo(t, srv, change, "PUT", gateOp, `{"spec":`+gateSpec(100, 0)+`}`); status != http.StatusOK {
		t.Fatalf("create it again as it was: %d %s, want 200", status, raw)
	}
}

// gateOddSpec is a store whose operations read as a spec this server cannot decode, as one a newer version wrote
// would: its variants are not a list.
type gateOddSpec struct{ core.Store }

func (s gateOddSpec) GetObject(ctx context.Context, project string, kind core.Kind, name string) (*core.Object, error) {
	obj, err := s.Store.GetObject(ctx, project, kind, name)
	if err == nil && kind == core.KindOperation {
		obj.Spec = json.RawMessage(`{"group":"support","type":"chat","variants":{"from":"a newer version"}}`)
	}
	return obj, err
}

func TestGateUnreadableStoredSpec(t *testing.T) {
	srv, _ := gateSlice(t)
	guarded := ab.Guard(gateOddSpec{srv.Store})
	if _, _, err := guarded.Put(context.Background(), gatePut(gateSpec(100, 10))); err != nil {
		t.Fatalf("with no gate: %v, want the write through", err)
	}
	gateSet(t, srv, "group", "support", "required")
	if _, _, err := guarded.Put(context.Background(), gatePut(gateSpec(100, 20))); !errors.Is(err, core.ErrUnreadable) {
		t.Fatalf("under required: %v, want an unreadable refusal", err)
	}
}

// gateRacer is a store whose first read of an operation lets a write that lowers default to 90 land right after it,
// as a write between the guard's read and its own would.
type gateRacer struct {
	core.Store
	t    *testing.T
	done bool
}

func (r *gateRacer) GetObject(ctx context.Context, project string, kind core.Kind, name string) (*core.Object, error) {
	obj, err := r.Store.GetObject(ctx, project, kind, name)
	if err != nil || kind != core.KindOperation || r.done {
		return obj, err
	}
	r.done = true
	in := gatePut(gateSpec(90, 0))
	in.ExpectedVersion, in.ActorRole = &obj.Version, core.RoleAdmin
	if _, _, err := r.Store.Put(ctx, in); err != nil {
		r.t.Fatalf("the racing write: %v", err)
	}
	return obj, nil
}

func TestGatePinsTheVersion(t *testing.T) {
	srv, _ := gateSlice(t)
	gateSet(t, srv, "group", "support", "required")
	gatePassingRun(t, srv)
	_, _, err := ab.Guard(&gateRacer{Store: srv.Store, t: t}).Put(context.Background(), gatePut(gateSpec(100, 10)))
	if !errors.Is(err, core.ErrVersionConflict) {
		t.Fatalf("a raise that raced a write: %v, want a version conflict", err)
	}
	if w := gateWeights(t, srv); w["default"] != 90 || w["concise"] != 0 {
		t.Fatalf("weights %v, want the racing write's: default 90, concise 0", w)
	}
}

// gateFails is a store where one read the gate makes fails: the group, the suites, the change rows or the runs.
type gateFails struct {
	core.Store
	read string
}

var errGateRead = errors.New("the read failed")

func (s gateFails) GetObject(ctx context.Context, project string, kind core.Kind, name string) (*core.Object, error) {
	if s.read == "group" && kind == core.KindGroup {
		return nil, errGateRead
	}
	return s.Store.GetObject(ctx, project, kind, name)
}

func (s gateFails) ListObjects(ctx context.Context, project string, kind core.Kind) ([]core.Object, error) {
	if s.read == "suites" && kind == core.KindSuite {
		return nil, errGateRead
	}
	return s.Store.ListObjects(ctx, project, kind)
}

func (s gateFails) ListChanges(ctx context.Context, project string, kind core.Kind, name string, beforeID int64, limit int) ([]core.Change, error) {
	if s.read == "changes" {
		return nil, errGateRead
	}
	return s.Store.ListChanges(ctx, project, kind, name, beforeID, limit)
}

func (s gateFails) ListEvalRuns(ctx context.Context, project string, f core.RunFilter) ([]core.EvalRun, string, error) {
	if s.read == "runs" {
		return nil, "", errGateRead
	}
	return s.Store.ListEvalRuns(ctx, project, f)
}

func TestGateFailsClosed(t *testing.T) {
	srv, _ := gateSlice(t)
	gateSet(t, srv, "group", "support", "required")
	gatePassingRun(t, srv)
	const v = "variant concise of support.draft: "
	for _, c := range []struct{ read, msg string }{
		{"group", v + "cannot read its eval gate: group support: the read failed"},
		{"suites", v + "cannot read the suites: the read failed"},
		{"changes", v + "cannot read the changes of operation support.draft: the read failed"},
		{"runs", v + "cannot read the runs of suite draft-quality: the read failed"},
	} {
		_, _, err := ab.Guard(gateFails{srv.Store, c.read}).Put(context.Background(), gatePut(gateSpec(100, 10)))
		if got := gateChecks(err); len(got) != 1 || got[0] != c.msg {
			t.Errorf("the %s read failing: %v, want the one check %q", c.read, err, c.msg)
		}
	}
	// With every read working, the passing run lets the raise through.
	if _, _, err := ab.Guard(gateFails{srv.Store, ""}).Put(context.Background(), gatePut(gateSpec(100, 10))); err != nil {
		t.Fatalf("with every read working: %v, want the write through", err)
	}
}

func TestGateBatchOrder(t *testing.T) {
	srv, _ := gateSlice(t)
	put(t, srv, "operation", "support.brief", gateSpec(100, 0))
	gateSet(t, srv, "group", "support", "required")
	three := `{"group":"support","type":"chat","settings":{"model":"small-1"},` +
		`"variants":[{"name":"default","weight":80},{"name":"wordy","weight":10},{"name":"concise","weight":10}]}`
	draft, brief := gatePut(three), gatePut(three)
	brief.Name = "support.brief"
	_, _, err := ab.Guard(srv.Store).PutMany(context.Background(), []core.PutObject{draft, brief})
	want := []string{
		"variant concise of support.brief: operation support.brief has no default suite",
		"variant wordy of support.brief: operation support.brief has no default suite",
		gateNoRunMsg,
		"variant wordy of support.draft: suite draft-quality has no finished server run of variant:wordy since its settings changed",
	}
	if got := gateChecks(err); !reflect.DeepEqual(got, want) {
		t.Fatalf("the batch: %v, want the checks in operation then variant order %q", err, want)
	}
	if w := gateWeights(t, srv); w["concise"] != 0 {
		t.Fatalf("weights %v, want concise at 0: the refused batch writes nothing", w)
	}
}

func TestGateApplyRefuses(t *testing.T) {
	srv, change := gateSlice(t)
	gateSet(t, srv, "group", "support", "required")
	n := len(gateChanges(t, srv))
	path := filepath.Join(t.TempDir(), "draft.yaml")
	if err := os.WriteFile(path, []byte("kind: operation\nname: support.draft\nspec:\n  group: support\n  type: chat\n"+
		"  settings:\n    model: small-1\n  variants:\n    - name: default\n      weight: 100\n    - name: concise\n      weight: 10\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, stderr, code := cliAs(t, srv, change, "apply", path, "--reason", "raise", "--json")
	if code != 5 {
		t.Fatalf("apply: exit %d, stdout %q, stderr %q, want exit 5", code, out, stderr)
	}
	gateRefused(t, "apply", http.StatusConflict, []byte(out), gateNoRunMsg)
	if got := len(gateChanges(t, srv)); got != n {
		t.Fatalf("the refused apply left %d change rows of support.draft, want %d", got, n)
	}
}

// gateReads is a store that counts the reads the gate makes for its checks: the suites, the change rows and the runs.
type gateReads struct {
	core.Store
	n int
}

func (s *gateReads) ListObjects(ctx context.Context, project string, kind core.Kind) ([]core.Object, error) {
	s.n++
	return s.Store.ListObjects(ctx, project, kind)
}

func (s *gateReads) ListChanges(ctx context.Context, project string, kind core.Kind, name string, beforeID int64, limit int) ([]core.Change, error) {
	s.n++
	return s.Store.ListChanges(ctx, project, kind, name, beforeID, limit)
}

func (s *gateReads) ListEvalRuns(ctx context.Context, project string, f core.RunFilter) ([]core.EvalRun, string, error) {
	s.n++
	return s.Store.ListEvalRuns(ctx, project, f)
}

func TestGateAdvisoryWithoutCollector(t *testing.T) {
	srv, _ := gateSlice(t)
	gateSet(t, srv, "group", "support", "advisory")
	reads := &gateReads{Store: srv.Store}
	guarded := ab.Guard(reads)
	if _, _, err := guarded.Put(context.Background(), gatePut(gateSpec(100, 10))); err != nil || reads.n != 0 {
		t.Fatalf("advisory with no collector: %v after %d reads, want the write through with none", err, reads.n)
	}
	var warnings []core.CheckResult
	ctx := ab.CollectWarnings(context.Background(), &warnings)
	if _, _, err := guarded.Put(ctx, gatePut(gateSpec(100, 20))); err != nil || reads.n == 0 || len(warnings) != 1 {
		t.Fatalf("advisory with a collector: %v after %d reads, warnings %+v; want the write through with one warning", err, reads.n, warnings)
	}
}
