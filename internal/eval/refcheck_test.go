// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"reflect"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// refStore answers GetObject, GetDataset and LoadSnapshot from its maps; any other call panics.
type refStore struct {
	core.Store
	objs     map[core.Kind]map[string]string // live specs by kind and name
	datasets map[string]bool
	ops      []string // the operations of the snapshot
}

func (f *refStore) GetObject(_ context.Context, project string, kind core.Kind, name string) (*core.Object, error) {
	spec, ok := f.objs[kind][name]
	if !ok {
		return nil, core.Errorf(core.ErrNotFound, "%s %s not found", kind, name)
	}
	return &core.Object{Project: project, Kind: kind, Name: name, Version: 1, Spec: json.RawMessage(spec)}, nil
}

func (f *refStore) GetDataset(_ context.Context, _, name string) (*core.Dataset, error) {
	if !f.datasets[name] {
		return nil, core.Errorf(core.ErrNotFound, "dataset %s not found", name)
	}
	return &core.Dataset{Name: name, Kind: core.DatasetCases}, nil
}

func (f *refStore) LoadSnapshot(_ context.Context, project string) (*core.Snapshot, error) {
	snap := &core.Snapshot{Project: project, Operations: map[string]core.OperationSpec{}}
	for _, op := range f.ops {
		snap.Operations[op] = core.OperationSpec{Group: "support", Type: core.TypeChat}
	}
	return snap, nil
}

const (
	refRubric = `{"criteria":[{"name":"helpful","question":"q","choices":[{"key":"yes","score":1},{"key":"no","score":0}]}]}`
	refJudge  = `{"rubric":"helpful","kind":"classify","model":"judge-1"}`
	refModel  = `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"judge-1"}]}]}`
	refFamily = `{"catalog_family":"acme/swift","current":"judge-1"}`
)

// refRegistry is a live registry in which every name of the run refRun builds resolves.
func refRegistry() *refStore {
	return &refStore{
		objs: map[core.Kind]map[string]string{
			core.KindRubric: {"helpful": refRubric},
			core.KindJudge:  {"helpful": refJudge},
			core.KindModel:  {"judge-1": refModel, "small-1": refModel},
			core.KindFamily: {"swift": refFamily},
		},
		datasets: map[string]bool{"support-gold": true},
		ops:      []string{"support.reply"},
	}
}

// refRun is a run of suite support-quality on support.reply over support-gold, whose judge scorer names judge
// helpful, with the specs Start copies.
func refRun(kind string) *core.EvalRun {
	suite := &core.SuiteSpec{Operation: "support.reply", Dataset: "support-gold", Scorers: []core.ScorerSpec{
		{Name: "non-empty", Type: core.ScorerRegex, Pattern: `\S`},
		{Name: "helpful", Type: core.ScorerJudge, Judge: "helpful"},
	}}
	return &core.EvalRun{ID: "run-1", Project: "demo", Kind: kind, Suite: "support-quality", Dataset: suite.Dataset,
		Specs: core.RunSpecs{Suite: suite, Judges: map[string]core.RunJudge{"helpful": {Version: 1}}}}
}

