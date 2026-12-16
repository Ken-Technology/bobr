// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package alerts_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/ab"
	"github.com/Ken-Technology/bobr/internal/ab/alerts"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/simple"
)

const guardrailReason = "error_rate +25.0% [+13.0%, +37.0%], limit +2.0%"

func f(v float64) *float64 { return &v }

// breach is a phase 1 report of experiment exp1 on support.draft, split ok, with guardrail error_rate broken on arm.
func breach(arm string) *core.Report {
	return &core.Report{Project: "demo", Experiment: "exp1", Operation: "support.draft", Phase: 1, ComputedAt: time.Now().UTC(),
		Control: "default", SplitCheck: core.SplitCheck{Status: core.SplitOK},
		Guardrails: []core.GuardrailResult{
			{Metric: "error_rate", MaxWorse: 0.02, Variant: arm, Change: f(0.25), Low: f(0.13), High: f(0.37), Bound: f(0.15), Broken: true},
		}}
}

// put writes one object through the admin API.
func put(t *testing.T, s *servertest.Server, kind, name, spec string) {
	t.Helper()
	resp, body := s.Do(t, "PUT", "/admin/v1/objects/"+kind+"/"+name, `{"spec":`+spec+`}`, core.HeaderReason, "test")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("put %s %s: %d %s", kind, name, resp.StatusCode, body)
	}
}

// getSpec reads one object's spec into v.
func getSpec(t *testing.T, s *servertest.Server, kind, name string, v any) {
	t.Helper()
	resp, body := s.Do(t, "GET", "/admin/v1/objects/"+kind+"/"+name, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get %s %s: %d %s", kind, name, resp.StatusCode, body)
	}
	var obj struct {
		Spec json.RawMessage `json:"spec"`
	}
	if err := json.Unmarshal(body, &obj); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(obj.Spec, v); err != nil {
		t.Fatalf("%s %s: %v: %s", kind, name, err, obj.Spec)
	}
}

func weights(vs []core.Variant) string {
	var parts []string
	for _, v := range vs {
		parts = append(parts, fmt.Sprintf("%s=%d", v.Name, v.Weight))
	}
	return strings.Join(parts, ",")
}

