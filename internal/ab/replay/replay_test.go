// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package replay_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/ab/replay"
	"github.com/Ken-Technology/bobr/internal/core"
)

// The demo: experiment draft-concise on support.draft with control default. Phase 1 (default 90, concise 10)
// starts at t1, phase 2 (50/50) at t2, and the experiment stopped at t3. The replay runs at now.
var (
	now = time.Unix(1764000000, 0).UTC()
	t0  = now.Add(-72 * time.Hour) // the operation and the experiment are written
	t1  = now.Add(-48 * time.Hour) // the start
	t2  = now.Add(-24 * time.Hour) // phase 2
	t3  = now.Add(-12 * time.Hour) // the stop
	t4  = now.Add(-6 * time.Hour)  // after the stop: concise moves to another model
)

// fakeStore holds registry objects and their change rows in memory, and records the replays saved. Every other
// method panics on the nil core.Store.
type fakeStore struct {
	core.Store
	objects  map[string]json.RawMessage // "<kind>/<name>"
	changes  []core.Change              // oldest first, ids from 1
	saved    []savedReplay
	replay   *core.ReplaySummary // what LatestReplay answers from its since on; nil answers an error wrapping ErrNotFound
	replayEr error               // when set, what LatestReplay answers
	runs     map[string]*core.EvalRun
	datasets map[string]bool // the live datasets by name
}

type savedReplay struct {
	project, experiment string
	phase               int
	runID, dataset      string
}

func (s *fakeStore) GetObject(_ context.Context, project string, kind core.Kind, name string) (*core.Object, error) {
	spec, ok := s.objects[string(kind)+"/"+name]
	if !ok || project != "demo" {
		return nil, core.Errorf(core.ErrNotFound, "%s %s does not exist", kind, name)
	}
	return &core.Object{Project: project, Kind: kind, Name: name, Version: 1, Spec: spec}, nil
}

func (s *fakeStore) ListChanges(_ context.Context, project string, kind core.Kind, name string, beforeID int64, limit int) ([]core.Change, error) {
	var out []core.Change
	for i := len(s.changes) - 1; i >= 0 && len(out) < limit; i-- {
		c := s.changes[i]
		if c.Project == project && c.Kind == kind && c.Name == name && (beforeID == 0 || c.ID < beforeID) {
			out = append(out, c)
		}
	}
	return out, nil
}

func (s *fakeStore) SaveReplay(_ context.Context, project, experiment string, phase int, runID, dataset string) error {
	s.saved = append(s.saved, savedReplay{project, experiment, phase, runID, dataset})
	return nil
}

func (s *fakeStore) LatestReplay(_ context.Context, _, _ string, _ int, since time.Time) (*core.ReplaySummary, error) {
	if s.replayEr != nil {
		return nil, s.replayEr
	}
	if s.replay == nil || s.replay.StartedAt.Before(since) {
		return nil, core.Errorf(core.ErrNotFound, "no replay")
	}
	r := *s.replay
	return &r, nil
}

func (s *fakeStore) GetEvalRun(_ context.Context, _ string, id string) (*core.EvalRun, error) {
	if r, ok := s.runs[id]; ok {
		return r, nil
	}
	return nil, core.Errorf(core.ErrNotFound, "run %s not found", id)
}

func (s *fakeStore) GetDataset(_ context.Context, project, name string) (*core.Dataset, error) {
	if !s.datasets[name] || project != "demo" {
		return nil, core.Errorf(core.ErrNotFound, "dataset %s not found", name)
	}
	return &core.Dataset{Name: name, Operation: "support.draft"}, nil
}

// LatestCalibration answers no calibration: the gate reads it only for judge scorers.
func (s *fakeStore) LatestCalibration(_ context.Context, _, judge string, version int64) (*core.Calibration, error) {
	return nil, core.Errorf(core.ErrNotFound, "judge %s version %d has no calibration", judge, version)
}