func TestStartCheckNamesMissing(t *testing.T) {
	const prefix = "this run names objects that do not exist: "
	for _, c := range []struct {
		name string
		edit func(st *refStore, run *core.EvalRun)
		want string // "" means the start passes
	}{
		{"everything present", func(*refStore, *core.EvalRun) {}, ""},
		{"dataset missing", func(st *refStore, _ *core.EvalRun) { delete(st.datasets, "support-gold") }, "dataset support-gold"},
		{"operation not in the snapshot", func(_ *refStore, run *core.EvalRun) { run.Specs.Suite.Operation = "support.old" },
			"operation support.old"},
		{"operation and dataset missing", func(st *refStore, run *core.EvalRun) {
			run.Specs.Suite.Operation = "support.old"
			delete(st.datasets, "support-gold")
		}, "operation support.old; dataset support-gold"},
		{"judge missing", func(st *refStore, _ *core.EvalRun) { delete(st.objs[core.KindJudge], "helpful") }, "judge helpful"},
		{"a judge that does not decode", func(st *refStore, _ *core.EvalRun) {
			st.objs[core.KindJudge]["helpful"] = `{"rubric":"helpful","kind":"classify","model":"judge-1","colour":1}`
		}, "judge helpful"},
		{"rubric missing", func(st *refStore, _ *core.EvalRun) { delete(st.objs[core.KindRubric], "helpful") }, "rubric helpful"},
		{"a rubric that does not decode", func(st *refStore, _ *core.EvalRun) { st.objs[core.KindRubric]["helpful"] = `{"criteria":[]}` },
			"rubric helpful"},
		{"model missing", func(st *refStore, _ *core.EvalRun) { delete(st.objs[core.KindModel], "judge-1") }, "model judge-1"},
		{"rubric and model missing", func(st *refStore, _ *core.EvalRun) {
			delete(st.objs[core.KindRubric], "helpful")
			delete(st.objs[core.KindModel], "judge-1")
		}, "rubric helpful; model judge-1"},
		{"a panel model missing", func(st *refStore, _ *core.EvalRun) {
			st.objs[core.KindJudge]["helpful"] = `{"rubric":"helpful","kind":"classify","panel":["small-1","ghost"]}`
		}, "model ghost"},
		{"a family counts as a model", func(st *refStore, _ *core.EvalRun) {
			st.objs[core.KindJudge]["helpful"] = `{"rubric":"helpful","kind":"classify","model":"swift"}`
		}, ""},
		{"a runner judge names no model", func(st *refStore, _ *core.EvalRun) {
			st.objs[core.KindJudge]["helpful"] = `{"rubric":"helpful","kind":"classify","runner":"claude/sonnet"}`
			delete(st.objs[core.KindModel], "judge-1")
		}, ""},
		{"a pairwise scorer's judge missing", func(_ *refStore, run *core.EvalRun) {
			run.Specs.Suite.Scorers = append(run.Specs.Suite.Scorers, core.ScorerSpec{Name: "vs", Type: core.ScorerPairwise, Judge: "nobody"})
		}, "judge nobody"},
		{"a calibration run's judge missing", func(_ *refStore, run *core.EvalRun) {
			run.Kind, run.Suite, run.Dataset, run.Specs = core.RunKindCalibration, "", "", core.RunSpecs{Judges: map[string]core.RunJudge{"stray": {}}}
		}, "judge stray"},
		{"a calibration run", func(_ *refStore, run *core.EvalRun) {
			run.Kind, run.Suite, run.Dataset, run.Specs = core.RunKindCalibration, "", "", core.RunSpecs{Judges: map[string]core.RunJudge{"helpful": {}}}
		}, ""},
		{"a backfill run reads calls, not the dataset", func(st *refStore, run *core.EvalRun) {
			run.Kind = core.RunKindBackfill
			delete(st.datasets, "support-gold")
		}, ""},
		{"an online run reads calls, not the dataset", func(st *refStore, run *core.EvalRun) {
			run.Kind = core.RunKindOnline
			delete(st.datasets, "support-gold")
		}, ""},
	} {
		st, run := refRegistry(), refRun(core.RunKindRun)
		c.edit(st, run)
		svc := New(Options{Store: st, Registry: registry.New(st, time.Hour, slog.New(slog.DiscardHandler))})
		err := refCheck(context.Background(), &Exec{Run: run, Svc: svc}, core.Principal{Project: "demo"})
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: %v, want the start to pass", c.name, err)
		case c.want != "" && (!errors.Is(err, core.ErrInvalid) || err.Error() != prefix+c.want):
			t.Errorf("%s: got %v, want invalid %q", c.name, err, prefix+c.want)
		}
	}
}

// TestStartCheckRegistered: refCheck is one of the start checks Start runs.
func TestStartCheckRegistered(t *testing.T) {
	for _, c := range startChecks {
		if reflect.ValueOf(c).Pointer() == reflect.ValueOf(refCheck).Pointer() {
			return
		}
	}
	t.Errorf("refCheck is not a registered start check")
}

// TestRefcheckSkipsOperationOnTraceSuite: a trace or session suite has no operation, so refCheck never names one
// for it, while a call suite's missing operation is still refused.
func TestRefcheckSkipsOperationOnTraceSuite(t *testing.T) {
	for _, c := range []struct {
		subject string
		want    string // "" means the start passes
	}{
		{core.SubjectTrace, ""},
		{core.SubjectSession, ""},
		{core.SubjectCall, "this run names objects that do not exist: operation support.old"},
	} {
		st, run := refRegistry(), refRun(core.RunKindRun)
		run.Specs.Suite.Subject, run.Specs.Suite.Operation = c.subject, "support.old"
		svc := New(Options{Store: st, Registry: registry.New(st, time.Hour, slog.New(slog.DiscardHandler))})
		err := refCheck(context.Background(), &Exec{Run: run, Svc: svc}, core.Principal{Project: "demo"})
		switch {
		case c.want == "" && err != nil:
			t.Errorf("subject %s: %v, want the start to pass", c.subject, err)
		case c.want != "" && (!errors.Is(err, core.ErrInvalid) || err.Error() != c.want):
			t.Errorf("subject %s: got %v, want invalid %q", c.subject, err, c.want)
		}
	}
}