func TestAutoStopLowersArmAndStops(t *testing.T) {
	ctx := context.Background()
	hook := fakevendor.Start(t)
	s := servertest.Start(t)
	s.RegisterSlice(t, fakevendor.Start(t), nil)
	put(t, s, "model", "draft-a", `{"types":["chat"],"price":{"input":1,"output":2},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-small"}]}]}`)
	put(t, s, "model", "draft-b", `{"types":["chat"],"price":{"input":1,"output":2},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-tiny"}]}]}`)
	put(t, s, "operation", "support.draft", `{"group":"support","type":"chat","variants":[`+
		`{"name":"default","weight":100,"settings":{"model":"draft-a"}},{"name":"concise","weight":0,"settings":{"model":"draft-b","max_tokens":256}}]}`)
	put(t, s, "experiment", "exp1", `{"operation":"support.draft","primary":{"metric":"cost_per_call"},"guardrails":[{"metric":"error_rate","max_worse":0.02}]}`)
	resp, body := s.Do(t, "POST", "/admin/v1/experiments/exp1/start", `{"weights":{"default":50,"concise":50}}`, core.HeaderReason, "test")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("start: %d %s", resp.StatusCode, body)
	}
	put(t, s, "settings", "project", fmt.Sprintf(`{"change_webhook_url":%q}`, hook.URL+"/hook/changes"))
	before, err := s.Store.LastChangeID(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}

	env := ab.HookEnv{Store: s.Parts.Store, Notifier: simple.Notifier{}, Refresh: s.Parts.Registry.Refresh}
	if err := (alerts.AutoStop{}).AfterReport(ctx, env, breach("concise")); err != nil {
		t.Fatalf("AfterReport: %v", err)
	}

	// The registry was refreshed by the hook.
	snap, err := s.Parts.Registry.Snapshot("demo")
	if err != nil {
		t.Fatal(err)
	}
	if got := weights(snap.Operations["support.draft"].Variants); got != "default=50,concise=0" {
		t.Fatalf("registry weights %s right after the call, want default=50,concise=0", got)
	}

	var op core.OperationSpec
	getSpec(t, s, "operation", "support.draft", &op)
	if got := weights(op.Variants); got != "default=50,concise=0" {
		t.Fatalf("weights %s, want default=50,concise=0", got)
	}
	var exp core.ExperimentSpec
	getSpec(t, s, "experiment", "exp1", &exp)
	if exp.State != core.ExperimentStopped || exp.EndedAt == nil || exp.EndReason != "guardrail error_rate" {
		t.Fatalf("experiment state %s, ended_at %v, end_reason %q", exp.State, exp.EndedAt, exp.EndReason)
	}
	if exp.Control != "" || exp.AutoStop != nil || exp.StartedAt == nil {
		t.Fatalf("the stored fields changed: control %q, auto_stop %v, started_at %v", exp.Control, exp.AutoStop, exp.StartedAt)
	}

	// Two new change rows, by bobr itself.
	resp, body = s.Do(t, "GET", "/admin/v1/changes?limit=10", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("changes: %d %s", resp.StatusCode, body)
	}
	var list struct {
		Changes []core.Change `json:"changes"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatal(err)
	}
	var fresh []core.Change
	for _, c := range list.Changes {
		if c.ID > before {
			fresh = append(fresh, c)
		}
	}
	if len(fresh) != 2 || fresh[0].Kind != core.KindExperiment || fresh[1].Kind != core.KindOperation {
		t.Fatalf("new changes %+v, want the experiment's and the operation's", fresh)
	}
	for _, c := range fresh {
		if c.Actor != "ab" || c.ActorKind != "system" || !strings.Contains(c.Reason, guardrailReason) {
			t.Fatalf("change %d: actor %q kind %q reason %q", c.ID, c.Actor, c.ActorKind, c.Reason)
		}
	}
	// What bobr audit list --kind operation reads.
	resp, body = s.Do(t, "GET", "/admin/v1/changes?kind=operation&limit=1", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"actor":"ab"`) {
		t.Fatalf("changes of kind operation: %d %s", resp.StatusCode, body)
	}

	// The change webhook got both, last.
	want := []int64{fresh[1].ID, fresh[0].ID}
	var got []int64
	deadline := time.Now().Add(10 * time.Second)
	for {
		got = hookIDs(t, hook.URL)
		if len(got) >= 2 && got[len(got)-2] == want[0] && got[len(got)-1] == want[1] {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the webhook got change ids %v, want them to end with %v", got, want)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// hookIDs reads the change ids the fake webhook receiver got, oldest first.
func hookIDs(t *testing.T, base string) []int64 {
	t.Helper()
	resp, err := http.Get(base + "/_fake/requests?path=/hook/changes")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct {
		Requests []struct {
			Body core.Change `json:"body"`
		} `json:"requests"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	ids := make([]int64, 0, len(out.Requests))
	for _, r := range out.Requests {
		ids = append(ids, r.Body.ID)
	}
	return ids
}

// memStore answers GetObject from objs and records each PutMany. It answers err from PutMany when set.
type memStore struct {
	core.Store
	mu      sync.Mutex
	objs    map[string]core.Object // by kind/name
	calls   [][]core.PutObject
	err     error
	written int // the PutMany calls that wrote
}

func newMem(op, exp string) *memStore {
	return &memStore{objs: map[string]core.Object{
		"operation/support.draft": {Project: "demo", Kind: core.KindOperation, Name: "support.draft", Version: 7, Spec: json.RawMessage(op)},
		"experiment/exp1":         {Project: "demo", Kind: core.KindExperiment, Name: "exp1", Version: 3, Spec: json.RawMessage(exp)},
	}}
}

func (m *memStore) GetObject(_ context.Context, _ string, kind core.Kind, name string) (*core.Object, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	o, ok := m.objs[string(kind)+"/"+name]
	if !ok {
		return nil, core.Errorf(core.ErrNotFound, "%s %s not found", kind, name)
	}
	return &o, nil
}

func (m *memStore) PutMany(_ context.Context, puts []core.PutObject) ([]core.Object, []core.Change, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls = append(m.calls, puts)
	if m.err != nil {
		return nil, nil, m.err
	}
	m.written++
	var objs []core.Object
	var changes []core.Change
	for _, p := range puts {
		objs = append(objs, core.Object{Project: p.Project, Kind: p.Kind, Name: p.Name, Spec: p.Spec})
		changes = append(changes, core.Change{Project: p.Project, Kind: p.Kind, Name: p.Name, Reason: p.Reason, Actor: p.Actor, ActorKind: p.ActorKind})
	}
	return objs, changes, nil
}

func (m *memStore) putCalls() [][]core.PutObject {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([][]core.PutObject(nil), m.calls...)
}

const (
	opSpec     = `{"group":"support","type":"chat","variants":[{"name":"default","weight":50},{"name":"concise","weight":50,"settings":{"max_tokens":256}}]}`
	runningExp = `{"operation":"support.draft","primary":{"metric":"cost_per_call"},"guardrails":[{"metric":"error_rate","max_worse":0.02}],` +
		`"state":"running","started_at":"2026-03-01T00:00:00Z"}`
)

// stop runs AutoStop on m behind the state guard, as the job's store is, and counts the refreshes.
func stop(t *testing.T, m *memStore, r *core.Report) (refreshes int, err error) {
	t.Helper()
	env := ab.HookEnv{Store: ab.Guard(m), Notifier: simple.Notifier{},
		Refresh: func(_ context.Context, project string) error {
			if project != "demo" {
				t.Errorf("refresh of %q", project)
			}
			refreshes++
			return nil
		}}
	err = (alerts.AutoStop{}).AfterReport(context.Background(), env, r)
	return refreshes, err
}

func noWrite(t *testing.T, m *memStore, r *core.Report) {
	t.Helper()
	refreshes, err := stop(t, m, r)
	if err != nil || len(m.putCalls()) != 0 || refreshes != 0 {
		t.Fatalf("err %v, %d PutMany calls, %d refreshes: want no write", err, len(m.putCalls()), refreshes)
	}
}

// checkPuts checks that no put raises a weight and the control's weight is untouched.
func checkPuts(t *testing.T, puts []core.PutObject, before string) {
	t.Helper()
	var was core.OperationSpec
	_ = json.Unmarshal([]byte(before), &was)
	for _, p := range puts {
		if p.Kind != core.KindOperation {
			continue
		}
		var now core.OperationSpec
		if err := json.Unmarshal(p.Spec, &now); err != nil {
			t.Fatal(err)
		}
		for i, v := range now.Variants {
			if v.Weight > was.Variants[i].Weight || v.Name == "default" && v.Weight != was.Variants[i].Weight {
				t.Fatalf("variant %s from %d to %d", v.Name, was.Variants[i].Weight, v.Weight)
			}
		}
	}
}

func TestAutoStopWrite(t *testing.T) {
	m := newMem(opSpec, runningExp)
	refreshes, err := stop(t, m, breach("concise"))
	if err != nil || refreshes != 1 {
		t.Fatalf("err %v, refreshes %d", err, refreshes)
	}
	calls := m.putCalls()
	if len(calls) != 1 || len(calls[0]) != 2 {
		t.Fatalf("PutMany calls %+v, want one of two puts", calls)
	}
	opPut, expPut := calls[0][0], calls[0][1]
	if opPut.Kind != core.KindOperation || opPut.Name != "support.draft" || expPut.Kind != core.KindExperiment || expPut.Name != "exp1" {
		t.Fatalf("puts %s/%s then %s/%s, want the operation then the experiment", opPut.Kind, opPut.Name, expPut.Kind, expPut.Name)
	}
	for _, p := range calls[0] {
		if p.Project != "demo" || p.Actor != "ab" || p.ActorKind != "system" || p.Reason != guardrailReason || p.DryRun || p.Delete {
			t.Fatalf("put %+v", p)
		}
	}
	if opPut.ExpectedVersion == nil || *opPut.ExpectedVersion != 7 || expPut.ExpectedVersion == nil || *expPut.ExpectedVersion != 3 {
		t.Fatalf("expected versions %v and %v, want 7 and 3", opPut.ExpectedVersion, expPut.ExpectedVersion)
	}
	checkPuts(t, calls[0], opSpec)
	var op core.OperationSpec
	if err := json.Unmarshal(opPut.Spec, &op); err != nil {
		t.Fatal(err)
	}
	if weights(op.Variants) != "default=50,concise=0" || op.Variants[1].Settings.MaxTokens != 256 ||
		op.Group != "support" || op.Type != "chat" {
		t.Fatalf("operation %s", opPut.Spec)
	}

	// The experiment keeps its stored fields as written, with the state, ended_at and end_reason set.
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(expPut.Spec, &fields); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"control", "auto_stop", "alpha", "mode", "unit"} {
		if _, ok := fields[k]; ok {
			t.Fatalf("the experiment put gained %s: %s", k, expPut.Spec)
		}
	}
	var exp core.ExperimentSpec
	if err := json.Unmarshal(expPut.Spec, &exp); err != nil {
		t.Fatal(err)
	}
	if exp.State != core.ExperimentStopped || exp.EndedAt == nil || exp.EndReason != "guardrail error_rate" ||
		exp.StartedAt == nil || !exp.StartedAt.Equal(time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)) || len(exp.Guardrails) != 1 {
		t.Fatalf("experiment %s", expPut.Spec)
	}
	if _, err := core.DecodeSpec(core.KindExperiment, expPut.Spec); err != nil {
		t.Fatalf("the experiment put does not decode: %v", err)
	}
}

func TestAutoStopTwoGuardrails(t *testing.T) {
	m := newMem(`{"group":"support","type":"chat","variants":[{"name":"default","weight":40},{"name":"concise","weight":30},{"name":"terse","weight":30}]}`, runningExp)
	r := breach("concise")
	r.Guardrails = append(r.Guardrails,
		core.GuardrailResult{Metric: "error_rate", MaxWorse: 0.02, Variant: "terse", Change: f(0.01), Low: f(-0.01), High: f(0.03)},
		core.GuardrailResult{Metric: "latency_ms", MaxWorse: 0.25, Relative: true, Variant: "concise", Change: f(0.3), Low: f(0.27), High: f(0.33), Broken: true})
	if _, err := stop(t, m, r); err != nil {
		t.Fatal(err)
	}
	calls := m.putCalls()
	if len(calls) != 1 || len(calls[0]) != 2 {
		t.Fatalf("PutMany calls %+v", calls)
	}
	var op core.OperationSpec
	_ = json.Unmarshal(calls[0][0].Spec, &op)
	if weights(op.Variants) != "default=40,concise=0,terse=30" {
		t.Fatalf("weights %s", weights(op.Variants))
	}
	if want := guardrailReason + "; latency_ms +30.0% [+27.0%, +33.0%], limit +25.0%"; calls[0][0].Reason != want {
		t.Fatalf("reason %q, want %q", calls[0][0].Reason, want)
	}
}

func TestAutoStopNeverControl(t *testing.T) {
	noWrite(t, newMem(opSpec, runningExp), breach("default"))

	// The experiment's own control counts too, when the report names another one.
	m := newMem(opSpec, strings.Replace(runningExp, `"operation"`, `"control":"concise","operation"`, 1))
	noWrite(t, m, breach("concise"))
}

func TestAutoStopNotOnBadSplit(t *testing.T) {
	for _, status := range []string{core.SplitMismatch, core.SplitLeak} {
		r := breach("concise")
		r.SplitCheck.Status = status
		noWrite(t, newMem(opSpec, runningExp), r)
	}
}

func TestAutoStopOff(t *testing.T) {
	noWrite(t, newMem(opSpec, strings.Replace(runningExp, `"state"`, `"auto_stop":false,"state"`, 1)), breach("concise"))
}

func TestAutoStopNotRunning(t *testing.T) {
	stopped := strings.Replace(runningExp, `"state":"running"`, `"state":"stopped","ended_at":"2026-03-02T00:00:00Z","end_reason":"stopped by ana"`, 1)
	noWrite(t, newMem(opSpec, stopped), breach("concise"))
	noWrite(t, newMem(opSpec, `{"operation":"support.draft","primary":{"metric":"cost_per_call"}}`), breach("concise"))

	m := newMem(opSpec, runningExp)
	delete(m.objs, "experiment/exp1")
	noWrite(t, m, breach("concise"))

	// An experiment on another operation than the report's.
	noWrite(t, newMem(opSpec, strings.Replace(runningExp, `"support.draft"`, `"support.other"`, 1)), breach("concise"))
}

func TestAutoStopNothingBroken(t *testing.T) {
	r := breach("concise")
	r.Guardrails[0].Broken = false
	noWrite(t, newMem(opSpec, runningExp), r)
	r.Guardrails = nil
	noWrite(t, newMem(opSpec, runningExp), r)
}

func TestAutoStopVersionConflict(t *testing.T) {
	m := newMem(opSpec, runningExp)
	m.err = core.Errorf(core.ErrVersionConflict, "operation support.draft: version 8, expected 7")
	refreshes, err := stop(t, m, breach("concise"))
	if err != nil || refreshes != 0 || m.written != 0 {
		t.Fatalf("err %v, refreshes %d, written %d: want nil and no write", err, refreshes, m.written)
	}
	for _, p := range m.putCalls()[0] {
		want := map[core.Kind]int64{core.KindOperation: 7, core.KindExperiment: 3}[p.Kind]
		if p.ExpectedVersion == nil || *p.ExpectedVersion != want {
			t.Fatalf("put %s expected version %v, want %d", p.Kind, p.ExpectedVersion, want)
		}
	}

	// The next round, on a store that accepts the write, writes once.
	m.err = nil
	refreshes, err = stop(t, m, breach("concise"))
	if err != nil || refreshes != 1 || m.written != 1 || len(m.putCalls()) != 2 {
		t.Fatalf("err %v, refreshes %d, written %d, calls %d", err, refreshes, m.written, len(m.putCalls()))
	}
}

func TestAutoStopOtherErrorReturned(t *testing.T) {
	m := newMem(opSpec, runningExp)
	m.err = core.Errorf(core.ErrInvalid, "operation support.draft: the weights sum to 0")
	_, err := stop(t, m, breach("concise"))
	if !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), "auto-stop of experiment exp1") {
		t.Fatalf("err %v, want the store's ErrInvalid, wrapped", err)
	}
}

func TestAutoStopRefreshErrorReturned(t *testing.T) {
	m := newMem(opSpec, runningExp)
	down := errors.New("registry down")
	env := ab.HookEnv{Store: ab.Guard(m), Notifier: simple.Notifier{},
		Refresh: func(context.Context, string) error { return down }}
	err := (alerts.AutoStop{}).AfterReport(context.Background(), env, breach("concise"))
	if !errors.Is(err, down) || !strings.Contains(err.Error(), "auto-stop of experiment exp1: refresh after the write") {
		t.Fatalf("err %v, want the refresh's error, wrapped", err)
	}
	if m.written != 1 {
		t.Fatalf("written %d, want the write kept", m.written)
	}
}

// The experiment's ended_at is the server's clock (HookEnv.Now), as stop and conclude use, not the wall clock.
func TestAutoStopEndedAtFromClock(t *testing.T) {
	m := newMem(opSpec, runningExp)
	at := time.Date(2026, 3, 2, 3, 4, 5, 0, time.FixedZone("UTC+2", 2*3600))
	env := ab.HookEnv{Store: ab.Guard(m), Notifier: simple.Notifier{}, Now: func() time.Time { return at }}
	if err := (alerts.AutoStop{}).AfterReport(context.Background(), env, breach("concise")); err != nil {
		t.Fatal(err)
	}
	calls := m.putCalls()
	if len(calls) != 1 || len(calls[0]) != 2 {
		t.Fatalf("PutMany calls %+v, want one of two puts", calls)
	}
	var exp core.ExperimentSpec
	if err := json.Unmarshal(calls[0][1].Spec, &exp); err != nil {
		t.Fatal(err)
	}
	if exp.EndedAt == nil || !exp.EndedAt.Equal(at) || exp.EndedAt.Location() != time.UTC {
		t.Fatalf("ended_at %v, want %v in UTC", exp.EndedAt, at.UTC())
	}
}

func TestAutoStopArmAlreadyAtZero(t *testing.T) {
	atZero := `{"group":"support","type":"chat","variants":[{"name":"default","weight":100},{"name":"concise","weight":0}]}`
	m := newMem(atZero, runningExp)
	if _, err := stop(t, m, breach("concise")); err != nil {
		t.Fatal(err)
	}
	calls := m.putCalls()
	if len(calls) != 1 {
		t.Fatalf("PutMany calls %d, want 1", len(calls))
	}
	checkPuts(t, calls[0], atZero)
	var sawExp bool
	for _, p := range calls[0] {
		if p.Kind == core.KindExperiment {
			sawExp = true
		}
		if p.Kind == core.KindOperation {
			var op core.OperationSpec
			_ = json.Unmarshal(p.Spec, &op)
			if weights(op.Variants) != "default=100,concise=0" {
				t.Fatalf("operation put with weights %s", weights(op.Variants))
			}
		}
	}
	if !sawExp {
		t.Fatalf("puts %+v, want the experiment's", calls[0])
	}
}