// put sets an object's spec and adds its change row at at. The rows stay in time order with their ids from 1, as
// a store numbers them.
func (s *fakeStore) put(kind core.Kind, name string, at time.Time, spec string) {
	before := s.objects[string(kind)+"/"+name]
	if before == nil {
		before = json.RawMessage("null")
	}
	s.objects[string(kind)+"/"+name] = json.RawMessage(spec)
	s.changes = append(s.changes, core.Change{Project: "demo", Kind: kind, Name: name, Before: before, After: json.RawMessage(spec), CreatedAt: at})
	slices.SortStableFunc(s.changes, func(a, b core.Change) int { return a.CreatedAt.Compare(b.CreatedAt) })
	for i := range s.changes {
		s.changes[i].ID, s.changes[i].Version = int64(i+1), int64(i+1)
	}
}

// opSpec is support.draft with the weights of default and concise, concise on model.
func opSpec(def, concise int, model string) string {
	return fmt.Sprintf(`{"group":"support","type":"chat","settings":{"model":"small-1"},"variants":[`+
		`{"name":"default","weight":%d},{"name":"concise","weight":%d,"settings":{"model":%q,"max_tokens":200}}]}`, def, concise, model)
}

// expSpec is draft-concise in state, with its start and end times when set.
func expSpec(state core.ExperimentState, started, ended *time.Time) string {
	m := map[string]any{"operation": "support.draft", "primary": map[string]any{"metric": "cost_per_call"}, "state": state}
	if started != nil {
		m["started_at"] = started
	}
	if ended != nil {
		m["ended_at"] = ended
	}
	b, _ := json.Marshal(m)
	return string(b)
}

const suiteSpec = `{"operation":"support.draft","dataset":"draft-quality-cases","scorers":[{"name":"good","type":"regex","pattern":"GOOD"}],` +
	`"gate":{"split":"all","min_n":5}}`

// demoStore is the demo as change rows: phases 1 and 2, the stop at t3, and the suite draft-quality.
func demoStore() *fakeStore {
	s := &fakeStore{objects: map[string]json.RawMessage{}, runs: map[string]*core.EvalRun{}, datasets: map[string]bool{}}
	s.put(core.KindOperation, "support.draft", t0, opSpec(100, 0, "small-1"))
	s.put(core.KindExperiment, "draft-concise", t0, expSpec(core.ExperimentDraft, nil, nil))
	s.put(core.KindOperation, "support.draft", t1, opSpec(90, 10, "small-1"))
	s.put(core.KindExperiment, "draft-concise", t1, expSpec(core.ExperimentRunning, &t1, nil))
	s.put(core.KindOperation, "support.draft", t2, opSpec(50, 50, "small-1"))
	s.put(core.KindExperiment, "draft-concise", t3, expSpec(core.ExperimentStopped, &t1, &t3))
	s.objects["suite/draft-quality"] = json.RawMessage(suiteSpec)
	return s
}

// fakeRunner records each StartRun and answers run run-1.
type fakeRunner struct {
	core.EvalRunner
	starts []core.StartRun
	who    []core.Principal
}

func (r *fakeRunner) Start(_ context.Context, p core.Principal, in core.StartRun) (*core.EvalRun, error) {
	r.starts, r.who = append(r.starts, in), append(r.who, p)
	return &core.EvalRun{ID: "run-1", Project: p.Project}, nil
}

type created struct {
	p                  core.Principal
	a                  core.Audit
	dataset, operation string
}

type filled struct {
	p       core.Principal
	a       core.Audit
	dataset string
	f       replay.FromCalls
}

// rig is one replay's fakes: the store, the runner, and what CreateDataset and AddFromCalls were called with.
// added answers how many cases AddFromCalls adds for one call; nil adds the sample.
type rig struct {
	st      *fakeStore
	runner  *fakeRunner
	created []created
	filled  []filled
	added   func(replay.FromCalls) int
}

func newRig() *rig { return &rig{st: demoStore(), runner: &fakeRunner{}} }

func (r *rig) env() replay.Env {
	return replay.Env{
		Store: r.st, Runner: r.runner, Now: func() time.Time { return now },
		CreateDataset: func(_ context.Context, p core.Principal, a core.Audit, name, operation string) error {
			r.created = append(r.created, created{p, a, name, operation})
			return nil
		},
		AddFromCalls: func(_ context.Context, p core.Principal, a core.Audit, dataset string, f replay.FromCalls) (core.CaseCounts, error) {
			r.filled = append(r.filled, filled{p, a, dataset, f})
			n := f.Sample
			if r.added != nil {
				n = r.added(f)
			}
			return core.CaseCounts{Added: n}, nil
		},
	}
}

var (
	principal = core.Principal{Project: "demo", Name: "ops-key", Kind: "key", Role: core.RoleChange}
	audit     = core.Audit{Reason: "replay phase 2", Actor: "ops-key", ActorKind: "key"}
)

// input is a replay of draft-concise on draft-quality with phase and sample.
func input(phase, sample int) replay.Input {
	return replay.Input{Project: "demo", Principal: principal, Audit: audit, Experiment: "draft-concise", Phase: phase,
		Suite: "draft-quality", Sample: sample}
}

func (r *rig) start(t *testing.T, in replay.Input) *replay.Started {
	t.Helper()
	out, err := replay.Start(context.Background(), r.env(), in)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	return out
}

func TestStartSplitsSampleAcrossArms(t *testing.T) {
	r := newRig()
	out := r.start(t, input(2, 20))
	if len(r.filled) != 2 {
		t.Fatalf("AddFromCalls ran %d times, want 2", len(r.filled))
	}
	for i, arm := range []string{"default", "concise"} {
		want := replay.FromCalls{Operation: "support.draft", Variant: arm, Experiment: "draft-concise", Since: t2, Until: t3, Sample: 10}
		if got := r.filled[i]; got.f != want || got.dataset != out.Dataset || got.a != audit || !reflect.DeepEqual(got.p, principal) {
			t.Errorf("AddFromCalls %d = %+v, want %+v on %s", i, got, want, out.Dataset)
		}
	}
	if !reflect.DeepEqual(out.Cases, map[string]int{"default": 10, "concise": 10}) {
		t.Errorf("cases %v, want 10 per arm", out.Cases)
	}
}

func TestStartRoundsUp(t *testing.T) {
	r := newRig()
	r.st.put(core.KindOperation, "support.draft", t3.Add(-time.Hour), `{"group":"support","type":"chat","settings":{"model":"small-1"},`+
		`"variants":[{"name":"default","weight":40},{"name":"brief","weight":30},{"name":"concise","weight":30}]}`)
	out := r.start(t, input(3, 20))
	var arms []string
	for _, f := range r.filled {
		arms = append(arms, f.f.Variant)
		if f.f.Sample != 7 {
			t.Errorf("%s: sample %d, want 7", f.f.Variant, f.f.Sample)
		}
	}
	if !slices.Equal(arms, []string{"default", "brief", "concise"}) || out.Phase != 3 {
		t.Fatalf("arms %v of phase %d, want default, brief, concise of phase 3", arms, out.Phase)
	}
}

func TestStartNamesTheDataset(t *testing.T) {
	r := newRig()
	out := r.start(t, input(2, 20))
	want := []created{{principal, audit, "ab.draft-concise.p2-1764000000", "support.draft"}}
	if out.Dataset != "ab.draft-concise.p2-1764000000" || !reflect.DeepEqual(r.created, want) {
		t.Fatalf("dataset %s, created %+v; want %+v", out.Dataset, r.created, want)
	}
}

func TestStartRunsTheControlAsBaseline(t *testing.T) {
	r := newRig()
	out := r.start(t, input(2, 20))
	// The evals service puts the baseline first among the run's candidates, and refuses a candidate twice, so
	// the request names the control as the baseline only. It scores every replayed call: split all.
	want := core.StartRun{Suite: "draft-quality", Dataset: "ab.draft-concise.p2-1764000000", Candidates: []string{"variant:concise"},
		Baseline: "variant:default", Split: core.SplitAll, CapUSD: 2}
	if len(r.runner.starts) != 1 || !reflect.DeepEqual(r.runner.starts[0], want) || !reflect.DeepEqual(r.runner.who[0], principal) {
		t.Fatalf("StartRun %+v by %+v, want %+v", r.runner.starts, r.runner.who, want)
	}
	if out.RunID != "run-1" || out.Baseline != "variant:default" || !slices.Equal(out.Candidates, []string{"variant:default", "variant:concise"}) ||
		out.CapUSD != 2 {
		t.Fatalf("started %+v", out)
	}
}

func TestStartCapIsTheSmaller(t *testing.T) {
	for _, tc := range []struct {
		settings string
		want     float64
	}{
		{`{"ab":{"replay_cap_usd":3}}`, 3},
		{`{"ab":{"replay_cap_usd":8},"tests":{"run_cap_usd":6}}`, 6},
		{`{"tests":{"run_cap_usd":1}}`, 1},
		{`{}`, 2},
	} {
		r := newRig()
		r.st.objects["settings/project"] = json.RawMessage(tc.settings)
		out := r.start(t, input(2, 20))
		if out.CapUSD != tc.want || r.runner.starts[0].CapUSD != tc.want {
			t.Errorf("%s: cap %v, run cap %v; want %v", tc.settings, out.CapUSD, r.runner.starts[0].CapUSD, tc.want)
		}
	}
}

func TestStartRecordsTheReplay(t *testing.T) {
	r := newRig()
	r.start(t, input(2, 20))
	want := []savedReplay{{"demo", "draft-concise", 2, "run-1", "ab.draft-concise.p2-1764000000"}}
	if !reflect.DeepEqual(r.st.saved, want) {
		t.Fatalf("saved %+v, want %+v", r.st.saved, want)
	}
}

func TestStartUsesTheNewestPhase(t *testing.T) {
	r := newRig()
	out := r.start(t, input(0, 0))
	if out.Phase != 2 || out.Dataset != "ab.draft-concise.p2-1764000000" || r.filled[0].f.Since != t2 || r.filled[0].f.Sample != 25 {
		t.Fatalf("started %+v, filled %+v; want phase 2 with 25 per arm", out, r.filled)
	}
}

// wantError checks that err wraps kind and says msg.
func wantError(t *testing.T, what string, err, kind error, msg string) {
	t.Helper()
	if !errors.Is(err, kind) || err.Error() != msg {
		t.Errorf("%s: %v, want %v %q", what, err, kind, msg)
	}
}

// wantNothingWritten checks that no dataset was created or filled, no run started and no replay saved.
func (r *rig) wantNothingWritten(t *testing.T, what string) {
	t.Helper()
	if len(r.created) != 0 || len(r.filled) != 0 || len(r.runner.starts) != 0 || len(r.st.saved) != 0 {
		t.Errorf("%s: created %d, filled %d, runs %d, saved %d; want nothing", what, len(r.created), len(r.filled), len(r.runner.starts), len(r.st.saved))
	}
}

func TestStartRefusesASensitiveOperation(t *testing.T) {
	r := newRig()
	r.st.objects["operation/support.draft"] = json.RawMessage(`{"group":"support","type":"chat","sensitive":true,` +
		`"settings":{"model":"small-1"},"variants":[{"name":"default","weight":50},{"name":"concise","weight":50}]}`)
	_, err := replay.Start(context.Background(), r.env(), input(2, 20))
	wantError(t, "sensitive", err, core.ErrInvalid, "operation support.draft is sensitive: it has no captures to replay")
	r.wantNothingWritten(t, "sensitive")
}

func TestStartRefuses(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*fakeStore)
		in    func(replay.Input) replay.Input
		kind  error
		want  string
	}{
		{"a draft", func(s *fakeStore) {
			s.objects["experiment/draft-concise"] = json.RawMessage(expSpec(core.ExperimentDraft, nil, nil))
		},
			nil, core.ErrInvalid, "experiment draft-concise has not started"},
		{"phase 5", nil, func(in replay.Input) replay.Input { in.Phase = 5; return in },
			core.ErrInvalid, "experiment draft-concise has no phase 5"},
		{"a suite on another operation", func(s *fakeStore) {
			s.objects["suite/draft-quality"] = json.RawMessage(`{"operation":"support.reply","dataset":"x","scorers":[]}`)
		}, nil, core.ErrInvalid, "suite draft-quality runs on operation support.reply, not support.draft"},
		{"a control at weight 0", func(s *fakeStore) {
			s.put(core.KindOperation, "support.draft", t3.Add(-time.Hour), opSpec(0, 100, "small-1"))
		}, func(in replay.Input) replay.Input { in.Phase = 3; return in }, core.ErrInvalid, "the control default had weight 0 in phase 3"},
		{"sample 1001", nil, func(in replay.Input) replay.Input { in.Sample = 1001; return in },
			core.ErrInvalid, "sample must be between 1 and 1000"},
		{"a negative sample", nil, func(in replay.Input) replay.Input { in.Sample = -1; return in },
			core.ErrInvalid, "sample must be between 1 and 1000"},
		{"a long name", func(s *fakeStore) {
			name := strings.Repeat("x", 120)
			s.put(core.KindExperiment, name, t0, expSpec(core.ExperimentDraft, nil, nil))
			s.put(core.KindExperiment, name, t1, expSpec(core.ExperimentRunning, &t1, nil))
			s.put(core.KindExperiment, name, t3, expSpec(core.ExperimentStopped, &t1, &t3))
		}, func(in replay.Input) replay.Input { in.Experiment = strings.Repeat("x", 120); return in }, core.ErrInvalid,
			"dataset name ab." + strings.Repeat("x", 120) + ".p2-1764000000 is too long; use a shorter experiment name"},
		{"a missing suite", nil, func(in replay.Input) replay.Input { in.Suite = "nope"; return in },
			core.ErrNotFound, "suite nope does not exist"},
		{"a missing experiment", nil, func(in replay.Input) replay.Input { in.Experiment = "nope"; return in },
			core.ErrNotFound, "experiment nope does not exist"},
	} {
		r := newRig()
		if tc.setup != nil {
			tc.setup(r.st)
		}
		in := input(2, 20)
		if tc.in != nil {
			in = tc.in(in)
		}
		_, err := replay.Start(context.Background(), r.env(), in)
		wantError(t, tc.name, err, tc.kind, tc.want)
		r.wantNothingWritten(t, tc.name)
	}
}

func TestStartWithNoCasesStartsNoRun(t *testing.T) {
	r := newRig()
	r.added = func(replay.FromCalls) int { return 0 }
	_, err := replay.Start(context.Background(), r.env(), input(2, 20))
	wantError(t, "no cases", err, core.ErrInvalid, "phase 2 of experiment draft-concise has no captured calls to replay")
	if len(r.created) != 1 || len(r.filled) != 2 || len(r.runner.starts) != 0 || len(r.st.saved) != 0 {
		t.Fatalf("created %d, filled %d, runs %d, saved %d; want the dataset made and filled, no run, nothing saved",
			len(r.created), len(r.filled), len(r.runner.starts), len(r.st.saved))
	}
}

// TestStartRefusesAnExistingDataset: a second replay of the phase in the same second names the same dataset. The
// dataset write would answer the first replay's dataset as it is, and the refill would add no case.
func TestStartRefusesAnExistingDataset(t *testing.T) {
	r := newRig()
	r.st.datasets["ab.draft-concise.p2-1764000000"] = true
	_, err := replay.Start(context.Background(), r.env(), input(2, 20))
	wantError(t, "an existing dataset", err, core.ErrConflict, "dataset ab.draft-concise.p2-1764000000 already exists; try again in a second")
	r.wantNothingWritten(t, "an existing dataset")
}

func TestStartDryRunWritesNothing(t *testing.T) {
	r := newRig()
	in := input(2, 20)
	in.DryRun = true
	out := r.start(t, in)
	want := &replay.Started{Dataset: "ab.draft-concise.p2-1764000000", Phase: 2, Cases: map[string]int{"default": 10, "concise": 10},
		Baseline: "variant:default", Candidates: []string{"variant:default", "variant:concise"}, Changed: []string{}, CapUSD: 2}
	if !reflect.DeepEqual(out, want) {
		t.Fatalf("dry run = %+v, want %+v", out, want)
	}
	r.wantNothingWritten(t, "dry run")
}

func TestStartSaysWhatChanged(t *testing.T) {
	r := newRig()
	if out := r.start(t, input(2, 20)); len(out.Changed) != 0 || out.Changed == nil {
		t.Fatalf("changed %v with no change after the phase, want []", out.Changed)
	}
	r = newRig()
	// After the stop: no phase starts, but concise now runs another model.
	r.st.put(core.KindOperation, "support.draft", t4, opSpec(50, 50, "small-2"))
	if out := r.start(t, input(2, 20)); !slices.Equal(out.Changed, []string{"concise"}) {
		t.Fatalf("changed %v, want [concise]", out.Changed)
	}
	// A variant the operation no longer has changed too.
	r = newRig()
	r.st.put(core.KindOperation, "support.draft", t4, `{"group":"support","type":"chat","settings":{"model":"small-1"},"variants":[{"name":"default","weight":100}]}`)
	if out := r.start(t, input(2, 20)); !slices.Equal(out.Changed, []string{"concise"}) {
		t.Fatalf("changed %v with concise removed, want [concise]", out.Changed)
	}
	// The same settings with the keys in another order did not change.
	r = newRig()
	r.st.put(core.KindOperation, "support.draft", t4, `{"group":"support","type":"chat","settings":{"model":"small-1"},`+
		`"variants":[{"name":"default","weight":50},{"name":"concise","weight":50,"settings":{"max_tokens":200,"model":"small-1"}}]}`)
	if out := r.start(t, input(2, 20)); len(out.Changed) != 0 {
		t.Fatalf("changed %v with the same settings, want none", out.Changed)
	}
	// The operation's own model moved after the stop: default, which sets no model of its own, now runs it; concise
	// sets its own model and runs what it ran.
	r = newRig()
	r.st.put(core.KindOperation, "support.draft", t4, `{"group":"support","type":"chat","settings":{"model":"small-2"},"variants":[`+
		`{"name":"default","weight":50},{"name":"concise","weight":50,"settings":{"model":"small-1","max_tokens":200}}]}`)
	if out := r.start(t, input(2, 20)); !slices.Equal(out.Changed, []string{"default"}) {
		t.Fatalf("changed %v after the operation's model moved, want [default]", out.Changed)
	}
	// The operation's eval_gate is not something an arm runs.
	r = newRig()
	r.st.put(core.KindOperation, "support.draft", t4, `{"group":"support","type":"chat","settings":{"model":"small-1","eval_gate":"required"},`+
		`"variants":[{"name":"default","weight":50},{"name":"concise","weight":50,"settings":{"model":"small-1","max_tokens":200}}]}`)
	if out := r.start(t, input(2, 20)); len(out.Changed) != 0 {
		t.Fatalf("changed %v after an eval_gate change, want none", out.Changed)
	}
}
